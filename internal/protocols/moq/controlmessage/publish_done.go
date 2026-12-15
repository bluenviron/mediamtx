package controlmessage

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typePublishDone varint.Varint = 0x0B

// PublishDoneStatusCode is the reason a subscription ended.
// spec:
// - draft-17, section 14.5.3
// - draft-18, section 15.10.3
// - draft-19/20, section 15.11.3
// - draft-21/22/23, section 12.4
type PublishDoneStatusCode uint64

// PublishDoneStatusTrackEnded indicates that the track has finished.
const PublishDoneStatusTrackEnded PublishDoneStatusCode = 0x02

// PublishDone is the PUBLISH_DONE control message.
// spec:
// - draft-17, section 9.13
// - draft-18/19, section 10.11
// - draft-20, section 10.12
// - draft-21/22/23, section 9.9
type PublishDone struct {
	StatusCode  PublishDoneStatusCode
	StreamCount uint64
	Reason      string
}

func (m PublishDone) String() string {
	return fmt.Sprintf("PUBLISH_DONE statusCode=%d streamCount=%d reason=%s", m.StatusCode, m.StreamCount, m.Reason)
}

func (m *PublishDone) unmarshal(buf []byte, ver version.Version) error {
	if ver < version.Draft23 {
		return fmt.Errorf("unknown message type: 0x%x", typePublishDone)
	}

	var status, count varint.Varint
	n, err := status.Unmarshal(buf, ver)
	if err != nil {
		return err
	}
	buf = buf[n:]

	n, err = count.Unmarshal(buf, ver)
	if err != nil {
		return err
	}
	buf = buf[n:]

	reason, n, err := unmarshalReason(buf, ver)
	if err != nil {
		return err
	}
	if n != len(buf) {
		return fmt.Errorf("unexpected bytes after PUBLISH_DONE reason phrase")
	}

	m.StatusCode = PublishDoneStatusCode(status)
	m.StreamCount = uint64(count)
	m.Reason = reason
	return nil
}

func (m PublishDone) payloadSize(ver version.Version) int {
	return varint.Varint(m.StatusCode).MarshalSize(ver) +
		varint.Varint(m.StreamCount).MarshalSize(ver) +
		varint.Varint(len(m.Reason)).MarshalSize(ver) + len(m.Reason)
}

func (m PublishDone) marshalSize(ver version.Version) int {
	return marshalTypeAndPayloadSizeSize(typePublishDone, m.payloadSize(ver), ver) + m.payloadSize(ver)
}

func (m PublishDone) marshalTo(buf []byte, ver version.Version) (int, error) {
	n, err := marshalTypeAndPayloadSize(typePublishDone, m.payloadSize(ver), buf, ver)
	if err != nil {
		return 0, err
	}

	k, err := varint.Varint(m.StatusCode).MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}
	n += k

	k, err = varint.Varint(m.StreamCount).MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}
	n += k

	k, err = varint.Varint(len(m.Reason)).MarshalTo(buf[n:], ver)
	if err != nil {
		return 0, err
	}
	n += k

	n += copy(buf[n:], m.Reason)
	return n, nil
}

// Marshal implements Message.
func (m PublishDone) Marshal(ver version.Version) ([]byte, error) {
	buf := make([]byte, m.marshalSize(ver))
	_, err := m.marshalTo(buf, ver)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
