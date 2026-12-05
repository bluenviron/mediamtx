package parameter

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeLargestObject = 0x09

// LargestObject is the LARGEST_OBJECT parameter.
// It contains the largest Location in the track.
// spec:
// * draft-16, section 9.2.2.7: length-prefixed Location, RFC 9000 varints
// * draft-17, section 9.3.9: Location, varints without the 7-byte form
// * draft-18, section 10.2.11: Location
// * draft-19, section 10.2.16: Location
// * draft-20, section 10.2.17: Location
// * draft-21, section 9.20.18: Location
// * draft-22, section 9.20.17: Location
type LargestObject struct {
	Group  uint64
	Object uint64
}

func (*LargestObject) isParameter() {}

func (*LargestObject) paramType() uint64 { return typeLargestObject }

func (p *LargestObject) unmarshal(buf []byte, versio version.Version) (int, error) {
	n := 0

	// in draft-16, parameters with an odd type are prefixed by their length.
	if versio == version.Draft16 {
		var length varint.Varint
		var err error
		n, err = length.UnmarshalVersion(buf, versio)
		if err != nil {
			return 0, err
		}
		if uint64(len(buf[n:])) < uint64(length) {
			return 0, fmt.Errorf("invalid largest object length: %d", length)
		}
		buf = buf[:n+int(length)]
	}

	var group varint.Varint
	used, err := group.UnmarshalVersion(buf[n:], versio)
	if err != nil {
		return 0, err
	}
	n += used

	var object varint.Varint
	used, err = object.UnmarshalVersion(buf[n:], versio)
	if err != nil {
		return 0, err
	}
	n += used

	if versio == version.Draft16 && n != len(buf) {
		return 0, fmt.Errorf("largest object length does not match its content")
	}

	p.Group = uint64(group)
	p.Object = uint64(object)
	return n, nil
}

func (p LargestObject) locationSize(versio version.Version) int {
	return varint.Varint(p.Group).MarshalSizeVersion(versio) +
		varint.Varint(p.Object).MarshalSizeVersion(versio)
}

func (p LargestObject) marshalSize(versio version.Version) int {
	n := p.locationSize(versio)
	if versio == version.Draft16 {
		n += varint.Varint(n).MarshalSizeVersion(versio)
	}
	return n
}

func (p LargestObject) marshalTo(buf []byte, versio version.Version) int {
	n := 0
	if versio == version.Draft16 {
		n = varint.Varint(p.locationSize(versio)).MarshalToVersion(buf, versio)
	}
	n += varint.Varint(p.Group).MarshalToVersion(buf[n:], versio)
	n += varint.Varint(p.Object).MarshalToVersion(buf[n:], versio)
	return n
}
