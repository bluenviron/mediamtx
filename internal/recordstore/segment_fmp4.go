package recordstore

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	amp4 "github.com/abema/go-mp4"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
)

// ErrNoCompleteFragments is returned when an fMP4 segment ends before its first complete fragment.
var ErrNoCompleteFragments = errors.New("no complete fMP4 fragments found")

func durationMp4ToGo(v int64, timeScale uint32) time.Duration {
	timeScale64 := int64(timeScale)
	secs := v / timeScale64
	dec := v % timeScale64
	return time.Duration(secs)*time.Second + time.Duration(dec)*time.Second/time.Duration(timeScale64)
}

const (
	maxFtypBoxSize = 4 * 1024
	maxMoovBoxSize = 16 * 1024 * 1024
)

func findInitTrack(tracks []*fmp4.InitTrack, id int) *fmp4.InitTrack {
	for _, track := range tracks {
		if track.ID == id {
			return track
		}
	}
	return nil
}

// SegmentFMP4ReadHeader reads the header of a recording segment in fMP4 format.
func SegmentFMP4ReadHeader(r io.ReadSeeker) (*fmp4.Init, time.Duration, error) {
	// ftyp

	buf := make([]byte, 8)
	_, err := io.ReadFull(r, buf)
	if err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, 0, ErrNoCompleteFragments
		}

		return nil, 0, err
	}

	if !bytes.Equal(buf[4:], []byte{'f', 't', 'y', 'p'}) {
		return nil, 0, fmt.Errorf("ftyp box not found")
	}

	ftypSize := binary.BigEndian.Uint32(buf)

	if ftypSize < 8 || ftypSize > maxFtypBoxSize {
		return nil, 0, fmt.Errorf("invalid ftyp box size: %d", ftypSize)
	}

	_, err = r.Seek(int64(ftypSize), io.SeekStart)
	if err != nil {
		return nil, 0, err
	}

	// moov

	_, err = io.ReadFull(r, buf)
	if err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, 0, ErrNoCompleteFragments
		}

		return nil, 0, err
	}

	if !bytes.Equal(buf[4:], []byte{'m', 'o', 'o', 'v'}) {
		return nil, 0, fmt.Errorf("moov box not found")
	}

	moovSize := binary.BigEndian.Uint32(buf)

	if moovSize < 8 || moovSize > maxMoovBoxSize {
		return nil, 0, fmt.Errorf("invalid moov box size: %d", moovSize)
	}

	_, err = r.Seek(8, io.SeekCurrent)
	if err != nil {
		return nil, 0, err
	}

	// moov -> mvhd

	var mvhd amp4.Mvhd
	_, err = amp4.Unmarshal(r, uint64(moovSize-8), &mvhd, amp4.Context{})
	if err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, 0, ErrNoCompleteFragments
		}

		return nil, 0, err
	}

	if mvhd.Timescale == 0 {
		return nil, 0, fmt.Errorf("invalid mvhd timescale: 0")
	}

	d := time.Duration(mvhd.DurationV0) * time.Second / time.Duration(mvhd.Timescale)

	// pass ftyp and moov to fmp4.Init

	_, err = r.Seek(0, io.SeekStart)
	if err != nil {
		return nil, 0, err
	}

	buf = make([]byte, uint64(ftypSize+moovSize))

	_, err = io.ReadFull(r, buf)
	if err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, 0, ErrNoCompleteFragments
		}

		return nil, 0, err
	}

	var init fmp4.Init
	err = init.Unmarshal(bytes.NewReader(buf))
	if err != nil {
		return nil, 0, err
	}

	for _, track := range init.Tracks {
		if track.TimeScale == 0 {
			return nil, 0, fmt.Errorf("invalid track timescale: 0")
		}
	}

	return &init, d, nil
}

