package mpegts

import (
	"slices"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
)

func cloneStreamMuxConfigWithoutDeprecatedParams(in *mpeg4audio.StreamMuxConfig) *mpeg4audio.StreamMuxConfig {
	out := *in
	out.Programs = slices.Clone(in.Programs)
	for i, program := range in.Programs {
		outProgram := *program
		outProgram.Layers = slices.Clone(program.Layers)
		for j, layer := range program.Layers {
			if layer.AudioSpecificConfig != nil {
				outLayer := *layer
				config := *layer.AudioSpecificConfig
				config.ChannelCount = 0 //nolint:staticcheck
				outLayer.AudioSpecificConfig = &config
				outProgram.Layers[j] = &outLayer
			}
		}
		out.Programs[i] = &outProgram
	}
	return &out
}
