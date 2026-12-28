package core

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
)

func TestGB28181(t *testing.T) {
	for _, mode := range []string{"udp", "tcp", "active"} {
		t.Run(mode, func(t *testing.T) {
			var device net.Listener
			source := mode + "+gb28181://127.0.0.1:0?pt=100&ssrc=0100000001&source=127.0.0.1"
			if mode == "active" {
				l, err := net.Listen("tcp", "127.0.0.1:0")
				require.NoError(t, err)
				device = l
				defer device.Close()
				source = "tcp+gb28181://" + device.Addr().String() + "?mode=active&pt=100&ssrc=0100000001"
			}
			p, ok := newInstance(t, "rtsp: false\nrtmp: false\nhls: false\nwebrtc: false\nsrt: false\nmoq: false\n"+
				"readTimeout: 1s\npaths:\n  cam:\n    source: "+source+"\n")
			require.True(t, ok)
			defer p.Close()

			var address string
			require.Eventually(t, func() bool {
				item, err := p.pathManager.APIStaticSourcesGet("cam")
				if err != nil || item.TypeSpecific == nil {
					return false
				}
				address = item.TypeSpecific.(*defs.APIStaticSourceTypeSpecificGB28181).LocalAddr
				return address != "" && address != "127.0.0.1:0"
			}, 3*time.Second, 10*time.Millisecond)
			online := func() bool {
				item, err := p.pathManager.APIPathsGet("cam")
				return err == nil && item.Online && item.InboundBytes > 0
			}
			offline := func() bool {
				item, err := p.pathManager.APIPathsGet("cam")
				return err == nil && !item.Online && !item.Available && item.OnlineTime == nil
			}
			require.True(t, offline())
			for attempt := range 2 {
				var conn net.Conn
				var err error
				switch mode {
				case "udp", "tcp":
					conn, err = net.DialTimeout(mode, address, time.Second)
					require.NoError(t, err)
				case "active":
					require.NoError(t, device.(*net.TCPListener).SetDeadline(time.Now().Add(3*time.Second)))
					conn, err = device.Accept()
					require.NoError(t, err)
				}
				defer conn.Close()

				payload := gbPack()
				send := func(pt uint8, ssrc uint32, seq uint16, marker bool, data []byte) {
					buf, marshalErr := (&rtp.Packet{Header: rtp.Header{
						Version: 2, SSRC: ssrc, PayloadType: pt, SequenceNumber: seq, Marker: marker,
					}, Payload: data}).Marshal()
					require.NoError(t, marshalErr)
					if mode != "udp" {
						// Null frame and a length prefix split across writes.
						length := binary.BigEndian.AppendUint16([]byte{0, 0}, uint16(len(buf)))
						_, writeErr := conn.Write(length[:3])
						require.NoError(t, writeErr)
						buf = append(length[3:], buf...)
					}
					_, writeErr := conn.Write(buf)
					require.NoError(t, writeErr)
				}
				if attempt == 0 {
					send(96, 100000001, 1, true, payload)
					send(100, 123, 2, true, payload)
					require.Never(t, online, 80*time.Millisecond, 10*time.Millisecond)
				}
				send(100, 100000001, 65535, false, payload[:3])
				if mode == "udp" {
					send(100, 100000001, 1, true, payload[26:])
				}
				send(100, 100000001, 0, false, payload[3:26])
				if mode != "udp" {
					send(100, 100000001, 1, true, payload[26:])
				}
				require.Eventually(t, online, 3*time.Second, 10*time.Millisecond)
				item, getErr := p.pathManager.APIPathsGet("cam")
				require.NoError(t, getErr)
				require.Equal(t, defs.APIPathSourceTypeGB28181Source, item.Source.Type)
				require.Len(t, item.Tracks2, 2)
				require.Equal(t, "H264", string(item.Tracks2[0].Codec))
				require.Equal(t, "G711", string(item.Tracks2[1].Codec))
				require.Zero(t, item.InboundFramesInError)
				if mode == "active" || attempt == 1 {
					break
				}
				require.NoError(t, conn.Close())
				require.Eventually(t, offline, 3*time.Second, 10*time.Millisecond)
			}
		})
	}
}

func gbPack() []byte {
	return []byte{
		0, 0, 1, 0xba, 0x44, 0, 4, 0, 4, 1, 0, 0, 3, 0xf8,
		0, 0, 1, 0xbc, 0, 18, 0xe0, 0xff, 0, 0, 0, 8,
		0x1b, 0xe0, 0, 0, 0x91, 0xc0, 0, 0, 0, 0, 0, 0,
		0, 0, 1, 0xe0, 0, 9, 0x80, 0, 0, 0, 0, 1, 0x65, 1, 2,
		0, 0, 1, 0xc0, 0, 6, 0x80, 0, 0, 1, 2, 3,
	}
}

