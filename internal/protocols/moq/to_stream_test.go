package moq_test

import (
	"testing"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/catalog"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
)

func TestToStream(t *testing.T) {
	cat := &catalog.Catalog{
		Tracks: []catalog.Track{
			{Name: "av1", Codec: "av01.0.04M.08"},
			{Name: "vp9", Codec: "vp09.00.10.08"},
			{Name: "vp8", Codec: "vp8"},
			{Name: "hev1", Codec: "hev1.1.6.L93.B0"},
			{Name: "hvc1", Codec: "hvc1.1.6.L93.B0"},
			{Name: "avc3", Codec: "avc3.640028"},
			{Name: "avc1", Codec: "avc1.640028"},
			{Name: "opus", Codec: "opus", ChannelConfig: "2"},
			{Name: "aac-stereo", Codec: "mp4a.40.2", Samplerate: 44100, ChannelConfig: "2"},
			{Name: "aac-8", Codec: "mp4a.40.2", Samplerate: 48000, ChannelConfig: "8"},
			{Name: "aac-7", Codec: "mp4a.40.2", Samplerate: 48000, ChannelConfig: "7"},
		},
	}

	medias, trackFuncs, err := moq.ToStream(cat, nil)
	require.NoError(t, err)
	require.Len(t, trackFuncs, len(cat.Tracks))
	for _, track := range cat.Tracks {
		require.NotNil(t, trackFuncs[track.Name])
	}

	require.Equal(t, []*description.Media{
		{
			Type:    description.MediaTypeVideo,
			Formats: []format.Format{&format.AV1{PayloadTyp: 96}},
		},
		{
			Type:    description.MediaTypeVideo,
			Formats: []format.Format{&format.VP9{PayloadTyp: 96}},
		},
		{
			Type:    description.MediaTypeVideo,
			Formats: []format.Format{&format.VP8{PayloadTyp: 96}},
		},
		{
			Type:    description.MediaTypeVideo,
			Formats: []format.Format{&format.H265{PayloadTyp: 96}},
		},
		{
			Type:    description.MediaTypeVideo,
			Formats: []format.Format{&format.H265{PayloadTyp: 96}},
		},
		{
			Type:    description.MediaTypeVideo,
			Formats: []format.Format{&format.H264{PayloadTyp: 96, PacketizationMode: 1}},
		},
		{
			Type:    description.MediaTypeVideo,
			Formats: []format.Format{&format.H264{PayloadTyp: 96, PacketizationMode: 1}},
		},
		{
			Type:    description.MediaTypeAudio,
			Formats: []format.Format{&format.Opus{PayloadTyp: 96, ChannelCount: 2}},
		},
		{
			Type: description.MediaTypeAudio,
			Formats: []format.Format{&format.MPEG4Audio{
				PayloadTyp: 96,
				Config: &mpeg4audio.AudioSpecificConfig{
					Type:          mpeg4audio.ObjectTypeAACLC,
					SampleRate:    44100,
					ChannelConfig: 2,
				},
				SizeLength:       13,
				IndexLength:      3,
				IndexDeltaLength: 3,
			}},
		},
		{
			Type: description.MediaTypeAudio,
			Formats: []format.Format{&format.MPEG4Audio{
				PayloadTyp: 96,
				Config: &mpeg4audio.AudioSpecificConfig{
					Type:          mpeg4audio.ObjectTypeAACLC,
					SampleRate:    48000,
					ChannelConfig: 7,
				},
				SizeLength:       13,
				IndexLength:      3,
				IndexDeltaLength: 3,
			}},
		},
		{
			Type: description.MediaTypeAudio,
			Formats: []format.Format{&format.MPEG4Audio{
				PayloadTyp: 96,
				Config: &mpeg4audio.AudioSpecificConfig{
					Type:          mpeg4audio.ObjectTypeAACLC,
					SampleRate:    48000,
					ChannelConfig: 7,
				},
				SizeLength:       13,
				IndexLength:      3,
				IndexDeltaLength: 3,
			}},
		},
	}, medias)

	medias[9].Formats[0].(*format.MPEG4Audio).Config.FrameLengthFlag = true
	cat, _, err = moq.FromStream(&description.Session{Medias: medias[9:10]})
	require.NoError(t, err)
	require.Equal(t, "8", cat.Tracks[0].ChannelConfig)

	medias, _, err = moq.ToStream(cat, nil)
	require.NoError(t, err)
	config := medias[0].Formats[0].(*format.MPEG4Audio).Config
	require.Equal(t, uint8(7), config.ChannelConfig)
	require.True(t, config.FrameLengthFlag)
}

func TestToStreamRejectsInvalidAACSampleRate(t *testing.T) {
	for _, rate := range []int{-1, 0, 1 << 24} {
		cat := &catalog.Catalog{
			Tracks: []catalog.Track{{Codec: "mp4a.40.2", Samplerate: rate, ChannelConfig: "2"}},
		}
		medias, writeFuncs, err := moq.ToStream(cat, nil)
		require.ErrorContains(t, err, "invalid AAC sample rate")
		require.Nil(t, medias)
		require.Nil(t, writeFuncs)
	}
}

func TestToStreamRejectsOutOfRangeChannelCount(t *testing.T) {
	for _, ca := range []struct {
		name  string
		track catalog.Track
	}{
		{"opus negative", catalog.Track{Codec: "opus", ChannelConfig: "-1"}},
		{"aac negative", catalog.Track{Codec: "mp4a.40.2", Samplerate: 48000, ChannelConfig: "-1"}},
		{"aac overflow", catalog.Track{Codec: "mp4a.40.2", Samplerate: 48000, ChannelConfig: "256"}},
	} {
		t.Run(ca.name, func(t *testing.T) {
			_, _, err := moq.ToStream(&catalog.Catalog{Tracks: []catalog.Track{ca.track}}, nil)
			require.ErrorContains(t, err, "channel count")
		})
	}
}

func TestBindSubGroupWriterRequiresPositiveTimescale(t *testing.T) {
	cat := &catalog.Catalog{
		Tracks: []catalog.Track{{Name: "audio", Codec: "opus", ChannelConfig: "1"}},
	}
	_, bindWriters, err := moq.ToStream(cat, nil)
	require.NoError(t, err)

	writer, err := bindWriters["audio"](nil)
	require.ErrorContains(t, err, "timescale track property is required")
	require.Nil(t, writer)

	writer, err = bindWriters["audio"](property.Properties{new(property.Timescale(0))})
	require.ErrorContains(t, err, "timescale must be positive")
	require.Nil(t, writer)
}
