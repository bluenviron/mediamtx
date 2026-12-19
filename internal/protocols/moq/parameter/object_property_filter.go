//nolint:dupl // Object and track property filters share a wire layout but have independent codecs.
package parameter

import (
	"fmt"
	"math"

	moqrange "github.com/bluenviron/mediamtx/internal/protocols/moq/range"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeObjectPropertyFilter = 0x28

// ObjectPropertyFilter selects objects by an integer-valued object property.
// spec:
// - draft-19/20, section 10.2.13
// - draft-21, section 9.20.14
// - draft-22, section 9.20.13
// - draft-23, section 9.19.13
type ObjectPropertyFilter struct {
	SetID        uint8
	PropertyType uint64
	Ranges       moqrange.Ranges
}

func (*ObjectPropertyFilter) paramType() uint64 { return typeObjectPropertyFilter }

func (p *ObjectPropertyFilter) unmarshal(buf []byte, ver version.Version) (int, error) {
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
	n++

	var typ varint.Varint
	k, err := typ.Unmarshal(buf[n:end], ver)
	if err != nil {
		return 0, fmt.Errorf("invalid range filter: property type: %w", err)
	}
	if typ%2 != 0 {
		return 0, fmt.Errorf("invalid range filter: property type %d is not even", typ)
	}
	p.PropertyType = uint64(typ)

	err = p.Ranges.Unmarshal(buf[n+k:end], ver, math.MaxUint64)
	if err != nil {
		return 0, err
	}
	return end, nil
}

func (p ObjectPropertyFilter) payloadSize(ver version.Version) int {
	if p.Ranges == nil {
		return 0
	}
	return 1 + varint.Varint(p.PropertyType).MarshalSize(ver) + p.Ranges.MarshalSize(ver)
}

func (p ObjectPropertyFilter) marshalSize(ver version.Version) int {
	size := p.payloadSize(ver)
	return varint.Varint(size).MarshalSize(ver) + size
}

func (p ObjectPropertyFilter) marshalTo(buf []byte, ver version.Version) (int, error) {
	length := varint.Varint(p.payloadSize(ver))

	n, err := length.MarshalTo(buf, ver)
	if err != nil || length == 0 {
		return n, err
	}

	buf[n] = p.SetID
	n++

	k, err := varint.Varint(p.PropertyType).MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}
	n += k

	k, err = p.Ranges.MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}

	return n + k, nil
}
