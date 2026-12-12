package controlmessage //nolint:dupl

import (
	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typePublishOk varint.Varint = 0x1E

// PublishOk is the PUBLISH_OK control message.
// spec:
// - draft-16, section 9.14
// - draft-17, section 9.12
// - draft-18/19/20, section 10.5
// - draft-21/22, section 9.3
type PublishOk struct {
	RequestID       uint64 // draft-16 only
	Parameters      parameter.Parameters
	TrackProperties property.Properties
}

func (*PublishOk) isMessage() {}

func (PublishOk) String() string {
	return "PUBLISH_OK"
}

func (m *PublishOk) unmarshal(buf []byte, versio version.Version) error {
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

func (m PublishOk) payloadSize(versio version.Version) int {
	n := varint.Varint(len(m.Parameters)).MarshalSize() +
		m.Parameters.MarshalSize() +
		m.TrackProperties.MarshalSize()

	if versio == version.Draft16 {
		n += varint.Varint(m.RequestID).MarshalSize()
	}

	return n
}

func (m PublishOk) marshalSize(versio version.Version) int {
	return marshalTypeAndPayloadSizeSize(typePublishOk) + m.payloadSize(versio)
}

func (m PublishOk) marshalTo(buf []byte, versio version.Version) int {
	n := marshalTypeAndPayloadSize(typePublishOk, m.payloadSize(versio), buf)

	if versio == version.Draft16 {
		n += varint.Varint(m.RequestID).MarshalTo(buf[n:])
	}

	n += varint.Varint(len(m.Parameters)).MarshalTo(buf[n:])
	n += m.Parameters.MarshalTo(buf[n:], versio)
	n += m.TrackProperties.MarshalTo(buf[n:])
	return n
}

// Marshal implements Message.
func (m PublishOk) Marshal(versio version.Version) []byte {
	buf := make([]byte, m.marshalSize(versio))
	m.marshalTo(buf, versio)
	return buf
}
