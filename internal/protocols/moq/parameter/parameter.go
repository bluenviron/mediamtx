// Package parameter contains MoQ parameters.
package parameter

import (
	"fmt"
	"math"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

// Parameter is a parameter of a control message.
// spec:
// - draft-16, section 9.2
// - draft-17, section 9.3
// - draft-18/19/20, section 10.2
// - draft-21/22, section 9.20
type Parameter interface {
	isParameter()
	paramType() uint64
	unmarshal(data []byte, ver version.Version) (int, error)
	marshalSize(ver version.Version) int
	marshalTo(buf []byte, ver version.Version) (int, error)
}

// Parameters is a list of parameters.
// spec:
// - draft-16, section 9.2
// - draft-17, section 9.3
// - draft-18/19/20, section 10.2
// - draft-21/22, section 9.20
type Parameters []Parameter

// Unmarshal decodes parameters. Returns the number of bytes consumed.
func (p *Parameters) Unmarshal(count int, buf []byte, ver version.Version) (int, error) {
	if count < 0 || count > len(buf)/2 {
		return 0, fmt.Errorf("invalid parameter count: %d", count)
	}

	var currentType uint64
	total := 0

	for range count {
		var typeDelta varint.Varint
		n, err := typeDelta.Unmarshal(buf, ver)
		if err != nil {
			return 0, err
		}
		buf = buf[n:]

		if uint64(typeDelta) > math.MaxUint64-currentType {
			return 0, fmt.Errorf("parameter type overflow")
		}

		total += n
		currentType += uint64(typeDelta)

		var param Parameter

		switch currentType {
		case typeAuthorizationToken:
			param = &AuthorizationToken{}

		case typeLocationFilter:
			param = &LocationFilter{}

		case typeFillParameters:
			param = &FillParameters{}

		case typeIncludeProperties:
			param = &IncludeProperties{}

		case typeExpires:
			param = &Expires{}

		case typeLargestObject:
			param = &LargestObject{}

		default:
			return 0, fmt.Errorf("unsupported parameter type: %d", currentType)
		}

		n, err = param.unmarshal(buf, ver)
		if err != nil {
			return 0, fmt.Errorf("failed to unmarshal parameter %d: %w", currentType, err)
		}
		buf = buf[n:]

		*p = append(*p, param)
		total += n
	}

	return total, nil
}

// MarshalSize returns the size of marshaled parameters.
func (p Parameters) MarshalSize(ver version.Version) int {
	n := 0
	var prevType uint64

	for _, param := range p {
		t := param.paramType()
		delta := t - prevType
		n += varint.Varint(delta).MarshalSize(ver) + param.marshalSize(ver)
		prevType = t
	}

	return n
}

// MarshalTo encodes parameters.
func (p Parameters) MarshalTo(buf []byte, ver version.Version) (int, error) {
	var k int
	var err error
	n := 0
	var prevType uint64

	for _, param := range p {
		t := param.paramType()
		delta := t - prevType
		k, err = varint.Varint(delta).MarshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		n += k
		k, err = param.marshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		n += k
		prevType = t
	}

	return n, nil
}
