//nolint:dupl
package controlmessage

import (
	"fmt"

	moqerrors "github.com/bluenviron/mediamtx/internal/protocols/moq/errors"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typePublishOk varint.Varint = 0x1E

// PublishOk is the standalone PUBLISH_OK control message in drafts 16 and 17.
// Drafts 18 and later use RequestOk instead.
// spec:
// - draft-16, section 9.14
// - draft-17, section 9.12
type PublishOk struct {
	// draft-16 only
	RequestID uint64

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
	if ver == version.Draft16 {
		var requestID varint.Varint
		n, err := requestID.Unmarshal(buf, ver)
		if err != nil {
			return err
		}
		buf = buf[n:]

		m.RequestID = uint64(requestID)
	}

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

	if ver != version.Draft16 {
		for _, p := range m.Parameters {
			switch p.(type) {
			case *parameter.Expires, *parameter.SubscriberPriority, *parameter.GroupOrder:
				if ver == version.Draft17 {
					continue
				}
			}
			return &moqerrors.ProtocolViolationError{Err: fmt.Errorf("parameter %T is not allowed", p)}
		}
	}

	return m.TrackProperties.Unmarshal(buf, ver)
}

func (m PublishOk) payloadSize(ver version.Version) int {
	n := varint.Varint(len(m.Parameters)).MarshalSize(ver) +
		m.Parameters.MarshalSize(ver) +
		m.TrackProperties.MarshalSize(ver)

	if ver == version.Draft16 {
		n += varint.Varint(m.RequestID).MarshalSize(ver)
	}

	return n
}

func (m PublishOk) marshalSize(ver version.Version) int {
	return marshalTypeAndPayloadSizeSize(typePublishOk, ver) + m.payloadSize(ver)
}

func (m PublishOk) marshalTo(buf []byte, ver version.Version) (int, error) {
	var k int
	n, err := marshalTypeAndPayloadSize(typePublishOk, m.payloadSize(ver), buf, ver)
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
