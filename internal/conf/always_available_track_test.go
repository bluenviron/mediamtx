package conf_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
)

func TestFixedWidthAlwaysAvailableAudio(t *testing.T) {
	for _, ca := range []struct {
		name         string
		codec        conf.AlwaysAvailableTrackCodec
		sampleRate   int64
		channelCount int64
		err          string
	}{
		{"AAC rate boundary", conf.CodecMPEG4Audio, 1<<24 - 1, 8, ""},
		{"AAC rate overflow", conf.CodecMPEG4Audio, 1 << 24, 2, "sampleRate must not exceed 16777215"},
		{"AAC seven channels", conf.CodecMPEG4Audio, 48000, 7, "channelCount must be 1 through 6 or 8"},
		{"AAC channel wrapping", conf.CodecMPEG4Audio, 48000, 258, "channelCount must be 1 through 6 or 8"},
		{"G711 eight channels", conf.CodecG711, 16000, 8, ""},
		{"G711 nine channels", conf.CodecG711, 16000, 9, "channelCount must be between 1 and 8"},
		{"G711 negative channel count", conf.CodecG711, 8000, -1, "channelCount must be between 1 and 8"},
		{"G711 signed sample rate overflow", conf.CodecG711, 1 << 32, 1, "sampleRate must not exceed 2147483647"},
		{"LPCM eight channels", conf.CodecLPCM, 192000, 8, ""},
		{"LPCM nine channels", conf.CodecLPCM, 8000, 9, "channelCount must be between 1 and 8"},
		{"LPCM oversized offline payload", conf.CodecLPCM, 1000000, 8, "produce an offline payload over 1048576 bytes"},
	} {
		t.Run(ca.name, func(t *testing.T) {
			cfg, _, err := conf.Load(createTempFile(t, fmt.Appendf(nil, `paths:
  offline:
    alwaysAvailable: true
    alwaysAvailableTracks:
    - codec: %s
      sampleRate: %d
      channelCount: %d
`, ca.codec, ca.sampleRate, ca.channelCount)), nil, nil)
			if ca.err != "" {
				require.ErrorContains(t, err, ca.err)
				return
			}
			require.NoError(t, err)
			track := cfg.Paths["offline"].AlwaysAvailableTracks[0]
			require.Equal(t, ca.sampleRate, track.SampleRate)
			require.Equal(t, ca.channelCount, track.ChannelCount)
		})
	}
}