func TestGB28181Multiplex(t *testing.T) {
	for _, network := range []string{"udp", "tcp"} {
		t.Run(network, func(t *testing.T) {
			p, ok := newInstance(t, "rtsp: false\nrtmp: false\nhls: false\nwebrtc: false\nsrt: false\nmoq: false\n"+
				"readTimeout: 1s\npathDefaults:\n  gb28181Multiplex: true\npaths: {}\n")
			require.True(t, ok)
			defer p.Close()
			add := func(name, ssrc string) error {
				t.Helper()
				var in conf.OptionalPath
				require.NoError(t, json.Unmarshal(fmt.Appendf(nil,
					`{"source":"%s+gb28181://127.0.0.1:0?ssrc=%s&source=127.0.0.1"}`, network, ssrc), &in))
				return p.APIConfigPathsAdd(t.Context(), name, in)
			}
			addr := func(name string) string {
				t.Helper()
				var result string
				require.Eventually(t, func() bool {
					item, err := p.pathManager.APIStaticSourcesGet(name)
					if err != nil || item.TypeSpecific == nil {
						return false
					}
					info := item.TypeSpecific.(*defs.APIStaticSourceTypeSpecificGB28181)
					result = info.LocalAddr
					return info.Multiplex && info.SSRC != nil
				}, 2*time.Second, 10*time.Millisecond)
				return result
			}
			require.NoError(t, add("a", "0000000001"))
			address := addr("a")
			require.NoError(t, add("b", "2"))
			require.Equal(t, address, addr("b"))
			require.ErrorContains(t, add("duplicate", "1"), "duplicate GB28181 SSRC")

			dial := func() net.Conn {
				t.Helper()
				conn, err := net.DialTimeout(network, address, time.Second)
				require.NoError(t, err)
				t.Cleanup(func() { conn.Close() })
				return conn
			}
			send := func(conn net.Conn, id uint32, seq uint16) {
				t.Helper()
				payload := gbPack()
				if id == 2 {
					payload[26] = 0x24 // H265
				}
				buf, err := (&rtp.Packet{Header: rtp.Header{
					Version: 2, SSRC: id, PayloadType: 96, SequenceNumber: seq, Marker: true,
				}, Payload: payload}).Marshal()
				require.NoError(t, err)
				if network == "tcp" {
					buf = append(binary.BigEndian.AppendUint16(nil, uint16(len(buf))), buf...)
				}
				_, err = conn.Write(buf)
				require.NoError(t, err)
			}
			online := func(name, codec string, after uint64) uint64 {
				t.Helper()
				var got uint64
				require.Eventually(t, func() bool {
					item, err := p.pathManager.APIPathsGet(name)
					if err != nil || !item.Online || len(item.Tracks2) == 0 || string(item.Tracks2[0].Codec) != codec {
						return false
					}
					got = item.InboundBytes
					return got > after
				}, 2*time.Second, 10*time.Millisecond)
				return got
			}
			conn := dial()
			send(conn, 42, 1)
			send(conn, 1, 1)
			online("a", "H264", 0)
			b, getErr := p.pathManager.APIPathsGet("b")
			require.NoError(t, getErr)
			require.False(t, b.Online)

			send(conn, 2, 1)
			size := online("b", "H265", 0)
			b, getErr = p.pathManager.APIPathsGet("b")
			require.NoError(t, getErr)
			g := b.Source.GB28181
			require.NotNil(t, g)
			require.NotEmpty(t, g.RemoteAddr)
			require.Equal(t, uint64(1), g.InboundRTPPackets)
			require.Positive(t, g.InboundBytes)
			require.Equal(t, 2, g.Listener.Routes)
			require.Equal(t, uint64(1), g.Listener.UnknownSSRC)
			require.Equal(t, uint64(3), g.Listener.Packets)
			require.Positive(t, b.InboundVideoFrames)
			require.NoError(t, p.APIConfigPathsDelete(t.Context(), "a"))
			require.Eventually(t, func() bool {
				_, err := p.pathManager.APIPathsGet("a")
				return err != nil
			}, 2*time.Second, 10*time.Millisecond)
			send(conn, 2, 2)
			size = online("b", "H265", size)
			require.NoError(t, add("c", "1"))
			require.Equal(t, address, addr("c"))
			other := dial()
			send(other, 1, 10)
			online("c", "H264", 0)
			other.Close()
			require.Eventually(t, func() bool {
				item, err := p.pathManager.APIPathsGet("c")
				return err == nil && !item.Online
			}, 2*time.Second, 10*time.Millisecond)
			send(conn, 2, 3)
			if network == "udp" {
				size = 0 // both sessions may have timed out
			}
			online("b", "H265", size)
		})
	}
}
