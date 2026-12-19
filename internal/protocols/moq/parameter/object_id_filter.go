//nolint:dupl // This parameter has its own codec despite sharing a wire layout with other range filters.
package parameter

import (
	"fmt"
	"math"

	moqrange "github.com/bluenviron/mediamtx/internal/protocols/moq/range"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeObjectIDFilter = 0x26

// ObjectIDFilter selects objects by object ID.
// spec:
// - draft-19/20, section 10.2.11
// - draft-21, section 9.20.12
// - draft-22, section 9.20.11
// - draft-23, section 9.19.11
type ObjectIDFilter struct {
	SetID  uint8
	Ranges moqrange.Ranges
}

func (*ObjectIDFilter) paramType() uint64 { return typeObjectIDFilter }

func (p *ObjectIDFilter) unmarshal(buf []byte, ver version.Version) (int, error) {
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
	err = p.Ranges.Unmarshal(buf[n+1:end], ver, math.MaxUint64)
	if err != nil {
		return 0, err
	}
	return end, nil
}

func (p ObjectIDFilter) payloadSize(ver version.Version) int {
	if p.Ranges == nil {
		return 0
	}
	return 1 + p.Ranges.MarshalSize(ver)
}

func (p ObjectIDFilter) marshalSize(ver version.Version) int {
	size := p.payloadSize(ver)
	return varint.Varint(size).MarshalSize(ver) + size
}

func (p ObjectIDFilter) marshalTo(buf []byte, ver version.Version) (int, error) {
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
