package rtmp

import (
	"slices"
	"time"

	"github.com/bluenviron/gortmplib"
	"github.com/bluenviron/gortmplib/pkg/amf0"
	"github.com/bluenviron/gortmplib/pkg/message"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"

	"github.com/bluenviron/mediamtx/internal/protocols/flv"
)

// HEVCMode reports the negotiated framing, or an empty string if HEVC was not selected.
func HEVCMode(desc *description.Session, list amf0.StrictArray, mode string) string {
	legacy, enhanced := hevcOutput(desc, list, mode)
	if legacy {
		return "legacy"
	}
	if enhanced {
		return "enhanced"
	}
	return ""
}

// A legacy player can only receive one video track. In auto mode prefer AVC
// when available, and respect an explicit list that omits HEVC.
func hevcOutput(desc *description.Session, list amf0.StrictArray, mode string) (legacy, enhanced bool) {
	var hevc *format.H265
	if desc.FindFormat(&hevc) == nil {
		return false, false
	}
	switch mode {
	case "legacy":
		return true, false
	case "enhanced":
		return false, true
	}
	if len(list) != 0 {
		return false, slices.Contains(list, any(fourCCToString(message.FourCCHEVC)))
	}
	var avc *format.H264
	return desc.FindFormat(&avc) == nil, false
}

// legacyHEVCConn adapts only the writer's single HEVC video track. Audio,
// control messages and the connection's read side pass through unchanged.
type legacyHEVCConn struct {
	gortmplib.Conn
	params flv.HEVCParams
}

func (c *legacyHEVCConn) Write(msg message.Message) error {
	switch m := msg.(type) {
	case *message.DataAMF0:
		for _, item := range m.Payload {
			if obj, ok := item.(amf0.Object); ok {
				for i := range obj {
					if obj[i].Key == "videocodecid" && obj[i].Value == float64(message.FourCCHEVC) {
						obj[i].Value = float64(message.CodecH265)
					}
				}
			}
		}
	case *message.VideoExSequenceStart:
		if m.FourCC == message.FourCCHEVC {
			// gortmplib substitutes dummy parameters when none were known at
			// initialization. In that case wait for the first real random access unit.
			if c.params[0] == nil || c.params[1] == nil || c.params[2] == nil {
				return nil
			}
			msg = &message.Video{
				ChunkStreamID: m.ChunkStreamID, MessageStreamID: m.MessageStreamID,
				FrameType: m.FrameType, Codec: message.CodecH265,
				PacketType: message.VideoPacketTypeConfig, HEVCConfig: m.HEVCConfig,
			}
		}
	case *message.VideoExFramesX:
		if m.FourCC == message.FourCCHEVC {
			msg = &message.Video{
				ChunkStreamID: m.ChunkStreamID, MessageStreamID: m.MessageStreamID,
				FrameType: m.FrameType, Codec: message.CodecH265,
				PacketType: message.VideoPacketTypeAU, DTS: m.DTS, AU: m.Payload,
			}
		}
	case *message.VideoExCodedFrames:
		if m.FourCC == message.FourCCHEVC {
			msg = &message.Video{
				ChunkStreamID: m.ChunkStreamID, MessageStreamID: m.MessageStreamID,
				FrameType: m.FrameType, Codec: message.CodecH265, PacketType: message.VideoPacketTypeAU,
				DTS: m.DTS, PTSDelta: m.PTSDelta, AU: m.Payload,
			}
		}
	}
	return c.Conn.Write(msg)
}

func (c *legacyHEVCConn) updateConfig(au [][]byte, dts time.Duration) error {
	params, ok := flv.Params(au)
	if !ok || c.params.Equal(params) {
		return nil
	}
	cfg, err := params.Config()
	if err != nil {
		return err
	}
	c.params = params
	return c.Conn.Write(&message.Video{
		ChunkStreamID: message.VideoChunkStreamID, MessageStreamID: 0x1000000, DTS: dts,
		FrameType: message.VideoFrameTypeKeyFrame, Codec: message.CodecH265,
		PacketType: message.VideoPacketTypeConfig, HEVCConfig: cfg,
	})
}
