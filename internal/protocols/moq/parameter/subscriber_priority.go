package parameter

import (
	"fmt"
	"math"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeSubscriberPriority = 0x20

// SubscriberPriority is the priority of a subscription or fetch response.
// spec:
// - draft-16, section 9.2.2.3
// - draft-17, section 9.3.5
// - draft-18/19/20, section 10.2.7
// - draft-21, section 9.20.8
// - draft-22, section 9.20.7
type SubscriberPriority struct {
	Value uint8
}

func (*SubscriberPriority) paramType() uint64 { return typeSubscriberPriority }

func (p *SubscriberPriority) unmarshal(buf []byte, ver version.Version) (int, error) {
	if ver == version.Draft16 {
		var value varint.Varint
		n, err := value.Unmarshal(buf, ver)
		if err != nil {
			return 0, err
		}
		if value > math.MaxUint8 {
			return 0, fmt.Errorf("invalid subscriber priority: %d", value)
		}
		p.Value = uint8(value)
		return n, nil
	}

	if len(buf) == 0 {
		return 0, fmt.Errorf("missing subscriber priority")
	}

	p.Value = buf[0]
	return 1, nil
}

func (p SubscriberPriority) marshalSize(ver version.Version) int {
	if ver == version.Draft16 {
		return varint.Varint(p.Value).MarshalSize(ver)
	}
	return 1
}

func (p SubscriberPriority) marshalTo(buf []byte, ver version.Version) (int, error) {
	if ver == version.Draft16 {
		return varint.Varint(p.Value).MarshalTo(buf, ver)
	}
	buf[0] = p.Value
	return 1, nil
}
