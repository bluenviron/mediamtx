package parameter

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeSubscriberPriority = 0x20

// SubscriberPriority is the priority of a subscription or fetch response.
// spec:
// - draft-17, section 9.3.5
// - draft-18/19/20, section 10.2.7
// - draft-21, section 9.20.8
// - draft-22, section 9.20.7
// - draft-23, section 9.19.7
type SubscriberPriority struct {
	Value uint8
}

func (*SubscriberPriority) paramType() uint64 { return typeSubscriberPriority }

func (p *SubscriberPriority) unmarshal(buf []byte, _ version.Version) (int, error) {
	if len(buf) == 0 {
		return 0, fmt.Errorf("missing subscriber priority")
	}

	p.Value = buf[0]
	return 1, nil
}

func (p SubscriberPriority) marshalSize(_ version.Version) int {
	return 1
}

func (p SubscriberPriority) marshalTo(buf []byte, _ version.Version) (int, error) {
	buf[0] = p.Value
	return 1, nil
}
