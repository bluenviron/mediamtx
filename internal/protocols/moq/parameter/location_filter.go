package parameter

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeLocationFilter = 0x21

// LocationFilter selects objects by location.
// spec:
// - draft-19/20, section 10.2.9
// - draft-21, section 9.20.10
// - draft-22, section 9.20.9
type LocationFilter struct {
	Type   uint64
	Fields []uint64
}

func (*LocationFilter) isParameter() {}

func (*LocationFilter) paramType() uint64 { return typeLocationFilter }

func (p *LocationFilter) unmarshal(buf []byte, ver version.Version) (int, error) {
	if ver < version.Draft19 {
		return 0, fmt.Errorf("unsupported parameter type for %s", ver)
	}

	var first varint.Varint
	n, err := first.Unmarshal(buf, ver)
	if err != nil {
		return 0, err
	}

	if ver >= version.Draft22 {
		counts := []int{0, 1, 2, 3, 4, 0}
		if first >= varint.Varint(len(counts)) {
			return 0, fmt.Errorf("invalid location filter type: %d", first)
		}
		p.Type = uint64(first)
		for range counts[first] {
			var field varint.Varint
			used, readErr := field.Unmarshal(buf[n:], ver)
			if readErr != nil {
				return 0, readErr
			}
			p.Fields = append(p.Fields, uint64(field))
			n += used
		}
		return n, nil
	}

	if uint64(len(buf[n:])) < uint64(first) {
		return 0, fmt.Errorf("invalid location filter length: %d", first)
	}
	end := n + int(first)
	for n < end {
		if len(p.Fields) == 4 {
			return 0, fmt.Errorf("too many location filter fields")
		}
		var field varint.Varint
		used, readErr := field.Unmarshal(buf[n:end], ver)
		if readErr != nil {
			return 0, readErr
		}
		p.Fields = append(p.Fields, uint64(field))
		n += used
	}
	return n, nil
}

func (p LocationFilter) marshalSize(ver version.Version) int {
	n := 0
	for _, field := range p.Fields {
		n += varint.Varint(field).MarshalSize(ver)
	}
	if ver >= version.Draft22 {
		return varint.Varint(p.Type).MarshalSize(ver) + n
	}
	return varint.Varint(n).MarshalSize(ver) + n
}

func (p LocationFilter) marshalTo(buf []byte, ver version.Version) (int, error) {
	var k int
	var err error
	var n int
	if ver >= version.Draft22 {
		n, err = varint.Varint(p.Type).MarshalTo(buf, ver)
		if err != nil {
			return 0, err
		}
	} else {
		length := 0
		for _, field := range p.Fields {
			length += varint.Varint(field).MarshalSize(ver)
		}
		n, err = varint.Varint(length).MarshalTo(buf, ver)
		if err != nil {
			return 0, err
		}
	}

	for _, field := range p.Fields {
		k, err = varint.Varint(field).MarshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		n += k
	}

	return n, nil
}
