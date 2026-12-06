package controlmessage //nolint:dupl

import (
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeServerSetup varint.Varint = 0x21

// ServerSetup is the SERVER_SETUP control message.
// spec: draft-16, section 9.3
type ServerSetup Setup

func (ServerSetup) messageType() varint.Varint { return typeServerSetup }

func (m ServerSetup) String() string {
	return "SERVER_SETUP path=" + m.Path + " authority=" + m.Authority
}

func (m *ServerSetup) unmarshal(buf []byte, version version.Version) error {
	return (*Setup)(m).unmarshal(buf, version)
}

func (m ServerSetup) marshalBodySize(versio version.Version) int {
	return Setup(m).marshalBodySize(versio)
}

func (m ServerSetup) marshalBodyTo(buf []byte, versio version.Version) {
	Setup(m).marshalBodyTo(buf, versio)
}

// Marshal implements Message.
func (m ServerSetup) Marshal(versio version.Version) []byte {
	return marshalMessage(&m, versio, m.marshalBodySize(versio))
}
