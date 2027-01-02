package playback

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"reflect"
	"time"

	amp4 "github.com/abema/go-mp4"
	"github.com/bluenviron/mediacommon/v2/pkg/bufferedreadseeker"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"

	"github.com/bluenviron/mediamtx/internal/recordstore"
)

const concatenationTolerance = 1 * time.Second

type readSeekerAt interface {
	io.Reader
	io.Seeker
	io.ReaderAt
}

type bufferedReadSeekerAt struct {
	*bufferedreadseeker.ReadSeeker
	io.ReaderAt
}

func durationGoToMp4(v time.Duration, timeScale uint32) int64 {
	timeScale64 := int64(timeScale)
	secs := v / time.Second
	dec := v % time.Second
	return int64(secs)*timeScale64 + int64(dec)*timeScale64/int64(time.Second)
}

func durationMp4ToGo(v int64, timeScale uint32) time.Duration {
	timeScale64 := int64(timeScale)
	secs := v / timeScale64
	dec := v % timeScale64
	return time.Duration(secs)*time.Second + time.Duration(dec)*time.Second/time.Duration(timeScale64)
}

func findInitTrack(tracks []*fmp4.InitTrack, id int) *fmp4.InitTrack {
	for _, track := range tracks {
		if track.ID == id {
			return track
		}
	}
	return nil
}

func findMtxi(userData []amp4.IBox) *recordstore.Mtxi {
	for _, box := range userData {
		if i, ok := box.(*recordstore.Mtxi); ok {
			return i
		}
	}
	return nil
}

func segmentFMP4TracksAreEqual(tracks1 []*fmp4.InitTrack, tracks2 []*fmp4.InitTrack) bool {
	if len(tracks1) != len(tracks2) {
		return false
	}

	for i, track1 := range tracks1 {
		track2 := tracks2[i]

		if track1.ID != track2.ID ||
			track1.TimeScale != track2.TimeScale ||
			reflect.TypeOf(track1.Codec) != reflect.TypeOf(track2.Codec) {
			return false
		}
	}

	return true
}

func segmentFMP4CanBeConcatenated(
	prevInit *fmp4.Init,
	prevEnd time.Time,
	curInit *fmp4.Init,
	curStart time.Time,
) bool {
	mtxi1 := findMtxi(prevInit.UserData)
	mtxi2 := findMtxi(curInit.UserData)

	switch {
	case mtxi1 == nil && mtxi2 != nil:
		return false

	case mtxi1 != nil && mtxi2 == nil:
		return false

	case mtxi1 == nil && mtxi2 == nil: // legacy method
		return segmentFMP4TracksAreEqual(prevInit.Tracks, curInit.Tracks) &&
			!curStart.Before(prevEnd.Add(-concatenationTolerance)) &&
			!curStart.After(prevEnd.Add(concatenationTolerance))

	default:
		return bytes.Equal(mtxi1.StreamID[:], mtxi2.StreamID[:]) &&
			(mtxi1.SegmentNumber+1) == mtxi2.SegmentNumber
	}
}

func segmentFMP4MuxParts(
	ctx context.Context,
	src readSeekerAt,
	startDTS time.Duration,
	duration time.Duration,
	tracks []*fmp4.InitTrack,
	m muxer,
) (time.Duration, error) {
	const (
		trunDataOffsetPresent  = 0x001
		trunDurationPresent    = 0x100
		trunSizePresent        = 0x200
		trunSampleFlagsPresent = 0x400
		trunPTSOffsetPresent   = 0x800

		trunRequiredFlags = trunDataOffsetPresent | trunDurationPresent | trunSizePresent
		trunOptionalFlags = trunSampleFlagsPresent | trunPTSOffsetPresent

		sampleFlagIsNonSyncSample = 1 << 16
	)

	// we are starting after ftyp and moov, which have already been read by SegmentFMP4ReadHeader

	// buffer sequential fragment metadata reads
	r := &bufferedReadSeekerAt{
		ReadSeeker: &bufferedreadseeker.ReadSeeker{R: src},
		ReaderAt:   src,
	}
	err := r.Initialize()
	if err != nil {
		return 0, err
	}

	moofPos, err := r.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, err
	}

	fileEnd, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, err
	}

	_, err = r.Seek(moofPos, io.SeekStart)
	if err != nil {
		return 0, err
	}

	var segmentDuration time.Duration
	var header [8]byte

