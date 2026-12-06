package controlmessage

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeRequestError varint.Varint = 0x05

// MaxReasonSize is the maximum reason phrase length in bytes. MediaMTX enforces it starting with draft-23.
// spec:
// - draft-16, section 1.4.3
// - draft-17/18/19/20, section 1.4.4
// - draft-21/22/23, section 8.5
const MaxReasonSize = 1024

func unmarshalReason(buf []byte, versio version.Version) (string, int, error) {
	var length varint.Varint
	n, err := length.Unmarshal(buf)
	if err != nil {
		return "", 0, err
	}
	if versio >= version.Draft23 && length > MaxReasonSize {
		return "", 0, fmt.Errorf("%w: reason phrase size %d", ErrFieldLengthExceeded, length)
	}
	if length > varint.Varint(len(buf)-n) {
		return "", 0, fmt.Errorf("not enough bytes for reason phrase")
	}
	end := n + int(length)
	return string(buf[n:end]), end, nil
}

// RequestErrorCode is a code of REQUEST_ERROR.
// spec:
// - draft-16, section 13.4.2
// - draft-17, section 14.5.2
// - draft-18, section 15.10.2
// - draft-19/20, section 15.11.2
// - draft-21/22, section 16.11.2
// - draft-23, section 12.3
type RequestErrorCode uint64

// Request error code values.
const (
	RequestErrorCodeUnauthorized RequestErrorCode = 0x01
	RequestErrorCodeNotSupported RequestErrorCode = 0x03
	RequestErrorCodeDoesNotExist RequestErrorCode = 0x10
	RequestErrorCodeUninterested RequestErrorCode = 0x20
)

// RequestError is the REQUEST_ERROR control message.
// spec:
// - draft-16, section 9.8
// - draft-17, section 9.7
// - draft-18/19/20, section 10.6.2
// - draft-21/22, section 9.4.2
// - draft-23, section 9.4.1
type RequestError struct {
	Code   RequestErrorCode
	Reason string
}

func (RequestError) messageType() varint.Varint { return typeRequestError }

func (m RequestError) String() string {
	return fmt.Sprintf("REQUEST_ERROR code=%d reason=%s", m.Code, m.Reason)
}

func (m *RequestError) unmarshal(buf []byte, versio version.Version) error {
	var code varint.Varint
	n, err := code.Unmarshal(buf)
	if err != nil {
		return err
	}
	buf = buf[n:]

	m.Code = RequestErrorCode(code)

	var retry varint.Varint
	n, err = retry.Unmarshal(buf)
	if err != nil {
		return err
	}
	buf = buf[n:]

	m.Reason, n, err = unmarshalReason(buf, versio)
	if err != nil || versio < version.Draft23 {
		return err
	}

	buf = buf[n:]
	var previousType varint.Varint
	for len(buf) > 0 {
		typ, _, consumed, detailErr := unmarshalKeyValue(buf, previousType)
		if detailErr != nil {
			return detailErr
		}
		previousType = typ
		buf = buf[consumed:]
	}
	return nil
}

func (m RequestError) marshalBodySize(_ version.Version) int {
	return varint.Varint(m.Code).MarshalSize() + 1 + varint.Varint(len(m.Reason)).MarshalSize() + len(m.Reason)
}

func (m RequestError) marshalBodyTo(buf []byte, _ version.Version) {
	n := varint.Varint(m.Code).MarshalTo(buf)
	buf[n] = 0x00
	n++
	n += varint.Varint(len(m.Reason)).MarshalTo(buf[n:])
	copy(buf[n:], m.Reason)
}

// Marshal implements Message.
func (m RequestError) Marshal(versio version.Version) []byte {
	return marshalMessage(&m, versio, m.marshalBodySize(versio))
}
