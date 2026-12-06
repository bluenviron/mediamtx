package controlmessage

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typePublishDone varint.Varint = 0x0B

// PublishDoneStatusCode is the reason a subscription ended.
// spec:
// - draft-16, section 13.4.3
// - draft-17, section 14.5.3
// - draft-18, section 15.10.3
// - draft-19/20, section 15.11.3
// - draft-21/22/23, section 12.4
type PublishDoneStatusCode uint64

// PublishDoneStatusTrackEnded indicates that the track has finished.
const PublishDoneStatusTrackEnded PublishDoneStatusCode = 0x02

// PublishDone is the PUBLISH_DONE control message. MediaMTX decodes it starting with draft-23.
// spec:
// - draft-16, section 9.15
// - draft-17, section 9.13
// - draft-18/19, section 10.11
// - draft-20, section 10.12
// - draft-21/22/23, section 9.9
type PublishDone struct {
	StatusCode  PublishDoneStatusCode
	StreamCount uint64
	Reason      string
}

func (PublishDone) messageType() varint.Varint { return typePublishDone }

func (m PublishDone) String() string {
	return fmt.Sprintf("PUBLISH_DONE statusCode=%d streamCount=%d reason=%s", m.StatusCode, m.StreamCount, m.Reason)
}

func (m *PublishDone) unmarshal(buf []byte, versio version.Version) error {
	if versio < version.Draft23 {
		return fmt.Errorf("unknown message type: 0x%x", typePublishDone)
	}

	var status, count varint.Varint
	n, err := status.Unmarshal(buf)
	if err != nil {
		return err
	}
	buf = buf[n:]
	n, err = count.Unmarshal(buf)
	if err != nil {
		return err
	}
	buf = buf[n:]

	reason, n, err := unmarshalReason(buf, versio)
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

func (m PublishDone) marshalBodySize(_ version.Version) int {
	return varint.Varint(m.StatusCode).MarshalSize() + varint.Varint(m.StreamCount).MarshalSize() +
		varint.Varint(len(m.Reason)).MarshalSize() + len(m.Reason)
}

func (m PublishDone) marshalBodyTo(buf []byte, _ version.Version) {
	n := varint.Varint(m.StatusCode).MarshalTo(buf)
	n += varint.Varint(m.StreamCount).MarshalTo(buf[n:])
	n += varint.Varint(len(m.Reason)).MarshalTo(buf[n:])
	copy(buf[n:], m.Reason)
}

// Marshal implements Message.
func (m PublishDone) Marshal(versio version.Version) []byte {
	return marshalMessage(&m, versio, m.marshalBodySize(versio))
}
