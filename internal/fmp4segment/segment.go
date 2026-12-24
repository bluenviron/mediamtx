// Package fmp4segment provides shared parsing and validation for fragmented MP4 files.
package fmp4segment

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"time"

	amp4 "github.com/abema/go-mp4"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
)

const (
	maxFtypBoxSize = 4 * 1024
	maxMoovBoxSize = 16 * 1024 * 1024
)

// Reader provides seekable, read-at support for MP4 parsing.
type Reader interface {
	io.ReadSeeker
	io.ReaderAt
}

// ReadHeader reads the fMP4 initialization section and media duration.
func ReadHeader(r io.ReadSeeker) (*fmp4.Init, time.Duration, error) {
	buf := make([]byte, 8)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, 0, err
	}
	if !bytes.Equal(buf[4:], []byte("ftyp")) {
		return nil, 0, fmt.Errorf("ftyp box not found")
	}
	ftypSize := binary.BigEndian.Uint32(buf)
	if ftypSize < 8 || ftypSize > maxFtypBoxSize {
		return nil, 0, fmt.Errorf("invalid ftyp box size: %d", ftypSize)
	}
	if _, err := r.Seek(int64(ftypSize), io.SeekStart); err != nil {
		return nil, 0, err
	}
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, 0, err
	}
	if !bytes.Equal(buf[4:], []byte("moov")) {
		return nil, 0, fmt.Errorf("moov box not found")
	}
	moovSize := binary.BigEndian.Uint32(buf)
	if moovSize < 8 || moovSize > maxMoovBoxSize {
		return nil, 0, fmt.Errorf("invalid moov box size: %d", moovSize)
	}
	if _, err := r.Seek(8, io.SeekCurrent); err != nil {
		return nil, 0, err
	}

	var mvhd amp4.Mvhd
	if _, err := amp4.Unmarshal(r, uint64(moovSize-8), &mvhd, amp4.Context{}); err != nil {
		return nil, 0, err
	}
	if mvhd.Timescale == 0 {
		return nil, 0, fmt.Errorf("invalid mvhd timescale: 0")
	}
	duration := time.Duration(mvhd.DurationV0) * time.Second / time.Duration(mvhd.Timescale)

	initData := make([]byte, int(ftypSize)+int(moovSize))
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, 0, err
	}
	if _, err := io.ReadFull(r, initData); err != nil {
		return nil, 0, err
	}
	var init fmp4.Init
	if err := init.Unmarshal(bytes.NewReader(initData)); err != nil {
		return nil, 0, err
	}
	for _, track := range init.Tracks {
		if track.TimeScale == 0 {
			return nil, 0, fmt.Errorf("invalid track timescale: 0")
		}
	}
	return &init, duration, nil
}

// ReadAndValidate reads and validates the init section and all fragments.
func ReadAndValidate(r Reader) (*fmp4.Init, error) {
	init, _, err := ReadHeader(r)
	if err != nil {
		return nil, err
	}

	buf := make([]byte, 8)
	if _, err = r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if _, err = io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	ftypSize := int64(binary.BigEndian.Uint32(buf))
	if _, err = r.Seek(ftypSize, io.SeekStart); err != nil {
		return nil, err
	}
	if _, err = io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	moovSize := int64(binary.BigEndian.Uint32(buf))
	pos := ftypSize + moovSize

	fileEnd, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	samplesPerTrack := make(map[int]uint64)

	for pos < fileEnd {
		if _, err = r.Seek(pos, io.SeekStart); err != nil {
			return nil, err
		}
		if _, err = io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		boxSize := int64(binary.BigEndian.Uint32(buf))

		if bytes.Equal(buf[4:], []byte("mfra")) {
			if boxSize < 8 || pos+boxSize != fileEnd {
				return nil, fmt.Errorf("invalid trailing mfra box")
			}
			break
		}
		if !bytes.Equal(buf[4:], []byte("moof")) {
			return nil, fmt.Errorf("moof box not found")
		}
		if boxSize < 8 {
			return nil, fmt.Errorf("invalid moof box size: %d", boxSize)
		}
		moofEnd := pos + boxSize
		if moofEnd > fileEnd {
			return nil, fmt.Errorf("truncated moof box")
		}
		if _, err = r.ReadAt(buf, moofEnd); err != nil {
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
		if boxSize+mdatSize > 64*1024*1024 {
			return nil, fmt.Errorf("fragment is too large")
		}
		fragment := make([]byte, boxSize+mdatSize)
		if _, err = r.ReadAt(fragment, pos); err != nil {
			return nil, err
		}
		var parts fmp4.Parts
		if err = parts.Unmarshal(fragment); err != nil {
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
