// Package controlmessage contains MoQ control messages.
package controlmessage

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

// MaxBodySize is the local receive limit and conservative send limit.
// spec: draft-23, section 9.1.8
const MaxBodySize = 65535

// ErrFieldLengthExceeded reports a control message field exceeding its length limit.
var ErrFieldLengthExceeded = errors.New("field length exceeded")

func readBodySize(r io.Reader, versio version.Version) (int, error) {
	if versio >= version.Draft23 {
		var length varint.Varint
		if err := length.Read(r); err != nil {
			return 0, err
		}
		if length > MaxBodySize {
			return 0, fmt.Errorf("%w: control message body size %d", ErrFieldLengthExceeded, length)
		}
		return int(length), nil
	}

	var buf [2]byte
	if _, err := io.ReadFull(r, buf[:]); err != nil {
		return 0, err
	}
	return int(binary.BigEndian.Uint16(buf[:])), nil
}

// Read reads a Message from a Reader.
func Read(r io.Reader, versio version.Version) (Message, error) {
	var t varint.Varint
	if err := t.Read(r); err != nil {
		return nil, err
	}
	length, err := readBodySize(r, versio)
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}

	payload := make([]byte, length)
	if _, err = io.ReadFull(r, payload); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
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
	case typePublishDone:
		m = &PublishDone{}
	default:
		return nil, fmt.Errorf("unknown message type: 0x%x", t)
	}

	if err = m.unmarshal(payload, versio); err != nil {
		return nil, err
	}

	return m, nil
}

func marshalMessage(m Message, versio version.Version, bodySize int) []byte {
	typ := m.messageType()
	lengthSize := 2
	length := varint.Varint(bodySize)
	if versio >= version.Draft23 {
		lengthSize = length.MarshalSize()
	}

	buf := make([]byte, typ.MarshalSize()+lengthSize+bodySize)
	n := typ.MarshalTo(buf)
	if versio >= version.Draft23 {
		n += length.MarshalTo(buf[n:])
	} else {
		binary.BigEndian.PutUint16(buf[n:], uint16(bodySize))
		n += 2
	}
	m.marshalBodyTo(buf[n:], versio)
	return buf
}

// Marshal encodes a message after checking that its body fits the send limit.
func Marshal(m Message, versio version.Version) ([]byte, error) {
	bodySize := m.marshalBodySize(versio)
	if bodySize > MaxBodySize {
		return nil, fmt.Errorf("%w: control message body size %d", ErrFieldLengthExceeded, bodySize)
	}
	return marshalMessage(m, versio, bodySize), nil
}

func unmarshalParameters(p *parameter.Parameters, buf []byte, versio version.Version) (int, error) {
	var count varint.Varint
	n, err := count.Unmarshal(buf)
	if err != nil {
		return 0, err
	}
	if count > varint.Varint(len(buf)-n) {
		return 0, fmt.Errorf("invalid parameter count: %d", count)
	}
	consumed, err := p.Unmarshal(int(count), buf[n:], versio)
	return n + consumed, err
}

// Message is a control message.
// spec:
// - draft-16/17/21/22/23, section 9
// - draft-18/19/20, section 10
type Message interface {
	// Marshal encodes the message to bytes. Use the package-level Marshal to enforce the send limit.
	Marshal(version version.Version) []byte
	String() string

	messageType() varint.Varint
	unmarshal(buf []byte, version version.Version) error
	marshalBodySize(version version.Version) int
	marshalBodyTo(buf []byte, version version.Version)
}
