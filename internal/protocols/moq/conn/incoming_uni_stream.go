package conn

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/webtransport-go"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/controlmessage"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/rawconn"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
)

// IsPeerStreamClosed reports whether the peer finished or reset the stream.
func IsPeerStreamClosed(err error) bool {
	qe, quicReset := errors.AsType[*quic.StreamError](err)
	we, webTransportReset := errors.AsType[*webtransport.StreamError](err)
	return errors.Is(err, io.EOF) || (quicReset && qe.Remote) || (webTransportReset && we.Remote)
}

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
	return first[0]&0x90 == 0x10, nil
}

// ReadMessage reads and logs a control message.
func (s *IncomingUniStream) ReadMessage() (controlmessage.Message, error) {
	return readControlMessage(s.reader, s.conn)
}

// MonitorControlStream waits for the peer to close its session control stream.
func (s *IncomingUniStream) MonitorControlStream() error {
	s.SetReadDeadline(time.Time{}) //nolint:errcheck
	msg, err := s.ReadMessage()
	if err == nil {
		s.conn.CloseWithError(0x303, "unexpected session control message")
		return fmt.Errorf("unexpected session control message: %T", msg)
	}

	if IsPeerStreamClosed(err) || errors.Is(err, io.ErrUnexpectedEOF) {
		s.conn.CloseWithError(0x306, "peer closed the session control stream")
		return fmt.Errorf("peer closed the session control stream: %w", err)
	}
	return err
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
