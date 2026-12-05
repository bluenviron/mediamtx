package controlmessage

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typePublishStateNotify varint.Varint = 0x22

// PublishStateNotify is the PUBLISH_STATE_NOTIFY control message.
// spec:
// - draft-20, section 10.10
// - draft-21/22/23, section 9.10
type PublishStateNotify struct {
	Parameters parameter.Parameters
}

func (PublishStateNotify) messageType() varint.Varint { return typePublishStateNotify }

func (PublishStateNotify) String() string {
	return "PUBLISH_STATE_NOTIFY"
}

func (m *PublishStateNotify) unmarshal(buf []byte, versio version.Version) error {
	consumed, err := unmarshalParameters(&m.Parameters, buf, versio)
	if err != nil {
		return err
	}
	if consumed != len(buf) {
		return fmt.Errorf("unexpected bytes after PUBLISH_STATE_NOTIFY parameters")
	}
	return nil
}

func (m PublishStateNotify) marshalBodySize(versio version.Version) int {
	return varint.Varint(len(m.Parameters)).MarshalSize() + m.Parameters.MarshalSize(versio)
}

func (m PublishStateNotify) marshalBodyTo(buf []byte, versio version.Version) {
	n := varint.Varint(len(m.Parameters)).MarshalTo(buf)
	m.Parameters.MarshalTo(buf[n:], versio)
}

// Marshal implements Message.
func (m PublishStateNotify) Marshal(versio version.Version) []byte {
	return marshalMessage(&m, versio, m.marshalBodySize(versio))
}
