package webrtc_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/pion/rtp"
	webrtclib "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/logger"
	pwebrtc "github.com/bluenviron/mediamtx/internal/protocols/webrtc"
	"github.com/bluenviron/mediamtx/internal/staticsources/webrtc"
	"github.com/bluenviron/mediamtx/internal/test"
)

func whipOffer(body []byte) *webrtclib.SessionDescription {
	return &webrtclib.SessionDescription{
		Type: webrtclib.SDPTypeOffer,
		SDP:  string(body),
	}
}

func TestSource(t *testing.T) {
	outboundTracks := []*pwebrtc.OutboundTrack{{
		Caps: webrtclib.RTPCodecCapability{
			MimeType:    "audio/opus",
			ClockRate:   48000,
			Channels:    2,
			SDPFmtpLine: "minptime=10;useinbandfec=1;stereo=1;sprop-stereo=1",
		},
	}}

	pc := &pwebrtc.PeerConnection{
		LocalRandomUDP:    true,
		IPsFromInterfaces: true,
		Publish:           true,
		OutboundTracks:    outboundTracks,
		Log:               test.NilLogger,
	}
	err := pc.Start()
	require.NoError(t, err)
	defer pc.Close()

	state := 0

	httpServ := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch state {
			case 0:
				require.Equal(t, http.MethodOptions, r.Method)
				require.Equal(t, "/my/resource", r.URL.Path)

				w.Header().Set("Access-Control-Allow-Methods", "OPTIONS, GET, POST, PATCH")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, If-Match")
				w.WriteHeader(http.StatusNoContent)

			case 1:
				require.Equal(t, http.MethodPost, r.Method)
				require.Equal(t, "/my/resource", r.URL.Path)
				require.Equal(t, "application/sdp", r.Header.Get("Content-Type"))

				body, err2 := io.ReadAll(r.Body)
				require.NoError(t, err2)
				offer := whipOffer(body)

				answer, err2 := pc.CreateFullAnswer(offer, false)
				require.NoError(t, err2)

				w.Header().Set("Content-Type", "application/sdp")
				w.Header().Set("ETag", "test_etag")
				w.Header().Set("Location", "/my/resource/sessionid")
				w.WriteHeader(http.StatusCreated)
				w.Write([]byte(answer.SDP))

				go func() {
					err3 := pc.WaitUntilConnected(10 * time.Second)
					require.NoError(t, err3)

					err3 = outboundTracks[0].WriteRTP(&rtp.Packet{
						Version:        2,
						Marker:         true,
						PayloadType:    111,
						SequenceNumber: 1123,
						Timestamp:      45343,
						SSRC:           563424,
						Payload:        []byte{5, 2},
					})
					require.NoError(t, err3)
				}()

			default:
				require.Equal(t, "/my/resource/sessionid", r.URL.Path)

				switch r.Method {
				case http.MethodPatch:
					w.WriteHeader(http.StatusNoContent)

				case http.MethodDelete:
					w.WriteHeader(http.StatusOK)

				default:
					t.Errorf("should not happen")
				}
			}
			state++
		}),
	}

	ln, err := net.Listen("tcp", "localhost:9003")
	require.NoError(t, err)

	go httpServ.Serve(ln)
	defer httpServ.Shutdown(context.Background())

	p := &test.StaticSourceParent{}
	p.Initialize()
	defer p.Close()

	so := &webrtc.Source{
		ReadTimeout: conf.Duration(10 * time.Second),
		Parent:      p,
	}

	done := make(chan struct{})
	defer func() { <-done }()

	ctx, ctxCancel := context.WithCancel(context.Background())
	defer ctxCancel()

	reloadConf := make(chan *conf.Path)

	go func() {
		so.Run(defs.StaticSourceRunParams{ //nolint:errcheck
			Context:        ctx,
			ResolvedSource: "whep://localhost:9003/my/resource",
			Conf:           &conf.Path{},
			ReloadConf:     reloadConf,
		})
		close(done)
	}()

	<-p.Unit

	require.Eventually(t, func() bool {
		info := so.Info()
		typeSpecific, ok := info.TypeSpecific.(*defs.APIStaticSourceTypeSpecificWebRTC)
		return ok && typeSpecific.PeerConnectionEstablished && typeSpecific.InboundRTPPackets > 0
	}, 5*time.Second, 10*time.Millisecond)

	// the source must be listening on ReloadConf
	reloadConf <- nil
}

type unreachableParent struct {
	t *testing.T
}

func (*unreachableParent) Log(logger.Level, string, ...any) {}

func (p *unreachableParent) SetReady(
	defs.PathSourceStaticSetReadyReq,
) defs.PathSourceStaticSetReadyRes {
	p.t.Error("should not happen")
	return defs.PathSourceStaticSetReadyRes{}
}

func (p *unreachableParent) SetNotReady(defs.PathSourceStaticSetNotReadyReq) {
	p.t.Error("should not happen")
}

func TestSourceInvalidResolvedSource(t *testing.T) {
	for _, ca := range []struct {
		name        string
		source      string
		expectedErr string
	}{
		{"unsupported scheme", "http://localhost:9003/my/resource", "unsupported scheme"},
		{"uppercase scheme", "WHEP://localhost:9003/my/resource", "unsupported scheme"},
		{"missing hostname", "whep:///my/resource", "missing hostname"},
	} {
		t.Run(ca.name, func(t *testing.T) {
			so := &webrtc.Source{
				ReadTimeout: conf.Duration(10 * time.Second),
				Parent:      &unreachableParent{t: t},
			}

			err := so.Run(defs.StaticSourceRunParams{
				Context:        context.Background(),
				ResolvedSource: ca.source,
				Conf:           &conf.Path{},
				ReloadConf:     make(chan *conf.Path),
			})
			require.EqualError(t, err, ca.expectedErr)
		})
	}
}
