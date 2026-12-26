package rtsp

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	rtspauth "github.com/bluenviron/gortsplib/v5/pkg/auth"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/headers"
	"github.com/bluenviron/gortsplib/v5/pkg/liberrors"
	"github.com/google/uuid"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/counterdumper"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/errordumper"
	"github.com/bluenviron/mediamtx/internal/externalcmd"
	"github.com/bluenviron/mediamtx/internal/hooks"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/rtsp"
	"github.com/bluenviron/mediamtx/internal/stream"
)

func profileLabel(p headers.TransportProfile) string {
	switch p {
	case headers.TransportProfileSAVP:
		return "SAVP"
	case headers.TransportProfileAVP:
		return "AVP"
	}
	return "unknown"
}

type sessionParent interface {
	logger.Writer
	getConnByRConnUnsafe(rconn *gortsplib.ServerConn) *conn
}

type session struct {
	encryption      bool
	transports      conf.RTSPTransports
	rsession        *gortsplib.ServerSession
	rconn           *gortsplib.ServerConn
	rserver         *gortsplib.Server
	externalCmdPool *externalcmd.Pool
	pathManager     serverPathManager
	parent          sessionParent

	uuid                        uuid.UUID
	created                     time.Time
	pathConf                    *conf.Path // record only
	path                        defs.Path
	stream                      *stream.Stream
	rtspStream                  *gortsplib.ServerStream
	onUnreadHook                func()
	inboundRTPPacketsLost       *counterdumper.Dumper
	inboundRTPPacketsInError    *errordumper.Dumper
	outboundRTPPacketsDiscarded *counterdumper.Dumper
	mutex                       sync.RWMutex
	user                        string
	expiresAt                   *time.Time
	expiryTimer                 *time.Timer
	userAgent                   string
	mpegtsDemuxer               *rtsp.MPEGTSDemuxer
}

func (s *session) initialize() {
	s.uuid = uuid.New()
	s.created = time.Now()

	s.inboundRTPPacketsLost = &counterdumper.Dumper{
		OnReport: func(val uint64) {
			s.Log(logger.Warn, "%d RTP %s lost",
				val,
				func() string {
					if val == 1 {
						return "packet"
					}
					return "packets"
				}())
		},
	}
	s.inboundRTPPacketsLost.Start()

	s.inboundRTPPacketsInError = &errordumper.Dumper{
		OnReport: func(val uint64, last error) {
			if val == 1 {
				s.Log(logger.Warn, "decode error: %v", last)
			} else {
				s.Log(logger.Warn, "%d decode errors, last was: %v", val, last)
			}
		},
	}
	s.inboundRTPPacketsInError.Start()

	s.outboundRTPPacketsDiscarded = &counterdumper.Dumper{
		OnReport: func(val uint64) {
			s.Log(logger.Warn, "reader is too slow, discarding %d %s",
				val,
				func() string {
					if val == 1 {
						return "frame"
					}
					return "frames"
				}())
		},
	}
	s.outboundRTPPacketsDiscarded.Start()

	s.Log(logger.Info, "created by %v", s.rconn.NetConn().RemoteAddr())
}

// Close closes a Session.
// this is not always called, so things that need to be released
// must go in onClose().
func (s *session) Close() {
	s.rsession.Close()
}

func (s *session) remoteAddr() net.Addr {
	return s.rconn.NetConn().RemoteAddr()
}

// Log implements logger.Writer.
func (s *session) Log(level logger.Level, format string, args ...any) {
	id := hex.EncodeToString(s.uuid[:4])
	s.parent.Log(level, "[session %s] "+format, append([]any{id}, args...)...)
}

