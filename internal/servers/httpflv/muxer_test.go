package httpflv

import (
	"bytes"
	"encoding/binary"
	"net/http/httptest"
	"testing"

	"github.com/abema/go-mp4"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/test"
	"github.com/bluenviron/mediamtx/internal/unit"
)

func readTag(t *testing.T, w *httptest.ResponseRecorder, typ byte, ts uint32) []byte {
	t.Helper()
	header := w.Body.Next(11)
	require.Len(t, header, 11)
	require.Equal(t, typ, header[0])
	size := int(binary.BigEndian.Uint32(header) & 0xffffff)
	require.Equal(t, ts, binary.BigEndian.Uint32(header[4:])>>8|uint32(header[7])<<24)
	require.Equal(t, []byte{0, 0, 0}, header[8:])
	data := w.Body.Next(size)
	require.Len(t, data, size)
	require.Equal(t, binary.BigEndian.AppendUint32(nil, uint32(11+size)), w.Body.Next(4))
	return data
}

func TestMuxer(t *testing.T) {
	w := httptest.NewRecorder()
	m := &muxer{w: w}
	desc := &description.Session{Medias: []*description.Media{test.MediaH264, test.MediaMPEG4Audio}}
	require.NoError(t, m.Initialize(desc, &stream.Reader{}))
	require.NoError(t, m.WriteHeader())
	require.True(t, w.Flushed)
	require.Equal(t, []byte{'F', 'L', 'V', 1, 5, 0, 0, 0, 9, 0, 0, 0, 0}, w.Body.Next(13))
	require.Equal(t, []byte{0xaf, 0, 0x12, 0x10}, readTag(t, w, 8, 0))

	// Join mid-GOP. Drop pre-roll on both tracks until a decodable frame arrives.
	require.NoError(t, m.writeVideo(&unit.Unit{Payload: unit.PayloadH264{{0x41, 1}}}))
	require.NoError(t, m.writeAudio(&unit.Unit{Payload: unit.PayloadMPEG4Audio{{1, 2}}}))
	require.Zero(t, w.Body.Len())

	sps, pps := test.FormatH264.SPS, test.FormatH264.PPS
	frame := unit.PayloadH264{sps, pps, {0x65, 1, 2}}
	require.NoError(t, m.writeVideo(&unit.Unit{PTS: 90000, Payload: frame}))
	config := readTag(t, w, 9, 0)
	require.Equal(t, []byte{0x17, 0, 0, 0, 0, 1, sps[1], sps[2], sps[3], 0xff, 0xe1}, config[:11])
	require.Equal(t, len(sps), int(binary.BigEndian.Uint16(config[11:])))
	require.Equal(t, sps, config[13:13+len(sps)])
	require.Equal(t, byte(1), config[13+len(sps)])
	require.Equal(t, len(pps), int(binary.BigEndian.Uint16(config[14+len(sps):])))
	require.Equal(t, pps, config[16+len(sps):])
	require.Equal(t, []byte{0x17, 1, 0, 0, 0, 0, 0, 0, 3, 0x65, 1, 2}, readTag(t, w, 9, 0))

	require.NoError(t, m.writeAudio(&unit.Unit{
		PTS: 44100 + 441, Payload: unit.PayloadMPEG4Audio{{1}, {2}},
	}))
	require.Equal(t, []byte{0xaf, 1, 1}, readTag(t, w, 8, 10))
	require.Equal(t, []byte{0xaf, 1, 2}, readTag(t, w, 8, 33))

	// Repeated SPS/PPS don't need another sequence header.
	require.NoError(t, m.writeVideo(&unit.Unit{PTS: 180000, Payload: frame}))
	require.Equal(t, byte(1), readTag(t, w, 9, 1000)[1])
	require.Zero(t, w.Body.Len())
}

func TestMuxerAudioOnly(t *testing.T) {
	w := httptest.NewRecorder()
	m := &muxer{w: w}
	desc := &description.Session{Medias: []*description.Media{test.MediaMPEG4Audio}}
	require.NoError(t, m.Initialize(desc, &stream.Reader{}))
	require.NoError(t, m.WriteHeader())
	require.Equal(t, byte(4), w.Body.Next(13)[4])
	readTag(t, w, 8, 0)

	for _, secs := range []int64{0, 18000} {
		require.NoError(t, m.writeAudio(&unit.Unit{
			PTS: (secs + 42) * 44100, Payload: unit.PayloadMPEG4Audio{{42}},
		}))
		require.Equal(t, []byte{0xaf, 1, 42}, readTag(t, w, 8, uint32(secs*1000)))
	}
}

