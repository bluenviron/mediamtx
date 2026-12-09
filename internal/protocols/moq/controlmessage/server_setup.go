package controlmessage

import (
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeServerSetup varint.Varint = 0x21

// ServerSetup is the SERVER_SETUP control message.
// spec: draft-16, section 9.3
type ServerSetup Setup

func (*ServerSetup) isMessage() {}

func (m ServerSetup) String() string {
	return "SERVER_SETUP path=" + m.Path + " authority=" + m.Authority
}

func (m *ServerSetup) unmarshal(buf []byte, versio version.Version) error {
	return (*Setup)(m).unmarshal(buf, versio)
}

// Marshal implements Message.
func (m ServerSetup) Marshal(versio version.Version) []byte {
	s := Setup(m)
	buf := make([]byte, s.marshalSize(typeServerSetup, versio))
	s.marshalTo(buf, typeServerSetup, versio)
	return buf
}