// onClose is called by rtspServer.
func (s *session) onClose(err error) {
	s.mutex.Lock()
	if s.expiryTimer != nil {
		s.expiryTimer.Stop()
	}
	s.mutex.Unlock()

	if s.rsession.State() == gortsplib.ServerSessionStatePlay {
		s.onUnreadHook()
	}

	if s.mpegtsDemuxer != nil {
		s.mpegtsDemuxer.Close()
	}

	switch s.rsession.State() {
	case gortsplib.ServerSessionStateInitial:
		// the reader was added by onSetup(), but the SETUP request
		// was then rejected by the library, leaving the session in its initial state.
		if s.path != nil {
			s.path.RemoveReader(defs.PathRemoveReaderReq{Author: s})
		}

	case gortsplib.ServerSessionStatePrePlay, gortsplib.ServerSessionStatePlay:
		s.path.RemoveReader(defs.PathRemoveReaderReq{Author: s})

	case gortsplib.ServerSessionStateRecord:
		if s.path != nil {
			reason := defs.PublisherCloseReasonDisconnected
			if _, ok := errors.AsType[liberrors.ErrServerSessionTornDown](err); ok {
				reason = defs.PublisherCloseReasonUnpublished
			}
			s.path.RemovePublisher(defs.PathRemovePublisherReq{Author: s, Reason: reason})
		}
	}

	s.path = nil
	s.stream = nil

	s.outboundRTPPacketsDiscarded.Stop()
	s.inboundRTPPacketsInError.Stop()
	s.inboundRTPPacketsLost.Stop()

	s.Log(logger.Info, "destroyed: %v", err)
}

// onAnnounce is called by rtspServer.
func (s *session) onAnnounce(c *conn, ctx *gortsplib.ServerHandlerOnAnnounceCtx) (*base.Response, error) {
	if len(ctx.Path) == 0 || ctx.Path[0] != '/' {
		return &base.Response{
			StatusCode: base.StatusBadRequest,
		}, fmt.Errorf("invalid path")
	}
	ctx.Path = ctx.Path[1:]

	// CustomVerifyFunc prevents hashed credentials from working.
	// Use it only when strictly needed.
	var customVerifyFunc func(expectedUser, expectedPass string) bool
	if slices.Contains(c.authMethods, rtspauth.MethodDigestMD5) {
		customVerifyFunc = func(expectedUser, expectedPass string) bool {
			return c.rconn.VerifyCredentials(ctx.Request, expectedUser, expectedPass)
		}
	}

	var userAgent string
	if ua, ok := ctx.Request.Header["User-Agent"]; ok && len(ua) > 0 {
		userAgent = ua[0]
	}

	res, err := s.pathManager.FindPathConf(defs.PathFindPathConfReq{
		Author: s,
		AccessRequest: defs.PathAccessRequest{
			Name:                 ctx.Path,
			Query:                ctx.Query,
			Publish:              true,
			UserAgent:            userAgent,
			Proto:                auth.ProtocolRTSP,
			ID:                   &s.uuid,
			Credentials:          rtsp.Credentials(ctx.Request),
			IP:                   c.ip(),
			CustomVerifyFunc:     customVerifyFunc,
			EnableAskCredentials: true,
		},
	})
	if err != nil {
		if terr, ok := errors.AsType[*auth.Error](err); ok {
			return c.handleAuthError(terr)
		}

		return &base.Response{
			StatusCode: base.StatusBadRequest,
		}, err
	}

	s.pathConf = res.Conf

	s.mutex.Lock()
	s.user = res.AuthRes.User
	s.expiresAt = res.AuthRes.ExpiresAt
	if s.expiresAt != nil {
		s.expiryTimer = time.AfterFunc(time.Until(*s.expiresAt), s.Close)
	}
	s.userAgent = userAgent
	s.mutex.Unlock()

	return &base.Response{
		StatusCode: base.StatusOK,
	}, nil
}

