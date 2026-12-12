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
	Parameters      parameter.Parameters
	TrackProperties property.Properties
}

func (*PublishOk) isMessage() {}

func (PublishOk) String() string {
	return "PUBLISH_OK"
}

func (m *PublishOk) unmarshal(buf []byte, versio version.Version) error {
	var numParams varint.Varint
	n, err := numParams.Unmarshal(buf, versio)
	if err != nil {
		return err
	}
	buf = buf[n:]

	consumed, err := m.Parameters.Unmarshal(int(numParams), buf, versio)
	if err != nil {
		return err
	}
	buf = buf[consumed:]

	return m.TrackProperties.Unmarshal(buf, versio)
}

func (m PublishOk) marshalSize(versio version.Version) int {
	payloadSize := varint.Varint(len(m.Parameters)).MarshalSize(versio) +
		m.Parameters.MarshalSize(versio) +
		m.TrackProperties.MarshalSize(versio)

	return marshalTypeAndPayloadSizeSize(typePublishOk, versio) + payloadSize
}

func (m PublishOk) marshalTo(buf []byte, versio version.Version) int {
	payloadSize := varint.Varint(len(m.Parameters)).MarshalSize(versio) +
		m.Parameters.MarshalSize(versio) +
		m.TrackProperties.MarshalSize(versio)

	n := marshalTypeAndPayloadSize(typePublishOk, payloadSize, buf, versio)

	n += varint.Varint(len(m.Parameters)).MarshalTo(buf[n:], versio)
	n += m.Parameters.MarshalTo(buf[n:], versio)
	n += m.TrackProperties.MarshalTo(buf[n:], versio)
	return n
}

// Marshal implements Message.
func (m PublishOk) Marshal(versio version.Version) []byte {
	buf := make([]byte, m.marshalSize(versio))
	m.marshalTo(buf, versio)
	return buf
}