func TestHEVC(t *testing.T) {
	for _, mode := range []string{"legacy", "enhanced"} {
		t.Run(mode, func(t *testing.T) {
			w := httptest.NewRecorder()
			m := NewFormat(func() string { return mode }).NewMuxer(w).(*muxer)
			f := test.FormatH265
			video := &description.Media{Type: description.MediaTypeVideo, Formats: []format.Format{f}}
			desc := &description.Session{Medias: []*description.Media{video, test.MediaMPEG4Audio}}
			require.NoError(t, m.Initialize(desc, &stream.Reader{}))
			require.NoError(t, m.WriteHeader())
			require.Equal(t, byte(5), w.Body.Next(13)[4])
			readTag(t, w, 8, 0)
			require.NoError(t, m.writeVideo(&unit.Unit{Payload: unit.PayloadH265{{0x02, 1}}}))
			require.NoError(t, m.writeAudio(&unit.Unit{Payload: unit.PayloadMPEG4Audio{{42}}}))
			require.Zero(t, w.Body.Len())
			au := unit.PayloadH265{f.VPS, f.SPS, f.PPS, {0x26, 1, 0xaf, 0x80}}
			require.NoError(t, m.writeVideo(&unit.Unit{PTS: 90000, Payload: au}))
			prefix := []byte{0x1c, 0, 0, 0, 0}
			// This SPS gives the first picture a composition offset of 100 ms.
			frame := []byte{0x1c, 1, 0, 0, 100}
			if mode == "enhanced" {
				prefix = []byte{0x90, 'h', 'v', 'c', '1'}
				frame = []byte{0x91, 'h', 'v', 'c', '1', 0, 0, 100}
			}
			tag := readTag(t, w, 9, 0)
			require.Equal(t, prefix, tag[:5])
			var cfg mp4.HvcC
			_, err := mp4.Unmarshal(bytes.NewReader(tag[5:]), uint64(len(tag)-5), &cfg, mp4.Context{})
			require.NoError(t, err)
			require.Equal(t, uint8(3), cfg.LengthSizeMinusOne)
			require.Len(t, cfg.NaluArrays, 3)
			for i, a := range cfg.NaluArrays {
				require.Equal(t, au[i], a.Nalus[0].NALUnit)
			}
			require.Equal(t, append(frame, 0, 0, 0, 4, 0x26, 1, 0xaf, 0x80), readTag(t, w, 9, 0))
			require.NoError(t, m.writeAudio(&unit.Unit{PTS: 44541, Payload: unit.PayloadMPEG4Audio{{42}}}))
			require.Equal(t, []byte{0xaf, 1, 42}, readTag(t, w, 8, 110))
			// Hold the composition offset constant while testing header replacement.
			m.extract = func(_ [][]byte, pts int64) (int64, error) { return pts - 9000, nil }
			require.NoError(t, m.writeVideo(&unit.Unit{PTS: 180000, Payload: au}))
			require.Equal(t, frame, readTag(t, w, 9, 1000)[:len(frame)])
			au[2] = append(bytes.Clone(f.PPS), 1)
			require.NoError(t, m.writeVideo(&unit.Unit{PTS: 270000, Payload: au}))
			require.Equal(t, prefix, readTag(t, w, 9, 2000)[:5])
			require.Equal(t, frame, readTag(t, w, 9, 2000)[:len(frame)])
			require.Zero(t, w.Body.Len())
		})
	}
}

func TestHEVCCompositionTime(t *testing.T) {
	require.Equal(t, []byte{0x2c, 1, 0xff, 0xff, 0xd8}, videoPrefix(true, false, false, -40))
	require.Equal(t, []byte{0xa1, 'h', 'v', 'c', '1', 0, 0, 40}, videoPrefix(true, true, false, 40))
	require.Equal(t, []byte{0xa3, 'h', 'v', 'c', '1'}, videoPrefix(true, true, false, 0))
}
