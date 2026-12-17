package parameter

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeGroupOrder = 0x22

// GroupOrder selects ascending (1) or descending (2) group order.
// spec:
// - draft-16, section 9.2.2.4
// - draft-17, section 9.3.6
// - draft-18/19/20, section 10.2.8
// - draft-21, section 9.20.9
// - draft-22, section 9.20.8
type GroupOrder struct {
	Value uint8
}

func (*GroupOrder) paramType() uint64 { return typeGroupOrder }

func (p *GroupOrder) unmarshal(buf []byte, ver version.Version) (int, error) {
	var value varint.Varint
	n := 1
	if ver == version.Draft16 {
		var err error
		n, err = value.Unmarshal(buf, ver)
		if err != nil {
			return 0, err
		}
	} else {
		if len(buf) == 0 {
			return 0, fmt.Errorf("missing group order")
		}
		value = varint.Varint(buf[0])
	}

	if value != 1 && value != 2 {
		return 0, fmt.Errorf("invalid group order")
	}

	p.Value = uint8(value)
	return n, nil
}

func (p GroupOrder) marshalSize(_ version.Version) int { return 1 }

func (p GroupOrder) marshalTo(buf []byte, ver version.Version) (int, error) {
	if p.Value != 1 && p.Value != 2 {
		return 0, fmt.Errorf("invalid group order")
	}

	if ver == version.Draft16 {
		return varint.Varint(p.Value).MarshalTo(buf, ver)
	}

	buf[0] = p.Value
	return 1, nil
}
