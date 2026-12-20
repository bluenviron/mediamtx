package controlmessage

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/moqerrors"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/namespace"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeFetch varint.Varint = 0x16

// FetchType is the type of a FETCH.
// spec:
// - draft-17, section 9.14
// - draft-18/19, section 10.12
type FetchType uint64

// supported types.
const (
	FetchTypeStandalone      FetchType = 0x01
	FetchTypeRelativeJoining FetchType = 0x02
	FetchTypeAbsoluteJoining FetchType = 0x03
)

// FetchStandalone contains the fields of a standalone FETCH.
// spec:
// - draft-17, section 9.14.1
// - draft-18/19, section 10.12.1
type FetchStandalone struct {
	StartGroup  uint64
	StartObject uint64
	EndGroup    uint64
	EndObject   uint64
}

func (f *FetchStandalone) fields() []*uint64 {
	return []*uint64{&f.StartGroup, &f.StartObject, &f.EndGroup, &f.EndObject}
}

// FetchJoining contains the fields of a joining FETCH.
// spec:
// - draft-17, section 9.14.2
// - draft-18/19, section 10.12.2
type FetchJoining struct {
	RequestID uint64
	Start     uint64
}

func (f *FetchJoining) fields() []*uint64 {
	return []*uint64{&f.RequestID, &f.Start}
}

// Fetch is the FETCH control message.
// spec:
// - draft-17, section 9.14
// - draft-18/19, section 10.12
// - draft-20, section 10.13
// - draft-21/22/23, section 9.11
type Fetch struct {
	RequestID              uint64
	RequiredRequestIDDelta uint64 // draft-17 only

	// draft-17/18/19 only
	Type       FetchType
	Standalone FetchStandalone // FetchTypeStandalone only
	Joining    FetchJoining    // FetchTypeRelativeJoining and FetchTypeAbsoluteJoining only

	// in draft-17/18/19, FetchTypeStandalone only
	Namespace namespace.Namespace
	TrackName string

	// Supported parameters:
	//   - AuthorizationToken
	//   - SubscriberPriority
	//   - GroupOrder
	//   - FillTimeout (since draft-18)
	//   - SubgroupFilter (since draft-19)
	//   - ObjectIDFilter (since draft-19)
	//   - PriorityFilter (since draft-19)
	//   - ObjectPropertyFilter (since draft-19)
	//   - LocationFilter (since draft-20)
	//   - IncludeProperties (since draft-20)
	Parameters parameter.Parameters
}

func (m Fetch) String() string {
	if m.Type == FetchTypeRelativeJoining || m.Type == FetchTypeAbsoluteJoining {
		return fmt.Sprintf("FETCH requestID=%d joiningRequestID=%d", m.RequestID, m.Joining.RequestID)
	}
	return fmt.Sprintf("FETCH requestID=%d namespace=%s trackName=%s", m.RequestID, m.Namespace, m.TrackName)
}

func (m Fetch) hasTrack(ver version.Version) bool {
	return ver >= version.Draft20 || m.Type == FetchTypeStandalone
}

// typeFields returns the fields that depend on the fetch type.
func (m *Fetch) typeFields(ver version.Version) []*uint64 {
	switch {
	case ver >= version.Draft20:
		return nil
	case m.Type == FetchTypeStandalone:
		return m.Standalone.fields()
	default:
		return m.Joining.fields()
	}
}

func (m *Fetch) unmarshal(buf []byte, ver version.Version) error {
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

	if ver < version.Draft20 {
		var typ varint.Varint
		n, err = typ.Unmarshal(buf, ver)
		if err != nil {
			return err
		}
		buf = buf[n:]

		m.Type = FetchType(typ)

		switch m.Type {
		case FetchTypeStandalone, FetchTypeRelativeJoining, FetchTypeAbsoluteJoining:
		default:
			return &moqerrors.CodedError{
				Code: moqerrors.CodeProtocolViolation,
				Err:  fmt.Errorf("invalid fetch type: %d", typ),
			}
		}
	}

	if m.hasTrack(ver) {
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
	}

	for _, field := range m.typeFields(ver) {
		var v varint.Varint
		n, err = v.Unmarshal(buf, ver)
		if err != nil {
			return err
		}
		buf = buf[n:]

		*field = uint64(v)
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
		return fmt.Errorf("unexpected bytes after FETCH parameters")
	}

	for _, p := range m.Parameters {
		switch p.(type) {
		case *parameter.AuthorizationToken, *parameter.SubscriberPriority, *parameter.GroupOrder,
			*parameter.FillTimeout:
			continue
		case *parameter.SubgroupFilter, *parameter.ObjectIDFilter, *parameter.PriorityFilter,
			*parameter.ObjectPropertyFilter:
			if ver >= version.Draft19 {
				continue
			}
		case *parameter.LocationFilter, *parameter.IncludeProperties:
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

func (m Fetch) payloadSize(ver version.Version) int {
	n := varint.Varint(m.RequestID).MarshalSize(ver)
	if ver == version.Draft17 {
		n += varint.Varint(m.RequiredRequestIDDelta).MarshalSize(ver)
	}
	if ver < version.Draft20 {
		n += varint.Varint(m.Type).MarshalSize(ver)
	}
	if m.hasTrack(ver) {
		n += m.Namespace.MarshalSize(ver) +
			varint.Varint(len(m.TrackName)).MarshalSize(ver) + len(m.TrackName)
	}
	for _, field := range m.typeFields(ver) {
		n += varint.Varint(*field).MarshalSize(ver)
	}
	return n +
		varint.Varint(len(m.Parameters)).MarshalSize(ver) +
		m.Parameters.MarshalSize(ver)
}

func (m Fetch) marshalSize(ver version.Version) int {
	return marshalTypeAndPayloadSizeSize(typeFetch, m.payloadSize(ver), ver) + m.payloadSize(ver)
}

func (m Fetch) marshalTo(buf []byte, ver version.Version) (int, error) {
	var k int
	n, err := marshalTypeAndPayloadSize(typeFetch, m.payloadSize(ver), buf, ver)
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
	if ver < version.Draft20 {
		k, err = varint.Varint(m.Type).MarshalTo(buf[n:], ver)
		if err != nil {
			return 0, err
		}
		n += k
	}
	if m.hasTrack(ver) {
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
	}
	for _, field := range m.typeFields(ver) {
		k, err = varint.Varint(*field).MarshalTo(buf[n:], ver)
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
func (m Fetch) Marshal(ver version.Version) ([]byte, error) {
	buf := make([]byte, m.marshalSize(ver))
	_, err := m.marshalTo(buf, ver)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
