package controlmessage

import (
	"fmt"
	"math"
	"strings"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/moqerrors"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/namespace"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeRequestError varint.Varint = 0x05

// spec: draft-23, section 16.11
const requestErrorDetailRedirect = 0x01

// maxReasonSize is the maximum reason phrase length in bytes.
// spec:
// - draft-17/18/19/20, section 1.4.4
// - draft-21/22/23, section 8.5
const maxReasonSize = 1024

func unmarshalReason(buf []byte, ver version.Version) (string, int, error) {
	var length varint.Varint
	n, err := length.Unmarshal(buf, ver)
	if err != nil {
		return "", 0, err
	}
	if length > maxReasonSize {
		code := moqerrors.CodeProtocolViolation
		if ver >= version.Draft23 {
			code = moqerrors.CodeFieldLengthExceeded
		}
		return "", 0, &moqerrors.CodedError{
			Code: code,
			Err:  fmt.Errorf("field length exceeded: reason phrase size %d", length),
		}
	}
	if length > varint.Varint(len(buf)-n) {
		return "", 0, fmt.Errorf("not enough bytes for reason phrase")
	}
	end := n + int(length)
	return string(buf[n:end]), end, nil
}

func unmarshalRedirectString(buf []byte, ver version.Version) (string, int, error) {
	var length varint.Varint
	n, err := length.Unmarshal(buf, ver)
	if err != nil {
		return "", 0, err
	}
	if length > varint.Varint(len(buf)-n) {
		return "", 0, fmt.Errorf("not enough bytes for redirect field")
	}
	end := n + int(length)
	return string(buf[n:end]), end, nil
}

func marshalRedirectString(buf []byte, value string, ver version.Version) (int, error) {
	n, err := varint.Varint(len(value)).MarshalTo(buf, ver)
	if err != nil {
		return 0, err
	}
	return n + copy(buf[n:], value), nil
}

// RequestErrorCode is a code of REQUEST_ERROR.
// spec:
// - draft-17, section 14.5.2
// - draft-18, section 15.10.2
// - draft-19/20, section 15.11.2
// - draft-21/22, section 16.11.2
// - draft-23, section 12.3
type RequestErrorCode uint64

// supported codes.
const (
	RequestErrorCodeUnauthorized         RequestErrorCode = 0x01
	RequestErrorCodeNotSupported         RequestErrorCode = 0x03
	RequestErrorCodeDoesNotExist         RequestErrorCode = 0x10
	RequestErrorCodeUninterested         RequestErrorCode = 0x20
	RequestErrorCodeUnsupportedExtension RequestErrorCode = 0x33
	RequestErrorCodeRedirect             RequestErrorCode = 0x34
)

// RequestErrorRedirect is the target of a REDIRECT error detail.
// spec: draft-23, section 9.4.2.1
type RequestErrorRedirect struct {
	ConnectURI string
	Namespace  namespace.Namespace
	TrackName  string
}

func (r *RequestErrorRedirect) unmarshal(buf []byte, ver version.Version) error {
	uri, n, err := unmarshalRedirectString(buf, ver)
	if err != nil {
		return err
	}
	buf = buf[n:]

	n, err = r.Namespace.Unmarshal(buf, ver)
	if err != nil {
		return err
	}
	buf = buf[n:]

	trackName, n, err := unmarshalRedirectString(buf, ver)
	if err != nil {
		return err
	}
	if n != len(buf) {
		return fmt.Errorf("unexpected bytes after redirect track name")
	}

	r.ConnectURI = uri
	r.TrackName = trackName
	return nil
}

func (r RequestErrorRedirect) payloadSize(ver version.Version) int {
	return varint.Varint(len(r.ConnectURI)).MarshalSize(ver) + len(r.ConnectURI) +
		r.Namespace.MarshalSize(ver) + varint.Varint(len(r.TrackName)).MarshalSize(ver) + len(r.TrackName)
}

func (r RequestErrorRedirect) marshalSize(ver version.Version) int {
	size := r.payloadSize(ver)
	return varint.Varint(requestErrorDetailRedirect).MarshalSize(ver) + varint.Varint(size).MarshalSize(ver) + size
}

func (r RequestErrorRedirect) marshalTo(buf []byte, ver version.Version) (int, error) {
	n, err := varint.Varint(requestErrorDetailRedirect).MarshalTo(buf, ver)
	if err != nil {
		return 0, err
	}
	k, err := varint.Varint(r.payloadSize(ver)).MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}
	n += k
	k, err = marshalRedirectString(buf[n:], r.ConnectURI, ver)
	if err != nil {
		return 0, err
	}
	n += k
	k, err = r.Namespace.MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}
	n += k
	k, err = marshalRedirectString(buf[n:], r.TrackName, ver)
	if err != nil {
		return 0, err
	}
	return n + k, nil
}

