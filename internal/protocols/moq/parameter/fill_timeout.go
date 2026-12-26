package parameter

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeFillTimeout = 0x0A

// FillTimeout is the maximum wait for objects not immediately available, in milliseconds.
// spec:
// - draft-18/19/20, section 10.2.5
// - draft-21, section 9.20.6
// - draft-22, section 9.20.5
// - draft-23, section 9.19.5
type FillTimeout struct {
	Value uint64
}

func (*FillTimeout) paramType() uint64 { return typeFillTimeout }

func (p *FillTimeout) unmarshal(buf []byte, ver version.Version) (int, error) {
	if ver < version.Draft18 {
		return 0, fmt.Errorf("unsupported parameter type for %s", ver)
	}

	var value varint.Varint
	n, err := value.Unmarshal(buf, ver)
	if err != nil {
		return 0, err
	}
	p.Value = uint64(value)
	return n, nil
}

func (p FillTimeout) marshalSize(ver version.Version) int {
	return varint.Varint(p.Value).MarshalSize(ver)
}

func (p FillTimeout) marshalTo(buf []byte, ver version.Version) (int, error) {
	return varint.Varint(p.Value).MarshalTo(buf, ver)
}
