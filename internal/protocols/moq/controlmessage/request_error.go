package controlmessage

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeRequestError varint.Varint = 0x05

// RequestErrorCode is a code of REQUEST_ERROR.
// spec:
// - draft-16, section 13.4.2
// - draft-17, section 14.5.2
// - draft-18, section 15.10.2
// - draft-19/20, section 15.11.2
// - draft-21/22, section 16.11.2
type RequestErrorCode uint64

// spec:
// - draft-16, section 13.4.2
// - draft-17, section 14.5.2
// - draft-18, section 15.10.2
// - draft-19/20, section 15.11.2
// - draft-21/22, section 16.11.2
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
type RequestError struct {
	RequestID uint64 // draft-16 only
	Code      RequestErrorCode
	Reason    string
}

func (*RequestError) isMessage() {}

func (m RequestError) String() string {
	return fmt.Sprintf("REQUEST_ERROR code=%d reason=%s", m.Code, m.Reason)
}

func (m *RequestError) unmarshal(buf []byte, ver version.Version) error {
	if ver == version.Draft16 {
		var requestID varint.Varint
		n, err := requestID.Unmarshal(buf, ver)
		if err != nil {
			return err
		}
		buf = buf[n:]

		m.RequestID = uint64(requestID)
	}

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

	var l varint.Varint
	n, err = l.Unmarshal(buf, ver)
	if err != nil {
		return err
	}
	buf = buf[n:]

	if uint64(len(buf)) < uint64(l) {
		return fmt.Errorf("not enough bytes")
	}

	m.Reason = string(buf[:l])

	return nil
}

func (m RequestError) payloadSize(ver version.Version) int {
	n := varint.Varint(m.Code).MarshalSize(ver) + 1 +
		varint.Varint(len(m.Reason)).MarshalSize(ver) + len(m.Reason)

	if ver == version.Draft16 {
		n += varint.Varint(m.RequestID).MarshalSize(ver)
	}

	return n
}

func (m RequestError) marshalSize(ver version.Version) int {
	return marshalTypeAndPayloadSizeSize(typeRequestError, ver) + m.payloadSize(ver)
}

func (m RequestError) marshalTo(buf []byte, ver version.Version) (int, error) {
	var k int
	n, err := marshalTypeAndPayloadSize(typeRequestError, m.payloadSize(ver), buf, ver)
	if err != nil {
		return 0, err
	}

	if ver == version.Draft16 {
		k, err = varint.Varint(m.RequestID).MarshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		n += k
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
