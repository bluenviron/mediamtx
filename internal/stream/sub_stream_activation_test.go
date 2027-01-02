package stream

import (
	"testing"

	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/unit"
)

func TestH264PacketStartsKeyframe(t *testing.T) {
	for _, ca := range []struct {
		name    string
		payload []byte
		ok      bool
	}{
		{"empty", nil, false},
		{"idr", []byte{0x65, 1}, true},
		{"sps", []byte{0x67, 1}, true},
		{"non-idr", []byte{0x41, 1}, false},
		{"stap-a with sps", []byte{0x78, 0, 2, 0x06, 1, 0, 2, 0x67, 1}, true},
		{"stap-a without keyframe", []byte{0x78, 0, 2, 0x06, 1, 0, 2, 0x41, 1}, false},
		{"stap-a truncated", []byte{0x78, 0, 9, 0x67}, false},
		{"fu-a start idr", []byte{0x7c, 0x85, 1}, true},
		{"fu-a middle idr", []byte{0x7c, 0x05, 1}, false},
		{"fu-a start non-idr", []byte{0x7c, 0x81, 1}, false},
	} {
		t.Run(ca.name, func(t *testing.T) {
			require.Equal(t, ca.ok, h264PacketStartsKeyframe(ca.payload))
		})
	}
}

func TestH265PacketStartsKeyframe(t *testing.T) {
	for _, ca := range []struct {
		name    string
		payload []byte
		ok      bool
	}{
		{"short", []byte{0x26}, false},
		{"idr", []byte{0x26, 1, 1}, true},
		{"vps", []byte{0x40, 1, 1}, true},
		{"trail", []byte{0x02, 1, 1}, false},
		{"ap with vps", []byte{0x60, 1, 0, 3, 0x40, 1, 1}, true},
		{"ap without keyframe", []byte{0x60, 1, 0, 3, 0x02, 1, 1}, false},
		{"fu start idr", []byte{0x62, 1, 0x93, 1}, true},
		{"fu middle idr", []byte{0x62, 1, 0x13, 1}, false},
		{"fu start trail", []byte{0x62, 1, 0x81, 1}, false},
	} {
		t.Run(ca.name, func(t *testing.T) {
			require.Equal(t, ca.ok, h265PacketStartsKeyframe(ca.payload))
		})
	}
}

func TestIsKeyframeStart(t *testing.T) {
	h264 := &format.H264{}

	require.True(t, isKeyframeStart(h264, &unit.Unit{Payload: unit.PayloadH264{{0x65, 1}}}))
	require.False(t, isKeyframeStart(h264, &unit.Unit{Payload: unit.PayloadH264{{0x41, 1}}}))
	require.True(t, isKeyframeStart(h264, &unit.Unit{RTPPackets: []*rtp.Packet{{Payload: []byte{0x7c, 0x85}}}}))
	require.False(t, isKeyframeStart(h264, &unit.Unit{RTPPackets: []*rtp.Packet{{Payload: []byte{0x7c, 0x05}}}}))
	require.False(t, isKeyframeStart(h264, &unit.Unit{}))
	require.True(t, isKeyframeStart(&format.VP8{}, &unit.Unit{RTPPackets: []*rtp.Packet{{Payload: []byte{1}}}}))
	require.True(t, isKeyframeStart(&format.Opus{}, &unit.Unit{Payload: unit.PayloadOpus{{1}}}))
}
