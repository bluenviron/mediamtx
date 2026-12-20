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

const (
	typeSubscribeNamespaceDraft17 varint.Varint = 0x11
	typeSubscribeNamespace        varint.Varint = 0x50 // since draft-18
)

func subscribeNamespaceType(ver version.Version) varint.Varint {
	if ver == version.Draft17 {
		return typeSubscribeNamespaceDraft17
	}
	return typeSubscribeNamespace
}

// SubscribeNamespaceOptions selects the messages requested by a SUBSCRIBE_NAMESPACE.
// spec: draft-17, section 9.20
type SubscribeNamespaceOptions uint64

// supported options.
const (
	SubscribeNamespaceOptionsPublish   SubscribeNamespaceOptions = 0x00
	SubscribeNamespaceOptionsNamespace SubscribeNamespaceOptions = 0x01
	SubscribeNamespaceOptionsBoth      SubscribeNamespaceOptions = 0x02
)

// SubscribeNamespace is the SUBSCRIBE_NAMESPACE control message.
// spec:
// - draft-17, section 9.20
// - draft-18/19, section 10.18
// - draft-20, section 10.19
// - draft-21/22, section 9.15
// - draft-23, section 9.14
type SubscribeNamespace struct {
	RequestID              uint64
	RequiredRequestIDDelta uint64 // draft-17 only
	NamespacePrefix        namespace.Namespace
	Options                SubscribeNamespaceOptions // draft-17 only

	// Supported parameters:
	//   - AuthorizationToken
	Parameters parameter.Parameters
}

func (m SubscribeNamespace) String() string {
	return fmt.Sprintf("SUBSCRIBE_NAMESPACE requestID=%d namespacePrefix=%s", m.RequestID, m.NamespacePrefix)
}

func (m *SubscribeNamespace) unmarshal(buf []byte, ver version.Version) error {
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

	n, err = m.NamespacePrefix.Unmarshal(buf, ver)
	if err != nil {
		return err
	}
	buf = buf[n:]

	if ver == version.Draft17 {
		var options varint.Varint
		n, err = options.Unmarshal(buf, ver)
		if err != nil {
			return err
		}
		buf = buf[n:]

		m.Options = SubscribeNamespaceOptions(options)
	}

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
		return fmt.Errorf("unexpected bytes after SUBSCRIBE_NAMESPACE parameters")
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

func (m SubscribeNamespace) payloadSize(ver version.Version) int {
	n := varint.Varint(m.RequestID).MarshalSize(ver)
	if ver == version.Draft17 {
		n += varint.Varint(m.RequiredRequestIDDelta).MarshalSize(ver) +
			varint.Varint(m.Options).MarshalSize(ver)
	}
	return n +
		m.NamespacePrefix.MarshalSize(ver) +
		varint.Varint(len(m.Parameters)).MarshalSize(ver) +
		m.Parameters.MarshalSize(ver)
}

func (m SubscribeNamespace) marshalSize(ver version.Version) int {
	return marshalTypeAndPayloadSizeSize(subscribeNamespaceType(ver), m.payloadSize(ver), ver) + m.payloadSize(ver)
}

func (m SubscribeNamespace) marshalTo(buf []byte, ver version.Version) (int, error) {
	var k int
	n, err := marshalTypeAndPayloadSize(subscribeNamespaceType(ver), m.payloadSize(ver), buf, ver)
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
	k, err = m.NamespacePrefix.MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}
	n += k
	if ver == version.Draft17 {
		k, err = varint.Varint(m.Options).MarshalTo(buf[n:], ver)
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

	return n, nil
}

// Marshal implements Message.
func (m SubscribeNamespace) Marshal(ver version.Version) ([]byte, error) {
	buf := make([]byte, m.marshalSize(ver))
	_, err := m.marshalTo(buf, ver)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
