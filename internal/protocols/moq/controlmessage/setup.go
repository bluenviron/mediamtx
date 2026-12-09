package controlmessage

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeSetup varint.Varint = 0x2F00

// SETUP option types.
// spec:
// - draft-16, section 9.3.1
// - draft-17, section 9.4.1
// - draft-18/19/20, section 10.3.1
// - draft-21/22, section 9.1
const (
	setupOptionPath      varint.Varint = 0x01
	setupOptionAuthority varint.Varint = 0x05
)

// Setup is the SETUP control message.
// spec:
// - draft-16, section 9.3
// - draft-17, section 9.4
// - draft-18/19/20, section 10.3
// - draft-21/22, section 9.1
type Setup struct {
	Path      string
	Authority string
}

func (*Setup) isMessage() {}

func (m Setup) String() string {
	return fmt.Sprintf("SETUP path=%s authority=%s", m.Path, m.Authority)
}

func (m *Setup) unmarshal(buf []byte, versio version.Version) error {
	var previousType uint64
	for len(buf) > 0 {
		var deltaType varint.Varint
		n, err := deltaType.Unmarshal(buf, versio)
		if err != nil {
			return err
		}
		buf = buf[n:]

		currentType := previousType + uint64(deltaType)
		previousType = currentType

		if currentType%2 == 0 { // even type: single varint value
			var v varint.Varint
			n, err = v.Unmarshal(buf, versio)
			if err != nil {
				return err
			}
			buf = buf[n:]
			continue
		}

		// odd type: length-prefixed byte field
		var l varint.Varint
		n, err = l.Unmarshal(buf, versio)
		if err != nil {
			return err
		}
		buf = buf[n:]

		if uint64(len(buf)) < uint64(l) {
			return fmt.Errorf("not enough bytes for setup option")
		}

		value := string(buf[:int(l)])
		buf = buf[int(l):]

		switch varint.Varint(currentType) {
		case setupOptionPath:
			m.Path = value

		case setupOptionAuthority:
			m.Authority = value
		}
	}

	return nil
}

func (m Setup) marshalSize(t varint.Varint, versio version.Version) int {
	payloadSize := 0
	var previousType varint.Varint

	if m.Path != "" {
		delta := setupOptionPath - previousType
		payloadSize += delta.MarshalSize(versio) +
			varint.Varint(len(m.Path)).MarshalSize(versio) +
			len(m.Path)
		previousType = setupOptionPath
	}

	if m.Authority != "" {
		delta := setupOptionAuthority - previousType
		payloadSize += delta.MarshalSize(versio) +
			varint.Varint(len(m.Authority)).MarshalSize(versio) +
			len(m.Authority)
	}

	return marshalTypeAndPayloadSizeSize(t, versio) + payloadSize
}

func (m Setup) marshalTo(buf []byte, t varint.Varint, versio version.Version) int {
	payloadSize := 0
	var previousType varint.Varint

	if m.Path != "" {
		delta := setupOptionPath - previousType
		payloadSize += delta.MarshalSize(versio) +
			varint.Varint(len(m.Path)).MarshalSize(versio) +
			len(m.Path)
		previousType = setupOptionPath
	}

	if m.Authority != "" {
		delta := setupOptionAuthority - previousType
		payloadSize += delta.MarshalSize(versio) +
			varint.Varint(len(m.Authority)).MarshalSize(versio) +
			len(m.Authority)
	}

	n := marshalTypeAndPayloadSize(t, payloadSize, buf, versio)

	previousType = 0

	if m.Path != "" {
		delta := setupOptionPath - previousType
		n += delta.MarshalTo(buf[n:], versio)
		n += varint.Varint(len(m.Path)).MarshalTo(buf[n:], versio)
		n += copy(buf[n:], m.Path)
		previousType = setupOptionPath
	}

	if m.Authority != "" {
		delta := setupOptionAuthority - previousType
		n += delta.MarshalTo(buf[n:], versio)
		n += varint.Varint(len(m.Authority)).MarshalTo(buf[n:], versio)
		n += copy(buf[n:], m.Authority)
	}

	return n
}

// Marshal implements Message.
func (m Setup) Marshal(versio version.Version) []byte {
	buf := make([]byte, m.marshalSize(typeSetup, versio))
	m.marshalTo(buf, typeSetup, versio)
	return buf
}
