package controlmessage //nolint:dupl

import (
	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typePublishOk varint.Varint = 0x1E

// PublishOk is the standalone PUBLISH_OK control message. Since draft-18, use [RequestOk] instead.
// spec:
// - draft-16, section 9.14
// - draft-17, section 9.12
// - draft-18/19/20, section 10.5
// - draft-21/22, section 9.3
type PublishOk struct {
	Parameters      parameter.Parameters
	TrackProperties property.Properties
}

func (PublishOk) messageType() varint.Varint { return typePublishOk }

func (PublishOk) String() string {
	return "PUBLISH_OK"
}

func (m *PublishOk) unmarshal(buf []byte, versio version.Version) error {
	consumed, err := unmarshalParameters(&m.Parameters, buf, versio)
	if err != nil {
		return err
	}
	buf = buf[consumed:]

	return m.TrackProperties.Unmarshal(buf)
}

func (m PublishOk) marshalBodySize(versio version.Version) int {
	return varint.Varint(len(m.Parameters)).MarshalSize() +
		m.Parameters.MarshalSize(versio) +
		m.TrackProperties.MarshalSize()
}

func (m PublishOk) marshalBodyTo(buf []byte, versio version.Version) {
	n := varint.Varint(len(m.Parameters)).MarshalTo(buf)
	n += m.Parameters.MarshalTo(buf[n:], versio)
	m.TrackProperties.MarshalTo(buf[n:])
}

// Marshal implements Message.
func (m PublishOk) Marshal(versio version.Version) []byte {
	return marshalMessage(&m, versio, m.marshalBodySize(versio))
}
