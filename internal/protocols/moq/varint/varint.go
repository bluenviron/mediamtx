// Package varint implements variable-length integers.
package varint

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

func bigEndianUint24(buf []byte) uint32 {
	_ = buf[2] // bounds check hint
	return uint32(buf[0])<<16 | uint32(buf[1])<<8 | uint32(buf[2])
}

func bigEndianPutUint24(buf []byte, v uint32) {
	_ = buf[2] // bounds check hint
	buf[0] = byte(v >> 16)
	buf[1] = byte(v >> 8)
	buf[2] = byte(v)
}

func bigEndianUint48(buf []byte) uint64 {
	return uint64(binary.BigEndian.Uint16(buf))<<32 | uint64(binary.BigEndian.Uint32(buf[2:]))
}

func bigEndianPutUint48(buf []byte, v uint64) {
	binary.BigEndian.PutUint16(buf, uint16(v>>32))
	binary.BigEndian.PutUint32(buf[2:], uint32(v))
}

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
			*v = Varint(binary.BigEndian.Uint16(buf) & 0x3FFF)
		case 4:
			*v = Varint(binary.BigEndian.Uint32(buf) & 0x3FFFFFFF)
		default: // 8
			*v = Varint(binary.BigEndian.Uint64(buf) & 0x3FFFFFFFFFFFFFFF)
		}
		return size, nil
	}

	if size == 1 {
		*v = Varint(b)
		return 1, nil
	}

	switch size { //nolint:dupl
	case 2:
		*v = Varint(binary.BigEndian.Uint16(buf) & 0x3FFF)
	case 3:
		*v = Varint(bigEndianUint24(buf) & 0x1FFFFF)
	case 4:
		*v = Varint(binary.BigEndian.Uint32(buf) & 0x0FFFFFFF)
	case 5:
		*v = Varint(b&0x07)<<32 | Varint(binary.BigEndian.Uint32(buf[1:]))
	case 6:
		*v = Varint(bigEndianUint48(buf) & 0x03FFFFFFFFFF)
	case 7:
		*v = Varint(b&0x01)<<48 | Varint(bigEndianUint48(buf[1:]))
	case 8:
		*v = Varint(binary.BigEndian.Uint64(buf) & 0x00FFFFFFFFFFFFFF)
	default: // 9
		*v = Varint(binary.BigEndian.Uint64(buf[1:]))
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
			binary.BigEndian.PutUint16(buf, uint16(v)|0x4000)
			return 2, nil
		case v < 1<<30:
			binary.BigEndian.PutUint32(buf, uint32(v)|0x80000000)
			return 4, nil
		default:
			binary.BigEndian.PutUint64(buf, uint64(v)|0xC000000000000000)
			return 8, nil
		}
	}

	switch {
	case v < 1<<7:
		buf[0] = byte(v)
		return 1, nil
	case v < 1<<14:
		binary.BigEndian.PutUint16(buf, uint16(v)|0x8000)
		return 2, nil
	case v < 1<<21:
		bigEndianPutUint24(buf, uint32(v)|0xC00000)
		return 3, nil
	case v < 1<<28:
		binary.BigEndian.PutUint32(buf, uint32(v)|0xE0000000)
		return 4, nil
	case v < 1<<35:
		buf[0] = 0xF0 | byte(v>>32)
		binary.BigEndian.PutUint32(buf[1:], uint32(v))
		return 5, nil
	case v < 1<<42:
		bigEndianPutUint48(buf, uint64(v)|0xF80000000000)
		return 6, nil
	case v < 1<<49 && ver != version.Draft17:
		buf[0] = 0xFC | byte(v>>48)
		bigEndianPutUint48(buf[1:], uint64(v))
		return 7, nil
	case v < 1<<56:
		binary.BigEndian.PutUint64(buf, uint64(v)|0xFE00000000000000)
		return 8, nil
	default:
		buf[0] = 0xFF
		binary.BigEndian.PutUint64(buf[1:], uint64(v))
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
