package httpfmp4

import (
	"bytes"
	"net/http/httptest"
	"testing"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/test"
	"github.com/bluenviron/mediamtx/internal/unit"
)

func newMuxer(t *testing.T, medias ...*description.Media) (*muxer, *httptest.ResponseRecorder) {
	t.Helper()
	w := httptest.NewRecorder()
	m := &muxer{w: w}
	require.NoError(t, m.Initialize(&description.Session{Medias: medias}, &stream.Reader{}))
	require.NoError(t, m.WriteHeader())
	return m, w
}

func readInit(t *testing.T, w *httptest.ResponseRecorder) []*fmp4.InitTrack {
	t.Helper()
	require.True(t, w.Flushed)
	var init fmp4.Init
	require.NoError(t, init.Unmarshal(bytes.NewReader(w.Body.Bytes())))
	w.Body.Reset()
	return init.Tracks
}

func TestMuxer(t *testing.T) {
	m, w := newMuxer(t, test.MediaH264, test.MediaMPEG4Audio)
	require.NoError(t, m.writeVideo(&unit.Unit{Payload: unit.PayloadH264{{0x41, 1}}}))
	require.NoError(t, m.writeAudio(&unit.Unit{Payload: unit.PayloadMPEG4Audio{{1}}}))
	require.Zero(t, w.Body.Len())

	frame := unit.PayloadH264{test.FormatH264.SPS, test.FormatH264.PPS, {0x65, 1, 2}}
	require.NoError(t, m.writeVideo(&unit.Unit{PTS: 90000, Payload: frame}))
	tracks := readInit(t, w)
	require.Equal(t, `video/mp4; codecs="avc1.42c028,mp4a.40.2"`, w.Header().Get("Content-Type"))
	require.Len(t, tracks, 2)
	require.Equal(t, uint32(90000), tracks[0].TimeScale)
	require.Equal(t, uint32(44100), tracks[1].TimeScale)
	require.NoError(t, m.writeAudio(&unit.Unit{PTS: 42000, Payload: unit.PayloadMPEG4Audio{{0}}}))
	require.NoError(t, m.writeAudio(&unit.Unit{PTS: 44541, Payload: unit.PayloadMPEG4Audio{{1}, {2}, {3}}}))
	require.NoError(t, m.writeVideo(&unit.Unit{PTS: 108000, Payload: frame}))
	require.NoError(t, m.writeVideo(&unit.Unit{PTS: 126000, Payload: frame}))

	var parts fmp4.Parts
	require.NoError(t, parts.Unmarshal(w.Body.Bytes()))
	require.Len(t, parts, 2)
	require.Equal(t, uint32(1), parts[0].SequenceNumber)
	require.Equal(t, uint32(2), parts[1].SequenceNumber)
	require.Len(t, parts[0].Tracks, 2)
	video, audio := parts[0].Tracks[0], parts[0].Tracks[1]
	require.Equal(t, uint64(0), video.BaseTime)
	require.Equal(t, uint64(18000), parts[1].Tracks[0].BaseTime)
	require.Equal(t, uint32(18000), video.Samples[0].Duration)
	require.False(t, video.Samples[0].IsNonSyncSample)
	require.Equal(t, []byte{0, 0, 0, 3, 0x65, 1, 2}, video.Samples[0].Payload)
	require.Equal(t, uint64(441), audio.BaseTime)
	require.Len(t, audio.Samples, 2)
	require.Equal(t, uint32(1024), audio.Samples[0].Duration)
	require.Equal(t, []byte{1}, audio.Samples[0].Payload)
}

func TestAudioOnly(t *testing.T) {
	m, w := newMuxer(t, test.MediaMPEG4Audio)
	require.Len(t, readInit(t, w), 1)
	require.Equal(t, `audio/mp4; codecs="mp4a.40.2"`, w.Header().Get("Content-Type"))
	for i := range 10 {
		require.NoError(t, m.writeAudio(&unit.Unit{PTS: 44100 + int64(i)*1024, Payload: unit.PayloadMPEG4Audio{{byte(i)}}}))
	}
	var parts fmp4.Parts
	require.NoError(t, parts.Unmarshal(w.Body.Bytes()))
	require.Len(t, parts, 1)
	require.Equal(t, uint64(0), parts[0].Tracks[0].BaseTime)
	require.Equal(t, uint32(1024), parts[0].Tracks[0].Samples[0].Duration)
}

func TestH265(t *testing.T) {
	f := test.FormatH265
	m, w := newMuxer(t, &description.Media{Type: description.MediaTypeVideo, Formats: []format.Format{f}})
	frame := unit.PayloadH265{f.VPS, f.SPS, f.PPS, {0x26, 1, 0xaf, 0x80}}
	require.NoError(t, m.writeVideo(&unit.Unit{PTS: 90000, Payload: frame}))
	require.Contains(t, w.Header().Get("Content-Type"), "hvc1.")
	tracks := readInit(t, w)
	require.Len(t, tracks, 1)
	require.IsType(t, &codecs.H265{}, tracks[0].Codec)
}
