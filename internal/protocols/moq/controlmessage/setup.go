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

func (m *Setup) unmarshal(buf []byte, ver version.Version) error {
	var previousType uint64
	for len(buf) > 0 {
		n, err := m.unmarshalOption(buf, &previousType, ver)
		if err != nil {
			return err
		}
		buf = buf[n:]
	}
	return nil
}

func (m *Setup) unmarshalWithCount(buf []byte, ver version.Version) error {
	var count varint.Varint
	n, err := count.Unmarshal(buf, ver)
	if err != nil {
		return err
	}
	buf = buf[n:]

	// every option takes at least 2 bytes
	if uint64(count) > uint64(len(buf)/2) {
		return fmt.Errorf("setup parameter count (%d) exceeds available bytes", count)
	}

	var previousType uint64
	for i := uint64(0); i < uint64(count); i++ {
		n, err = m.unmarshalOption(buf, &previousType, ver)
		if err != nil {
			return err
		}
		buf = buf[n:]
	}

	if len(buf) != 0 {
		return fmt.Errorf("%d unread bytes after setup parameters", len(buf))
	}

	return nil
}

const maxVarint = 1<<62 - 1

func (m *Setup) unmarshalOption(buf []byte, previousType *uint64, ver version.Version) (int, error) {
	pos := 0

	var deltaType varint.Varint
	n, err := deltaType.Unmarshal(buf[pos:], ver)
	if err != nil {
		return 0, err
	}
	pos += n

	if uint64(deltaType) > maxVarint-*previousType {
		return 0, fmt.Errorf("setup option type overflow")
	}

	currentType := *previousType + uint64(deltaType)
	*previousType = currentType

	if currentType%2 == 0 { // even type: single varint value
		var v varint.Varint
		n, err = v.Unmarshal(buf[pos:], ver)
		if err != nil {
			return 0, err
		}
		return pos + n, nil
	}

	// odd type: length-prefixed byte field
	var l varint.Varint
	n, err = l.Unmarshal(buf[pos:], ver)
	if err != nil {
		return 0, err
	}
	pos += n

	if uint64(len(buf)-pos) < uint64(l) {
		return 0, fmt.Errorf("not enough bytes for setup option")
	}

	value := string(buf[pos : pos+int(l)])
	pos += int(l)

	switch varint.Varint(currentType) {
	case setupOptionPath:
		m.Path = value

	case setupOptionAuthority:
		m.Authority = value
	}

	return pos, nil
}

func (m Setup) optionCount() int {
	n := 0
	if m.Path != "" {
		n++
	}
	if m.Authority != "" {
		n++
	}
	return n
}

func (m Setup) optionsSize(ver version.Version) int {
	size := 0
	var previousType varint.Varint

	if m.Path != "" {
		delta := setupOptionPath - previousType
		size += delta.MarshalSize(ver) +
			varint.Varint(len(m.Path)).MarshalSize(ver) +
			len(m.Path)
		previousType = setupOptionPath
	}

	if m.Authority != "" {
		delta := setupOptionAuthority - previousType
		size += delta.MarshalSize(ver) +
			varint.Varint(len(m.Authority)).MarshalSize(ver) +
			len(m.Authority)
	}

	return size
}

func (m Setup) marshalSize(t varint.Varint, withCount bool, ver version.Version) int {
	size := marshalTypeAndPayloadSizeSize(t, ver) + m.optionsSize(ver)
	if withCount {
		size += varint.Varint(m.optionCount()).MarshalSize(ver)
	}
	return size
}

func (m Setup) marshalTo(buf []byte, t varint.Varint, withCount bool, ver version.Version) (int, error) {
	var k int
	payloadSize := len(buf) - marshalTypeAndPayloadSizeSize(t, ver)
	n, err := marshalTypeAndPayloadSize(t, payloadSize, buf, ver)
	if err != nil {
		return 0, err
	}

	if withCount {
		k, err = varint.Varint(m.optionCount()).MarshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		n += k
	}

	var previousType varint.Varint

	if m.Path != "" {
		delta := setupOptionPath - previousType
		k, err = delta.MarshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		n += k
		k, err = varint.Varint(len(m.Path)).MarshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		n += k
		n += copy(buf[n:], m.Path)
		previousType = setupOptionPath
	}

	if m.Authority != "" {
		delta := setupOptionAuthority - previousType
		k, err = delta.MarshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		n += k
		k, err = varint.Varint(len(m.Authority)).MarshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		n += k
		n += copy(buf[n:], m.Authority)
	}

	return n, nil
}

// Marshal implements Message.
func (m Setup) Marshal(ver version.Version) ([]byte, error) {
	buf := make([]byte, m.marshalSize(typeSetup, false, ver))
	_, err := m.marshalTo(buf, typeSetup, false, ver)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
