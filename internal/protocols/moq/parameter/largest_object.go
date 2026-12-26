package parameter

import (
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeLargestObject = 0x09

// LargestObject is the largest location in a track.
// spec:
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

func (p *LargestObject) unmarshal(buf []byte, ver version.Version) (int, error) {
	var group varint.Varint
	n, err := group.Unmarshal(buf, ver)
	if err != nil {
		return 0, err
	}

	var object varint.Varint
	used, err := object.Unmarshal(buf[n:], ver)
	if err != nil {
		return 0, err
	}

	p.Group = uint64(group)
	p.Object = uint64(object)
	return n + used, nil
}

func (p LargestObject) marshalSize(ver version.Version) int {
	return varint.Varint(p.Group).MarshalSize(ver) + varint.Varint(p.Object).MarshalSize(ver)
}

func (p LargestObject) marshalTo(buf []byte, ver version.Version) (int, error) {
	n, err := varint.Varint(p.Group).MarshalTo(buf, ver)
	if err != nil {
		return 0, err
	}

	k, err := varint.Varint(p.Object).MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}
	return n + k, nil
}
