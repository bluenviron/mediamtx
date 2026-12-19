package controlmessage

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/moqerrors"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typePublishStateNotify varint.Varint = 0x22

// PublishStateNotify is a unilateral publisher notification in drafts 20 and later.
// spec:
// - draft-20, section 10.10
// - draft-21/22/23, section 9.10
type PublishStateNotify struct {
	// Supported parameters:
	//   - LargestObject
	//   - LocationFilter
	//   - Paused (since draft-23)
	Parameters parameter.Parameters
}

func (PublishStateNotify) String() string {
	return "PUBLISH_STATE_NOTIFY"
}

func (m *PublishStateNotify) unmarshal(buf []byte, ver version.Version) error {
	var count varint.Varint
	n, err := count.Unmarshal(buf, ver)
	if err != nil {
		return err
	}
	consumed, err := m.Parameters.Unmarshal(int(count), buf[n:], ver)
	if err != nil {
		return err
	}
	if n+consumed != len(buf) {
		return fmt.Errorf("unexpected bytes after PUBLISH_STATE_NOTIFY parameters")
	}

	for _, p := range m.Parameters {
		switch p.(type) {
		case *parameter.Paused:
			continue
		case *parameter.LargestObject, *parameter.LocationFilter:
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

func (m PublishStateNotify) marshalSize(ver version.Version) int {
	payloadSize := varint.Varint(len(m.Parameters)).MarshalSize(ver) + m.Parameters.MarshalSize(ver)

	return marshalTypeAndPayloadSizeSize(typePublishStateNotify, payloadSize, ver) + payloadSize
}

func (m PublishStateNotify) marshalTo(buf []byte, ver version.Version) (int, error) {
	var k int
	payloadSize := varint.Varint(len(m.Parameters)).MarshalSize(ver) + m.Parameters.MarshalSize(ver)

	n, err := marshalTypeAndPayloadSize(typePublishStateNotify, payloadSize, buf, ver)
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
	return n, nil
}

// Marshal implements Message.
func (m PublishStateNotify) Marshal(ver version.Version) ([]byte, error) {
	buf := make([]byte, m.marshalSize(ver))
	_, err := m.marshalTo(buf, ver)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
