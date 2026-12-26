//nolint:dupl
package controlmessage

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/moqerrors"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/namespace"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typePublishNamespace varint.Varint = 0x06

// PublishNamespace is the PUBLISH_NAMESPACE control message.
// spec:
// - draft-17, section 9.17
// - draft-18/19, section 10.15
// - draft-20, section 10.16
// - draft-21/22, section 9.14
// - draft-23, section 9.13
type PublishNamespace struct {
	RequestID              uint64
	RequiredRequestIDDelta uint64 // draft-17 only

	// this is a namespace prefix since draft-22
	Namespace namespace.Namespace

	// Supported parameters:
	//   - AuthorizationToken
	Parameters parameter.Parameters
}

func (m PublishNamespace) String() string {
	return fmt.Sprintf("PUBLISH_NAMESPACE requestID=%d namespace=%s", m.RequestID, m.Namespace)
}

func (m *PublishNamespace) unmarshal(buf []byte, ver version.Version) error {
	var requestID varint.Varint
	n, err := requestID.Unmarshal(buf, ver)
	if err != nil {
		return err
	}
	buf = buf[n:]

	m.RequestID = uint64(requestID)

	if ver == version.Draft17 {
		var delta varint.Varint
		n, err = delta.Unmarshal(buf, ver)
		if err != nil {
			return err
		}
		buf = buf[n:]

		err = checkRequiredRequestIDDelta(m.RequestID, uint64(delta))
		if err != nil {
			return err
		}

		m.RequiredRequestIDDelta = uint64(delta)
	}

	n, err = m.Namespace.Unmarshal(buf, ver)
	if err != nil {
		return err
	}
	buf = buf[n:]

	var paramCount varint.Varint
	n, err = paramCount.Unmarshal(buf, ver)
	if err != nil {
		return err
	}
	buf = buf[n:]

	n, err = m.Parameters.Unmarshal(int(paramCount), buf, ver)
	if err != nil {
		return err
	}

	if n != len(buf) {
		return fmt.Errorf("unexpected bytes after PUBLISH_NAMESPACE parameters")
	}

	for _, p := range m.Parameters {
		if _, ok := p.(*parameter.AuthorizationToken); !ok {
			return &moqerrors.CodedError{
				Code: notAllowedCode(ver),
				Err:  fmt.Errorf("parameter %T is not allowed", p),
			}
		}
	}

	return nil
}

func (m PublishNamespace) payloadSize(ver version.Version) int {
	n := varint.Varint(m.RequestID).MarshalSize(ver)
	if ver == version.Draft17 {
		n += varint.Varint(m.RequiredRequestIDDelta).MarshalSize(ver)
	}
	return n +
		m.Namespace.MarshalSize(ver) +
		varint.Varint(len(m.Parameters)).MarshalSize(ver) +
		m.Parameters.MarshalSize(ver)
}

func (m PublishNamespace) marshalSize(ver version.Version) int {
	return marshalTypeAndPayloadSizeSize(typePublishNamespace, m.payloadSize(ver), ver) + m.payloadSize(ver)
}

func (m PublishNamespace) marshalTo(buf []byte, ver version.Version) (int, error) {
	var k int
	n, err := marshalTypeAndPayloadSize(typePublishNamespace, m.payloadSize(ver), buf, ver)
	if err != nil {
		return 0, err
	}

	k, err = varint.Varint(m.RequestID).MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}
	n += k
	if ver == version.Draft17 {
		k, err = varint.Varint(m.RequiredRequestIDDelta).MarshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		n += k
	}
	k, err = m.Namespace.MarshalTo(buf[n:], ver)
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

	return n, nil
}

// Marshal implements Message.
func (m PublishNamespace) Marshal(ver version.Version) ([]byte, error) {
	buf := make([]byte, m.marshalSize(ver))
	_, err := m.marshalTo(buf, ver)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
