// Package rtsp contains the RTSP static source.
package rtsp

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/headers"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/counterdumper"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/errordumper"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/packetdumper"
	"github.com/bluenviron/mediamtx/internal/protocols/rtsp"
	ptls "github.com/bluenviron/mediamtx/internal/protocols/tls"
	"github.com/bluenviron/mediamtx/internal/stream"
)

func createRangeHeader(cnf *conf.Path) (*headers.Range, error) {
	switch cnf.RTSPRangeType {
	case conf.RTSPRangeTypeClock:
		start, err := time.Parse("20060102T150405Z", cnf.RTSPRangeStart)
		if err != nil {
			return nil, err
		}

		return &headers.Range{
			Value: &headers.RangeUTC{
				Start: start,
			},
		}, nil

	case conf.RTSPRangeTypeNPT:
		start, err := time.ParseDuration(cnf.RTSPRangeStart)
		if err != nil {
			return nil, err
		}

		return &headers.Range{
			Value: &headers.RangeNPT{
				Start: start,
			},
		}, nil

	case conf.RTSPRangeTypeSMPTE:
		start, err := time.ParseDuration(cnf.RTSPRangeStart)
		if err != nil {
			return nil, err
		}

		return &headers.Range{
			Value: &headers.RangeSMPTE{
				Start: headers.RangeSMPTETime{
					Time: start,
				},
			},
		}, nil

	default:
		return nil, nil
	}
}

type parent interface {
	logger.Writer
	SetReady(req defs.PathSourceStaticSetReadyReq) defs.PathSourceStaticSetReadyRes
	SetNotReady(req defs.PathSourceStaticSetNotReadyReq)
}

// Source is a RTSP static source.
type Source struct {
	DumpPackets        bool
	ReadTimeout        conf.Duration
	WriteTimeout       conf.Duration
	WriteQueueSize     int
	UDPReadBufferSize  uint
	UDPWriteBufferSize uint
	UDPMaxPayloadSize  int
	Parent             parent

	mutex  sync.RWMutex
	client *gortsplib.Client
}

// Log implements logger.Writer.
func (s *Source) Log(level logger.Level, format string, args ...any) {
	s.Parent.Log(level, "[RTSP source] "+format, args...)
}

// Info returns runtime information.
func (s *Source) Info() defs.StaticSourceInfo {
	s.mutex.RLock()
	defer s.mutex.RUnlock()

	if s.client == nil {
		return defs.StaticSourceInfo{}
	}

	stats := s.client.Stats().Session

	transport := ""
	if tr := s.client.Transport(); tr.Session != nil {
		transport = tr.Session.Protocol.String()
	}

	remoteAddr := ""
	if netConn := s.client.NetConn(); netConn != nil {
		remoteAddr = netConn.RemoteAddr().String()
	}

	return defs.StaticSourceInfo{
		TypeSpecific: &defs.APIStaticSourceTypeSpecificRTSP{
			RemoteAddr:                remoteAddr,
			Transport:                 transport,
			InboundBytes:              stats.InboundBytes,
			InboundRTPPackets:         stats.InboundRTPPackets,
			InboundRTPPacketsLost:     stats.InboundRTPPacketsLost,
			InboundRTPPacketsInError:  stats.InboundRTPPacketsInError,
			InboundRTPPacketsJitter:   stats.InboundRTPPacketsJitter,
			InboundRTPPacketsJitterUs: normalizedJitterUs(stats),
			InboundRTCPPackets:        stats.InboundRTCPPackets,
			InboundRTCPPacketsInError: stats.InboundRTCPPacketsInError,
			OutboundBytes:             stats.OutboundBytes,
			OutboundRTPPackets:        stats.OutboundRTPPackets,
			OutboundRTCPPackets:       stats.OutboundRTCPPackets,
		},
	}
}

// gortsplib's aggregate jitter averages RTP clock ticks across formats, which
// cannot be converted after averaging streams with different clock rates.
func normalizedJitterUs(stats gortsplib.SessionStats) *float64 {
	var total float64
	var count int
	for _, media := range stats.Medias {
		for forma, formatStats := range media.Formats {
			if formatStats.InboundRTPPackets == 0 {
				continue
			}
			clockRate := forma.ClockRate()
			if clockRate <= 0 {
				return nil
			}
			total += formatStats.InboundRTPPacketsJitter * 1_000_000 / float64(clockRate)
			count++
		}
	}
	if count == 0 {
		return nil
	}
	value := total / float64(count)
	return &value
}

