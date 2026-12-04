package controlmessage

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeSubscribeOk varint.Varint = 0x04

// SubscribeOk is the SUBSCRIBE_OK control message.
// spec:
// - draft-16, section 9.10
// - draft-17, section 9.9
// - draft-18/19/20, section 10.8
// - draft-21/22/23, section 9.7
type SubscribeOk struct {
	TrackAlias      uint64
	Parameters      parameter.Parameters
	TrackProperties property.Properties
}

func (SubscribeOk) messageType() varint.Varint { return typeSubscribeOk }

func (m SubscribeOk) String() string {
	return fmt.Sprintf("SUBSCRIBE_OK trackAlias=%d", m.TrackAlias)
}

func (m *SubscribeOk) unmarshal(buf []byte, versio version.Version) error {
	var v varint.Varint
	n, err := v.Unmarshal(buf)
	if err != nil {
		return err
	}
	buf = buf[n:]

	m.TrackAlias = uint64(v)

	consumed, err := unmarshalParameters(&m.Parameters, buf, versio)
	if err != nil {
		return err
	}
	buf = buf[consumed:]

	return m.TrackProperties.Unmarshal(buf)
}

func (m SubscribeOk) marshalBodySize(versio version.Version) int {
	return varint.Varint(m.TrackAlias).MarshalSize() +
		varint.Varint(len(m.Parameters)).MarshalSize() +
		m.Parameters.MarshalSize(versio) +
		m.TrackProperties.MarshalSize()
}

func (m SubscribeOk) marshalBodyTo(buf []byte, versio version.Version) {
	n := varint.Varint(m.TrackAlias).MarshalTo(buf)
	n += varint.Varint(len(m.Parameters)).MarshalTo(buf[n:])
	n += m.Parameters.MarshalTo(buf[n:], versio)
	m.TrackProperties.MarshalTo(buf[n:])
}

// Marshal implements Message.
func (m SubscribeOk) Marshal(versio version.Version) []byte {
	return marshalMessage(&m, versio, m.marshalBodySize(versio))
}
