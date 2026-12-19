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
// - draft-21/22, section 12.4
type PublishDoneStatusCode uint64

// PublishDoneStatusTrackEnded indicates that the track has finished.
const PublishDoneStatusTrackEnded PublishDoneStatusCode = 0x02

// PublishDone is the PUBLISH_DONE control message.
// spec:
// - draft-17, section 9.13
// - draft-18/19, section 10.11
// - draft-20, section 10.12
// - draft-21/22, section 9.9
type PublishDone struct {
	StatusCode  PublishDoneStatusCode
	StreamCount uint64
	Reason      string
}

func (m PublishDone) String() string {
	return fmt.Sprintf("PUBLISH_DONE statusCode=%d streamCount=%d reason=%s", m.StatusCode, m.StreamCount, m.Reason)
}

func (m *PublishDone) unmarshal(buf []byte, ver version.Version) error {
	var status, count, length varint.Varint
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

	n, err = length.Unmarshal(buf, ver)
	if err != nil {
		return err
	}
	buf = buf[n:]
	if length != varint.Varint(len(buf)) {
		return fmt.Errorf("invalid PUBLISH_DONE reason length: %d", length)
	}

	m.StatusCode = PublishDoneStatusCode(status)
	m.StreamCount = uint64(count)
	m.Reason = string(buf)
	return nil
}

// Marshal implements Message.
func (m PublishDone) Marshal(ver version.Version) ([]byte, error) {
	status := varint.Varint(m.StatusCode)
	count := varint.Varint(m.StreamCount)
	length := varint.Varint(len(m.Reason))
	payloadSize := status.MarshalSize(ver) + count.MarshalSize(ver) + length.MarshalSize(ver) + len(m.Reason)
	buf := make([]byte, marshalTypeAndPayloadSizeSize(typePublishDone, ver)+payloadSize)
	n, err := marshalTypeAndPayloadSize(typePublishDone, payloadSize, buf, ver)
	if err != nil {
		return nil, err
	}

	k, err := status.MarshalTo(buf[n:], ver)
	if err != nil {
		return nil, err
	}
	n += k

	k, err = count.MarshalTo(buf[n:], ver)
	if err != nil {
		return nil, err
	}
	n += k

	k, err = length.MarshalTo(buf[n:], ver)
	if err != nil {
		return nil, err
	}
	copy(buf[n+k:], m.Reason)
	return buf, nil
}
