package rtmp

import (
	"testing"
	"time"

	"github.com/bluenviron/gortmplib"
	"github.com/bluenviron/gortmplib/pkg/amf0"
	"github.com/bluenviron/gortmplib/pkg/message"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/test"
)

func TestHEVCOutput(t *testing.T) {
	h265 := &description.Media{Type: description.MediaTypeVideo, Formats: []format.Format{test.FormatH265}}
	for _, tc := range []struct {
		name             string
		mode             string
		avc              bool
		list             amf0.StrictArray
		legacy, enhanced bool
	}{
		{"legacy_player", "auto", false, nil, true, false},
		{"enhanced_player", "auto", false, amf0.StrictArray{"hvc1"}, false, true},
		{"explicitly_no_hevc", "auto", false, amf0.StrictArray{"avc1"}, false, false},
		{"prefer_avc", "auto", true, nil, false, false},
		{"force_legacy", "legacy", true, amf0.StrictArray{"hvc1"}, true, false},
		{"force_enhanced", "enhanced", false, nil, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			desc := &description.Session{Medias: []*description.Media{h265}}
			if tc.avc {
				desc.Medias = append(desc.Medias, test.MediaH264)
			}
			legacy, enhanced := hevcOutput(desc, tc.list, tc.mode)
			require.Equal(t, tc.legacy, legacy)
			require.Equal(t, tc.enhanced, enhanced)
		})
	}
}

type hevcSink struct {
	gortmplib.Conn
	messages []message.Message
}

func (s *hevcSink) Write(msg message.Message) error {
	s.messages = append(s.messages, msg)
	return nil
}

func TestHEVCLegacyFrames(t *testing.T) {
	sink := &hevcSink{}
	conn := &legacyHEVCConn{Conn: sink}
	require.NoError(t, conn.Write(&message.VideoExSequenceStart{FourCC: message.FourCCHEVC}))
	require.Empty(t, sink.messages)
	f := test.FormatH265
	au := [][]byte{f.VPS, f.SPS, f.PPS, {0x26, 1}}
	require.NoError(t, conn.updateConfig(au, time.Second))
	require.NoError(t, conn.updateConfig(au, 2*time.Second))
	require.Len(t, sink.messages, 1)
	config := sink.messages[0].(*message.Video)
	require.Equal(t, message.VideoPacketTypeConfig, config.PacketType)
	require.Equal(t, time.Second, config.DTS)
	require.NoError(t, conn.Write(&message.VideoExCodedFrames{
		ChunkStreamID: 6, MessageStreamID: 1, FourCC: message.FourCCHEVC, FrameType: message.VideoFrameTypeInterFrame,
		DTS: time.Second, PTSDelta: -40 * time.Millisecond, Payload: []byte{1, 2},
	}))
	require.Equal(t, &message.Video{
		ChunkStreamID: 6, MessageStreamID: 1, Codec: 12, FrameType: message.VideoFrameTypeInterFrame,
		PacketType: message.VideoPacketTypeAU, DTS: time.Second, PTSDelta: -40 * time.Millisecond, AU: []byte{1, 2},
	}, sink.messages[1])
}
