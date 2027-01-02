package recorder_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
	mcodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/recorder"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/test"
	"github.com/bluenviron/mediamtx/internal/unit"
)

func TestRecorderFMP4AudioCodecParameters(t *testing.T) {
	opus := &format.Opus{PayloadTyp: 96, ChannelCount: 6}
	ac3WithoutSamples := &format.AC3{PayloadTyp: 96, SampleRate: 32000, ChannelCount: 6}
	ac3WithSamples := &format.AC3{PayloadTyp: 96, SampleRate: 48000, ChannelCount: 2}
	aac := &format.MPEG4Audio{
		PayloadTyp: 96,
		Config: &mpeg4audio.AudioSpecificConfig{
			Type:                mpeg4audio.ObjectTypeAACLC,
			SampleRate:          24000,
			ChannelConfig:       7,
			ChannelCount:        2, //nolint:staticcheck
			ExtensionType:       mpeg4audio.ObjectTypeSBR,
			ExtensionSampleRate: 48000,
			FrameLengthFlag:     true,
			DependsOnCoreCoder:  true,
			CoreCoderDelay:      42,
		},
	}

	desc := &description.Session{Medias: []*description.Media{
		{Type: description.MediaTypeAudio, Formats: []format.Format{opus}},
		{Type: description.MediaTypeAudio, Formats: []format.Format{ac3WithoutSamples}},
		{Type: description.MediaTypeAudio, Formats: []format.Format{ac3WithSamples}},
		{Type: description.MediaTypeAudio, Formats: []format.Format{aac}},
	}}
	strm := &stream.Stream{
		OrigDesc:          desc,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		Parent:            test.NilLogger,
	}
	require.NoError(t, strm.Initialize())
	defer strm.Close()

	subStream := &stream.SubStream{Stream: strm}
	require.NoError(t, subStream.Initialize())

	completed := make(chan string, 1)
	w := &recorder.Recorder{
		PathFormat:      filepath.Join(t.TempDir(), "%path/%Y-%m-%d_%H-%M-%S-%f"),
		Format:          conf.RecordFormatFMP4,
		PartDuration:    100 * time.Millisecond,
		MaxPartSize:     50 * 1024 * 1024,
		SegmentDuration: 60 * time.Millisecond,
		PathName:        "mypath",
		Stream:          strm,
		OnSegmentComplete: func(path string, _ time.Duration) {
			completed <- path
		},
		Parent: test.NilLogger,
	}
	w.Initialize()
	defer w.Close()

	ntp := time.Date(2008, 5, 20, 22, 15, 25, 0, time.UTC)
	for i := range 2 {
		subStream.WriteUnit(desc.Medias[2], ac3WithSamples, &unit.Unit{
			PTS: int64(i) * 1536,
			NTP: ntp.Add(time.Duration(i) * 32 * time.Millisecond),
			// 44.1 kHz, stereo + LFE, unlike the format's advertised parameters.
			Payload: unit.PayloadAC3{{0x0b, 0x77, 0, 0, 0x4a, 0x43, 0x44}},
		})
	}
	for i := range 4 {
		subStream.WriteUnit(desc.Medias[0], opus, &unit.Unit{
			PTS:     int64(i) * 960,
			NTP:     ntp.Add(time.Duration(i) * 20 * time.Millisecond),
			Payload: unit.PayloadOpus{{0xf8, 0xff, 0xfe}},
		})
	}

	var path string
	select {
	case path = <-completed:
	case <-time.After(3 * time.Second):
		t.Fatal("recording did not complete")
	}

	f, err := os.Open(path)
	require.NoError(t, err)
	defer f.Close()

	var init fmp4.Init
	require.NoError(t, init.Unmarshal(f))
	require.Len(t, init.Tracks, 4)
	require.Equal(t, &mcodecs.Opus{
		ChannelCount:         6,
		ChannelMappingFamily: 1,
		StreamCount:          4,
		CoupledCount:         2,
		ChannelMapping:       []uint8{0, 4, 1, 2, 3, 5},
	}, init.Tracks[0].Codec)
	require.Equal(t, &mcodecs.AC3{
		Fscod:        2,
		Bsid:         8,
		Acmod:        7,
		LfeOn:        true,
		BitRateCode:  7,
		SampleRate:   32000, //nolint:staticcheck
		ChannelCount: 6,     //nolint:staticcheck
	}, init.Tracks[1].Codec)
	require.Equal(t, &mcodecs.AC3{
		Fscod:        1,
		Bsid:         8,
		Bsmod:        3,
		Acmod:        2,
		LfeOn:        true,
		BitRateCode:  5,
		SampleRate:   44100, //nolint:staticcheck
		ChannelCount: 3,     //nolint:staticcheck
	}, init.Tracks[2].Codec)

	wantAAC := *aac.Config
	wantAAC.ChannelCount = 8 //nolint:staticcheck
	require.Equal(t, &mcodecs.MPEG4Audio{Config: wantAAC}, init.Tracks[3].Codec)
	require.Equal(t, 2, aac.Config.ChannelCount) //nolint:staticcheck
}
