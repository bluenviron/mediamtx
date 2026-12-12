package controlmessage //nolint:dupl

import (
	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeRequestOk varint.Varint = 0x07

// RequestOk is the REQUEST_OK control message.
// spec:
// - draft-16, section 9.7
// - draft-17, section 9.6
// - draft-18/19/20, section 10.5
// - draft-21/22, section 9.3
type RequestOk struct {
	RequestID       uint64 // draft-16 only
	Parameters      parameter.Parameters
	TrackProperties property.Properties
}

func (*RequestOk) isMessage() {}

func (RequestOk) String() string {
	return "REQUEST_OK"
}

func (m *RequestOk) unmarshal(buf []byte, versio version.Version) error {
	if versio == version.Draft16 {
		var requestID varint.Varint
		n, err := requestID.Unmarshal(buf)
		if err != nil {
			return err
		}
		buf = buf[n:]

		m.RequestID = uint64(requestID)
	}

	var numParams varint.Varint
	n, err := numParams.Unmarshal(buf)
	if err != nil {
		return err
	}
	buf = buf[n:]

	consumed, err := m.Parameters.Unmarshal(int(numParams), buf, versio)
	if err != nil {
		return err
	}
	buf = buf[consumed:]

	return m.TrackProperties.Unmarshal(buf)
}

func (m RequestOk) payloadSize(versio version.Version) int {
	n := varint.Varint(len(m.Parameters)).MarshalSize() +
		m.Parameters.MarshalSize() +
		m.TrackProperties.MarshalSize()

	if versio == version.Draft16 {
		n += varint.Varint(m.RequestID).MarshalSize()
	}

	return n
}

func (m RequestOk) marshalSize(versio version.Version) int {
	return marshalTypeAndPayloadSizeSize(typeRequestOk) + m.payloadSize(versio)
}

func (m RequestOk) marshalTo(buf []byte, versio version.Version) int {
	n := marshalTypeAndPayloadSize(typeRequestOk, m.payloadSize(versio), buf)

	if versio == version.Draft16 {
		n += varint.Varint(m.RequestID).MarshalTo(buf[n:])
	}

	n += varint.Varint(len(m.Parameters)).MarshalTo(buf[n:])
	n += m.Parameters.MarshalTo(buf[n:], versio)
	n += m.TrackProperties.MarshalTo(buf[n:])
	return n
}

// Marshal implements Message.
func (m RequestOk) Marshal(versio version.Version) []byte {
	buf := make([]byte, m.marshalSize(versio))
	m.marshalTo(buf, versio)
	return buf
}