// onSetup is called by rtspServer.
func (s *session) onSetup(c *conn, ctx *gortsplib.ServerHandlerOnSetupCtx,
) (*base.Response, *gortsplib.ServerStream, error) {
	if len(ctx.Path) == 0 || ctx.Path[0] != '/' {
		return &base.Response{
			StatusCode: base.StatusBadRequest,
		}, nil, fmt.Errorf("invalid path")
	}
	ctx.Path = ctx.Path[1:]

	// in case the client is setupping a stream with UDP or UDP-multicast, and these
	// transport protocols are disabled, gortsplib already blocks the request.
	// we only have to handle the case in which the transport protocol is TCP
	// and it is disabled.
	if ctx.Transport.Protocol == gortsplib.ProtocolTCP {
		if _, ok := s.transports[gortsplib.ProtocolTCP]; !ok {
			return &base.Response{
				StatusCode: base.StatusUnsupportedTransport,
			}, nil, nil
		}
	}

	// CustomVerifyFunc prevents hashed credentials from working.
	// Use it only when strictly needed.
	var customVerifyFunc func(expectedUser, expectedPass string) bool
	if slices.Contains(c.authMethods, rtspauth.MethodDigestMD5) {
		customVerifyFunc = func(expectedUser, expectedPass string) bool {
			return c.rconn.VerifyCredentials(ctx.Request, expectedUser, expectedPass)
		}
	}

	var userAgent string
	if ua, ok := ctx.Request.Header["User-Agent"]; ok && len(ua) > 0 {
		userAgent = ua[0]
	}

	switch s.rsession.State() {
	case gortsplib.ServerSessionStateInitial: // play
		res, err := s.pathManager.AddReader(defs.PathAddReaderReq{
			Author: s,
			AccessRequest: defs.PathAccessRequest{
				Name:                 ctx.Path,
				Query:                ctx.Query,
				UserAgent:            userAgent,
				Proto:                auth.ProtocolRTSP,
				ID:                   &s.uuid,
				Credentials:          rtsp.Credentials(ctx.Request),
				IP:                   c.ip(),
				CustomVerifyFunc:     customVerifyFunc,
				EnableAskCredentials: true,
			},
		})
		if err != nil {
			if terr, ok := errors.AsType[*auth.Error](err); ok {
				res, err2 := c.handleAuthError(terr)
				return res, nil, err2
			}

			if _, ok := errors.AsType[*defs.PathNoStreamAvailableError](err); ok {
				return &base.Response{
					StatusCode: base.StatusNotFound,
				}, nil, err
			}

			return &base.Response{
				StatusCode: base.StatusBadRequest,
			}, nil, err
		}

		var rtspStream *gortsplib.ServerStream
		if !s.encryption {
			rtspStream, err = res.Stream.RTSPStream(s.rserver)
		} else {
			rtspStream, err = res.Stream.RTSPSStream(s.rserver)
		}

		if err != nil {
			res.Path.RemoveReader(defs.PathRemoveReaderReq{Author: s})
			return &base.Response{
				StatusCode: base.StatusBadRequest,
			}, nil, err
		}

		s.stream = res.Stream
		s.rtspStream = rtspStream
		s.path = res.Path

		s.mutex.Lock()
		s.user = res.AuthRes.User
		s.expiresAt = res.AuthRes.ExpiresAt
		if s.expiresAt != nil {
			s.expiryTimer = time.AfterFunc(time.Until(*s.expiresAt), s.Close)
		}
		s.userAgent = userAgent
		s.mutex.Unlock()

		return &base.Response{
			StatusCode: base.StatusOK,
		}, s.rtspStream, nil

	case gortsplib.ServerSessionStatePrePlay: // play, subsequent calls
		return &base.Response{
			StatusCode: base.StatusOK,
		}, s.rtspStream, nil

	default: // record
		return &base.Response{
			StatusCode: base.StatusOK,
		}, nil, nil
	}
}

// onPlay is called by rtspServer.
func (s *session) onPlay(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
	h := make(base.Header)

	if s.rsession.State() == gortsplib.ServerSessionStatePrePlay {
		s.Log(logger.Info, "is reading from path '%s', with %s, %s",
			s.path.Name(),
			s.rsession.Transport().Protocol,
			defs.MediasInfo(s.rsession.Medias()))

		s.onUnreadHook = hooks.OnRead(hooks.OnReadParams{
			Logger:          s,
			ExternalCmdPool: s.externalCmdPool,
			Conf:            s.path.SafeConf(),
			ExternalCmdEnv:  s.path.ExternalCmdEnv(),
			Reader:          *s.APIReaderDescribe(),
			Query:           s.rsession.Query(),
		})
	}

	return &base.Response{
		StatusCode: base.StatusOK,
		Header:     h,
	}, nil
}

