package controlmessage

import (
	"fmt"
	"math"

	moqerrors "github.com/bluenviron/mediamtx/internal/protocols/moq/errors"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeRequestError varint.Varint = 0x05

// MaxReasonSize is the maximum reason phrase length in bytes. MediaMTX enforces it starting with draft-23.
// spec:
// - draft-17/18/19/20, section 1.4.4
// - draft-21/22/23, section 8.5
const MaxReasonSize = 1024

func unmarshalReason(buf []byte, ver version.Version) (string, int, error) {
	var length varint.Varint
	n, err := length.Unmarshal(buf, ver)
	if err != nil {
		return "", 0, err
	}
	if ver >= version.Draft23 && length > MaxReasonSize {
		return "", 0, fmt.Errorf("%w: reason phrase size %d", moqerrors.ErrFieldLengthExceeded, length)
	}
	if length > varint.Varint(len(buf)-n) {
		return "", 0, fmt.Errorf("not enough bytes for reason phrase")
	}
	end := n + int(length)
	return string(buf[n:end]), end, nil
}

func skipKeyValues(buf []byte, ver version.Version) error {
	var previousType varint.Varint
	for len(buf) > 0 {
		var delta varint.Varint
		n, err := delta.Unmarshal(buf, ver)
		if err != nil {
			return err
		}
		if delta > math.MaxUint64-previousType {
			return fmt.Errorf("key-value type overflow")
		}
		previousType += delta
		buf = buf[n:]

		var valueOrLength varint.Varint
		n, err = valueOrLength.Unmarshal(buf, ver)
		if err != nil {
			return err
		}
		buf = buf[n:]

		if previousType%2 == 0 {
			continue
		}
		if valueOrLength > MaxBodySize {
			return fmt.Errorf("%w: key-value field size %d", moqerrors.ErrFieldLengthExceeded, valueOrLength)
		}
		if valueOrLength > varint.Varint(len(buf)) {
			return fmt.Errorf("not enough bytes for key-value field")
		}
		buf = buf[valueOrLength:]
	}
	return nil
}

// RequestErrorCode is a code of REQUEST_ERROR.
// spec:
// - draft-17, section 14.5.2
// - draft-18, section 15.10.2
// - draft-19/20, section 15.11.2
// - draft-21/22, section 16.11.2
// - draft-23, section 12.3
type RequestErrorCode uint64

// spec:
// - draft-17, section 14.5.2
// - draft-18, section 15.10.2
// - draft-19/20, section 15.11.2
// - draft-21/22, section 16.11.2
// - draft-23, section 12.3
const (
	RequestErrorCodeUnauthorized RequestErrorCode = 0x01
	RequestErrorCodeNotSupported RequestErrorCode = 0x03
	RequestErrorCodeDoesNotExist RequestErrorCode = 0x10
	RequestErrorCodeUninterested RequestErrorCode = 0x20
)

// RequestError is the REQUEST_ERROR control message.
// spec:
// - draft-17, section 9.7
// - draft-18/19/20, section 10.6.2
// - draft-21/22, section 9.4.2
// - draft-23, section 9.4.1
type RequestError struct {
	Code   RequestErrorCode
	Reason string
}

func (m RequestError) String() string {
	return fmt.Sprintf("REQUEST_ERROR code=%d reason=%s", m.Code, m.Reason)
}

func (m *RequestError) unmarshal(buf []byte, ver version.Version) error {
	var code varint.Varint
	n, err := code.Unmarshal(buf, ver)
	if err != nil {
		return err
	}
	buf = buf[n:]

	m.Code = RequestErrorCode(code)

	var retry varint.Varint
	n, err = retry.Unmarshal(buf, ver)
	if err != nil {
		return err
	}
	buf = buf[n:]

	m.Reason, n, err = unmarshalReason(buf, ver)
	if err != nil || ver < version.Draft23 {
		return err
	}

	return skipKeyValues(buf[n:], ver)
}

func (m RequestError) payloadSize(ver version.Version) int {
	return varint.Varint(m.Code).MarshalSize(ver) + 1 +
		varint.Varint(len(m.Reason)).MarshalSize(ver) + len(m.Reason)
}

func (m RequestError) marshalSize(ver version.Version) int {
	return marshalTypeAndPayloadSizeSize(typeRequestError, m.payloadSize(ver), ver) + m.payloadSize(ver)
}

func (m RequestError) marshalTo(buf []byte, ver version.Version) (int, error) {
	var k int
	n, err := marshalTypeAndPayloadSize(typeRequestError, m.payloadSize(ver), buf, ver)
	if err != nil {
		return 0, err
	}

	k, err = varint.Varint(m.Code).MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}
	n += k
	buf[n] = 0x00
	n++
	k, err = varint.Varint(len(m.Reason)).MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}
	n += k
	n += copy(buf[n:], m.Reason)
	return n, nil
}

// Marshal implements Message.
func (m RequestError) Marshal(ver version.Version) ([]byte, error) {
	buf := make([]byte, m.marshalSize(ver))
	_, err := m.marshalTo(buf, ver)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
