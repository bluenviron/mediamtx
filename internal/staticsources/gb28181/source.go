// Package gb28181 contains the GB/T 28181 media source.
package gb28181

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"sync/atomic"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/rtpreceiver"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/errordumper"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/packetdumper"
	"github.com/bluenviron/mediamtx/internal/protocols/gb28181"
	"github.com/bluenviron/mediamtx/internal/protocols/udp"
	"github.com/bluenviron/mediamtx/internal/restrictnetwork"
)

type parent interface {
	logger.Writer
	SetReady(defs.PathSourceStaticSetReadyReq) defs.PathSourceStaticSetReadyRes
	SetNotReady()
}

// Source receives one PS-over-RTP stream per path.
type Source struct {
	Pool              *Pool
	DumpPackets       bool
	ReadTimeout       conf.Duration
	UDPReadBufferSize uint
	Parent            parent

	info atomic.Pointer[defs.APIStaticSourceTypeSpecificGB28181]
}

// Log implements logger.Writer.
func (s *Source) Log(level logger.Level, format string, args ...any) {
	s.Parent.Log(level, "[GB28181 source] "+format, args...)
}

// Info returns runtime information.
func (s *Source) Info() defs.StaticSourceInfo {
	if info := s.info.Load(); info != nil {
		return defs.StaticSourceInfo{TypeSpecific: info}
	}
	return defs.StaticSourceInfo{}
}

// APISourceDescribe implements StaticSource.
func (*Source) APISourceDescribe() *defs.APIPathSource {
	return &defs.APIPathSource{Type: defs.APIPathSourceTypeGB28181Source}
}

// Run implements StaticSource.
func (s *Source) Run(params defs.StaticSourceRunParams) error {
	u, err := gb28181.ParseURL(params.ResolvedSource)
	if err != nil {
		return err
	}

	done := make(chan error)
	go func() {
		if params.Conf != nil && params.Conf.GB28181Multiplex {
			done <- s.runShared(params.Context, u)
		} else if u.TCP {
			done <- s.runTCP(params.Context, u)
		} else {
			done <- s.runUDP(params.Context, u)
		}
	}()

	for {
		select {
		case err = <-done:
			return err
		case <-params.ReloadConf:
		}
	}
}

func (s *Source) udpListener(address string) *udp.Listener {
	l := &udp.Listener{Address: address, UDPReadBufferSize: int(s.UDPReadBufferSize)}
	if s.DumpPackets {
		l.ListenPacket = func(network, address string) (net.PacketConn, error) {
			pc, err := net.ListenPacket(network, address)
			if err != nil {
				return nil, err
			}
			d := &packetdumper.PacketConn{Wrapped: pc, Prefix: "gb28181_source_udp"}
			if err = d.Initialize(); err != nil {
				pc.Close()
				return nil, err
			}
			return d, nil
		}
	}
	return l
}

func (s *Source) tcpListener(address string) (net.Listener, error) {
	l, err := net.Listen(restrictnetwork.Restrict("tcp", address))
	if err != nil {
		return nil, err
	}
	if s.DumpPackets {
		l = &packetdumper.Listener{Wrapped: l, Prefix: "gb28181_source_tcp"}
	}
	return l, nil
}

func (s *Source) runUDP(ctx context.Context, u *gb28181.URL) error {
	l := s.udpListener(u.Address)
	if u.Source != nil {
		l.Source = u.Source.String()
	}

	if err := l.Initialize(); err != nil {
		return err
	}
	defer l.Close()
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()
	addr := l.LocalAddr().String()
	s.info.Store(&defs.APIStaticSourceTypeSpecificGB28181{LocalAddr: addr, Transport: "udp", SSRC: u.SSRC})
	defer s.info.Store(nil)
	s.Log(logger.Info, "listening on %s (UDP)", addr)

	for {
		err := s.readConn(ctx, u, l)
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			return err
		}
		// Keep the port bound while waiting for a new session.
		l.SetReadDeadline(time.Time{})
	}
}