// onRecord is called by rtspServer.
func (s *session) onRecord(_ *gortsplib.ServerHandlerOnRecordCtx) (*base.Response, error) {
	if s.pathConf.RTSPDemuxMpegts {
		mpegtsMedia, mpegtsFormat := rtsp.FindSingleMPEGTSFormat(s.rsession.AnnouncedDescription())
		if mpegtsFormat != nil {
			s.Log(logger.Info, "MPEG-TS demux mode enabled, starting demuxer...")

			onTracks := func(desc *description.Session) (*stream.SubStream, error) {
				res, err := s.pathManager.AddPublisher(defs.PathAddPublisherReq{
					Author:        s,
					Desc:          desc,
					UseRTPPackets: false,
					ReplaceNTP:    true,
					ConfToMatch:   s.pathConf,
					AccessRequest: defs.PathAccessRequest{
						Name:     s.rsession.Path()[1:],
						Query:    s.rsession.Query(),
						Publish:  true,
						SkipAuth: true,
					},
				})
				if err != nil {
					return nil, fmt.Errorf("failed to add publisher: %w", err)
				}

				s.path = res.Path

				return res.SubStream, nil
			}

			s.mpegtsDemuxer = &rtsp.MPEGTSDemuxer{
				Source:       s.rsession,
				Log:          s,
				Media:        mpegtsMedia,
				Format:       mpegtsFormat,
				DecodeErrors: s.inboundRTPPacketsInError,
				OnTracks:     onTracks,
				OnError: func(err error) {
					s.Log(logger.Error, "demux error: %v", err)
					s.Close()
				},
			}
			err := s.mpegtsDemuxer.Initialize()
			if err != nil {
				return &base.Response{
					StatusCode: base.StatusInternalServerError,
				}, err
			}

			return &base.Response{
				StatusCode: base.StatusOK,
			}, nil
		}
	}

	res, err := s.pathManager.AddPublisher(defs.PathAddPublisherReq{
		Author:        s,
		Desc:          s.rsession.AnnouncedDescription(),
		UseRTPPackets: true,
		ReplaceNTP:    !s.pathConf.UseAbsoluteTimestamp,
		ConfToMatch:   s.pathConf,
		AccessRequest: defs.PathAccessRequest{
			Name:      s.rsession.Path()[1:],
			Query:     s.rsession.Query(),
			UserAgent: s.userAgent,
			Publish:   true,
			SkipAuth:  true,
		},
	})
	if err != nil {
		return &base.Response{
			StatusCode: base.StatusBadRequest,
		}, err
	}

	rtsp.ToStream(
		s.rsession,
		s.rsession.AnnouncedDescription().Medias,
		res.Path.SafeConf(),
		&res.SubStream,
		s)

	s.path = res.Path

	return &base.Response{
		StatusCode: base.StatusOK,
	}, nil
}

// onPause is called by rtspServer.
func (s *session) onPause(_ *gortsplib.ServerHandlerOnPauseCtx) (*base.Response, error) {
	// we can't close mpegtsDemuxer during pause because OnPacketRTP() is paused after onPause(),
	// therefore a call to pipeWriter.CloseWithError() would cause a race condition.
	if s.mpegtsDemuxer != nil {
		return &base.Response{
			StatusCode: base.StatusBadRequest,
		}, fmt.Errorf("cannot pause in MPEG-TS demux mode")
	}

	switch s.rsession.State() {
	case gortsplib.ServerSessionStatePlay:
		s.onUnreadHook()

	case gortsplib.ServerSessionStateRecord:
		s.path.RemovePublisher(defs.PathRemovePublisherReq{Author: s, Reason: defs.PublisherCloseReasonUnpublished})
	}

	return &base.Response{
		StatusCode: base.StatusOK,
	}, nil
}

// APIReaderDescribe implements reader.
func (s *session) APIReaderDescribe() *defs.APIPathReader {
	return &defs.APIPathReader{
		Type: func() defs.APIPathReaderType {
			if s.encryption {
				return defs.APIPathReaderTypeRTSPSSession
			}
			return defs.APIPathReaderTypeRTSPSession
		}(),
		ID: s.uuid.String(),
	}
}

// APISourceDescribe implements source.
func (s *session) APISourceDescribe() *defs.APIPathSource {
	return &defs.APIPathSource{
		Type: func() defs.APIPathSourceType {
			if s.encryption {
				return defs.APIPathSourceTypeRTSPSSession
			}
			return defs.APIPathSourceTypeRTSPSession
		}(),
		ID: s.uuid.String(),
	}
}

