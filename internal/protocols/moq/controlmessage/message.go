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

// ErrUnsupportedRequest reports a valid request for a feature not implemented by the live flow.
var ErrUnsupportedRequest = errors.New("unsupported request")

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

func readMessage(t varint.Varint, versio version.Version) Message {
	switch t {
	case typeSetup:
		return &Setup{}
	case typeClientSetup:
		return &ClientSetup{}
	case typeServerSetup:
		return &ServerSetup{}
	case typeSubscribe:
		return &Subscribe{}
	case typeSubscribeOk:
		return &SubscribeOk{}
	case typeRequestError:
		return &RequestError{}
	case typePublish:
		return &Publish{}
	case typePublishOk:
		return &PublishOk{}
	case typeRequestOk:
		return &RequestOk{}
	case typePublishStateNotify:
		return &PublishStateNotify{}
	case typePublishDone:
		if versio >= version.Draft23 {
			return &PublishDone{}
		}
	}
	return nil
}

func validateLiveRequest(m Message, versio version.Version) error {
	if versio < version.Draft23 {
		return nil
	}

	var params parameter.Parameters
	switch m := m.(type) {
	case *Publish:
		params = m.Parameters
	case *Subscribe:
		params = m.Parameters
	}

	for _, param := range params {
		switch param := param.(type) {
		case *parameter.Paused:
			if param.Value {
				return fmt.Errorf("%w: PAUSED", ErrUnsupportedRequest)
			}
		case *parameter.FillParameters:
			return fmt.Errorf("%w: FILL_PARAMETERS", ErrUnsupportedRequest)
		}
	}
	return nil
}

// Read reads a Message from a Reader. If a valid request asks for an unsupported
// feature, Read returns the decoded request alongside ErrUnsupportedRequest.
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

	m := readMessage(t, versio)
	if m == nil {
		return nil, fmt.Errorf("unknown message type: 0x%x", t)
	}
	if err = m.unmarshal(payload, versio); err != nil {
		return nil, err
	}
	return m, validateLiveRequest(m, versio)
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
