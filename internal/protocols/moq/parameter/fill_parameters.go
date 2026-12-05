package parameter

import (
	"fmt"
	"math"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeFillParameters = 0x23

// Parameter types parsed inside FILL_PARAMETERS.
// spec: draft-23, section 9.19.15
const (
	fillTypeTimeout              = 0x0A
	fillTypeSubscriberPriority   = 0x20
	fillTypeGroupOrder           = 0x22
	fillTypeSubgroupFilter       = 0x25
	fillTypeObjectIDFilter       = 0x26
	fillTypePriorityFilter       = 0x27
	fillTypeObjectPropertyFilter = 0x28
)

func skipFillParameter(typ uint64, buf []byte, versio version.Version) (int, error) {
	switch typ {
	case fillTypeSubscriberPriority, fillTypeGroupOrder:
		if len(buf) == 0 {
			return 0, fmt.Errorf("missing fill parameter value")
		}
		return 1, nil
	case typeLocationFilter:
		var filter LocationFilter
		return filter.unmarshal(buf, versio)
	case fillTypeTimeout:
		var value varint.Varint
		return value.Unmarshal(buf)
	case fillTypeSubgroupFilter, fillTypeObjectIDFilter, fillTypePriorityFilter, fillTypeObjectPropertyFilter:
		var size varint.Varint
		n, err := size.Unmarshal(buf)
		if err != nil {
			return 0, err
		}
		if size > varint.Varint(len(buf)-n) {
			return 0, fmt.Errorf("invalid fill filter size: %d", size)
		}
		return n + int(size), nil
	default:
		return 0, fmt.Errorf("invalid nested fill parameter type: %d", typ)
	}
}

func skipFillParameters(buf []byte, count varint.Varint, versio version.Version) (int, error) {
	if count > varint.Varint(len(buf)/2) {
		return 0, fmt.Errorf("invalid fill parameter count: %d", count)
	}

	var typ uint64
	var pos int
	for range int(count) {
		var delta varint.Varint
		n, err := delta.Unmarshal(buf[pos:])
		if err != nil {
			return 0, err
		}
		if uint64(delta) > math.MaxUint64-typ {
			return 0, fmt.Errorf("fill parameter type overflow")
		}
		typ += uint64(delta)
		pos += n

		n, err = skipFillParameter(typ, buf[pos:], versio)
		if err != nil {
			return 0, err
		}
		pos += n
	}
	return pos, nil
}

// FillParameters requests a fill fetch stream, which the live server does not support.
// spec:
// - draft-20, section 10.2.15
// - draft-21, section 9.20.16
// - draft-22, section 9.20.15
// - draft-23, section 9.19.15
type FillParameters struct {
	Count uint64 // number of nested parameters in draft 23 and newer
	Value []byte
}

func (*FillParameters) paramType() uint64 { return typeFillParameters }

func (p *FillParameters) unmarshal(buf []byte, versio version.Version) (int, error) {
	if versio < version.Draft20 {
		return 0, fmt.Errorf("unsupported parameter type for %s", versio)
	}

	var length varint.Varint
	n, err := length.Unmarshal(buf)
	if err != nil {
		return 0, err
	}

	if versio >= version.Draft23 {
		consumed, skipErr := skipFillParameters(buf[n:], length, versio)
		if skipErr != nil {
			return 0, skipErr
		}
		p.Count = uint64(length)
		length = varint.Varint(consumed)
	} else if length > varint.Varint(len(buf)-n) {
		return 0, fmt.Errorf("invalid fill parameters length: %d", length)
	}

	p.Value = append(p.Value[:0], buf[n:n+int(length)]...)
	return n + int(length), nil
}

func (p FillParameters) sizeOrCount(versio version.Version) varint.Varint {
	if versio >= version.Draft23 {
		return varint.Varint(p.Count)
	}
	return varint.Varint(len(p.Value))
}

func (p FillParameters) marshalSize(versio version.Version) int {
	return p.sizeOrCount(versio).MarshalSize() + len(p.Value)
}

func (p FillParameters) marshalTo(buf []byte, versio version.Version) int {
	n := p.sizeOrCount(versio).MarshalTo(buf)
	return n + copy(buf[n:], p.Value)
}
