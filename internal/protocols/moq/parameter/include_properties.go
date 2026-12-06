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
// - draft-23, section 9.19.22
type IncludeProperties struct {
	Value bool
}

func (*IncludeProperties) paramType() uint64 { return typeIncludeProperties }

func (p *IncludeProperties) unmarshal(buf []byte, versio version.Version) (int, error) {
	if versio < version.Draft20 {
		return 0, fmt.Errorf("unsupported parameter type for %s", versio)
	}

	return unmarshalBool(buf, &p.Value, "INCLUDE_PROPERTIES")
}

func (p IncludeProperties) marshalSize(_ version.Version) int { return 1 }

func (p IncludeProperties) marshalTo(buf []byte, _ version.Version) int {
	return marshalBoolTo(buf, p.Value)
}
