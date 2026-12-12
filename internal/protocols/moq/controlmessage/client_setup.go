package controlmessage

import (
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeClientSetup varint.Varint = 0x20

// ClientSetup is the CLIENT_SETUP control message.
// spec: draft-16, section 9.3
type ClientSetup Setup

func (*ClientSetup) isMessage() {}

func (m ClientSetup) String() string {
	return "CLIENT_SETUP path=" + m.Path + " authority=" + m.Authority
}

func (m *ClientSetup) unmarshal(buf []byte, ver version.Version) error {
	return (*Setup)(m).unmarshalWithCount(buf, ver)
}

// Marshal implements Message.
func (m ClientSetup) Marshal(ver version.Version) ([]byte, error) {
	s := Setup(m)
	buf := make([]byte, s.marshalSize(typeClientSetup, true, ver))
	_, err := s.marshalTo(buf, typeClientSetup, true, ver)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
