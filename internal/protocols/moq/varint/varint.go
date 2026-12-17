// Package varint implements variable-length integers.
package varint

import (
	"fmt"
	"io"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

// Varint is a variable-length integer.
// spec:
// - draft-16, section 1.4
// - draft-17/18/19/20, section 1.4.1
// - draft-21/22, section 8.1
type Varint uint64

const (
	maxSize         = 9
	maxDraft16Value = Varint(1) << 62
)

// Read reads a Varint from a Reader.
func (v *Varint) Read(r io.Reader, ver version.Version) error {
	var buf [maxSize]byte
	_, err := io.ReadFull(r, buf[:1])
	if err != nil {
		return err
	}

	var size int
	switch {
	case ver == version.Draft16:
		size = 1 << (buf[0] >> 6)
	case buf[0]&0x80 == 0:
		size = 1
	case buf[0]&0xC0 == 0x80:
		size = 2
	case buf[0]&0xE0 == 0xC0:
		size = 3
	case buf[0]&0xF0 == 0xE0:
		size = 4
	case buf[0]&0xF8 == 0xF0:
		size = 5
	case buf[0]&0xFC == 0xF8:
		size = 6
	case buf[0]&0xFE == 0xFC:
		if ver == version.Draft17 {
			return fmt.Errorf("unsupported varint prefix: 0x%02X", buf[0])
		}
		size = 7
	case buf[0] == 0xFE:
		size = 8
	default:
		size = 9
	}

	_, err = io.ReadFull(r, buf[1:size])
	if err != nil {
		return err
	}

	_, err = v.Unmarshal(buf[:size], ver)
	return err
}

// Unmarshal decodes a Varint from a buffer.
func (v *Varint) Unmarshal(buf []byte, ver version.Version) (int, error) {
	if len(buf) == 0 {
		return 0, fmt.Errorf("not enough bytes")
	}
	b := buf[0]

	var size int
	switch {
	case ver == version.Draft16:
		size = 1 << (b >> 6)
	case b&0x80 == 0:
		size = 1
	case b&0xC0 == 0x80:
		size = 2
	case b&0xE0 == 0xC0:
		size = 3
	case b&0xF0 == 0xE0:
		size = 4
	case b&0xF8 == 0xF0:
		size = 5
	case b&0xFC == 0xF8:
		size = 6
	case b&0xFE == 0xFC:
		if ver == version.Draft17 {
			return 0, fmt.Errorf("unsupported varint prefix: 0x%02X", b)
		}
		size = 7
	case b == 0xFE:
		size = 8
	default:
		size = 9
	}

	if len(buf) < size {
		return 0, fmt.Errorf("not enough bytes")
	}

	if ver == version.Draft16 {
		switch size {
		case 1:
			*v = Varint(b & 0x3F)
		case 2:
			*v = Varint(b&0x3F)<<8 | Varint(buf[1])
		case 4:
			*v = Varint(b&0x3F)<<24 | Varint(buf[1])<<16 | Varint(buf[2])<<8 | Varint(buf[3])
		default: // 8
			*v = Varint(b&0x3F)<<56 | Varint(buf[1])<<48 | Varint(buf[2])<<40 |
				Varint(buf[3])<<32 | Varint(buf[4])<<24 | Varint(buf[5])<<16 |
				Varint(buf[6])<<8 | Varint(buf[7])
		}
		return size, nil
	}

	if size == 1 {
		*v = Varint(b)
		return 1, nil
	}

	switch size { //nolint:dupl
	case 2:
		*v = Varint(b&0x3F)<<8 | Varint(buf[1])
	case 3:
		*v = Varint(b&0x1F)<<16 | Varint(buf[1])<<8 | Varint(buf[2])
	case 4:
		*v = Varint(b&0x0F)<<24 | Varint(buf[1])<<16 | Varint(buf[2])<<8 |
			Varint(buf[3])
	case 5:
		*v = Varint(b&0x07)<<32 | Varint(buf[1])<<24 | Varint(buf[2])<<16 |
			Varint(buf[3])<<8 | Varint(buf[4])
	case 6:
		*v = Varint(b&0x03)<<40 | Varint(buf[1])<<32 | Varint(buf[2])<<24 |
			Varint(buf[3])<<16 | Varint(buf[4])<<8 | Varint(buf[5])
	case 7:
		*v = Varint(b&0x01)<<48 | Varint(buf[1])<<40 | Varint(buf[2])<<32 |
			Varint(buf[3])<<24 | Varint(buf[4])<<16 | Varint(buf[5])<<8 | Varint(buf[6])
	case 8:
		*v = Varint(buf[1])<<48 | Varint(buf[2])<<40 | Varint(buf[3])<<32 |
			Varint(buf[4])<<24 | Varint(buf[5])<<16 | Varint(buf[6])<<8 | Varint(buf[7])
	default: // 9
		*v = Varint(buf[1])<<56 | Varint(buf[2])<<48 | Varint(buf[3])<<40 |
			Varint(buf[4])<<32 | Varint(buf[5])<<24 | Varint(buf[6])<<16 |
			Varint(buf[7])<<8 | Varint(buf[8])
	}

	return size, nil
}

// MarshalSize returns the number of bytes required to marshal the Varint.
func (v Varint) MarshalSize(ver version.Version) int {
	if ver == version.Draft16 {
		switch {
		case v < 1<<6:
			return 1
		case v < 1<<14:
			return 2
		case v < 1<<30:
			return 4
		default:
			return 8
		}
	}

	switch {
	case v < 1<<7:
		return 1
	case v < 1<<14:
		return 2
	case v < 1<<21:
		return 3
	case v < 1<<28:
		return 4
	case v < 1<<35:
		return 5
	case v < 1<<42:
		return 6
	case v < 1<<49 && ver != version.Draft17:
		return 7
	case v < 1<<56:
		return 8
	default:
		return 9
	}
}

// MarshalTo encodes the Varint to a buffer.
func (v Varint) MarshalTo(buf []byte, ver version.Version) (int, error) {
	if ver == version.Draft16 {
		if v >= maxDraft16Value {
			return 0, fmt.Errorf("value %d does not fit in a draft-16 varint", uint64(v))
		}

		switch {
		case v < 1<<6:
			buf[0] = byte(v)
			return 1, nil
		case v < 1<<14:
			buf[0] = 0x40 | byte(v>>8)
			buf[1] = byte(v)
			return 2, nil
		case v < 1<<30:
			buf[0] = 0x80 | byte(v>>24)
			buf[1] = byte(v >> 16)
			buf[2] = byte(v >> 8)
			buf[3] = byte(v)
			return 4, nil
		default:
			buf[0] = 0xC0 | byte(v>>56)
			buf[1] = byte(v >> 48)
			buf[2] = byte(v >> 40)
			buf[3] = byte(v >> 32)
			buf[4] = byte(v >> 24)
			buf[5] = byte(v >> 16)
			buf[6] = byte(v >> 8)
			buf[7] = byte(v)
			return 8, nil
		}
	}

	switch {
	case v < 1<<7:
		buf[0] = byte(v)
		return 1, nil
	case v < 1<<14:
		buf[0] = 0x80 | byte(v>>8)
		buf[1] = byte(v)
		return 2, nil
	case v < 1<<21:
		buf[0] = 0xC0 | byte(v>>16)
		buf[1] = byte(v >> 8)
		buf[2] = byte(v)
		return 3, nil
	case v < 1<<28:
		buf[0] = 0xE0 | byte(v>>24)
		buf[1] = byte(v >> 16)
		buf[2] = byte(v >> 8)
		buf[3] = byte(v)
		return 4, nil
	case v < 1<<35:
		buf[0] = 0xF0 | byte(v>>32)
		buf[1] = byte(v >> 24)
		buf[2] = byte(v >> 16)
		buf[3] = byte(v >> 8)
		buf[4] = byte(v)
		return 5, nil
	case v < 1<<42:
		buf[0] = 0xF8 | byte(v>>40)
		buf[1] = byte(v >> 32)
		buf[2] = byte(v >> 24)
		buf[3] = byte(v >> 16)
		buf[4] = byte(v >> 8)
		buf[5] = byte(v)
		return 6, nil
	case v < 1<<49 && ver != version.Draft17:
		buf[0] = 0xFC | byte(v>>48)
		buf[1] = byte(v >> 40)
		buf[2] = byte(v >> 32)
		buf[3] = byte(v >> 24)
		buf[4] = byte(v >> 16)
		buf[5] = byte(v >> 8)
		buf[6] = byte(v)
		return 7, nil
	case v < 1<<56:
		buf[0] = 0xFE
		buf[1] = byte(v >> 48)
		buf[2] = byte(v >> 40)
		buf[3] = byte(v >> 32)
		buf[4] = byte(v >> 24)
		buf[5] = byte(v >> 16)
		buf[6] = byte(v >> 8)
		buf[7] = byte(v)
		return 8, nil
	default:
		buf[0] = 0xFF
		buf[1] = byte(v >> 56)
		buf[2] = byte(v >> 48)
		buf[3] = byte(v >> 40)
		buf[4] = byte(v >> 32)
		buf[5] = byte(v >> 24)
		buf[6] = byte(v >> 16)
		buf[7] = byte(v >> 8)
		buf[8] = byte(v)
		return 9, nil
	}
}

// Marshal encodes the Varint to bytes.
func (v Varint) Marshal(ver version.Version) ([]byte, error) {
	buf := make([]byte, v.MarshalSize(ver))
	_, err := v.MarshalTo(buf, ver)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
