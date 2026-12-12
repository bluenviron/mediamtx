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

func (m *ServerSetup) unmarshal(buf []byte, ver version.Version) error {
	return (*Setup)(m).unmarshalWithCount(buf, ver)
}

// Marshal implements Message.
func (m ServerSetup) Marshal(ver version.Version) ([]byte, error) {
	s := Setup(m)
	buf := make([]byte, s.marshalSize(typeServerSetup, true, ver))
	_, err := s.marshalTo(buf, typeServerSetup, true, ver)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
