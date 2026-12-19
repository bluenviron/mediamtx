//nolint:dupl // Priority and subgroup filters share a wire layout but have independent codecs.
package parameter

import (
	"fmt"
	"math"

	moqrange "github.com/bluenviron/mediamtx/internal/protocols/moq/range"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typePriorityFilter = 0x27

// PriorityFilter selects objects by publisher priority.
// spec:
// - draft-19/20, section 10.2.12
// - draft-21, section 9.20.13
// - draft-22, section 9.20.12
// - draft-23, section 9.19.12
type PriorityFilter struct {
	SetID  uint8
	Ranges moqrange.Ranges
}

func (*PriorityFilter) paramType() uint64 { return typePriorityFilter }

func (p *PriorityFilter) unmarshal(buf []byte, ver version.Version) (int, error) {
	if ver < version.Draft19 {
		return 0, fmt.Errorf("unsupported parameter type for %s", ver)
	}

	var length varint.Varint
	n, err := length.Unmarshal(buf, ver)
	if err != nil {
		return 0, err
	}
	if length > varint.Varint(len(buf)-n) {
		return 0, fmt.Errorf("invalid range filter length: %d", length)
	}
	if length == 0 {
		return n, nil
	}

	end := n + int(length)
	p.SetID = buf[n]

	err = p.Ranges.Unmarshal(buf[n+1:end], ver, math.MaxUint8)
	if err != nil {
		return 0, err
	}
	return end, nil
}

func (p PriorityFilter) payloadSize(ver version.Version) int {
	if p.Ranges == nil {
		return 0
	}
	return 1 + p.Ranges.MarshalSize(ver)
}

func (p PriorityFilter) marshalSize(ver version.Version) int {
	size := p.payloadSize(ver)
	return varint.Varint(size).MarshalSize(ver) + size
}

func (p PriorityFilter) marshalTo(buf []byte, ver version.Version) (int, error) {
	length := varint.Varint(p.payloadSize(ver))

	n, err := length.MarshalTo(buf, ver)
	if err != nil || length == 0 {
		return n, err
	}

	buf[n] = p.SetID
	n++

	k, err := p.Ranges.MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}

	return n + k, nil
}
