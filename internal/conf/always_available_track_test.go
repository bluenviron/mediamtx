package conf_test

import (
	"fmt"
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
)

func TestAlwaysAvailableOfflineAudioBounds(t *testing.T) {
	for _, ca := range []struct {
		name         string
		codec        conf.AlwaysAvailableTrackCodec
		sampleRate   uint64
		channelCount uint64
		err          string
	}{
		{"AAC rate boundary", conf.CodecMPEG4Audio, 1<<24 - 1, 8, ""},
		{"AAC rate overflow", conf.CodecMPEG4Audio, 1 << 24, 2, "sampleRate must not exceed 16777215"},
		{"AAC seven channels", conf.CodecMPEG4Audio, 48000, 7, "channelCount must be 1 through 6 or 8"},
		{"AAC channel wrapping", conf.CodecMPEG4Audio, 48000, 258, "channelCount must be 1 through 6 or 8"},
		{"G711 eight channels", conf.CodecG711, 16000, 8, ""},
		{"G711 nine channels", conf.CodecG711, 8000, 9, "channelCount must be between 1 and 8"},
		{"G711 sample rate exceeds int32", conf.CodecG711, 1 << 32, 1, "sampleRate must not exceed 2147483647"},
		{"LPCM nine channels", conf.CodecLPCM, 8000, 9, "channelCount must be between 1 and 8"},
		{"LPCM at payload limit", conf.CodecLPCM, 655360, 8, ""},
		{"LPCM above payload limit", conf.CodecLPCM, 655370, 8, "produce an offline payload over 1048576 bytes"},
		{"LPCM size exceeds int32", conf.CodecLPCM, math.MaxInt32, 8, "produce an offline payload over 1048576 bytes"},
	} {
		t.Run(ca.name, func(t *testing.T) {
			file := createTempFile(t, fmt.Appendf(nil, `paths:
  offline:
    alwaysAvailable: true
    alwaysAvailableTracks:
    - codec: %s
      sampleRate: %d
      channelCount: %d
`, ca.codec, ca.sampleRate, ca.channelCount))
			cfg, _, err := conf.Load(file, nil, nil)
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

func TestAlwaysAvailableTrackRejectsNegativeValues(t *testing.T) {
	for _, key := range []string{"sampleRate", "channelCount"} {
		t.Run(key, func(t *testing.T) {
			file := createTempFile(t, fmt.Appendf(nil, `pathDefaults:
  alwaysAvailableTracks:
  - codec: G711
    %s: -1
`, key))
			_, _, err := conf.Load(file, nil, nil)
			require.ErrorContains(t, err, "cannot unmarshal number -1 into Go value of type uint64")
		})
	}
}
