package parameter

import (
	"fmt"

	moqerrors "github.com/bluenviron/mediamtx/internal/protocols/moq/errors"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeFillParameters = 0x23

// FillParameters carries parameters for a fill fetch stream (since draft-20).
// spec:
// - draft-20, section 10.2.15
// - draft-21, section 9.20.16
// - draft-22, section 9.20.15
type FillParameters struct {
	// Supported parameters:
	//   - FillTimeout
	//   - SubscriberPriority
	//   - LocationFilter
	//   - GroupOrder
	//   - SubgroupFilter
	//   - ObjectIDFilter
	//   - PriorityFilter
	//   - ObjectPropertyFilter
	Parameters Parameters
}

func (*FillParameters) paramType() uint64 { return typeFillParameters }

func (p *FillParameters) unmarshal(buf []byte, ver version.Version) (int, error) {
	if ver < version.Draft20 {
		return 0, fmt.Errorf("unsupported parameter type for %s", ver)
	}

	var length varint.Varint
	n, err := length.Unmarshal(buf, ver)
	if err != nil {
		return 0, err
	}
	if length > varint.Varint(len(buf)-n) {
		return 0, fmt.Errorf("invalid fill parameters length: %d", length)
	}

	var params Parameters
	used, err := params.unmarshal(parametersUntilEnd, buf[n:n+int(length)], ver, true)
	if err != nil {
		return 0, err
	}

	for _, param := range params {
		switch param.(type) {
		case *FillTimeout, *SubscriberPriority, *LocationFilter, *GroupOrder,
			*SubgroupFilter, *ObjectIDFilter, *PriorityFilter, *ObjectPropertyFilter:
		default:
			return 0, &moqerrors.ProtocolViolationError{Err: fmt.Errorf("parameter %T is not allowed", param)}
		}
	}

	p.Parameters = params
	return n + used, nil
}

func (p FillParameters) marshalSize(ver version.Version) int {
	size := p.Parameters.MarshalSize(ver)
	return varint.Varint(size).MarshalSize(ver) + size
}

func (p FillParameters) marshalTo(buf []byte, ver version.Version) (int, error) {
	length := varint.Varint(p.Parameters.MarshalSize(ver))

	n, err := length.MarshalTo(buf, ver)
	if err != nil {
		return 0, err
	}

	used, err := p.Parameters.MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}

	return n + used, nil
}
