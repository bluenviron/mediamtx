package parameter

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeGroupOrder = 0x22

// GroupOrder selects ascending (1) or descending (2) group order.
// spec:
// - draft-17, section 9.3.6
// - draft-18/19/20, section 10.2.8
// - draft-21, section 9.20.9
// - draft-22, section 9.20.8
// - draft-23, section 9.19.8
type GroupOrder struct {
	Value uint8
}

func (*GroupOrder) paramType() uint64 { return typeGroupOrder }

func (p *GroupOrder) unmarshal(buf []byte, _ version.Version) (int, error) {
	if len(buf) == 0 {
		return 0, fmt.Errorf("missing group order")
	}

	value := buf[0]
	if value != 1 && value != 2 {
		return 0, fmt.Errorf("invalid group order")
	}

	p.Value = value
	return 1, nil
}

func (p GroupOrder) marshalSize(_ version.Version) int { return 1 }

func (p GroupOrder) marshalTo(buf []byte, _ version.Version) (int, error) {
	buf[0] = p.Value
	return 1, nil
}
