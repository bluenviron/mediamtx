package parameter

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeIncludeProperties = 0x35

// IncludeProperties controls whether Track Properties appear in the response.
// spec:
// - draft-20, section 10.2.21
// - draft-21, section 9.20.22
// - draft-22, section 9.20.21
type IncludeProperties struct {
	Value bool
}

func (*IncludeProperties) isParameter() {}

func (*IncludeProperties) paramType() uint64 { return typeIncludeProperties }

func (p *IncludeProperties) unmarshal(buf []byte, ver version.Version) (int, error) {
	if ver < version.Draft20 {
		return 0, fmt.Errorf("unsupported parameter type for %s", ver)
	}

	if len(buf) == 0 || buf[0] > 1 {
		return 0, fmt.Errorf("invalid INCLUDE_PROPERTIES value")
	}

	p.Value = buf[0] == 1
	return 1, nil
}

func (p IncludeProperties) marshalSize(_ version.Version) int { return 1 }

func (p IncludeProperties) marshalTo(buf []byte, _ version.Version) (int, error) {
	if p.Value {
		buf[0] = 1
	} else {
		buf[0] = 0
	}
	return 1, nil
}
