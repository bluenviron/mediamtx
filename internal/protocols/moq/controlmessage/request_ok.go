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
// - draft-21/22/23, section 9.3
type RequestOk struct {
	Parameters      parameter.Parameters
	TrackProperties property.Properties
}

func (RequestOk) messageType() varint.Varint { return typeRequestOk }

func (RequestOk) String() string {
	return "REQUEST_OK"
}

func (m *RequestOk) unmarshal(buf []byte, versio version.Version) error {
	consumed, err := unmarshalParameters(&m.Parameters, buf, versio)
	if err != nil {
		return err
	}
	buf = buf[consumed:]

	return m.TrackProperties.Unmarshal(buf)
}

func (m RequestOk) marshalBodySize(versio version.Version) int {
	return varint.Varint(len(m.Parameters)).MarshalSize() +
		m.Parameters.MarshalSize(versio) +
		m.TrackProperties.MarshalSize()
}

func (m RequestOk) marshalBodyTo(buf []byte, versio version.Version) {
	n := varint.Varint(len(m.Parameters)).MarshalTo(buf)
	n += m.Parameters.MarshalTo(buf[n:], versio)
	m.TrackProperties.MarshalTo(buf[n:])
}

// Marshal implements Message.
func (m RequestOk) Marshal(versio version.Version) []byte {
	return marshalMessage(&m, versio, m.marshalBodySize(versio))
}