outer:
	for {
		if errCtx := ctx.Err(); errCtx != nil {
			return 0, errCtx
		}

		// moof

		_, err = io.ReadFull(r, header[:])
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				break outer
			}

			return 0, err
		}

		if string(header[4:]) != "moof" {
			return 0, fmt.Errorf("moof box not found")
		}

		moofSize := int64(binary.BigEndian.Uint32(header[:4]))
		if moofSize < 8 {
			return 0, fmt.Errorf("invalid moof box size: %d", moofSize)
		}

		moofEnd := moofPos + moofSize

		// mdat (checked immediately to skip incomplete ones)

		_, err = r.ReadAt(header[:], moofEnd)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				break outer
			}

			return 0, err
		}

		if string(header[4:]) != "mdat" {
			return 0, fmt.Errorf("mdat box not found")
		}

		mdatSize := int64(binary.BigEndian.Uint32(header[:4]))
		if mdatSize < 8 {
			return 0, fmt.Errorf("invalid mdat box size: %d", mdatSize)
		}

		// skip incomplete mdats
		if mdatSize > fileEnd-moofEnd {
			// do a 2nd check by recomputing file end
			fileEnd, err = r.Seek(0, io.SeekEnd)
			if err != nil {
				return 0, err
			}

			if mdatSize > fileEnd-moofEnd {
				break
			}

			_, err = r.Seek(moofPos+int64(len(header)), io.SeekStart)
			if err != nil {
				return 0, err
			}
		}

		mdatEnd := moofEnd + mdatSize

		// moof -> mfhd

		var mfhd [16]byte
		_, err = io.ReadFull(r, mfhd[:])
		if err != nil {
			return 0, err
		}

		if binary.BigEndian.Uint32(mfhd[:4]) != uint32(len(mfhd)) || string(mfhd[4:8]) != "mfhd" {
			return 0, fmt.Errorf("invalid mfhd box")
		}

		endReached := false
		remaining := moofSize - 8 - int64(len(mfhd))

		for remaining != 0 {
			// moof -> traf

			_, err = io.ReadFull(r, header[:])
			if err != nil {
				return 0, err
			}

			if string(header[4:]) != "traf" {
				return 0, fmt.Errorf("traf box not found")
			}

			trafSize := int64(binary.BigEndian.Uint32(header[:4]))

			var tfhd [16]byte
			var tfdt [20]byte
			var trun [20]byte

			fixedSize := int64(len(header) + len(tfhd) + len(tfdt) + len(trun))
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

			// moof -> traf -> tfdt (version 1)

			_, err = io.ReadFull(r, tfdt[:])
			if err != nil {
				return 0, err
			}

			if binary.BigEndian.Uint32(tfdt[:4]) != uint32(len(tfdt)) || string(tfdt[4:8]) != "tfdt" ||
				binary.BigEndian.Uint32(tfdt[8:12]) != 0x01000000 {
				return 0, fmt.Errorf("invalid tfdt box")
			}

			baseTime := int64(binary.BigEndian.Uint64(tfdt[12:20]))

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
			if dataOffset < moofSize+8 || dataOffset > mdatEnd-moofPos {
				return 0, fmt.Errorf("trun data offset is outside mdat")
			}

			sampleOffset := moofPos + dataOffset

			track := findInitTrack(tracks, trackID)
			if track == nil {
				return 0, fmt.Errorf("invalid track ID: %v", trackID)
			}

			m.setTrack(trackID)

			startDTSMP4 := durationGoToMp4(startDTS, track.TimeScale)
			durationMP4 := durationGoToMp4(duration, track.TimeScale)
			dts := baseTime + startDTSMP4

			var entry [16]byte

			for range entryCount {
				_, err = io.ReadFull(r, entry[:entrySize])
				if err != nil {
					return 0, err
				}

				if dts >= durationMP4 {
					endReached = true
					continue
				}

				sampleSize := binary.BigEndian.Uint32(entry[4:8])
				if sampleSize == 0 {
					return 0, fmt.Errorf("invalid sample size")
				}

				if int64(sampleSize) > mdatEnd-sampleOffset {
					return 0, fmt.Errorf("trun samples extend past mdat")
				}

				dataStart := sampleOffset
				sampleOffset += int64(sampleSize)

				sampleDuration := binary.BigEndian.Uint32(entry[:4])
				var isNonSync bool
				var ptsOffset int32
				optional := entry[8:entrySize]

				if flags&trunSampleFlagsPresent != 0 {
					isNonSync = binary.BigEndian.Uint32(optional[:4])&sampleFlagIsNonSyncSample != 0
					optional = optional[4:]
				}

				if flags&trunPTSOffsetPresent != 0 {
					ptsOffset = int32(binary.BigEndian.Uint32(optional[:4]))
				}

				err = m.writeSample(dts, ptsOffset, isNonSync, sampleSize, func() ([]byte, error) {
					if errCtx := ctx.Err(); errCtx != nil {
						return nil, errCtx
					}

					payload := make([]byte, sampleSize)
					_, readErr := r.ReadAt(payload, dataStart)
					if readErr != nil {
						return nil, readErr
					}

					return payload, nil
				})
				if err != nil {
					return 0, err
				}

				dts += int64(sampleDuration)
			}

			m.writeFinalDTS(dts)
			segmentDuration = max(segmentDuration, durationMp4ToGo(dts-startDTSMP4, track.TimeScale))
		}

		if endReached {
			break
		}

		_, err = r.Seek(mdatEnd, io.SeekStart)
		if err != nil {
			return 0, err
		}

		moofPos = mdatEnd
	}

	return segmentDuration, nil
}
