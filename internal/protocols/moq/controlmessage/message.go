// Package controlmessage contains MoQ control messages.
package controlmessage

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	moqerrors "github.com/bluenviron/mediamtx/internal/protocols/moq/errors"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

// MaxBodySize is the local receive limit and conservative send limit.
// spec: draft-23, section 9.1.8
const MaxBodySize = 65535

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

func readBodySize(r io.Reader, ver version.Version) (int, error) {
	if ver >= version.Draft23 {
		var length varint.Varint
		if err := length.Read(r, ver); err != nil {
			return 0, err
		}
		if length > MaxBodySize {
			return 0, fmt.Errorf("%w: control message body size %d", moqerrors.ErrFieldLengthExceeded, length)
		}
		return int(length), nil
	}

	var buf [2]byte
	if _, err := io.ReadFull(r, buf[:]); err != nil {
		return 0, err
	}
	return int(binary.BigEndian.Uint16(buf[:])), nil
}

func toUnexpectedEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// Read reads a Message from a Reader.
func Read(r io.Reader, ver version.Version) (Message, error) {
	var t varint.Varint
	if err := t.Read(r, ver); err != nil {
		return nil, err
	}

	length, err := readBodySize(r, ver)
	if err != nil {
		return nil, toUnexpectedEOF(err)
	}

	payload := make([]byte, length)
	_, err = io.ReadFull(r, payload)
	if err != nil {
		return nil, toUnexpectedEOF(err)
	}

	var m Message

	switch t {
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
	case typeRequestOk:
		m = &RequestOk{}
	case typePublishStateNotify:
		m = &PublishStateNotify{}
	case typePublishDone:
		m = &PublishDone{}
	default:
		return nil, fmt.Errorf("unknown message type: 0x%x", t)
	}

	err = m.unmarshal(payload, ver)
	if err != nil {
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
	if payloadSize > MaxBodySize {
		return 0, fmt.Errorf("%w: control message body size %d", moqerrors.ErrFieldLengthExceeded, payloadSize)
	}

	n, err := typ.MarshalTo(buf, ver)
	if err != nil {
		return 0, err
	}

	if ver >= version.Draft23 {
		k, err := varint.Varint(payloadSize).MarshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		return n + k, nil
	}

	binary.BigEndian.PutUint16(buf[n:], uint16(payloadSize))
	return n + 2, nil
}
