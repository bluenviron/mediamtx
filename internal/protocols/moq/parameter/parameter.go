// Package parameter contains MoQ parameters.
package parameter

import (
	"fmt"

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
	unmarshal(data []byte, versio version.Version) (int, error)
	marshalSize(versio version.Version) int
	marshalTo(buf []byte, versio version.Version) int
}

// Parameters is a list of parameters.
// spec:
// - draft-16, section 9.2
// - draft-17, section 9.3
// - draft-18/19/20, section 10.2
// - draft-21/22, section 9.20
type Parameters []Parameter

// Unmarshal decodes parameters. Returns the number of bytes consumed.
func (p *Parameters) Unmarshal(count int, buf []byte, versio version.Version) (int, error) {
	var currentType uint64
	total := 0

	for range uint64(count) {
		var typeDelta varint.Varint
		n, err := typeDelta.Unmarshal(buf, versio)
		if err != nil {
			return 0, err
		}
		buf = buf[n:]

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

		case typeLargestObject:
			param = &LargestObject{}

		default:
			return 0, fmt.Errorf("unsupported parameter type: %d", currentType)
		}

		n, err = param.unmarshal(buf, versio)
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
func (p Parameters) MarshalSize(versio version.Version) int {
	n := 0
	var prevType uint64

	for _, param := range p {
		t := param.paramType()
		delta := t - prevType
		n += varint.Varint(delta).MarshalSize(versio) + param.marshalSize(versio)
		prevType = t
	}

	return n
}

// MarshalTo encodes parameters.
func (p Parameters) MarshalTo(buf []byte, versio version.Version) int {
	n := 0
	var prevType uint64

	for _, param := range p {
		t := param.paramType()
		delta := t - prevType
		n += varint.Varint(delta).MarshalTo(buf[n:], versio)
		n += param.marshalTo(buf[n:], versio)
		prevType = t
	}

	return n
}