// SegmentFMP4ReadAndValidate reads and validates a complete fMP4 segment.
func SegmentFMP4ReadAndValidate(r interface {
	io.ReadSeeker
	io.ReaderAt
}) (*fmp4.Init, error) {
	init, _, err := SegmentFMP4ReadHeader(r)
	if err != nil {
		return nil, err
	}

	_, err = r.Seek(0, io.SeekStart)
	if err != nil {
		return nil, err
	}

	buf := make([]byte, 8)
	_, err = io.ReadFull(r, buf)
	if err != nil {
		return nil, err
	}
	ftypSize := int64(binary.BigEndian.Uint32(buf))

	_, err = r.Seek(ftypSize, io.SeekStart)
	if err != nil {
		return nil, err
	}
	_, err = io.ReadFull(r, buf)
	if err != nil {
		return nil, err
	}
	moovSize := int64(binary.BigEndian.Uint32(buf))

	pos, err := r.Seek(moovSize-8, io.SeekCurrent)
	if err != nil {
		return nil, err
	}

	fileEnd, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	samplesPerTrack := make(map[int]uint64)

	for pos < fileEnd {
		_, err = r.Seek(pos, io.SeekStart)
		if err != nil {
			return nil, err
		}
		_, err = io.ReadFull(r, buf)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(buf[4:], []byte("moof")) {
			return nil, fmt.Errorf("moof box not found")
		}
		moofSize := int64(binary.BigEndian.Uint32(buf))
		if moofSize < 8 {
			return nil, fmt.Errorf("invalid moof box size: %d", moofSize)
		}
		moofEnd := pos + moofSize
		if moofEnd > fileEnd {
			return nil, fmt.Errorf("truncated moof box")
		}

		_, err = r.ReadAt(buf, moofEnd)
		if err != nil {
			return nil, fmt.Errorf("truncated mdat box")
		}
		if !bytes.Equal(buf[4:], []byte("mdat")) {
			return nil, fmt.Errorf("mdat box not found")
		}
		mdatSize := int64(binary.BigEndian.Uint32(buf))
		if mdatSize < 8 {
			return nil, fmt.Errorf("invalid mdat box size: %d", mdatSize)
		}
		mdatEnd := moofEnd + mdatSize
		if mdatEnd > fileEnd {
			return nil, fmt.Errorf("truncated mdat box")
		}

		fragment := make([]byte, moofSize+mdatSize)
		_, err = r.ReadAt(fragment, pos)
		if err != nil {
			return nil, err
		}
		var parts fmp4.Parts
		err = parts.Unmarshal(fragment)
		if err != nil {
			return nil, err
		}
		for _, part := range parts {
			for _, track := range part.Tracks {
				samplesPerTrack[track.ID] += uint64(len(track.Samples))
			}
		}

		pos = mdatEnd
	}

	for _, track := range init.Tracks {
		if samplesPerTrack[track.ID] == 0 {
			return nil, fmt.Errorf("track %d does not contain any sample", track.ID)
		}
	}
	return init, nil
}

