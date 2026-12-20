package moq_test

import (
	"encoding/base64"
	"encoding/hex"
	"testing"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/flac"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/catalog"
)

func TestFromStream(t *testing.T) {
	flacEnc, err := (&flac.StreamInfo{
		SampleRate:   44100,
		ChannelCount: 2,
		BitDepth:     16,
	}).Marshal()
	require.NoError(t, err)

	mpeg4Config := &mpeg4audio.AudioSpecificConfig{
		Type:          2,
		SampleRate:    44100,
		ChannelConfig: 2,
	}
	mpeg4Enc, err := mpeg4Config.Marshal()
	require.NoError(t, err)

	mpeg4Config71 := &mpeg4audio.AudioSpecificConfig{
		Type:          2,
		SampleRate:    48000,
		ChannelConfig: 7,
	}
	mpeg4Enc71, err := mpeg4Config71.Marshal()
	require.NoError(t, err)

	desc := &description.Session{
		Medias: []*description.Media{
			{Formats: []format.Format{&format.AV1{}}},
			{Formats: []format.Format{&format.VP9{}}},
			{Formats: []format.Format{&format.VP8{}}},
			{Formats: []format.Format{&format.H265{}}},
			{Formats: []format.Format{&format.H264{}}},
			{Formats: []format.Format{&format.Opus{ChannelCount: 2}}},
			{Formats: []format.Format{&format.Generic{
				RTPMa:    "FLAC/44100/2",
				ClockRat: 44100,
				FMT:      map[string]string{"streaminfo": hex.EncodeToString(flacEnc)},
			}}},
			{Formats: []format.Format{&format.MPEG4Audio{
				Config:           mpeg4Config,
				SizeLength:       13,
				IndexLength:      3,
				IndexDeltaLength: 3,
			}}},
			{Formats: []format.Format{&format.G711{
				SampleRate:   8000,
				ChannelCount: 1,
			}}},
			{Formats: []format.Format{&format.LPCM{
				BitDepth:     16,
				SampleRate:   44100,
				ChannelCount: 2,
			}}},
			{Formats: []format.Format{&format.MPEG4Audio{
				Config:           mpeg4Config71,
				SizeLength:       13,
				IndexLength:      3,
				IndexDeltaLength: 3,
			}}},
		},
	}

	cat, _, err := moq.FromStream(desc)
	require.NoError(t, err)

	require.Equal(t, &catalog.Catalog{
		Version: "draft-02",
		Tracks: []catalog.Track{
			{
				Name:      "0",
				Packaging: "loc",
				IsLive:    true,
				Codec:     "av01.0.04M.08",
				Bitrate:   200_000_000,
			},
			{
				Name:      "1",
				Packaging: "loc",
				IsLive:    true,
				Codec:     "vp09.00.10.08",
				Bitrate:   200_000_000,
			},
			{
				Name:      "2",
				Packaging: "loc",
				IsLive:    true,
				Codec:     "vp8",
				Bitrate:   200_000_000,
			},
			{
				Name:      "3",
				Packaging: "loc",
				IsLive:    true,
				Codec:     "hev1.1.6.L93.B0",
				Bitrate:   200_000_000,
			},
			{
				Name:      "4",
				Packaging: "loc",
				IsLive:    true,
				Codec:     "avc1.640028",
				Bitrate:   200_000_000,
			},
			{
				Name:          "5",
				Packaging:     "loc",
				IsLive:        true,
				Codec:         "opus",
				Bitrate:       10_000_000,
				Samplerate:    48000,
				ChannelConfig: "2",
			},
			{
				Name:          "6",
				Packaging:     "loc",
				IsLive:        true,
				Codec:         "flac",
				Bitrate:       100_000_000,
				Samplerate:    44100,
				ChannelConfig: "2",
				InitRef:       "0",
			},
			{
				Name:          "7",
				Packaging:     "loc",
				IsLive:        true,
				Codec:         "mp4a.40.2",
				Bitrate:       10_000_000,
				Samplerate:    44100,
				ChannelConfig: "2",
				InitRef:       "1",
			},
			{
				Name:          "8",
				Packaging:     "loc",
				IsLive:        true,
				Codec:         "pcm-s16",
				Bitrate:       128_000,
				Samplerate:    8000,
				ChannelConfig: "1",
			},
			{
				Name:          "9",
				Packaging:     "loc",
				IsLive:        true,
				Codec:         "pcm-s16",
				Bitrate:       1_411_200,
				Samplerate:    44100,
				ChannelConfig: "2",
			},
			{
				Name:          "10",
				Packaging:     "loc",
				IsLive:        true,
				Codec:         "mp4a.40.2",
				Bitrate:       10_000_000,
				Samplerate:    48000,
				ChannelConfig: "8",
				InitRef:       "2",
			},
		},
		InitDataList: []catalog.InitData{
			{ID: "0", Type: "inline", Data: base64.StdEncoding.EncodeToString(flacEnc)},
			{ID: "1", Type: "inline", Data: base64.StdEncoding.EncodeToString(mpeg4Enc)},
			{ID: "2", Type: "inline", Data: base64.StdEncoding.EncodeToString(mpeg4Enc71)},
		},
	}, cat)
}
