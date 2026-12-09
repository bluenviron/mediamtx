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
	Parameters      parameter.Parameters
	TrackProperties property.Properties
}

func (*RequestOk) isMessage() {}

func (RequestOk) String() string {
	return "REQUEST_OK"
}

func (m *RequestOk) unmarshal(buf []byte, versio version.Version) error {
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

func (m RequestOk) marshalSize(versio version.Version) int {
	payloadSize := varint.Varint(len(m.Parameters)).MarshalSize(versio) +
		m.Parameters.MarshalSize(versio) +
		m.TrackProperties.MarshalSize(versio)

	return marshalTypeAndPayloadSizeSize(typeRequestOk, versio) + payloadSize
}

func (m RequestOk) marshalTo(buf []byte, versio version.Version) int {
	payloadSize := varint.Varint(len(m.Parameters)).MarshalSize(versio) +
		m.Parameters.MarshalSize(versio) +
		m.TrackProperties.MarshalSize(versio)

	n := marshalTypeAndPayloadSize(typeRequestOk, payloadSize, buf, versio)

	n += varint.Varint(len(m.Parameters)).MarshalTo(buf[n:], versio)
	n += m.Parameters.MarshalTo(buf[n:], versio)
	n += m.TrackProperties.MarshalTo(buf[n:], versio)
	return n
}

// Marshal implements Message.
func (m RequestOk) Marshal(versio version.Version) []byte {
	buf := make([]byte, m.marshalSize(versio))
	m.marshalTo(buf, versio)
	return buf
}
