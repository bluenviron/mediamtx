package controlmessage

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/namespace"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typePublish varint.Varint = 0x1d

// Publish is the PUBLISH control message.
// spec:
// - draft-16, section 9.13
// - draft-17, section 9.11
// - draft-18/19, section 10.10
// - draft-20, section 10.11
// - draft-21/22/23, section 9.8
type Publish struct {
	RequestID       uint64
	Namespace       namespace.Namespace
	TrackName       string
	TrackAlias      uint64
	Parameters      parameter.Parameters
	TrackProperties property.Properties
}

func (Publish) messageType() varint.Varint { return typePublish }

func (m Publish) String() string {
	return fmt.Sprintf("PUBLISH requestID=%d namespace=%s trackName=%s trackAlias=%d",
		m.RequestID, m.Namespace, m.TrackName, m.TrackAlias)
}

func (m *Publish) unmarshal(buf []byte, versio version.Version) error {
	var requestID varint.Varint
	n, err := requestID.Unmarshal(buf)
	if err != nil {
		return err
	}
	buf = buf[n:]

	m.RequestID = uint64(requestID)

	n, err = m.Namespace.Unmarshal(buf)
	if err != nil {
		return err
	}
	buf = buf[n:]

	var tnLen varint.Varint
	n, err = tnLen.Unmarshal(buf)
	if err != nil {
		return err
	}
	buf = buf[n:]

	if uint64(len(buf)) < uint64(tnLen) || (versio >= version.Draft23 && tnLen == 0) {
		return fmt.Errorf("invalid track name length: %d", tnLen)
	}

	m.TrackName = string(buf[:tnLen])
	buf = buf[int(tnLen):]

	var trackAlias varint.Varint
	n, err = trackAlias.Unmarshal(buf)
	if err != nil {
		return err
	}
	buf = buf[n:]

	m.TrackAlias = uint64(trackAlias)

	consumed, err := unmarshalParameters(&m.Parameters, buf, versio)
	if err != nil {
		return err
	}
	buf = buf[consumed:]

	return m.TrackProperties.Unmarshal(buf)
}

func (m Publish) marshalBodySize(versio version.Version) int {
	return varint.Varint(m.RequestID).MarshalSize() +
		m.Namespace.MarshalSize() +
		varint.Varint(len(m.TrackName)).MarshalSize() + len(m.TrackName) +
		varint.Varint(m.TrackAlias).MarshalSize() +
		varint.Varint(len(m.Parameters)).MarshalSize() +
		m.Parameters.MarshalSize(versio) +
		m.TrackProperties.MarshalSize()
}

func (m Publish) marshalBodyTo(buf []byte, versio version.Version) {
	n := varint.Varint(m.RequestID).MarshalTo(buf)
	n += m.Namespace.MarshalTo(buf[n:])
	n += varint.Varint(len(m.TrackName)).MarshalTo(buf[n:])
	n += copy(buf[n:], m.TrackName)
	n += varint.Varint(m.TrackAlias).MarshalTo(buf[n:])
	n += varint.Varint(len(m.Parameters)).MarshalTo(buf[n:])
	n += m.Parameters.MarshalTo(buf[n:], versio)
	m.TrackProperties.MarshalTo(buf[n:])
}

// Marshal implements Message.
func (m Publish) Marshal(versio version.Version) []byte {
	return marshalMessage(&m, versio, m.marshalBodySize(versio))
}
