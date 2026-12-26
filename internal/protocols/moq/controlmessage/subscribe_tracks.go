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

const typeSubscribeTracks varint.Varint = 0x51

// SubscribeTracks is the SUBSCRIBE_TRACKS control message (since draft-18).
// spec:
// - draft-18/19, section 10.19
// - draft-20, section 10.20
// - draft-21/22, section 9.18
// - draft-23, section 9.17
type SubscribeTracks struct {
	RequestID       uint64
	NamespacePrefix namespace.Namespace

	// Supported parameters:
	//   - AuthorizationToken
	//   - SubscriberPriority (since draft-19)
	//   - LocationFilter (since draft-19)
	//   - GroupOrder (since draft-19)
	//   - SubgroupFilter (since draft-19)
	//   - ObjectIDFilter (since draft-19)
	//   - PriorityFilter (since draft-19)
	//   - ObjectPropertyFilter (since draft-19)
	//   - TrackPropertyFilter (since draft-19)
	//   - FillParameters (since draft-20)
	//   - IncludeProperties (since draft-20)
	//   - Paused (since draft-23)
	Parameters parameter.Parameters
}

func (m SubscribeTracks) String() string {
	return fmt.Sprintf("SUBSCRIBE_TRACKS requestID=%d namespacePrefix=%s", m.RequestID, m.NamespacePrefix)
}

func (m *SubscribeTracks) unmarshal(buf []byte, ver version.Version) error {
	var requestID varint.Varint
	n, err := requestID.Unmarshal(buf, ver)
	if err != nil {
		return err
	}
	buf = buf[n:]

	m.RequestID = uint64(requestID)

	n, err = m.NamespacePrefix.Unmarshal(buf, ver)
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
		return fmt.Errorf("unexpected bytes after SUBSCRIBE_TRACKS parameters")
	}

	for _, p := range m.Parameters {
		switch p.(type) {
		case *parameter.AuthorizationToken, *parameter.Paused:
			continue
		case *parameter.SubscriberPriority, *parameter.LocationFilter, *parameter.GroupOrder,
			*parameter.SubgroupFilter, *parameter.ObjectIDFilter, *parameter.PriorityFilter,
			*parameter.ObjectPropertyFilter, *parameter.TrackPropertyFilter:
			if ver >= version.Draft19 {
				continue
			}
		case *parameter.FillParameters, *parameter.IncludeProperties:
			if ver >= version.Draft20 {
				continue
			}
		}
		return &moqerrors.CodedError{
			Code: notAllowedCode(ver),
			Err:  fmt.Errorf("parameter %T is not allowed", p),
		}
	}

	return nil
}

func (m SubscribeTracks) payloadSize(ver version.Version) int {
	return varint.Varint(m.RequestID).MarshalSize(ver) +
		m.NamespacePrefix.MarshalSize(ver) +
		varint.Varint(len(m.Parameters)).MarshalSize(ver) +
		m.Parameters.MarshalSize(ver)
}

func (m SubscribeTracks) marshalSize(ver version.Version) int {
	return marshalTypeAndPayloadSizeSize(typeSubscribeTracks, m.payloadSize(ver), ver) + m.payloadSize(ver)
}

func (m SubscribeTracks) marshalTo(buf []byte, ver version.Version) (int, error) {
	var k int
	n, err := marshalTypeAndPayloadSize(typeSubscribeTracks, m.payloadSize(ver), buf, ver)
	if err != nil {
		return 0, err
	}

	k, err = varint.Varint(m.RequestID).MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}
	n += k
	k, err = m.NamespacePrefix.MarshalTo(buf[n:], ver)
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
func (m SubscribeTracks) Marshal(ver version.Version) ([]byte, error) {
	buf := make([]byte, m.marshalSize(ver))
	_, err := m.marshalTo(buf, ver)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