// RequestError is the REQUEST_ERROR control message.
// spec:
// - draft-17, section 9.7
// - draft-18/19/20, section 10.6.2
// - draft-21/22, section 9.4.2
// - draft-23, section 9.4.1
type RequestError struct {
	Code     RequestErrorCode
	Reason   string
	Redirect *RequestErrorRedirect // draft-23 only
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
	if err != nil {
		return err
	}

	if ver < version.Draft23 {
		return nil
	}

	buf = buf[n:]
	var detailType varint.Varint
	for len(buf) > 0 {
		var delta varint.Varint
		n, err = delta.Unmarshal(buf, ver)
		if err != nil {
			return err
		}
		if delta > math.MaxUint64-detailType {
			return &moqerrors.CodedError{
				Code: moqerrors.CodeDeltaEncodingOverflow,
				Err:  fmt.Errorf("key-value type overflow"),
			}
		}
		detailType += delta
		buf = buf[n:]

		var valueOrLength varint.Varint
		n, err = valueOrLength.Unmarshal(buf, ver)
		if err != nil {
			return err
		}
		buf = buf[n:]

		if detailType%2 == 0 {
			continue
		}

		if valueOrLength > maxBodySize {
			return &moqerrors.CodedError{
				Code: moqerrors.CodeFieldLengthExceeded,
				Err:  fmt.Errorf("field length exceeded: key-value field size %d", valueOrLength),
			}
		}
		if valueOrLength > varint.Varint(len(buf)) {
			return fmt.Errorf("not enough bytes for key-value field")
		}
		if detailType == requestErrorDetailRedirect && m.Code == RequestErrorCodeRedirect {
			var redirect RequestErrorRedirect
			err = redirect.unmarshal(buf[:valueOrLength], ver)
			if err != nil {
				return &moqerrors.CodedError{
					Code: moqerrors.CodeMalformedKeyValue,
					Err:  fmt.Errorf("invalid redirect detail: %w", err),
				}
			}
			m.Redirect = &redirect
		}
		buf = buf[valueOrLength:]
	}
	if m.Code == RequestErrorCodeRedirect && m.Redirect == nil {
		return &moqerrors.CodedError{
			Code: moqerrors.CodeMalformedMessage,
			Err:  fmt.Errorf("missing redirect detail"),
		}
	}

	return nil
}

func (m RequestError) payloadSize(ver version.Version) int {
	size := varint.Varint(m.Code).MarshalSize(ver) + 1 +
		varint.Varint(len(m.Reason)).MarshalSize(ver) + len(m.Reason)
	if ver >= version.Draft23 && m.Redirect != nil {
		size += m.Redirect.marshalSize(ver)
	}
	return size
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
	if ver >= version.Draft23 && m.Redirect != nil {
		k, err = m.Redirect.marshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		n += k
	}
	return n, nil
}

// Marshal implements Message.
func (m RequestError) Marshal(ver version.Version) ([]byte, error) {
	m.Reason = strings.ToValidUTF8(m.Reason[:min(len(m.Reason), maxReasonSize)], "")
	buf := make([]byte, m.marshalSize(ver))
	_, err := m.marshalTo(buf, ver)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
