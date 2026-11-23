package core

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/gortsplib/v5/pkg/ntp"
	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/test"
)

func TestPathNTP64Extension(t *testing.T) {
	for _, ca := range []string{"teststream", "relay"} {
		t.Run(ca, func(t *testing.T) {
			p, ok := newInstance(t, "paths:\n"+
				"  teststream:\n"+
				"    useAbsoluteTimestamp: yes\n"+
				"  relay:\n"+
				"    source: rtsp://localhost:8554/teststream\n"+
				"    sourceOnDemand: yes\n"+
				"    useAbsoluteTimestamp: yes\n")
			require.Equal(t, true, ok)
			defer p.Close()

			medi := &description.Media{
				Type:             description.MediaTypeVideo,
				HeaderExtensions: []description.HeaderExtension{{ID: 1, URI: description.NTP64ExtensionURI}},
				Formats:          []format.Format{test.FormatH264},
			}

			source := gortsplib.Client{}
			err := source.StartRecording("rtsp://localhost:8554/teststream",
				&description.Session{Medias: []*description.Media{medi}})
			require.NoError(t, err)
			defer source.Close()

			u, err := base.ParseURL("rtsp://localhost:8554/" + ca)
			require.NoError(t, err)

			reader := gortsplib.Client{Scheme: u.Scheme, Host: u.Host}
			err = reader.Start()
			require.NoError(t, err)
			defer reader.Close()

			desc, _, err := reader.Describe(u)
			require.NoError(t, err)
			require.Equal(t, medi.HeaderExtensions, desc.Medias[0].HeaderExtensions)

			err = reader.SetupAll(desc.BaseURL, desc.Medias)
			require.NoError(t, err)

			type received struct {
				seq uint16
				ntp time.Time
				ok  bool
			}
			recv := make(chan received, 1)
			reader.OnPacketRTP(desc.Medias[0], desc.Medias[0].Formats[0], func(pkt *rtp.Packet) {
				v, hasNTP := reader.PacketNTP(desc.Medias[0], pkt)
				select {
				case recv <- received{pkt.SequenceNumber, v, hasNTP}:
				default:
				}
			})

			_, err = reader.Play(nil)
			require.NoError(t, err)

			// packets are sent until one arrives, since the relay may not be playing yet.
			// The first packet that reaches each hop precedes its first RTCP sender report,
			// so the reader gets the NTP-64 value of that packet.
			stamps := make(map[uint16]time.Time)

			for seq := uint16(0); ; seq++ {
				require.Less(t, seq, uint16(50), "first packet not received")

				stamps[seq] = time.Now()
				ext := make([]byte, 8)
				binary.BigEndian.PutUint64(ext, ntp.Encode(stamps[seq]))

				pkt := &rtp.Packet{
					Version:        2,
					Marker:         true,
					PayloadType:    96,
					SequenceNumber: seq,
					Timestamp:      uint32(seq) * 9000,
					Payload:        []byte{5, 1, 2, 3, 4},
				}
				err = pkt.SetExtension(1, ext)
				require.NoError(t, err)

				err = source.WritePacketRTP(medi, pkt)
				require.NoError(t, err)

				select {
				case r := <-recv:
					require.True(t, r.ok)
					// a sender report of the server may arrive first; its 90 kHz RTP clock limits the precision.
					require.WithinDuration(t, stamps[r.seq], r.ntp, time.Millisecond)
					return
				case <-time.After(100 * time.Millisecond):
				}
			}
		})
	}
}
