package parameter

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeLargestObject = 0x09

// LargestObject is the largest location in a track.
// spec:
// - draft-16, section 9.2.2.7
// - draft-17, section 9.3.9
// - draft-18, section 10.2.11
// - draft-19, section 10.2.16
// - draft-20, section 10.2.17
// - draft-21, section 9.20.18
// - draft-22, section 9.20.17
type LargestObject struct {
	Group  uint64
	Object uint64
}

func (*LargestObject) isParameter() {}

func (*LargestObject) paramType() uint64 { return typeLargestObject }

func (p *LargestObject) unmarshal(buf []byte, ver version.Version) (int, error) {
	n := 0
	end := len(buf)

	if ver == version.Draft16 {
		var length varint.Varint
		used, err := length.Unmarshal(buf, ver)
		if err != nil {
			return 0, err
		}
		n = used
		if uint64(len(buf[n:])) < uint64(length) {
			return 0, fmt.Errorf("invalid largest object length: %d", length)
		}
		end = n + int(length)
	}

	var group varint.Varint
	used, err := group.Unmarshal(buf[n:end], ver)
	if err != nil {
		return 0, err
	}
	n += used

	var object varint.Varint
	used, err = object.Unmarshal(buf[n:end], ver)
	if err != nil {
		return 0, err
	}
	n += used

	if ver == version.Draft16 && n != end {
		return 0, fmt.Errorf("largest object length does not match its content")
	}

	p.Group = uint64(group)
	p.Object = uint64(object)
	return n, nil
}

func (p LargestObject) locationSize(ver version.Version) int {
	return varint.Varint(p.Group).MarshalSize(ver) + varint.Varint(p.Object).MarshalSize(ver)
}

func (p LargestObject) marshalSize(ver version.Version) int {
	n := p.locationSize(ver)
	if ver == version.Draft16 {
		n += varint.Varint(n).MarshalSize(ver)
	}
	return n
}

func (p LargestObject) marshalTo(buf []byte, ver version.Version) (int, error) {
	n := 0
	if ver == version.Draft16 {
		var err error
		n, err = varint.Varint(p.locationSize(ver)).MarshalTo(buf, ver)
		if err != nil {
			return 0, err
		}
	}

	k, err := varint.Varint(p.Group).MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}
	n += k

	k, err = varint.Varint(p.Object).MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}
	return n + k, nil
}
