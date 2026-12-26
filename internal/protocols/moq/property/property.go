// Package property contains Media over QUIC object properties.
package property

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

// Property is an object property.
// spec:
// - draft-17, section 10.2.1.2
// - draft-18/19/20, section 11.2.1.2
// - draft-21, section 11.1.3
// - draft-22/23, section 11.1.2
type Property interface {
	isProperty()
	propType() varint.Varint
	unmarshal(buf []byte, ver version.Version) (int, error)
	marshalSize(ver version.Version) int
	marshalTo(buf []byte, ver version.Version) (int, error)
}

// Properties are object properties.
// spec:
// - draft-17, section 10.2.1.2
// - draft-18/19/20, section 11.2.1.2
// - draft-21, section 11.1.3
// - draft-22/23, section 11.1.2
type Properties []Property

// Unmarshal decodes properties.
func (p *Properties) Unmarshal(buf []byte, ver version.Version) error {
	var currentType uint64

	for len(buf) != 0 {
		var delta varint.Varint
		n, err := delta.Unmarshal(buf, ver)
		if err != nil {
			return err
		}
		buf = buf[n:]

		currentType += uint64(delta)

		var prop Property
		switch currentType {
		case timescalePropertyType:
			prop = new(Timescale)

		case timestampPropertyType:
			prop = new(Timestamp)

		default:
			if currentType%2 == 1 {
				var length varint.Varint
				var n2 int
				n2, err = length.Unmarshal(buf, ver)
				if err != nil {
					return err
				}

				if uint64(len(buf))-uint64(n2) < uint64(length) {
					return fmt.Errorf("not enough bytes for unknown property")
				}

				buf = buf[n2+int(length):]
			} else {
				var skip varint.Varint
				var n2 int
				n2, err = skip.Unmarshal(buf, ver)
				if err != nil {
					return err
				}
				buf = buf[n2:]
			}
			continue
		}

		n, err = prop.unmarshal(buf, ver)
		if err != nil {
			return err
		}
		*p = append(*p, prop)
		buf = buf[n:]
	}

	return nil
}

// MarshalSize returns the size of marshaled properties.
func (p Properties) MarshalSize(ver version.Version) int {
	n := 0
	var prevType varint.Varint

	for _, prop := range p {
		t := prop.propType()
		delta := t - prevType
		n += delta.MarshalSize(ver) + prop.marshalSize(ver)
		prevType = t
	}

	return n
}

// MarshalTo encodes properties.
func (p Properties) MarshalTo(buf []byte, ver version.Version) (int, error) {
	var k int
	var err error
	n := 0
	var prevType varint.Varint

	for _, prop := range p {
		t := prop.propType()
		delta := t - prevType
		k, err = delta.MarshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		n += k
		k, err = prop.marshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		n += k
		prevType = t
	}

	return n, nil
}
