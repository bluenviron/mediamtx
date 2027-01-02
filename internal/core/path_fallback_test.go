package core

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/test"
)

type fallbackTestServer struct {
	testServer
	sessionCount atomic.Int32
}

func (s *fallbackTestServer) OnSessionOpen(*gortsplib.ServerHandlerOnSessionOpenCtx) {
	s.sessionCount.Add(1)
}

func (s *fallbackTestServer) OnSessionClose(*gortsplib.ServerHandlerOnSessionCloseCtx) {
	s.sessionCount.Add(-1)
}

func TestPathFallbackSource(t *testing.T) {
	for _, mode := range []string{"preconnect", "ondemand"} {
		t.Run(mode, func(t *testing.T) {
			var strm *gortsplib.ServerStream
			ok := &base.Response{StatusCode: base.StatusOK}

			handler := &fallbackTestServer{
				onDescribe: func(*gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
					return ok, strm, nil
				},
				onSetup: func(*gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
					return ok, strm, nil
				},
				onPlay: func(*gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
					return ok, nil
				},
			}

			s := gortsplib.Server{
				Handler:     handler,
				RTSPAddress: "127.0.0.1:8555",
			}
			err := s.Start()
			require.NoError(t, err)
			defer s.Close()

			medi := &description.Media{
				Type: description.MediaTypeVideo,
				Formats: []format.Format{&format.H264{
					PayloadTyp:        97,
					SPS:               test.FormatH264.SPS,
					PPS:               test.FormatH264.PPS,
					PacketizationMode: 1,
				}},
			}

			strm = &gortsplib.ServerStream{
				Server: &s,
				Desc:   &description.Session{Medias: []*description.Media{medi}},
			}
			err = strm.Initialize()
			require.NoError(t, err)
			defer strm.Close()

			p, isOK := newInstance(t, "paths:\n"+
				"  main:\n"+
				"    fallbackSource: rtsp://127.0.0.1:8555/fb\n"+
				"    fallbackSourceMode: "+mode+"\n")
			require.Equal(t, true, isOK)
			defer p.Close()

			u, err := base.ParseURL("rtsp://localhost:8554/main")
			require.NoError(t, err)

			// the path is ready once the fallback source is connected.
			var c *gortsplib.Client
			var desc *description.Session
			require.Eventually(t, func() bool {
				c = &gortsplib.Client{
					Scheme:   u.Scheme,
					Host:     u.Host,
					Protocol: new(gortsplib.ProtocolTCP),
				}
				err = c.Start()
				if err != nil {
					return false
				}
				desc, _, err = c.Describe(u)
				if err != nil {
					c.Close()
				}
				return err == nil
			}, 10*time.Second, 50*time.Millisecond)
			defer c.Close()

			err = c.SetupAll(desc.BaseURL, desc.Medias)
			require.NoError(t, err)

			var prev *rtp.Packet
			var fallbackActive atomic.Bool

			c.OnPacketRTP(desc.Medias[0], desc.Medias[0].Formats[0], func(pkt *rtp.Packet) {
				if prev != nil && (pkt.PayloadType != prev.PayloadType ||
					pkt.SequenceNumber != prev.SequenceNumber+1 ||
					pkt.Timestamp-prev.Timestamp > 90000) {
					t.Errorf("discontinuity: %v, %v", prev, pkt)
				}
				prev = pkt

				// packets of the fallback have a 2-byte payload, parameters are longer.
				if len(pkt.Payload) <= 2 {
					fallbackActive.Store(len(pkt.Payload) == 2)
				}
			})

			_, err = c.Play(nil)
			require.NoError(t, err)

			seq := uint16(0)
			waitFallback := func(active bool, writePrimary func() error) {
				require.Eventually(t, func() bool {
					seq++
					err2 := strm.WritePacketRTP(medi, &rtp.Packet{
						Version:        2,
						Marker:         true,
						PayloadType:    97,
						SequenceNumber: seq,
						Timestamp:      uint32(seq) * 900,
						Payload:        []byte{5, 1},
					})
					return err2 == nil && (writePrimary == nil || writePrimary() == nil) &&
						fallbackActive.Load() == active
				}, 10*time.Second, 10*time.Millisecond)
			}

			waitFallback(true, nil)

			// two cycles: the second drop must bring the fallback back as well.
			for range 2 {
				primary, write := publishH264(t, "main", 900)
				waitFallback(false, write)

				// in ondemand mode, the fallback is disconnected meanwhile.
				require.Eventually(t, func() bool {
					return (handler.sessionCount.Load() == 0) == (mode == "ondemand")
				}, 10*time.Second, 10*time.Millisecond)

				primary.Close()
				waitFallback(true, nil)
			}
		})
	}
}
