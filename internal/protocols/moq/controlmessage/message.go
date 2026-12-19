// Package controlmessage contains MoQ control messages.
package controlmessage

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/moqerrors"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

// spec: draft-23, section 9.1.8
const maxBodySize = 65535

func notAllowedCode(ver version.Version) moqerrors.Code {
	if ver >= version.Draft23 {
		return moqerrors.CodeInvalidParameter
	}
	return moqerrors.CodeProtocolViolation
}

// Message is a control message.
// spec:
// - draft-17, section 9
// - draft-18/19/20, section 10
// - draft-21/22/23, section 9
type Message interface {
	// Marshal encodes the message to bytes.
	Marshal(ver version.Version) ([]byte, error)
	String() string

	unmarshal(buf []byte, ver version.Version) error
}

// Read reads a Message from a Reader.
func Read(r io.Reader, ver version.Version) (Message, error) {
	var t varint.Varint
	if err := t.Read(r, ver); err != nil {
		return nil, err
	}

	var length int
	if ver >= version.Draft23 {
		var size varint.Varint
		if err := size.Read(r, ver); err != nil {
			return nil, err
		}
		if size > maxBodySize {
			return nil, &moqerrors.CodedError{
				Code: moqerrors.CodeFieldLengthExceeded,
				Err:  fmt.Errorf("field length exceeded: control message body size %d", size),
			}
		}
		length = int(size)
	} else {
		var buf [2]byte
		if _, err := io.ReadFull(r, buf[:]); err != nil {
			return nil, err
		}
		length = int(binary.BigEndian.Uint16(buf[:]))
	}

	payload := make([]byte, length)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, err
	}

	var m Message

	switch t {
	case subscribeNamespaceType(ver):
		m = &SubscribeNamespace{}
	case typePublishNamespace:
		m = &PublishNamespace{}
	case typeTrackStatus:
		m = &TrackStatus{}
	case typeFetch:
		m = &Fetch{}
	case typeSubscribeTracks:
		if ver < version.Draft18 {
			return nil, fmt.Errorf("unknown message type: 0x%x", t)
		}
		m = &SubscribeTracks{}
	case typeSetup:
		m = &Setup{}
	case typeSubscribe:
		m = &Subscribe{}
	case typeSubscribeOk:
		m = &SubscribeOk{}
	case typeRequestError:
		m = &RequestError{}
	case typePublish:
		m = &Publish{}
	case typePublishOk:
		m = &PublishOk{}
	case typePublishDone:
		m = &PublishDone{}
	case typeRequestOk:
		m = &RequestOk{}
	case typePublishStateNotify:
		m = &PublishStateNotify{}
	default:
		return nil, fmt.Errorf("unknown message type: 0x%x", t)
	}

	if err := m.unmarshal(payload, ver); err != nil {
		return nil, err
	}

	return m, nil
}

func payloadSizeSize(payloadSize int, ver version.Version) int {
	if ver >= version.Draft23 {
		return varint.Varint(payloadSize).MarshalSize(ver)
	}
	return 2
}

func marshalTypeAndPayloadSizeSize(typ varint.Varint, payloadSize int, ver version.Version) int {
	return typ.MarshalSize(ver) + payloadSizeSize(payloadSize, ver)
}

func marshalTypeAndPayloadSize(typ varint.Varint, payloadSize int, buf []byte, ver version.Version) (int, error) {
	if payloadSize > maxBodySize {
		var code moqerrors.Code
		if ver >= version.Draft23 {
			code = moqerrors.CodeFieldLengthExceeded
		}
		return 0, &moqerrors.CodedError{
			Code: code,
			Err:  fmt.Errorf("field length exceeded: control message body size %d", payloadSize),
		}
	}

	n, err := typ.MarshalTo(buf, ver)
	if err != nil {
		return 0, err
	}

	if ver >= version.Draft23 {
		k, sizeErr := varint.Varint(payloadSize).MarshalTo(buf[n:], ver)
		if sizeErr != nil {
			return 0, sizeErr
		}
		return n + k, nil
	}

	binary.BigEndian.PutUint16(buf[n:], uint16(payloadSize))
	return n + 2, nil
}
