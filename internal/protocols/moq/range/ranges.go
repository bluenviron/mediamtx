package moqrange

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

// Ranges is a sequence of ranges that is delta-encoded on the wire.
// spec:
// - draft-19, section 5.1.3
// - draft-20, section 5.1.4
// - draft-21/22, section 8.6
type Ranges []Range

// Unmarshal decodes ranges from the entire buffer, rejecting endpoints above maxValue.
func (rs *Ranges) Unmarshal(buf []byte, ver version.Version, maxValue uint64) error {
	ranges := make(Ranges, 0)
	var previousEnd uint64
	for len(buf) != 0 {
		var delta varint.Varint
		n, err := delta.Unmarshal(buf, ver)
		if err != nil {
			return fmt.Errorf("invalid range filter: range start: %w", err)
		}
		if uint64(delta) > maxValue-previousEnd {
			return fmt.Errorf("invalid range filter: range start exceeds %d", maxValue)
		}
		buf = buf[n:]
		r := Range{Start: previousEnd + uint64(delta)}

		if len(buf) != 0 {
			n, err = delta.Unmarshal(buf, ver)
			if err != nil {
				return fmt.Errorf("invalid range filter: range end: %w", err)
			}
			if uint64(delta) > maxValue-r.Start {
				return fmt.Errorf("invalid range filter: range end exceeds %d", maxValue)
			}
			buf = buf[n:]
			end := r.Start + uint64(delta)
			r.End = &end
			previousEnd = end
		}

		ranges = append(ranges, r)
	}
	*rs = ranges
	return nil
}

// MarshalSize returns the size of marshaled ranges.
func (rs Ranges) MarshalSize(ver version.Version) int {
	size := 0
	var previousEnd uint64
	for _, r := range rs {
		size += varint.Varint(r.Start - previousEnd).MarshalSize(ver)
		if r.End != nil {
			size += varint.Varint(*r.End - r.Start).MarshalSize(ver)
			previousEnd = *r.End
		}
	}
	return size
}

// MarshalTo encodes the ranges.
func (rs Ranges) MarshalTo(buf []byte, ver version.Version) (int, error) {
	n := 0
	var previousEnd uint64
	for _, r := range rs {
		k, err := varint.Varint(r.Start-previousEnd).MarshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		n += k
		if r.End != nil {
			k, err = varint.Varint(*r.End-r.Start).MarshalTo(buf[n:], ver)
			if err != nil {
				return 0, err
			}
			n += k
			previousEnd = *r.End
		}
	}
	return n, nil
}
