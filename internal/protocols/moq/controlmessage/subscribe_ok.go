package controlmessage

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/moqerrors"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeSubscribeOk varint.Varint = 0x04

// SubscribeOk is the SUBSCRIBE_OK control message.
// spec:
// - draft-17, section 9.9
// - draft-18/19/20, section 10.8
// - draft-21/22/23, section 9.7
type SubscribeOk struct {
	TrackAlias uint64

	// Supported parameters:
	//   - Expires
	//   - LargestObject
	Parameters parameter.Parameters

	TrackProperties property.Properties
}

func (m SubscribeOk) String() string {
	return fmt.Sprintf("SUBSCRIBE_OK trackAlias=%d", m.TrackAlias)
}

func (m *SubscribeOk) unmarshal(buf []byte, ver version.Version) error {
	var v varint.Varint
	n, err := v.Unmarshal(buf, ver)
	if err != nil {
		return err
	}
	buf = buf[n:]

	m.TrackAlias = uint64(v)

	var numParams varint.Varint
	n, err = numParams.Unmarshal(buf, ver)
	if err != nil {
		return err
	}
	buf = buf[n:]

	consumed, err := m.Parameters.Unmarshal(int(numParams), buf, ver)
	if err != nil {
		return err
	}
	buf = buf[consumed:]

	for _, p := range m.Parameters {
		switch p.(type) {
		case *parameter.Expires, *parameter.LargestObject:
		default:
			return &moqerrors.CodedError{
				Code: notAllowedCode(ver),
				Err:  fmt.Errorf("parameter %T is not allowed", p),
			}
		}
	}

	return m.TrackProperties.Unmarshal(buf, ver)
}

func (m SubscribeOk) payloadSize(ver version.Version) int {
	return varint.Varint(m.TrackAlias).MarshalSize(ver) +
		varint.Varint(len(m.Parameters)).MarshalSize(ver) +
		m.Parameters.MarshalSize(ver) +
		m.TrackProperties.MarshalSize(ver)
}

func (m SubscribeOk) marshalSize(ver version.Version) int {
	return marshalTypeAndPayloadSizeSize(typeSubscribeOk, m.payloadSize(ver), ver) + m.payloadSize(ver)
}

func (m SubscribeOk) marshalTo(buf []byte, ver version.Version) (int, error) {
	var k int
	n, err := marshalTypeAndPayloadSize(typeSubscribeOk, m.payloadSize(ver), buf, ver)
	if err != nil {
		return 0, err
	}

	k, err = varint.Varint(m.TrackAlias).MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}
	n += k
	k, err = varint.Varint(len(m.Parameters)).MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}
	n += k
	k, err = m.Parameters.MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}
	n += k
	k, err = m.TrackProperties.MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}
	n += k
	return n, nil
}

// Marshal implements Message.
func (m SubscribeOk) Marshal(ver version.Version) ([]byte, error) {
	buf := make([]byte, m.marshalSize(ver))
	_, err := m.marshalTo(buf, ver)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