func segmentFMP4ReadDurationFromParts(
	ctx context.Context,
	r io.ReadSeeker,
	init *fmp4.Init,
) (time.Duration, error) {
	const (
		trunDataOffsetPresent  = 0x001
		trunDurationPresent    = 0x100
		trunSizePresent        = 0x200
		trunSampleFlagsPresent = 0x400
		trunPTSOffsetPresent   = 0x800

		trunRequiredFlags = trunDataOffsetPresent | trunDurationPresent | trunSizePresent
		trunOptionalFlags = trunSampleFlagsPresent | trunPTSOffsetPresent
	)

	fileEnd, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, err
	}

	_, err = r.Seek(0, io.SeekStart)
	if err != nil {
		return 0, err
	}

	// ftyp

	buf := make([]byte, 8)
	_, err = io.ReadFull(r, buf)
	if err != nil {
		return 0, err
	}

	if !bytes.Equal(buf[4:], []byte{'f', 't', 'y', 'p'}) {
		return 0, fmt.Errorf("ftyp box not found")
	}

	ftypSize := binary.BigEndian.Uint32(buf)

	if ftypSize < 8 || ftypSize > maxFtypBoxSize {
		return 0, fmt.Errorf("invalid ftyp box size: %d", ftypSize)
	}

	_, err = r.Seek(int64(ftypSize), io.SeekStart)
	if err != nil {
		return 0, err
	}

	// moov

	_, err = io.ReadFull(r, buf)
	if err != nil {
		return 0, err
	}

	if !bytes.Equal(buf[4:], []byte{'m', 'o', 'o', 'v'}) {
		return 0, fmt.Errorf("moov box not found")
	}

	moovSize := binary.BigEndian.Uint32(buf)

	if moovSize < 8 || moovSize > maxMoovBoxSize {
		return 0, fmt.Errorf("invalid moov box size: %d", moovSize)
	}

	moofPos, err := r.Seek(int64(moovSize)-8, io.SeekCurrent)
	if err != nil {
		return 0, err
	}

	// find last valid moof and mdat

	lastValidMoofPos := int64(-1)
	var lastValidMoofSize, lastValidMdatSize int64

	for {
		if errCtx := ctx.Err(); errCtx != nil {
			return 0, errCtx
		}

		// moof

		_, err = io.ReadFull(r, buf)
		if err != nil {
			break
		}

		if !bytes.Equal(buf[4:], []byte{'m', 'o', 'o', 'f'}) {
			break
		}

		moofSize := int64(binary.BigEndian.Uint32(buf[:4]))
		if moofSize < 8 {
			break
		}

		_, err = r.Seek(moofSize-8, io.SeekCurrent)
		if err != nil {
			break
		}

		moofEnd := moofPos + moofSize

		// mdat

		_, err = io.ReadFull(r, buf)
		if err != nil {
			break
		}

		if !bytes.Equal(buf[4:], []byte{'m', 'd', 'a', 't'}) {
			break
		}

		mdatSize := int64(binary.BigEndian.Uint32(buf[:4]))
		if mdatSize < 8 {
			break
		}

		// skip incomplete mdats
		if mdatSize > fileEnd-moofEnd {
			// do a 2nd check by recomputing file end
			fileEnd, err = r.Seek(0, io.SeekEnd)
			if err != nil {
				break
			}

			if mdatSize > fileEnd-moofEnd {
				err = io.ErrUnexpectedEOF
				break
			}
		}

		var newMoofPos int64
		newMoofPos, err = r.Seek(moofEnd+mdatSize, io.SeekStart)
		if err != nil {
			break
		}

		lastValidMoofPos = moofPos
		lastValidMoofSize = moofSize
		lastValidMdatSize = mdatSize
		moofPos = newMoofPos
	}

	if lastValidMoofPos < 0 {
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return 0, ErrNoCompleteFragments
			}

			return 0, err
		}

		return 0, fmt.Errorf("no moof boxes found")
	}

	// open last moof

	_, err = r.Seek(lastValidMoofPos+8, io.SeekStart)
	if err != nil {
		return 0, err
	}

	// moof -> mfhd

	var mfhd [16]byte
	_, err = io.ReadFull(r, mfhd[:])
	if err != nil {
		return 0, err
	}

	if binary.BigEndian.Uint32(mfhd[:4]) != uint32(len(mfhd)) || string(mfhd[4:8]) != "mfhd" {
		return 0, fmt.Errorf("invalid mfhd box")
	}

	var maxElapsed time.Duration
	remaining := lastValidMoofSize - 8 - int64(len(mfhd))
	mdatEndOffset := lastValidMoofSize + lastValidMdatSize

	for remaining != 0 {
		// moof -> traf

		_, err = io.ReadFull(r, buf)
		if err != nil {
			return 0, err
		}

		if string(buf[4:]) != "traf" {
			return 0, fmt.Errorf("traf box not found")
		}

		trafSize := int64(binary.BigEndian.Uint32(buf[:4]))

		var tfhd [16]byte
		var tfdt [20]byte
		var trun [20]byte

		fixedSize := int64(len(buf) + len(tfhd) + len(tfdt) + len(trun))
		if trafSize < fixedSize || trafSize > remaining {
			return 0, fmt.Errorf("invalid traf box size: %d", trafSize)
		}

		remaining -= trafSize

		// moof -> traf -> tfhd (version 0)

		_, err = io.ReadFull(r, tfhd[:])
		if err != nil {
			return 0, err
		}

		if binary.BigEndian.Uint32(tfhd[:4]) != uint32(len(tfhd)) || string(tfhd[4:8]) != "tfhd" ||
			binary.BigEndian.Uint32(tfhd[8:12]) != 0x020000 {
			return 0, fmt.Errorf("invalid tfhd box")
		}

		trackID := int(binary.BigEndian.Uint32(tfhd[12:16]))
		track := findInitTrack(init.Tracks, trackID)
		if track == nil {
			return 0, fmt.Errorf("invalid track ID: %v", trackID)
		}

		if track.TimeScale == 0 {
			return 0, fmt.Errorf("invalid track timescale: 0")
		}

		// moof -> traf -> tfdt (version 1)

		_, err = io.ReadFull(r, tfdt[:])
		if err != nil {
			return 0, err
		}

		if binary.BigEndian.Uint32(tfdt[:4]) != uint32(len(tfdt)) || string(tfdt[4:8]) != "tfdt" ||
			binary.BigEndian.Uint32(tfdt[8:12]) != 0x01000000 {
			return 0, fmt.Errorf("invalid tfdt box")
		}

		elapsed := int64(binary.BigEndian.Uint64(tfdt[12:20]))

		// moof -> traf -> trun

		_, err = io.ReadFull(r, trun[:])
		if err != nil {
			return 0, err
		}

		if string(trun[4:8]) != "trun" {
			return 0, fmt.Errorf("trun box not found")
		}

		entriesSize := trafSize - fixedSize
		if int64(binary.BigEndian.Uint32(trun[:4])) != int64(len(trun))+entriesSize {
			return 0, fmt.Errorf("invalid trun box size")
		}

		flags := binary.BigEndian.Uint32(trun[8:12]) & 0xffffff
		if trun[8] != 1 || flags&^trunOptionalFlags != trunRequiredFlags {
			return 0, fmt.Errorf("unsupported trun version or flags")
		}

		entrySize := 8
		if flags&trunSampleFlagsPresent != 0 {
			entrySize += 4
		}
		if flags&trunPTSOffsetPresent != 0 {
			entrySize += 4
		}

		entryCount := int64(binary.BigEndian.Uint32(trun[12:16]))
		if entryCount*int64(entrySize) != entriesSize {
			return 0, fmt.Errorf("invalid trun sample count: %d", entryCount)
		}

		dataOffset := int64(int32(binary.BigEndian.Uint32(trun[16:20])))
		if dataOffset < lastValidMoofSize+8 || dataOffset > mdatEndOffset {
			return 0, fmt.Errorf("trun data offset is outside mdat")
		}

		sampleBytesRemaining := mdatEndOffset - dataOffset
		var entry [16]byte

		for range entryCount {
			_, err = io.ReadFull(r, entry[:entrySize])
			if err != nil {
				return 0, err
			}

			sampleSize := int64(binary.BigEndian.Uint32(entry[4:8]))
			if sampleSize == 0 {
				return 0, fmt.Errorf("invalid sample size")
			}

			if sampleSize > sampleBytesRemaining {
				return 0, fmt.Errorf("trun samples extend past mdat")
			}
			sampleBytesRemaining -= sampleSize

			elapsed += int64(binary.BigEndian.Uint32(entry[:4]))
		}

		maxElapsed = max(maxElapsed, durationMp4ToGo(elapsed, track.TimeScale))
	}

	return maxElapsed, nil
}

// SegmentFMP4ReadHeaderAndDuration reads the header and duration of a recording segment in fMP4 format.
func SegmentFMP4ReadHeaderAndDuration(
	ctx context.Context,
	fpath string,
) (*fmp4.Init, time.Duration, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}

	f, err := os.Open(fpath)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()

	init, duration, err := SegmentFMP4ReadHeader(f)
	if err != nil {
		return nil, 0, err
	}

	// if duration is not present in the header, compute it
	// by parsing each part
	if duration == 0 {
		duration, err = segmentFMP4ReadDurationFromParts(ctx, f, init)
		if err != nil {
			return nil, 0, err
		}
	}

	return init, duration, nil
}
