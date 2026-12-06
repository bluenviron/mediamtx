package controlmessage //nolint:dupl

import (
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeClientSetup varint.Varint = 0x20

// ClientSetup is the CLIENT_SETUP control message.
// spec: draft-16, section 9.3
type ClientSetup Setup

func (ClientSetup) messageType() varint.Varint { return typeClientSetup }

func (m ClientSetup) String() string {
	return "CLIENT_SETUP path=" + m.Path + " authority=" + m.Authority
}

func (m *ClientSetup) unmarshal(buf []byte, version version.Version) error {
	return (*Setup)(m).unmarshal(buf, version)
}

func (m ClientSetup) marshalBodySize(versio version.Version) int {
	return Setup(m).marshalBodySize(versio)
}

func (m ClientSetup) marshalBodyTo(buf []byte, versio version.Version) {
	Setup(m).marshalBodyTo(buf, versio)
}

// Marshal implements Message.
func (m ClientSetup) Marshal(versio version.Version) []byte {
	return marshalMessage(&m, versio, m.marshalBodySize(versio))
}
