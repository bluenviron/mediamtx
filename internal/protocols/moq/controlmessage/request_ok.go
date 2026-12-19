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

const typeRequestOk varint.Varint = 0x07

// RequestOk is the REQUEST_OK control message.
// spec:
// - draft-17, section 9.6
// - draft-18/19/20, section 10.5
// - draft-21/22/23, section 9.3
type RequestOk struct {
	// Supported parameters:
	//   - LargestObject
	//   - Expires (since draft-17)
	//   - SubscriberPriority (draft-18/19 only)
	//   - GroupOrder (draft-18 only)
	//   - LocationFilter (draft-19 only)
	//   - SubgroupFilter (draft-19 only)
	//   - ObjectIDFilter (draft-19 only)
	//   - PriorityFilter (draft-19 only)
	//   - ObjectPropertyFilter (draft-19 only)
	Parameters parameter.Parameters

	TrackProperties property.Properties
}

func (RequestOk) String() string {
	return "REQUEST_OK"
}

func (m *RequestOk) unmarshal(buf []byte, ver version.Version) error {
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
		case *parameter.Expires, *parameter.LargestObject:
			continue
		case *parameter.SubscriberPriority:
			if ver == version.Draft18 || ver == version.Draft19 {
				continue
			}
		case *parameter.GroupOrder:
			if ver == version.Draft18 {
				continue
			}
		case *parameter.LocationFilter, *parameter.SubgroupFilter, *parameter.ObjectIDFilter,
			*parameter.PriorityFilter, *parameter.ObjectPropertyFilter:
			if ver == version.Draft19 {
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

func (m RequestOk) payloadSize(ver version.Version) int {
	return varint.Varint(len(m.Parameters)).MarshalSize(ver) +
		m.Parameters.MarshalSize(ver) +
		m.TrackProperties.MarshalSize(ver)
}

func (m RequestOk) marshalSize(ver version.Version) int {
	return marshalTypeAndPayloadSizeSize(typeRequestOk, m.payloadSize(ver), ver) + m.payloadSize(ver)
}

func (m RequestOk) marshalTo(buf []byte, ver version.Version) (int, error) {
	var k int
	n, err := marshalTypeAndPayloadSize(typeRequestOk, m.payloadSize(ver), buf, ver)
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
func (m RequestOk) Marshal(ver version.Version) ([]byte, error) {
	buf := make([]byte, m.marshalSize(ver))
	_, err := m.marshalTo(buf, ver)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
