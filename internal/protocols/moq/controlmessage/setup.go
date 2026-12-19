package controlmessage

import (
	"fmt"

	moqerrors "github.com/bluenviron/mediamtx/internal/protocols/moq/errors"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeSetup varint.Varint = 0x2F00

// SETUP option types.
// spec:
// - draft-17, section 9.4.1
// - draft-18/19/20, section 10.3.1
// - draft-21/22/23, section 9.1
const (
	setupOptionPath                  varint.Varint = 0x01
	setupOptionAuthority             varint.Varint = 0x05
	setupOptionMaxControlMessageSize varint.Varint = 0x09
)

// Setup is the SETUP control message.
// spec:
// - draft-17, section 9.4
// - draft-18/19/20, section 10.3
// - draft-21/22/23, section 9.1
type Setup struct {
	Path                  string
	Authority             string
	MaxControlMessageSize uint64
}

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

	if ver >= version.Draft23 && l > MaxBodySize {
		return 0, fmt.Errorf("%w: setup option size %d", moqerrors.ErrFieldLengthExceeded, l)
	}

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

	case setupOptionMaxControlMessageSize:
		if ver >= version.Draft23 {
			err = m.unmarshalMaxControlMessageSize([]byte(value), ver)
			if err != nil {
				return 0, err
			}
		}
	}

	return pos, nil
}

func (m *Setup) unmarshalMaxControlMessageSize(value []byte, ver version.Version) error {
	var limit varint.Varint
	decoded, err := limit.Unmarshal(value, ver)
	if err != nil || decoded != len(value) || limit < MaxBodySize || m.MaxControlMessageSize != 0 {
		return fmt.Errorf("invalid MAX_CONTROL_MESSAGE_SIZE setup option")
	}
	m.MaxControlMessageSize = uint64(limit)
	return nil
}

func (m Setup) hasMaxControlMessageSize(ver version.Version) bool {
	return ver >= version.Draft23 && m.MaxControlMessageSize != 0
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
		previousType = setupOptionAuthority
	}

	if m.hasMaxControlMessageSize(ver) {
		delta := setupOptionMaxControlMessageSize - previousType
		length := varint.Varint(varint.Varint(m.MaxControlMessageSize).MarshalSize(ver))
		size += delta.MarshalSize(ver) + length.MarshalSize(ver) + int(length)
	}

	return size
}

func (m Setup) marshalTo(buf []byte, payloadSize int, ver version.Version) (int, error) {
	var k int
	n, err := marshalTypeAndPayloadSize(typeSetup, payloadSize, buf, ver)
	if err != nil {
		return 0, err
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
		previousType = setupOptionAuthority
	}

	if m.hasMaxControlMessageSize(ver) {
		value := varint.Varint(m.MaxControlMessageSize)
		delta := setupOptionMaxControlMessageSize - previousType
		k, err = delta.MarshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		n += k
		k, err = varint.Varint(value.MarshalSize(ver)).MarshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		n += k
		k, err = value.MarshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		n += k
	}

	return n, nil
}

// Marshal implements Message.
func (m Setup) Marshal(ver version.Version) ([]byte, error) {
	payloadSize := m.optionsSize(ver)
	buf := make([]byte, marshalTypeAndPayloadSizeSize(typeSetup, payloadSize, ver)+payloadSize)
	_, err := m.marshalTo(buf, payloadSize, ver)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
