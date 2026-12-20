package controlmessage

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/moqerrors"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/namespace"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeTrackStatus varint.Varint = 0x0D

// TrackStatus is the TRACK_STATUS control message.
// spec:
// - draft-17, section 9.16
// - draft-18/19, section 10.14
// - draft-20, section 10.15
// - draft-21/22, section 9.13
// - draft-23, section 9.12
type TrackStatus struct {
	RequestID              uint64
	RequiredRequestIDDelta uint64 // draft-17 only
	Namespace              namespace.Namespace
	TrackName              string

	// Supported parameters:
	//   - AuthorizationToken
	//   - IncludeProperties (since draft-20)
	Parameters parameter.Parameters
}

func (m TrackStatus) String() string {
	return fmt.Sprintf("TRACK_STATUS requestID=%d namespace=%s trackName=%s", m.RequestID, m.Namespace, m.TrackName)
}

func (m *TrackStatus) unmarshal(buf []byte, ver version.Version) error {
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
		return fmt.Errorf("unexpected bytes after TRACK_STATUS parameters")
	}

	for _, p := range m.Parameters {
		switch p.(type) {
		case *parameter.AuthorizationToken:
			continue
		case *parameter.IncludeProperties:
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

func (m TrackStatus) payloadSize(ver version.Version) int {
	n := varint.Varint(m.RequestID).MarshalSize(ver)
	if ver == version.Draft17 {
		n += varint.Varint(m.RequiredRequestIDDelta).MarshalSize(ver)
	}
	return n +
		m.Namespace.MarshalSize(ver) +
		varint.Varint(len(m.TrackName)).MarshalSize(ver) + len(m.TrackName) +
		varint.Varint(len(m.Parameters)).MarshalSize(ver) +
		m.Parameters.MarshalSize(ver)
}

func (m TrackStatus) marshalSize(ver version.Version) int {
	return marshalTypeAndPayloadSizeSize(typeTrackStatus, m.payloadSize(ver), ver) + m.payloadSize(ver)
}

func (m TrackStatus) marshalTo(buf []byte, ver version.Version) (int, error) {
	var k int
	n, err := marshalTypeAndPayloadSize(typeTrackStatus, m.payloadSize(ver), buf, ver)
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
func (m TrackStatus) Marshal(ver version.Version) ([]byte, error) {
	buf := make([]byte, m.marshalSize(ver))
	_, err := m.marshalTo(buf, ver)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
