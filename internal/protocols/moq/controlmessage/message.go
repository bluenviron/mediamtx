// Package controlmessage contains MoQ control messages.
package controlmessage

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

// Message is a control message.
// spec:
// - draft-16/17, section 9
// - draft-18/19/20, section 10
// - draft-21/22, section 9
type Message interface {
	// Marshal encodes the message to bytes.
	Marshal(ver version.Version) ([]byte, error)
	String() string

	isMessage()
	unmarshal(buf []byte, ver version.Version) error
}

// UnknownMessageTypeError is returned by Read when a message has a type that is not supported.
type UnknownMessageTypeError struct {
	Type    uint64
	Payload []byte
}

// Error implements the error interface.
func (e UnknownMessageTypeError) Error() string {
	return fmt.Sprintf("unknown message type: 0x%x", e.Type)
}

// Read reads a Message from a Reader.
func Read(r io.Reader, ver version.Version) (Message, error) {
	var t varint.Varint
	if err := t.Read(r, ver); err != nil {
		return nil, err
	}

	var lenBuf [2]byte
	_, err := io.ReadFull(r, lenBuf[:])
	if err != nil {
		return nil, err
	}
	length := binary.BigEndian.Uint16(lenBuf[:])

	payload := make([]byte, length)
	_, err = io.ReadFull(r, payload)
	if err != nil {
		return nil, err
	}

	var m Message

	switch t {
	case typeSetup:
		m = &Setup{}
	case typeClientSetup:
		m = &ClientSetup{}
	case typeServerSetup:
		m = &ServerSetup{}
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
	default:
		return nil, UnknownMessageTypeError{Type: uint64(t), Payload: payload}
	}

	err = m.unmarshal(payload, ver)
	if err != nil {
		return nil, err
	}

	return m, nil
}

func marshalTypeAndPayloadSizeSize(typ varint.Varint, ver version.Version) int {
	return typ.MarshalSize(ver) + 2
}

func marshalTypeAndPayloadSize(typ varint.Varint, payloadSize int, buf []byte, ver version.Version) (int, error) {
	if payloadSize > 0xFFFF {
		return 0, fmt.Errorf("payload too big: %d", payloadSize)
	}

	n, err := typ.MarshalTo(buf, ver)
	if err != nil {
		return 0, err
	}

	binary.BigEndian.PutUint16(buf[n:], uint16(payloadSize))
	n += 2

	return n, nil
}
