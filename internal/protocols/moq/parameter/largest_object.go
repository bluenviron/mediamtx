package parameter

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeLargestObject = 0x09

// LargestObject is the position of the largest object known to the sender. MediaMTX decodes it starting with draft-23.
// spec:
// - draft-16, section 9.2.2.7
// - draft-17, section 9.3.9
// - draft-18, section 10.2.11
// - draft-19, section 10.2.16
// - draft-20, section 10.2.17
// - draft-21, section 9.20.18
// - draft-22, section 9.20.17
// - draft-23, section 9.19.17
type LargestObject struct {
	Group  uint64
	Object uint64
}

func (*LargestObject) paramType() uint64 { return typeLargestObject }

func (p *LargestObject) unmarshal(buf []byte, versio version.Version) (int, error) {
	if versio < version.Draft23 {
		return 0, fmt.Errorf("unsupported parameter type for %s", versio)
	}

	var group, object varint.Varint
	n, err := group.Unmarshal(buf)
	if err != nil {
		return 0, err
	}
	size, err := object.Unmarshal(buf[n:])
	if err != nil {
		return 0, err
	}
	p.Group, p.Object = uint64(group), uint64(object)
	return n + size, nil
}

func (p LargestObject) marshalSize(_ version.Version) int {
	return varint.Varint(p.Group).MarshalSize() + varint.Varint(p.Object).MarshalSize()
}

func (p LargestObject) marshalTo(buf []byte, _ version.Version) int {
	n := varint.Varint(p.Group).MarshalTo(buf)
	return n + varint.Varint(p.Object).MarshalTo(buf[n:])
}
