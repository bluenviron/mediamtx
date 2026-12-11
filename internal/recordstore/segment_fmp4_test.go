package recordstore_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	amp4 "github.com/abema/go-mp4"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4/seekablebuffer"
	mcodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/recordstore"
	"github.com/bluenviron/mediamtx/internal/test"
)

func TestSegmentFMP4ReadHeaderAndDuration(t *testing.T) {
	for _, cached := range []bool{false, true} {
		t.Run(map[bool]string{false: "parts", true: "header"}[cached], func(t *testing.T) {
			fpath := filepath.Join(t.TempDir(), "segment.mp4")
			test.WriteRecordingSegment(t, fpath, 2250*time.Millisecond, cached)

			init, duration, err := recordstore.SegmentFMP4ReadHeaderAndDuration(context.Background(), fpath)
			require.NoError(t, err)
			require.Len(t, init.Tracks, 1)
			require.Equal(t, 2250*time.Millisecond, duration)
		})
	}
}

func TestSegmentFMP4ReadHeaderAndDurationOptionalSampleFields(t *testing.T) {
	for _, ca := range []struct {
		name      string
		isNonSync bool
		ptsOffset int32
	}{
		{name: "sample flags", isNonSync: true},
		{name: "PTS offset", ptsOffset: -3000},
		{name: "both", isNonSync: true, ptsOffset: -3000},
	} {
		t.Run(ca.name, func(t *testing.T) {
			codec := &mcodecs.H264{SPS: test.FormatH264.SPS, PPS: test.FormatH264.PPS}
			init := fmp4.Init{Tracks: []*fmp4.InitTrack{
				{ID: 1, TimeScale: 90000, Codec: codec},
				{ID: 2, TimeScale: 48000, Codec: codec},
			}}
			var buf seekablebuffer.Buffer
			require.NoError(t, init.Marshal(&buf))

			part := fmp4.Part{Tracks: []*fmp4.PartTrack{
				{
					ID:       1,
					BaseTime: 50000 * 90000,
					Samples: []*fmp4.Sample{
						{Duration: 22500, Payload: []byte{1}},
						{Duration: 22500, Payload: []byte{2}, IsNonSyncSample: ca.isNonSync, PTSOffset: ca.ptsOffset},
					},
				},
				{
					ID:       2,
					BaseTime: 50000 * 48000,
					Samples:  []*fmp4.Sample{{Duration: 12000, Payload: []byte{3}}},
				},
			}}
			require.NoError(t, part.Marshal(&buf))

			fpath := filepath.Join(t.TempDir(), "segment.mp4")
			require.NoError(t, os.WriteFile(fpath, buf.Bytes(), 0o644))

			_, duration, err := recordstore.SegmentFMP4ReadHeaderAndDuration(t.Context(), fpath)
			require.NoError(t, err)
			require.Equal(t, 50000*time.Second+500*time.Millisecond, duration)
		})
	}
}

func TestSegmentFMP4ReadHeaderAndDurationIncompleteMdat(t *testing.T) {
	fpath := filepath.Join(t.TempDir(), "segment.mp4")
	test.WriteRecordingSegment(t, fpath, 2*time.Second, false)

	info, err := os.Stat(fpath)
	require.NoError(t, err)
	require.NoError(t, os.Truncate(fpath, info.Size()-1))

	_, duration, err := recordstore.SegmentFMP4ReadHeaderAndDuration(t.Context(), fpath)
	require.NoError(t, err)
	require.Equal(t, time.Second, duration)
}

