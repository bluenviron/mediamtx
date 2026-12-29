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
		sampleRate   int
		channelCount int
		err          string
	}{
		{"G711 eight channels", conf.CodecG711, 16000, 8, ""},
		{"G711 negative channel count", conf.CodecG711, 8000, -1, "channelCount must be between 1 and 8"},
		{"G711 nine channels", conf.CodecG711, 8000, 9, "channelCount must be between 1 and 8"},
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
			_, _, err := conf.Load(file, nil, nil)
			if ca.err != "" {
				require.ErrorContains(t, err, ca.err)
				return
			}
			require.NoError(t, err)
		})
	}
}