// Run implements StaticSource.
func (s *Source) Run(params defs.StaticSourceRunParams) error {
	s.Log(logger.Debug, "connecting")

	packetsLost := &counterdumper.Dumper{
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

	packetsLost.Start()
	defer packetsLost.Stop()

	decodeErrors := &errordumper.Dumper{
		OnReport: func(val uint64, last error) {
			if val == 1 {
				s.Log(logger.Warn, "decode error: %v", last)
			} else {
				s.Log(logger.Warn, "%d decode errors, last was: %v", val, last)
			}
		},
	}

	decodeErrors.Start()
	defer decodeErrors.Stop()

	u0, err := url.Parse(params.ResolvedSource)
	if err != nil {
		return err
	}

	udpReadBufferSize := s.UDPReadBufferSize
	if params.Conf.RTSPUDPReadBufferSize != nil {
		udpReadBufferSize = *params.Conf.RTSPUDPReadBufferSize
	}

	c := &gortsplib.Client{
		Protocol:           params.Conf.RTSPTransport.Protocol,
		ReadTimeout:        time.Duration(s.ReadTimeout),
		WriteTimeout:       time.Duration(s.WriteTimeout),
		UDPReadBufferSize:  int(udpReadBufferSize),
		UDPWriteBufferSize: int(s.UDPWriteBufferSize),
		WriteQueueSize:     s.WriteQueueSize,
		MaxPacketSize:      s.UDPMaxPayloadSize,
		AnyPortEnable:      params.Conf.RTSPAnyPort,
		UDPSourcePortRange: [2]uint16{
			uint16(params.Conf.RTSPUDPSourcePortRange[0]),
			uint16(params.Conf.RTSPUDPSourcePortRange[1]),
		},
		OnRequest: func(req *base.Request) {
			if params.Conf.RTSPScale != "" && req.Method == base.Play {
				if req.Header == nil {
					req.Header = base.Header{}
				}
				req.Header["Scale"] = base.HeaderValue{params.Conf.RTSPScale}
			}

			s.Log(logger.Debug, "[c->s] %s", rtsp.RequestForLog(req))
		},
		OnResponse: func(res *base.Response) {
			s.Log(logger.Debug, "[s->c] %v", res)
		},
		OnTransportSwitch: func(err error) {
			s.Log(logger.Warn, err.Error())
		},
		OnPacketsLost: func(lost uint64) {
			packetsLost.Add(lost)
		},
		OnDecodeError: func(err error) {
			decodeErrors.Add(err)
		},
	}

	switch u0.Scheme {
	case "rtsp+http", "rtsps+http":
		c.Tunnel = gortsplib.TunnelHTTP
	case "rtsp+ws", "rtsps+ws":
		c.Tunnel = gortsplib.TunnelWebSocket
	}

	switch u0.Scheme {
	case "rtsp", "rtsp+http", "rtsp+ws":
		u0.Scheme = "rtsp"
	default:
		u0.Scheme = "rtsps"
	}

	u, err := base.ParseURL(u0.String())
	if err != nil {
		return err
	}

	c.Scheme = u.Scheme
	c.Host = u.Host

	tlsConfig := ptls.MakeConfig(params.Conf.SourceFingerprint)

	if s.DumpPackets {
		c.DialContext = (&packetdumper.DialContext{
			Prefix: u.Scheme + "_source_conn",
		}).Do

		c.DialTLSContext = (&packetdumper.DialTLSContext{
			DialContext: c.DialContext,
			TLSConfig:   tlsConfig,
		}).Do
	} else {
		c.TLSConfig = tlsConfig
	}

	c.ListenPacket = func(network, address string) (net.PacketConn, error) {
		pc, err2 := net.ListenPacket(network, address)
		if err2 != nil {
			return nil, err2
		}

		if s.DumpPackets {
			pc2 := &packetdumper.PacketConn{
				Wrapped: pc,
				Prefix:  u.Scheme + "_source_packet_conn",
			}
			err2 = pc2.Initialize()
			if err2 != nil {
				pc.Close() //nolint:errcheck
				return nil, err2
			}

			pc = pc2
		}

		return pc, nil
	}

	err = c.Start()
	if err != nil {
		return err
	}
	defer c.Close()

	s.mutex.Lock()
	s.client = c
	s.mutex.Unlock()

	defer func() {
		s.mutex.Lock()
		s.client = nil
		s.mutex.Unlock()
	}()

	readErr := make(chan error)
	go func() {
		readErr <- s.runInner(params.Context, c, u, params.Conf, decodeErrors)
	}()

	for {
		select {
		case err = <-readErr:
			return err

		case <-params.ReloadConf:

		case <-params.Context.Done():
			c.Close()
			<-readErr //nolint:errcheck
			return nil
		}
	}
}

func (s *Source) runInner(
	ctx context.Context,
	c *gortsplib.Client,
	u *base.URL,
	pathConf *conf.Path,
	decodeErrors *errordumper.Dumper,
) error {
	desc, _, err := c.Describe(u)
	if err != nil {
		return err
	}

	var medias []*description.Media

	for _, m := range desc.Medias {
		if !m.IsBackChannel {
			_, err = c.Setup(desc.BaseURL, m, 0, 0)
			if err != nil {
				return err
			}

			medias = append(medias, m)
		}
	}

	if medias == nil {
		return fmt.Errorf("no medias have been setupped")
	}

	desc2 := &description.Session{
		Title:  desc.Title,
		Medias: medias,
	}

	var demuxer *rtsp.MPEGTSDemuxer

	if pathConf.RTSPDemuxMpegts {
		mpegtsMedia, mpegtsFormat := rtsp.FindSingleMPEGTSFormat(desc2)
		if mpegtsFormat != nil {
			s.Log(logger.Info, "MPEG-TS demux mode enabled")

			var streamReady atomic.Bool

			defer func() {
				if streamReady.Load() {
					s.Parent.SetNotReady(defs.PathSourceStaticSetNotReadyReq{})
				}
			}()

			onTracks := func(desc *description.Session) (*stream.SubStream, error) {
				res := s.Parent.SetReady(defs.PathSourceStaticSetReadyReq{
					Desc:          desc,
					UseRTPPackets: false,
					ReplaceNTP:    true,
				})
				if res.Err != nil {
					return nil, res.Err
				}

				streamReady.Store(true)

				return res.SubStream, nil
			}

			demuxer = &rtsp.MPEGTSDemuxer{
				Source:       c,
				Log:          s,
				Media:        mpegtsMedia,
				Format:       mpegtsFormat,
				DecodeErrors: decodeErrors,
				OnTracks:     onTracks,
			}
			err = demuxer.Initialize()
			if err != nil {
				return err
			}
			defer demuxer.Close()
		}
	}

	if demuxer == nil {
		var subStream *stream.SubStream

		rtsp.ToStream(
			c,
			desc2.Medias,
			pathConf,
			&subStream,
			s)

		res := s.Parent.SetReady(defs.PathSourceStaticSetReadyReq{
			Desc:          desc2,
			UseRTPPackets: true,
			ReplaceNTP:    !pathConf.UseAbsoluteTimestamp,
		})
		if res.Err != nil {
			return res.Err
		}

		defer s.Parent.SetNotReady(defs.PathSourceStaticSetNotReadyReq{})

		subStream = res.SubStream
	}

	rangeHeader, err := createRangeHeader(pathConf)
	if err != nil {
		return err
	}

	_, err = c.Play(rangeHeader)
	if err != nil {
		return err
	}

	if demuxer != nil {
		clientErr := make(chan error, 1)
		go func() {
			clientErr <- c.Wait()
		}()

		demuxerErr := make(chan error, 1)
		go func() {
			demuxerErr <- demuxer.Wait(ctx)
		}()

		select {
		case err = <-clientErr:
			demuxer.Close()
			<-demuxerErr //nolint:errcheck
			return err

		case err = <-demuxerErr:
			c.Close()
			<-clientErr //nolint:errcheck
			return err
		}
	}

	return c.Wait()
}

// APISourceDescribe implements StaticSource.
func (*Source) APISourceDescribe() *defs.APIPathSource {
	return &defs.APIPathSource{
		Type: defs.APIPathSourceTypeRTSPSource,
		ID:   "",
	}
}
