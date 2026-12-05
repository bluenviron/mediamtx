package controlmessage

import (
	"fmt"
	"math"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeSetup varint.Varint = 0x2F00

// SETUP option types.
// spec:
// - draft-16, section 9.3.1
// - draft-17, section 9.4.1
// - draft-18/19/20, section 10.3.1
// - draft-21/22/23, section 9.1
const (
	setupOptionPath                  varint.Varint = 0x01
	setupOptionAuthority             varint.Varint = 0x05
	setupOptionMaxControlMessageSize varint.Varint = 0x09
)

func unmarshalKeyValue(buf []byte, previousType varint.Varint) (varint.Varint, []byte, int, error) {
	var delta varint.Varint
	n, err := delta.Unmarshal(buf)
	if err != nil {
		return 0, nil, 0, err
	}
	if delta > math.MaxUint64-previousType {
		return 0, nil, 0, fmt.Errorf("key-value type overflow")
	}
	typ := previousType + delta

	var valueOrLength varint.Varint
	size, err := valueOrLength.Unmarshal(buf[n:])
	if err != nil {
		return 0, nil, 0, err
	}
	n += size
	if typ%2 == 0 {
		return typ, nil, n, nil
	}
	if valueOrLength > MaxBodySize {
		return 0, nil, 0, fmt.Errorf("%w: key-value field size %d", ErrFieldLengthExceeded, valueOrLength)
	}
	if valueOrLength > varint.Varint(len(buf)-n) {
		return 0, nil, 0, fmt.Errorf("not enough bytes for key-value field")
	}
	end := n + int(valueOrLength)
	return typ, buf[n:end], end, nil
}

// Setup is the SETUP control message, which replaced CLIENT_SETUP and SERVER_SETUP in draft-17.
// spec:
// - draft-17, section 9.4
// - draft-18/19/20, section 10.3
// - draft-21/22/23, section 9.1
type Setup struct {
	Path                  string
	Authority             string
	MaxControlMessageSize uint64
}

func (Setup) messageType() varint.Varint { return typeSetup }

func (m Setup) String() string {
	return fmt.Sprintf("SETUP path=%s authority=%s", m.Path, m.Authority)
}

func (m *Setup) unmarshal(buf []byte, versio version.Version) error {
	var previousType varint.Varint
	for len(buf) > 0 {
		typ, value, n, err := unmarshalKeyValue(buf, previousType)
		if err != nil {
			return err
		}
		buf = buf[n:]
		previousType = typ

		switch typ {
		case setupOptionPath:
			m.Path = string(value)

		case setupOptionAuthority:
			m.Authority = string(value)

		case setupOptionMaxControlMessageSize:
			if versio < version.Draft23 {
				continue
			}
			var limit varint.Varint
			decoded, decodeErr := limit.Unmarshal(value)
			if decodeErr != nil || decoded != len(value) || limit < MaxBodySize || m.MaxControlMessageSize != 0 {
				return fmt.Errorf("invalid MAX_CONTROL_MESSAGE_SIZE setup option")
			}
			m.MaxControlMessageSize = uint64(limit)
		}
	}

	return nil
}

func (m Setup) marshalBodySize(versio version.Version) int {
	var size int
	var previousType varint.Varint

	if m.Path != "" {
		delta := setupOptionPath - previousType
		size += delta.MarshalSize() + varint.Varint(len(m.Path)).MarshalSize() + len(m.Path)
		previousType = setupOptionPath
	}

	if m.Authority != "" {
		delta := setupOptionAuthority - previousType
		size += delta.MarshalSize() + varint.Varint(len(m.Authority)).MarshalSize() + len(m.Authority)
		previousType = setupOptionAuthority
	}

	if versio >= version.Draft23 && m.MaxControlMessageSize != 0 {
		delta := setupOptionMaxControlMessageSize - previousType
		length := varint.Varint(varint.Varint(m.MaxControlMessageSize).MarshalSize())
		size += delta.MarshalSize() + length.MarshalSize() + int(length)
	}
	return size
}

func (m Setup) marshalBodyTo(buf []byte, versio version.Version) {
	var n int
	var previousType varint.Varint

	if m.Path != "" {
		delta := setupOptionPath - previousType
		n += delta.MarshalTo(buf[n:])
		n += varint.Varint(len(m.Path)).MarshalTo(buf[n:])
		n += copy(buf[n:], m.Path)
		previousType = setupOptionPath
	}

	if m.Authority != "" {
		delta := setupOptionAuthority - previousType
		n += delta.MarshalTo(buf[n:])
		n += varint.Varint(len(m.Authority)).MarshalTo(buf[n:])
		n += copy(buf[n:], m.Authority)
		previousType = setupOptionAuthority
	}

	if versio >= version.Draft23 && m.MaxControlMessageSize != 0 {
		delta := setupOptionMaxControlMessageSize - previousType
		value := varint.Varint(m.MaxControlMessageSize)
		n += delta.MarshalTo(buf[n:])
		n += varint.Varint(value.MarshalSize()).MarshalTo(buf[n:])
		value.MarshalTo(buf[n:])
	}
}

// Marshal implements Message.
func (m Setup) Marshal(versio version.Version) []byte {
	return marshalMessage(&m, versio, m.marshalBodySize(versio))
}
