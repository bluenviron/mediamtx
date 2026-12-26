package parameter

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/moqerrors"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typePaused = 0x11

// Paused specifies whether a subscription is paused.
// spec: draft-23, section 9.19.18
type Paused struct {
	Value bool
}

func (*Paused) paramType() uint64 { return typePaused }

func (p *Paused) unmarshal(buf []byte, ver version.Version) (int, error) {
	if ver < version.Draft23 {
		return 0, fmt.Errorf("unsupported parameter type for %s", ver)
	}

	if len(buf) == 0 || buf[0] > 1 {
		return 0, &moqerrors.CodedError{
			Code: moqerrors.CodeInvalidParameter,
			Err:  fmt.Errorf("invalid PAUSED value"),
		}
	}

	p.Value = buf[0] == 1
	return 1, nil
}

func (p Paused) marshalSize(_ version.Version) int { return 1 }

func (p Paused) marshalTo(buf []byte, _ version.Version) (int, error) {
	if p.Value {
		buf[0] = 1
	} else {
		buf[0] = 0
	}
	return 1, nil
}
