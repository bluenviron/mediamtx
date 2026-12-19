//nolint:dupl
package controlmessage

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/moqerrors"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typePublishOk varint.Varint = 0x1E

// PublishOk is the standalone PUBLISH_OK control message in draft-17.
// Drafts 18 and later use RequestOk instead.
// spec: draft-17, section 9.12
type PublishOk struct {
	// Supported parameters:
	//   - Expires
	//   - SubscriberPriority
	//   - GroupOrder
	Parameters parameter.Parameters

	TrackProperties property.Properties
}

func (PublishOk) String() string {
	return "PUBLISH_OK"
}

func (m *PublishOk) unmarshal(buf []byte, ver version.Version) error {
	var numParams varint.Varint
	n, err := numParams.Unmarshal(buf, ver)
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
		case *parameter.Expires, *parameter.SubscriberPriority, *parameter.GroupOrder:
			if ver == version.Draft17 {
				continue
			}
		}
		return &moqerrors.CodedError{
			Code: notAllowedCode(ver),
			Err:  fmt.Errorf("parameter %T is not allowed", p),
		}
	}

	return m.TrackProperties.Unmarshal(buf, ver)
}

func (m PublishOk) payloadSize(ver version.Version) int {
	return varint.Varint(len(m.Parameters)).MarshalSize(ver) +
		m.Parameters.MarshalSize(ver) +
		m.TrackProperties.MarshalSize(ver)
}

func (m PublishOk) marshalSize(ver version.Version) int {
	return marshalTypeAndPayloadSizeSize(typePublishOk, m.payloadSize(ver), ver) + m.payloadSize(ver)
}

func (m PublishOk) marshalTo(buf []byte, ver version.Version) (int, error) {
	var k int
	n, err := marshalTypeAndPayloadSize(typePublishOk, m.payloadSize(ver), buf, ver)
	if err != nil {
		return 0, err
	}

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
func (m PublishOk) Marshal(ver version.Version) ([]byte, error) {
	buf := make([]byte, m.marshalSize(ver))
	_, err := m.marshalTo(buf, ver)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
