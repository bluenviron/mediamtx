package conn

import (
	"context"
	"time"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/controlmessage"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/rawconn"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
)

// OutgoingUniStream writes one or more control messages or subgroups.
type OutgoingUniStream struct {
	stream rawconn.SendStream
	conn   *Conn
}

// Context is canceled when the send side is closed or canceled.
func (s *OutgoingUniStream) Context() context.Context {
	return s.stream.Context()
}

// WriteMessage writes and logs a control message.
func (s *OutgoingUniStream) WriteMessage(msg controlmessage.Message) error {
	return writeControlMessage(s.conn, s.stream, msg)
}

// SetWriteDeadline sets the deadline for writes to the stream.
func (s *OutgoingUniStream) SetWriteDeadline(t time.Time) error {
	return s.stream.SetWriteDeadline(t)
}

// WriteSubGroup writes a subgroup.
func (s *OutgoingUniStream) WriteSubGroup(h subgroup.Header, objs subgroup.Objects) error {
	buf := make([]byte, h.MarshalSize(s.conn.Version)+objs.MarshalSize(&h, s.conn.Version))
	n, err := h.MarshalTo(buf, s.conn.Version)
	if err != nil {
		return err
	}

	_, err = objs.MarshalTo(buf[n:], &h, s.conn.Version)
	if err != nil {
		return err
	}

	_, err = s.stream.Write(buf)
	return err
}

// Close closes the stream.
func (s *OutgoingUniStream) Close() error {
	return s.stream.Close()
}
