package parameter

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeLargestObject = 0x09

// LargestObject is the largest location in a track.
// spec:
// * draft-16, section 9.2.2.7
// * draft-22, section 9.20.17
type LargestObject struct {
	Group  uint64
	Object uint64
}

func (*LargestObject) isParameter() {}

func (*LargestObject) paramType() uint64 { return typeLargestObject }

func (p *LargestObject) unmarshal(buf []byte, versio version.Version) (int, error) {
	n := 0
	end := len(buf)

	// draft-16 prefixes the location with its length.
	if versio == version.Draft16 {
		var length varint.Varint
		used, err := length.Unmarshal(buf)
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
	used, err := group.Unmarshal(buf[n:end])
	if err != nil {
		return 0, err
	}
	n += used

	var object varint.Varint
	used, err = object.Unmarshal(buf[n:end])
	if err != nil {
		return 0, err
	}
	n += used

	if versio == version.Draft16 && n != end {
		return 0, fmt.Errorf("invalid largest object length")
	}

	p.Group = uint64(group)
	p.Object = uint64(object)
	return n, nil
}

func (p LargestObject) marshalSize(versio version.Version) int {
	n := varint.Varint(p.Group).MarshalSize() + varint.Varint(p.Object).MarshalSize()
	if versio == version.Draft16 {
		n += varint.Varint(n).MarshalSize()
	}
	return n
}

func (p LargestObject) marshalTo(buf []byte, versio version.Version) int {
	n := 0
	if versio == version.Draft16 {
		size := varint.Varint(p.Group).MarshalSize() + varint.Varint(p.Object).MarshalSize()
		n += varint.Varint(size).MarshalTo(buf)
	}
	n += varint.Varint(p.Group).MarshalTo(buf[n:])
	n += varint.Varint(p.Object).MarshalTo(buf[n:])
	return n
}
