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

	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
)

// The end of the file is read backwards in chunks while looking for the last moof box.
// A segment that was not closed (the one being recorded, or one cut by a crash)
// has no duration in mvhd, and walking every part from the start costs one
// random read per part, which is slow on a cold cache and on HDDs.
var (
	segmentFMP4TailChunk int64 = 1 << 20
	segmentFMP4TailMax   int64 = 64 << 20
)

// segmentFMP4Tail holds the size of a file that may still be growing.
type segmentFMP4Tail struct {
	f       *os.File
	fileEnd int64
}

// fits reports whether a box that ends at end is complete. Like the walk,
// it reads the file size again before giving up, since the file may be growing.
func (t *segmentFMP4Tail) fits(end int64) bool {
	if end <= t.fileEnd {
		return true
	}

	fi, err := t.f.Stat()
	if err != nil {
		return false
	}
	t.fileEnd = fi.Size()

	return end <= t.fileEnd
}

// part reports whether a complete part (a moof box followed by a complete mdat box)
// starts at pos, with the same checks as segmentFMP4ReadDurationFromParts.
func (t *segmentFMP4Tail) part(pos int64) (moofSize int64, mdatSize int64, ok bool) {
	var hdr [32]byte
	_, err := t.f.ReadAt(hdr[:], pos)
	if err != nil {
		return 0, 0, false
	}

	moofSize = int64(binary.BigEndian.Uint32(hdr[:4]))

	if !bytes.Equal(hdr[4:8], []byte("moof")) ||
		binary.BigEndian.Uint32(hdr[8:12]) != 16 ||
		!bytes.Equal(hdr[12:16], []byte("mfhd")) ||
		!bytes.Equal(hdr[28:32], []byte("traf")) ||
		moofSize < int64(len(hdr)) {
		return 0, 0, false
	}

	var mdat [8]byte
	_, err = t.f.ReadAt(mdat[:], pos+moofSize)
	if err != nil || !bytes.Equal(mdat[4:], []byte("mdat")) {
		return 0, 0, false
	}

	mdatSize = int64(binary.BigEndian.Uint32(mdat[:4]))
	if mdatSize < 8 || !t.fits(pos+moofSize+mdatSize) {
		return 0, 0, false
	}

	return moofSize, mdatSize, true
}

// segmentFMP4ReadDurationFromTail finds the last complete part by reading the end of
// the file backwards, then follows the moof/mdat chain from there with the same
// rules as segmentFMP4ReadDurationFromParts.
func segmentFMP4ReadDurationFromTail(
	ctx context.Context,
	f *os.File,
	init *fmp4.Init,
) (time.Duration, error) {
	fi, err := f.Stat()
	if err != nil {
		return 0, err
	}

	t := &segmentFMP4Tail{f: f, fileEnd: fi.Size()}
	size := t.fileEnd

	dataStart, err := segmentFMP4DataStart(f)
	if err != nil {
		return 0, err
	}

	// a box header that starts in a chunk can end in the next one
	const overlap = 7
	buf := make([]byte, segmentFMP4TailChunk+overlap)
	lowest := max(size-segmentFMP4TailMax, dataStart)

	for end := size; end > lowest; {
		if err = ctx.Err(); err != nil {
			return 0, err
		}

		from := max(end-segmentFMP4TailChunk, lowest)
		n := end - from + min(overlap, size-end)

		_, err = f.ReadAt(buf[:n], from)
		if err != nil && !errors.Is(err, io.EOF) {
			return 0, err
		}

		// look for the last complete part that starts in this chunk
		for i := n - 8; i >= 0; i-- {
			if buf[i+4] != 'm' || !bytes.Equal(buf[i+4:i+8], []byte("moof")) {
				continue
			}

			pos := from + i
			moofSize, mdatSize, ok := t.part(pos)
			if !ok {
				continue
			}

			// follow the chain, in case parts were written after the read
			for {
				next := pos + moofSize + mdatSize
				nextMoof, nextMdat, ok2 := t.part(next)
				if !ok2 {
					break
				}
				pos, moofSize, mdatSize = next, nextMoof, nextMdat
			}

			return segmentFMP4ReadMoofDuration(f, init, pos, moofSize, mdatSize)
		}

		end = from
	}

	return 0, fmt.Errorf("no complete moof boxes found in the last %d bytes", segmentFMP4TailMax)
}

// segmentFMP4DataStart returns the position after ftyp and moov.
func segmentFMP4DataStart(r io.ReaderAt) (int64, error) {
	var hdr [8]byte
	pos := int64(0)

	for _, typ := range []string{"ftyp", "moov"} {
		_, err := r.ReadAt(hdr[:], pos)
		if err != nil {
			return 0, err
		}
		if string(hdr[4:]) != typ {
			return 0, fmt.Errorf("%s box not found", typ)
		}
		pos += int64(binary.BigEndian.Uint32(hdr[:4]))
	}

	return pos, nil
}
