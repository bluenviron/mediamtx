package parameter

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeFillParameters = 0x23

// FillParameters requests a fill fetch stream, which the live server does not support.
// spec:
// - draft-20, section 10.2.15
// - draft-21, section 9.20.16
// - draft-22, section 9.20.15
type FillParameters struct {
	Value []byte
}

func (*FillParameters) isParameter() {}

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

	if uint64(len(buf[n:])) < uint64(length) {
		return 0, fmt.Errorf("invalid fill parameters length: %d", length)
	}

	p.Value = append(p.Value[:0], buf[n:n+int(length)]...)
	return n + int(length), nil
}

func (p FillParameters) marshalSize(ver version.Version) int {
	return varint.Varint(len(p.Value)).MarshalSize(ver) + len(p.Value)
}

func (p FillParameters) marshalTo(buf []byte, ver version.Version) (int, error) {
	n, err := varint.Varint(len(p.Value)).MarshalTo(buf, ver)
	if err != nil {
		return 0, err
	}
	return n + copy(buf[n:], p.Value), nil
}
