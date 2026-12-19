package controlmessage

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/moqerrors"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/namespace"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typePublish varint.Varint = 0x1d

// spec: draft-17, section 9.2
func checkRequiredRequestIDDelta(requestID uint64, delta uint64) error {
	if delta > requestID/2 {
		return fmt.Errorf("invalid required request ID delta: %d (request ID %d)", delta, requestID)
	}
	return nil
}

// Publish is the PUBLISH control message.
// spec:
// - draft-17, section 9.11
// - draft-18/19, section 10.10
// - draft-20, section 10.11
// - draft-21/22/23, section 9.8
type Publish struct {
	RequestID uint64

	// draft-17 only
	RequiredRequestIDDelta uint64

	Namespace namespace.Namespace

	TrackName string

	TrackAlias uint64

	// Supported parameters:
	//   - AuthorizationToken
	//   - Expires
	//   - LargestObject
	//   - SubscriberPriority (since draft-20)
	//   - LocationFilter (since draft-20)
	//   - GroupOrder (since draft-20)
	//   - Paused (since draft-23)
	//   - FillParameters (since draft-23)
	Parameters parameter.Parameters

	TrackProperties property.Properties
}

func (m Publish) String() string {
	return fmt.Sprintf("PUBLISH requestID=%d namespace=%s trackName=%s trackAlias=%d",
		m.RequestID, m.Namespace, m.TrackName, m.TrackAlias)
}

func (m *Publish) unmarshal(buf []byte, ver version.Version) error {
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

	var tnLen varint.Varint
	n, err = tnLen.Unmarshal(buf, ver)
	if err != nil {
		return err
	}
	buf = buf[n:]

	if uint64(len(buf)) < uint64(tnLen) || (ver >= version.Draft23 && tnLen == 0) {
		return fmt.Errorf("invalid track name length: %d", tnLen)
	}

	m.TrackName = string(buf[:tnLen])
	buf = buf[int(tnLen):]

	var trackAlias varint.Varint
	n, err = trackAlias.Unmarshal(buf, ver)
	if err != nil {
		return err
	}
	buf = buf[n:]

	m.TrackAlias = uint64(trackAlias)

	var paramCount varint.Varint
	n, err = paramCount.Unmarshal(buf, ver)
	if err != nil {
		return err
	}
	buf = buf[n:]

	consumed, err := m.Parameters.Unmarshal(int(paramCount), buf, ver)
	if err != nil {
		return err
	}
	buf = buf[consumed:]

	for _, p := range m.Parameters {
		switch p.(type) {
		case *parameter.AuthorizationToken, *parameter.Expires, *parameter.LargestObject, *parameter.Paused:
			continue
		case *parameter.SubscriberPriority, *parameter.LocationFilter, *parameter.GroupOrder:
			if ver >= version.Draft20 {
				continue
			}
		case *parameter.FillParameters:
			if ver >= version.Draft23 {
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

func (m Publish) requiredRequestIDDeltaSize(ver version.Version) int {
	if ver != version.Draft17 {
		return 0
	}
	return varint.Varint(m.RequiredRequestIDDelta).MarshalSize(ver)
}

func (m Publish) marshalSize(ver version.Version) int {
	payloadSize := varint.Varint(m.RequestID).MarshalSize(ver) +
		m.requiredRequestIDDeltaSize(ver) +
		m.Namespace.MarshalSize(ver) +
		varint.Varint(len(m.TrackName)).MarshalSize(ver) + len(m.TrackName) +
		varint.Varint(m.TrackAlias).MarshalSize(ver) +
		varint.Varint(len(m.Parameters)).MarshalSize(ver) +
		m.Parameters.MarshalSize(ver) +
		m.TrackProperties.MarshalSize(ver)

	return marshalTypeAndPayloadSizeSize(typePublish, payloadSize, ver) + payloadSize
}

func (m Publish) marshalTo(buf []byte, ver version.Version) (int, error) {
	var k int
	payloadSize := varint.Varint(m.RequestID).MarshalSize(ver) +
		m.requiredRequestIDDeltaSize(ver) +
		m.Namespace.MarshalSize(ver) +
		varint.Varint(len(m.TrackName)).MarshalSize(ver) + len(m.TrackName) +
		varint.Varint(m.TrackAlias).MarshalSize(ver) +
		varint.Varint(len(m.Parameters)).MarshalSize(ver) +
		m.Parameters.MarshalSize(ver) +
		m.TrackProperties.MarshalSize(ver)

	n, err := marshalTypeAndPayloadSize(typePublish, payloadSize, buf, ver)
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
	k, err = varint.Varint(len(m.TrackName)).MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}
	n += k
	n += copy(buf[n:], m.TrackName)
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
func (m Publish) Marshal(ver version.Version) ([]byte, error) {
	buf := make([]byte, m.marshalSize(ver))
	_, err := m.marshalTo(buf, ver)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