func TestSegmentFMP4ReadHeaderAndDurationSampleDataBounds(t *testing.T) {
	fpath := filepath.Join(t.TempDir(), "segment.mp4")
	test.WriteRecordingSegment(t, fpath, 2*time.Second, false)
	segment, err := os.ReadFile(fpath)
	require.NoError(t, err)

	truns, err := amp4.ExtractBox(bytes.NewReader(segment), nil,
		amp4.BoxPath{amp4.BoxTypeMoof(), amp4.BoxTypeTraf(), amp4.BoxTypeTrun()})
	require.NoError(t, err)
	require.Len(t, truns, 2)

	trun := truns[1].Offset + truns[1].HeaderSize
	dataOffsetField := trun + 8
	sampleSizeField := trun + 16
	dataOffset := binary.BigEndian.Uint32(segment[dataOffsetField:])
	sampleSize := binary.BigEndian.Uint32(segment[sampleSizeField:])

	for _, ca := range []struct {
		name  string
		field uint64
		value uint32
		err   string
	}{
		{"offset before payload", dataOffsetField, dataOffset - 1, "trun data offset is outside mdat"},
		{"offset after mdat", dataOffsetField, dataOffset + sampleSize + 1, "trun data offset is outside mdat"},
		{"sample exceeds mdat", sampleSizeField, sampleSize + 1, "trun samples extend past mdat"},
		{"zero sample size", sampleSizeField, 0, "invalid sample size"},
	} {
		t.Run(ca.name, func(t *testing.T) {
			data := bytes.Clone(segment)
			binary.BigEndian.PutUint32(data[ca.field:], ca.value)
			modifiedPath := filepath.Join(t.TempDir(), "segment.mp4")
			require.NoError(t, os.WriteFile(modifiedPath, data, 0o644))

			_, _, readErr := recordstore.SegmentFMP4ReadHeaderAndDuration(t.Context(), modifiedPath)
			require.EqualError(t, readErr, ca.err)
		})
	}
}

func TestSegmentFMP4ReadHeaderAndDurationInvalid(t *testing.T) {
	fpath := filepath.Join(t.TempDir(), "segment.mp4")

	_, _, err := recordstore.SegmentFMP4ReadHeaderAndDuration(context.Background(), fpath)
	require.Error(t, err)

	err = os.WriteFile(fpath, []byte{}, 0o644)
	require.NoError(t, err)

	_, _, err = recordstore.SegmentFMP4ReadHeaderAndDuration(context.Background(), fpath)
	require.Error(t, err)
}

func TestSegmentFMP4ReadHeader(t *testing.T) {
	fpath := filepath.Join(t.TempDir(), "segment.mp4")
	test.WriteRecordingSegment(t, fpath, 1500*time.Millisecond, true)

	buf, err := os.ReadFile(fpath)
	require.NoError(t, err)

	init, duration, err := recordstore.SegmentFMP4ReadHeader(bytes.NewReader(buf))
	require.NoError(t, err)
	require.Len(t, init.Tracks, 1)
	require.Equal(t, 1500*time.Millisecond, duration)
}

func TestSegmentFMP4ReadHeaderMalformed(t *testing.T) {
	fpath := filepath.Join(t.TempDir(), "segment.mp4")
	test.WriteRecordingSegment(t, fpath, time.Second, true)

	valid, err := os.ReadFile(fpath)
	require.NoError(t, err)

	ftypSize := int(binary.BigEndian.Uint32(valid))
	mvhdTimescale := bytes.Index(valid, []byte("mvhd")) + 4 + 12

	for _, ca := range []struct {
		name   string
		mutate func([]byte)
	}{
		{"zero timescale", func(b []byte) { binary.BigEndian.PutUint32(b[mvhdTimescale:], 0) }},
		{"ftyp size too small", func(b []byte) { binary.BigEndian.PutUint32(b, 4) }},
		{"ftyp size huge", func(b []byte) { binary.BigEndian.PutUint32(b, 0xFFFFFFFF) }},
		{"moov size too small", func(b []byte) { binary.BigEndian.PutUint32(b[ftypSize:], 4) }},
		{"moov size zero", func(b []byte) { binary.BigEndian.PutUint32(b[ftypSize:], 0) }},
		{"moov size huge", func(b []byte) { binary.BigEndian.PutUint32(b[ftypSize:], 0xFFFFFFFF) }},
	} {
		t.Run(ca.name, func(t *testing.T) {
			buf := append([]byte(nil), valid...)
			ca.mutate(buf)

			require.NotPanics(t, func() {
				_, _, err2 := recordstore.SegmentFMP4ReadHeader(bytes.NewReader(buf))
				require.Error(t, err2)
			})
		})
	}
}

func TestSegmentFMP4ReadHeaderAndDurationCanceledContext(t *testing.T) {
	fpath := filepath.Join(t.TempDir(), "segment.mp4")
	test.WriteRecordingSegment(t, fpath, 2250*time.Millisecond, false)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, _, err := recordstore.SegmentFMP4ReadHeaderAndDuration(ctx, fpath)
	require.ErrorIs(t, err, context.Canceled)
}
