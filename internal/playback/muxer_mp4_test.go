package playback

import (
	"bytes"
	"testing"

	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
	mcodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/pmp4"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/recordstore"
	"github.com/bluenviron/mediamtx/internal/test"
)

// Test that tracks with no samples are not included in the output
func TestMuxerMP4EmptyTracks(t *testing.T) {
	var buf bytes.Buffer

	mux := &muxerMP4{
		w: &buf,
	}

	init := &fmp4.Init{
		Tracks: []*fmp4.InitTrack{
			{
				ID:        1,
				TimeScale: 90000,
				Codec: &mcodecs.H264{
					SPS: test.FormatH264.SPS,
					PPS: test.FormatH264.PPS,
				},
			},
			{
				ID:        2,
				TimeScale: 48000,
				Codec:     &mcodecs.Opus{},
			},
		},
	}

	mux.writeInit(init)

	// Only write samples to the first track
	mux.setTrack(1)
	err := mux.writeSample(0, 0, false, 5, func() ([]byte, error) {
		return []byte{0x01, 0x02, 0x03, 0x04, 0x05}, nil
	})
	require.NoError(t, err)

	err = mux.writeSample(90000, 0, true, 5, func() ([]byte, error) {
		return []byte{0x06, 0x07, 0x08, 0x09, 0x0a}, nil
	})
	require.NoError(t, err)

	mux.writeFinalDTS(180000)

	err = mux.flush()
	require.NoError(t, err)

	require.Greater(t, buf.Len(), 0)
}

// Test that flushing without any written sample returns an error instead of panicking
func TestMuxerMP4NoSamples(t *testing.T) {
	var buf bytes.Buffer

	mux := &muxerMP4{
		w: &buf,
	}

	init := &fmp4.Init{
		Tracks: []*fmp4.InitTrack{
			{
				ID:        1,
				TimeScale: 90000,
				Codec: &mcodecs.H264{
					SPS: test.FormatH264.SPS,
					PPS: test.FormatH264.PPS,
				},
			},
		},
	}

	mux.writeInit(init)

	err := mux.flush()
	require.ErrorIs(t, err, recordstore.ErrNoSegmentsFound)
}

// Test that PTS offsets of key frames are preserved in GOPs after the first one
func TestMuxerMP4BFrames(t *testing.T) {
	var buf bytes.Buffer

	mux := &muxerMP4{
		w: &buf,
	}

	init := &fmp4.Init{
		Tracks: []*fmp4.InitTrack{
			{
				ID:        1,
				TimeScale: 90000,
				Codec: &mcodecs.H264{
					SPS: test.FormatH264.SPS,
					PPS: test.FormatH264.PPS,
				},
			},
		},
	}

	mux.writeInit(init)
	mux.setTrack(1)

	// two GOPs, each with frames in decoding order I P B
	for i, ptsOffset := range []int32{3000, 6000, 0, 3000, 6000, 0} {
		err := mux.writeSample(int64(i)*3000, ptsOffset, (i%3) != 0, 1, func() ([]byte, error) {
			return []byte{0x01}, nil
		})
		require.NoError(t, err)
	}

	mux.writeFinalDTS(6 * 3000)

	err := mux.flush()
	require.NoError(t, err)

	var pres pmp4.Presentation
	err = pres.Unmarshal(bytes.NewReader(buf.Bytes()))
	require.NoError(t, err)
	require.Len(t, pres.Tracks, 1)

	ptsOffsets := make([]int32, len(pres.Tracks[0].Samples))
	for i, sa := range pres.Tracks[0].Samples {
		ptsOffsets[i] = sa.PTSOffset
	}

	// the offset of the first sample is always zero, in order to prevent
	// players from complaining about a missing key frame
	require.Equal(t, []int32{0, 6000, 0, 3000, 6000, 0}, ptsOffsets)
}