func (s *Source) runTCP(ctx context.Context, u *gb28181.URL) error {
	if u.Active {
		dialCtx, cancel := context.WithTimeout(ctx, time.Duration(s.ReadTimeout))
		dial := (&net.Dialer{}).DialContext
		if s.DumpPackets {
			dial = (&packetdumper.DialContext{Prefix: "gb28181_source_tcp"}).Do
		}
		conn, err := dial(dialCtx, "tcp", u.Address)
		cancel()
		if err != nil {
			return err
		}
		s.info.Store(&defs.APIStaticSourceTypeSpecificGB28181{
			LocalAddr: conn.LocalAddr().String(), Transport: "tcp-active", SSRC: u.SSRC,
		})
		defer s.info.Store(nil)
		return s.readTCP(ctx, u, conn)
	}

	l, err := s.tcpListener(u.Address)
	if err != nil {
		return err
	}
	defer l.Close()
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()
	addr := l.Addr().String()
	s.info.Store(&defs.APIStaticSourceTypeSpecificGB28181{LocalAddr: addr, Transport: "tcp-passive", SSRC: u.SSRC})
	defer s.info.Store(nil)
	s.Log(logger.Info, "listening on %s (TCP)", addr)

	for {
		conn, err := l.Accept()
		if err != nil {
			return err
		}
		if u.Source != nil && !conn.RemoteAddr().(*net.TCPAddr).IP.Equal(u.Source) {
			conn.Close()
			continue
		}
		err = s.readTCP(ctx, u, conn)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.Log(logger.Info, "connection closed: %v", err)
	}
}

func (s *Source) readTCP(ctx context.Context, u *gb28181.URL, conn net.Conn) error {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	conn.SetReadDeadline(time.Now().Add(time.Duration(s.ReadTimeout)))
	return s.readConn(ctx, u, conn)
}

// RFC 4571 uses a two-byte length prefix. A null frame is a keepalive.
func readTCPPacket(r io.Reader, buf []byte) (int, error) {
	if _, err := io.ReadFull(r, buf[:2]); err != nil {
		return 0, err
	}
	size := binary.BigEndian.Uint16(buf)
	return io.ReadFull(r, buf[:size])
}

func (s *Source) readConn(ctx context.Context, u *gb28181.URL, conn net.Conn) error {
	buf := make([]byte, 65535)
	read := conn.Read
	if u.TCP {
		read = func(buf []byte) (int, error) { return readTCPPacket(conn, buf) }
	}
	return s.readSession(ctx, u, func() ([]byte, error) {
		n, err := read(buf)
		return buf[:n], err
	}, conn.SetReadDeadline)
}

func (s *Source) readSession(ctx context.Context, u *gb28181.URL,
	read func() ([]byte, error), setDeadline func(time.Time) error,
) error {
	decodeErrors := &errordumper.Dumper{OnReport: func(count uint64, last error) {
		s.Log(logger.Warn, "%d decode errors, last was: %v", count, last)
	}}
	decodeErrors.Start()
	defer decodeErrors.Stop()

	ss := &session{setReady: s.Parent.SetReady, onError: decodeErrors.Add}
	defer func() {
		if ss.stream != nil && ctx.Err() == nil && !u.Active {
			s.Parent.SetNotReady()
		}
	}()

	var rr rtpreceiver.Receiver
	if !u.TCP {
		rr.UnrealiableTransport = true
		rr.Period = 10 * time.Second
		rr.WritePacketRTCP = func(rtcp.Packet) {}
		if err := rr.Initialize(); err != nil {
			return err
		}
		defer rr.Close()
	}

	ssrc := u.SSRC
	var decoder gb28181.Decoder
	started := false
	for {
		buf, err := read()
		if err != nil {
			return err
		}
		if len(buf) == 0 {
			continue
		}
		var pkt rtp.Packet
		if err = pkt.Unmarshal(buf); err != nil {
			decodeErrors.Add(err)
			continue
		}
		if pkt.Version != 2 || pkt.PayloadType != u.PayloadType || len(pkt.Payload) == 0 ||
			(ssrc != nil && pkt.SSRC != *ssrc) {
			continue
		}
		if !started {
			started = true
			ssrc = new(pkt.SSRC)
			if err = setDeadline(time.Now().Add(time.Duration(s.ReadTimeout))); err != nil {
				return err
			}
		}

		pkts := []*rtp.Packet{&pkt}
		if !u.TCP {
			// The reorder buffer may keep the packet after the next read.
			pkts, _ = rr.ProcessPacket2(pkt.Clone(), time.Now(), false)
		}
		for _, p := range pkts {
			packs, decodeErr := decoder.Decode(p)
			if decodeErr != nil {
				decodeErrors.Add(decodeErr)
			}
			for _, pack := range packs {
				if err = ss.write(pack); err != nil {
					return err
				}
				if err = setDeadline(time.Now().Add(time.Duration(s.ReadTimeout))); err != nil {
					return err
				}
			}
		}
	}
}
