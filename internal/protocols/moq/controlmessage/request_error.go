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

func (m *RequestError) unmarshal(buf []byte, versio version.Version) error {
	if versio == version.Draft16 {
		var requestID varint.Varint
		n, err := requestID.Unmarshal(buf)
		if err != nil {
			return err
		}
		buf = buf[n:]

		m.RequestID = uint64(requestID)
	}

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

	var l varint.Varint
	n, err = l.Unmarshal(buf)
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

func (m RequestError) payloadSize(versio version.Version) int {
	n := varint.Varint(m.Code).MarshalSize() + 1 +
		varint.Varint(len(m.Reason)).MarshalSize() + len(m.Reason)

	if versio == version.Draft16 {
		n += varint.Varint(m.RequestID).MarshalSize()
	}

	return n
}

func (m RequestError) marshalSize(versio version.Version) int {
	return marshalTypeAndPayloadSizeSize(typeRequestError) + m.payloadSize(versio)
}

func (m RequestError) marshalTo(buf []byte, versio version.Version) int {
	n := marshalTypeAndPayloadSize(typeRequestError, m.payloadSize(versio), buf)

	if versio == version.Draft16 {
		n += varint.Varint(m.RequestID).MarshalTo(buf[n:])
	}

	n += varint.Varint(m.Code).MarshalTo(buf[n:])
	buf[n] = 0x00
	n++
	n += varint.Varint(len(m.Reason)).MarshalTo(buf[n:])
	n += copy(buf[n:], m.Reason)
	return n
}

// Marshal implements Message.
func (m RequestError) Marshal(versio version.Version) []byte {
	buf := make([]byte, m.marshalSize(versio))
	m.marshalTo(buf, versio)
	return buf
}
