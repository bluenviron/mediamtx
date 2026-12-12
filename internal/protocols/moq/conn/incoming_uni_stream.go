package conn

import (
	"bufio"
	"io"
	"math/bits"
	"time"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/controlmessage"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/rawconn"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

// IncomingUniStream reads control messages or subgroups.
type IncomingUniStream struct {
	stream rawconn.ReceiveStream
	reader *bufio.Reader
	conn   *Conn
}

// SetReadDeadline sets the deadline for reads from the stream.
func (s *IncomingUniStream) SetReadDeadline(t time.Time) error {
	return s.stream.SetReadDeadline(t)
}

// IsSubGroup reports whether the stream begins with a subgroup header.
func (s *IncomingUniStream) IsSubGroup() (bool, error) {
	first, err := s.reader.Peek(1)
	if err != nil {
		return false, err
	}

	versio := s.conn.Version
	size := 1 + bits.LeadingZeros8(^first[0])
	if versio == version.Draft16 {
		size = 1 << (first[0] >> 6)
	}

	buf, err := s.reader.Peek(size)
	if err != nil {
		return false, err
	}

	var streamType varint.Varint
	_, err = streamType.Unmarshal(buf, versio)
	return streamType&^0x6f == 0x10, err
}

// ReadMessage reads and logs a control message.
func (s *IncomingUniStream) ReadMessage() (controlmessage.Message, error) {
	return readControlMessage(s.reader, s.conn)
}

// ReadSubGroupHeader reads the header of a subgroup.
func (s *IncomingUniStream) ReadSubGroupHeader() (subgroup.Header, error) {
	var h subgroup.Header
	err := h.Read(s.reader, s.conn.Version)
	return h, err
}

// ReadSubGroupObjects reads the objects of a subgroup, after its header has been read.
func (s *IncomingUniStream) ReadSubGroupObjects(h subgroup.Header) (subgroup.Objects, error) {
	var objs subgroup.Objects
	if err := objs.Read(s.reader, &h, s.conn.Version); err != nil {
		return nil, err
	}
	return objs, nil
}

// Drain discards any remaining bytes on the stream.
func (s *IncomingUniStream) Drain() error {
	_, err := io.Copy(io.Discard, s.reader)
	return err
}
