package subgroup

import (
	"fmt"
	"io"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const (
	maxPropsLen    = 128 * 1024
	maxPayloadSize = 10 * 1024 * 1024
)

// Object status codes.
// spec:
// - draft-17, section 10.2.1.1
// - draft-18/19/20, section 11.2.1.1
// - draft-21, section 11.1.2
// - draft-22/23, section 11.1.1
const (
	objectStatusEndOfGroup = 0x03
	objectStatusEndOfTrack = 0x04
)

// Object is an object of a subgroup stream.
// spec:
// - draft-17, section 10.4.2
// - draft-18/19/20, section 11.4.2
// - draft-21/22/23, section 11.3.1
type Object struct {
	IDDelta    uint64
	Properties property.Properties
	Payload    []byte
}

func (o *Object) read(r io.Reader, header *Header, ver version.Version) error {
	var idDelta varint.Varint
	if err := idDelta.Read(r, ver); err != nil {
		return err
	}

	o.IDDelta = uint64(idDelta)

	if header.HasProperties {
		var propsLen varint.Varint
		err := propsLen.Read(r, ver)
		if err != nil {
			return err
		}

		if propsLen > 0 {
			if propsLen > maxPropsLen {
				return fmt.Errorf("properties too large: %d", propsLen)
			}

			props := make([]byte, propsLen)
			_, err = io.ReadFull(r, props)
			if err != nil {
				return err
			}

			err = o.Properties.Unmarshal(props, ver)
			if err != nil {
				return err
			}
		}
	}

	var payloadLen varint.Varint
	err := payloadLen.Read(r, ver)
	if err != nil {
		return err
	}

	if payloadLen == 0 {
		var status varint.Varint
		if err = status.Read(r, ver); err != nil {
			return err
		}

		if status != objectStatusEndOfGroup && status != objectStatusEndOfTrack {
			return fmt.Errorf("unexpected status: 0x%x", status)
		}

		return nil
	}

	if payloadLen > maxPayloadSize {
		return fmt.Errorf("payload too large: %d", payloadLen)
	}

	o.Payload = make([]byte, payloadLen)
	_, err = io.ReadFull(r, o.Payload)
	if err != nil {
		return err
	}

	return nil
}

// MarshalSize returns the encoded size of the object.
func (o Object) MarshalSize(header *Header, ver version.Version) int {
	propsFieldSize := 0
	if header.HasProperties {
		propsLen := o.Properties.MarshalSize(ver)
		propsFieldSize = varint.Varint(propsLen).MarshalSize(ver) + propsLen
	}

	if len(o.Payload) == 0 {
		return varint.Varint(o.IDDelta).MarshalSize(ver) + propsFieldSize + 2
	}

	return varint.Varint(o.IDDelta).MarshalSize(ver) +
		propsFieldSize +
		varint.Varint(len(o.Payload)).MarshalSize(ver) +
		len(o.Payload)
}

// MarshalTo encodes the object into buf and returns the number of bytes written.
func (o Object) MarshalTo(buf []byte, header *Header, ver version.Version) (int, error) {
	var k int
	n, err := varint.Varint(o.IDDelta).MarshalTo(buf, ver)
	if err != nil {
		return 0, err
	}

	if header.HasProperties {
		propsLen := o.Properties.MarshalSize(ver)
		k, err = varint.Varint(propsLen).MarshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		n += k
		k, err = o.Properties.MarshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		n += k
	}

	if len(o.Payload) == 0 {
		buf[n] = 0x00
		n++
		buf[n] = objectStatusEndOfGroup
		n++
		return n, nil
	}

	k, err = varint.Varint(len(o.Payload)).MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}
	n += k
	n += copy(buf[n:], o.Payload)

	return n, nil
}
