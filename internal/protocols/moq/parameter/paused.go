package parameter

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typePaused = 0x11

// Paused specifies whether a subscription is paused.
// spec: draft-23, section 9.19.18
type Paused struct {
	Value bool
}

func (*Paused) paramType() uint64 { return typePaused }

func (p *Paused) unmarshal(buf []byte, versio version.Version) (int, error) {
	if versio < version.Draft23 {
		return 0, fmt.Errorf("unsupported parameter type for %s", versio)
	}

	return unmarshalBool(buf, &p.Value, "PAUSED")
}

func (p Paused) marshalSize(_ version.Version) int { return 1 }

func (p Paused) marshalTo(buf []byte, _ version.Version) int {
	return marshalBoolTo(buf, p.Value)
}
