package core

import (
	"context"
	"sync"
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

// fallbackTestPublisher publishes single-packet IDR frames tagged with a source byte.
type fallbackTestPublisher struct {
	client gortsplib.Client
	cancel func()
	wg     sync.WaitGroup
}

func startFallbackTestPublisher(t *testing.T, path string, payloadType uint8, tag byte) *fallbackTestPublisher {
	t.Helper()

	forma := &format.H264{
		PayloadTyp:        payloadType,
		SPS:               test.FormatH264.SPS,
		PPS:               test.FormatH264.PPS,
		PacketizationMode: 1,
	}
	medi := &description.Media{Type: description.MediaTypeVideo, Formats: []format.Format{forma}}

	p := &fallbackTestPublisher{}
	err := p.client.StartRecording("rtsp://localhost:8554/"+path, &description.Session{Medias: []*description.Media{medi}})
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel

	p.wg.Go(func() {
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()

		start := time.Now()

		for i := uint16(0); ; i++ {
			select {
			case <-ticker.C:
			case <-ctx.Done():
				return
			}

			// writes fail once the client is closed.
			_ = p.client.WritePacketRTP(medi, &rtp.Packet{
				Version:        2,
				Marker:         true,
				PayloadType:    payloadType,
				SequenceNumber: 30000*uint16(tag) + i,
				Timestamp:      uint32(tag)<<24 + uint32(time.Since(start).Seconds()*90000),
				SSRC:           uint32(tag),
				Payload:        []byte{5, tag},
			})
		}
	})

	return p
}

func (p *fallbackTestPublisher) close() {
	p.cancel()
	p.wg.Wait()
	p.client.Close()
}

func TestPathFallbackSource(t *testing.T) {
	for _, mode := range []string{"preconnect", "ondemand"} {
		t.Run(mode, func(t *testing.T) {
			p, ok := newInstance(t, "rtmp: no\n"+
				"hls: no\n"+
				"webrtc: no\n"+
				"srt: no\n"+
				"moq: no\n"+
				"paths:\n"+
				"  fb:\n"+
				"  main:\n"+
				"    fallbackSource: rtsp://localhost:8554/fb\n"+
				"    fallbackSourceMode: "+mode+"\n")
			require.Equal(t, true, ok)
			defer p.Close()

			fb := startFallbackTestPublisher(t, "fb", 97, 0xfb)
			defer fb.close()

			u, err := base.ParseURL("rtsp://localhost:8554/main")
			require.NoError(t, err)

			var c *gortsplib.Client
			var desc *description.Session

			// the path is ready once the fallback source is connected.
			for range 100 {
				c = &gortsplib.Client{
					Scheme:   u.Scheme,
					Host:     u.Host,
					Protocol: new(gortsplib.ProtocolTCP),
				}
				err = c.Start()
				require.NoError(t, err)

				desc, _, err = c.Describe(u)
				if err == nil {
					break
				}
				c.Close()
				time.Sleep(50 * time.Millisecond)
			}
			require.NoError(t, err)
			defer c.Close()

			err = c.SetupAll(desc.BaseURL, desc.Medias)
			require.NoError(t, err)

			tags := make(chan byte, 4096)
			var errs []string
			var errsMutex sync.Mutex
			var prevSeq uint16
			var prevTS uint32
			first := true

			c.OnPacketRTP(desc.Medias[0], desc.Medias[0].Formats[0], func(pkt *rtp.Packet) {
				var e string
				switch {
				case pkt.PayloadType != desc.Medias[0].Formats[0].PayloadType():
					e = "wrong payload type"
				case !first && pkt.SequenceNumber != prevSeq+1:
					e = "sequence number jump"
				case !first && pkt.Timestamp-prevTS > 90000:
					e = "timestamp jump"
				}
				if e != "" {
					errsMutex.Lock()
					errs = append(errs, e)
					errsMutex.Unlock()
				}
				prevSeq = pkt.SequenceNumber
				prevTS = pkt.Timestamp
				first = false

				if len(pkt.Payload) == 2 {
					tags <- pkt.Payload[1]
				}
			})

			_, err = c.Play(nil)
			require.NoError(t, err)

			waitTag := func(tag byte) {
				timeout := time.After(10 * time.Second)
				for {
					select {
					case got := <-tags:
						if got == tag {
							return
						}
					case <-timeout:
						t.Fatalf("source %x did not take over", tag)
					}
				}
			}

			waitTag(0xfb)

			// two cycles: the second drop must bring the fallback back as well.
			for _, tag := range []byte{0xa1, 0xa2} {
				pub := startFallbackTestPublisher(t, "main", 96, tag)
				waitTag(tag)
				pub.close()
				waitTag(0xfb)
			}

			errsMutex.Lock()
			defer errsMutex.Unlock()
			require.Empty(t, errs)
		})
	}
}