// onPacketLost is called by rtspServer.
func (s *session) onPacketsLost(ctx *gortsplib.ServerHandlerOnPacketsLostCtx) {
	s.inboundRTPPacketsLost.Add(ctx.Lost)
}

// onDecodeError is called by rtspServer.
func (s *session) onDecodeError(ctx *gortsplib.ServerHandlerOnDecodeErrorCtx) {
	s.inboundRTPPacketsInError.Add(ctx.Error)
}

// onStreamWriteError is called by rtspServer.
func (s *session) onStreamWriteError(_ *gortsplib.ServerHandlerOnStreamWriteErrorCtx) {
	// currently the only error returned by OnStreamWriteError is ErrServerWriteQueueFull
	s.outboundRTPPacketsDiscarded.Increase()
}

func (s *session) apiItem() *defs.APIRTSPSession {
	stats := s.rsession.Stats()

	s.mutex.RLock()
	defer s.mutex.RUnlock()

	transport := s.rsession.Transport()

	transportProtocol := func() *string {
		if transport == nil {
			return nil
		}
		v := transport.Protocol.String()
		return &v
	}()

	transportProfile := func() *string {
		if transport == nil {
			return nil
		}
		v := profileLabel(transport.Profile)
		return &v
	}()

	return &defs.APIRTSPSession{
		ID:         s.uuid,
		Created:    s.created,
		RemoteAddr: s.remoteAddr().String(),
		State: func() defs.APIRTSPSessionState {
			state := s.rsession.State()
			switch state {
			case gortsplib.ServerSessionStatePlay:
				return defs.APIRTSPSessionStateRead

			case gortsplib.ServerSessionStateRecord:
				return defs.APIRTSPSessionStatePublish

			default:
				return defs.APIRTSPSessionStateIdle
			}
		}(),
		Path: func() string {
			pa := s.rsession.Path()
			if len(pa) >= 1 {
				return pa[1:]
			}
			return ""
		}(),
		Query:             s.rsession.Query(),
		User:              s.user,
		ExpiresAt:         s.expiresAt,
		UserAgent:         s.userAgent,
		TransportProtocol: transportProtocol,
		TransportProfile:  transportProfile,
		Transport:         transportProtocol,
		Profile:           transportProfile,
		Conns: func() []uuid.UUID {
			ret := []uuid.UUID{}

			for _, rconn := range s.rsession.Conns() {
				conn := s.parent.getConnByRConnUnsafe(rconn)
				if conn != nil {
					ret = append(ret, conn.uuid)
				}
			}

			return ret
		}(),
		InboundBytes:                   stats.InboundBytes,
		InboundRTPPackets:              stats.InboundRTPPackets,
		InboundRTPPacketsLost:          stats.InboundRTPPacketsLost,
		InboundRTPPacketsInError:       stats.InboundRTPPacketsInError,
		InboundRTPPacketsJitter:        stats.InboundRTPPacketsJitter,
		InboundRTCPPackets:             stats.InboundRTCPPackets,
		InboundRTCPPacketsInError:      stats.InboundRTCPPacketsInError,
		OutboundBytes:                  stats.OutboundBytes,
		OutboundRTPPackets:             stats.OutboundRTPPackets,
		OutboundRTPPacketsReportedLost: stats.OutboundRTPPacketsReportedLost,
		OutboundRTPPacketsDiscarded:    s.outboundRTPPacketsDiscarded.Get(),
		OutboundRTCPPackets:            stats.OutboundRTCPPackets,
		BytesReceived:                  stats.InboundBytes,
		BytesSent:                      stats.OutboundBytes,
		RTPPacketsReceived:             stats.InboundRTPPackets,
		RTPPacketsSent:                 stats.OutboundRTPPackets,
		RTPPacketsLost:                 stats.InboundRTPPacketsLost,
		RTPPacketsInError:              stats.InboundRTPPacketsInError,
		RTPPacketsJitter:               stats.InboundRTPPacketsJitter,
		RTCPPacketsReceived:            stats.InboundRTCPPackets,
		RTCPPacketsSent:                stats.OutboundRTCPPackets,
		RTCPPacketsInError:             stats.InboundRTCPPacketsInError,
	}
}
