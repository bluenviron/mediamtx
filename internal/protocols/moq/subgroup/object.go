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
// - draft-16/17, section 10.2.1.1
// - draft-18/19/20, section 11.2.1.1
// - draft-21, section 11.1.2
// - draft-22, section 11.1.1
const (
	objectStatusEndOfGroup = 0x03
	objectStatusEndOfTrack = 0x04
)

// Object is an object of a subgroup stream.
// spec:
// - draft-16/17, section 10.4.2
// - draft-18/19/20, section 11.4.2
// - draft-21/22, section 11.3.1
type Object struct {
	IDDelta    uint64
	Properties property.Properties
	Payload    []byte
}

func (o *Object) read(r io.Reader, header *Header, versio version.Version) error {
	var idDelta varint.Varint
	if err := idDelta.Read(r, versio); err != nil {
		return err
	}

	o.IDDelta = uint64(idDelta)

	if header.HasProperties {
		var propsLen varint.Varint
		err := propsLen.Read(r, versio)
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

			err = o.Properties.Unmarshal(props, versio)
			if err != nil {
				return err
			}
		}
	}

	var payloadLen varint.Varint
	err := payloadLen.Read(r, versio)
	if err != nil {
		return err
	}

	if payloadLen == 0 {
		var status varint.Varint
		if err = status.Read(r, versio); err != nil {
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
func (o Object) MarshalSize(header *Header, versio version.Version) int {
	propsFieldSize := 0
	if header.HasProperties {
		propsLen := o.Properties.MarshalSize(versio)
		propsFieldSize = varint.Varint(propsLen).MarshalSize(versio) + propsLen
	}

	if len(o.Payload) == 0 {
		return varint.Varint(o.IDDelta).MarshalSize(versio) + propsFieldSize + 2
	}

	return varint.Varint(o.IDDelta).MarshalSize(versio) +
		propsFieldSize +
		varint.Varint(len(o.Payload)).MarshalSize(versio) +
		len(o.Payload)
}

// MarshalTo encodes the object into buf and returns the number of bytes written.
func (o Object) MarshalTo(buf []byte, header *Header, versio version.Version) int {
	n := varint.Varint(o.IDDelta).MarshalTo(buf, versio)

	if header.HasProperties {
		propsLen := o.Properties.MarshalSize(versio)
		n += varint.Varint(propsLen).MarshalTo(buf[n:], versio)
		n += o.Properties.MarshalTo(buf[n:], versio)
	}

	if len(o.Payload) == 0 {
		n += varint.Varint(0).MarshalTo(buf[n:], versio)
		n += varint.Varint(objectStatusEndOfGroup).MarshalTo(buf[n:], versio)
		return n
	}

	n += varint.Varint(len(o.Payload)).MarshalTo(buf[n:], versio)
	n += copy(buf[n:], o.Payload)

	return n
}
