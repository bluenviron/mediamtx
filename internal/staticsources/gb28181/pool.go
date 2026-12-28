package gb28181

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/gb28181"
	"github.com/bluenviron/mediamtx/internal/protocols/udp"
)

// Pool owns the shared listeners of one path manager. Its zero value is ready to use.
type Pool struct {
	mu        sync.Mutex
	listeners map[poolKey]*listener
}

type poolKey struct {
	gb28181.ListenerKey
	first, last int
}

type listener struct {
	key     poolKey
	ctx     context.Context
	cancel  context.CancelFunc
	socket  io.Closer
	addr    string
	timeout time.Duration
	wg      sync.WaitGroup
	done    chan struct{}
	err     error

	mu     sync.Mutex
	routes map[uint32]*route
	stats  defs.APISharedListener
}

type packet struct {
	data []byte
	addr net.Addr
}

type route struct {
	source  *Source
	url     *gb28181.URL
	packets chan packet
	owner   net.Conn
}

func (p *Pool) subscribe(ctx context.Context, s *Source, u *gb28181.URL) (*listener, *route, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.listeners == nil {
		p.listeners = make(map[poolKey]*listener)
	}
	key := poolKey{ListenerKey: u.ListenerKey()}
	if s.Receiver != nil {
		key.first, key.last = s.Receiver.First, s.Receiver.Last
	}
	l := p.listeners[key]
	if l == nil {
		l = &listener{
			key:     key,
			timeout: time.Duration(s.ReadTimeout), done: make(chan struct{}),
			routes: make(map[uint32]*route),
		}
		var run func() error
		if u.TCP {
			ln, err := bind(ctx, s.Receiver, u.Address, s.tcpListener)
			if err != nil {
				return nil, nil, err
			}
			l.socket, l.addr = ln, ln.Addr().String()
			run = func() error { return l.runTCP(ln) }
		} else {
			ln, err := s.listenUDP(ctx, u.Address, nil)
			if err != nil {
				return nil, nil, err
			}
			l.socket, l.addr = ln, ln.LocalAddr().String()
			run = func() error { return l.runUDP(ln) }
		}
		l.ctx, l.cancel = context.WithCancel(context.Background())
		p.listeners[key] = l
		l.wg.Go(func() {
			l.err = run()
			close(l.done)
		})
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.routes[*u.SSRC]; ok {
		return nil, nil, fmt.Errorf("SSRC %d already in use on %s", *u.SSRC, l.addr)
	}
	r := &route{source: s, url: u, packets: make(chan packet, 256)}
	l.routes[*u.SSRC] = r
	return l, r, nil
}

func (p *Pool) unsubscribe(l *listener, r *route) {
	p.mu.Lock()
	defer p.mu.Unlock()
	l.mu.Lock()
	delete(l.routes, *r.url.SSRC)
	last := len(l.routes) == 0
	l.mu.Unlock()
	if last {
		delete(p.listeners, l.key)
		l.cancel()
		l.socket.Close()
		l.wg.Wait()
	}
}

// Only inspect fixed RTP fields here. Each path validates and decodes its
// own packets, and a slow consumer cannot block the other SSRCs.
func (l *listener) dispatch(buf []byte, addr net.Addr, ip net.IP, conn net.Conn) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.stats.Packets++
	l.stats.Bytes += uint64(len(buf))
	if len(buf) < 12 || buf[0]>>6 != 2 {
		l.stats.InvalidPackets++
		return false
	}
	ssrc := binary.BigEndian.Uint32(buf[8:])
	r := l.routes[ssrc]
	if r == nil {
		l.stats.UnknownSSRC++
		return false
	}
	if r.url.PayloadType != buf[1]&127 || (r.url.Source != nil && !r.url.Source.Equal(ip)) ||
		(r.owner != nil && r.owner != conn) {
		l.stats.FilteredPackets++
		return false
	}
	// Reserve a slot for the TCP session boundary.
	if len(r.packets) < cap(r.packets)-1 {
		r.owner = conn
		r.packets <- packet{bytes.Clone(buf), addr}
	} else {
		l.stats.QueueDrops++
		r.source.drops.Add(1)
	}
	return true
}

func (l *listener) runUDP(ln *udp.Listener) error {
	buf := make([]byte, 65535)
	for {
		n, addr, err := ln.ReadFrom(buf)
		if err != nil {
			return err
		}
		l.dispatch(buf[:n], addr, addr.(*net.UDPAddr).IP, nil)
	}
}

func (l *listener) runTCP(ln net.Listener) error {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return err
		}
		l.wg.Go(func() { l.readTCP(conn) })
	}
}

func (l *listener) readTCP(conn net.Conn) {
	defer conn.Close()
	stop := context.AfterFunc(l.ctx, func() { conn.Close() })
	defer stop()
	defer func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		for _, r := range l.routes {
			if r.owner == conn {
				r.owner = nil
				r.packets <- packet{}
			}
		}
	}()

	ip := conn.RemoteAddr().(*net.TCPAddr).IP
	buf := make([]byte, 65535)
	conn.SetReadDeadline(time.Now().Add(l.timeout))
	for {
		n, err := readTCPPacket(conn, buf)
		if err != nil {
			return
		}
		if l.dispatch(buf[:n], conn.RemoteAddr(), ip, conn) {
			conn.SetReadDeadline(time.Now().Add(l.timeout))
		}
	}
}

func (s *Source) runShared(ctx context.Context, u *gb28181.URL) error {
	if s.Pool == nil || u.Active || u.SSRC == nil {
		return fmt.Errorf("invalid GB28181 multiplex configuration")
	}
	l, r, err := s.Pool.subscribe(ctx, s, u)
	if err != nil {
		return err
	}
	defer s.Pool.unsubscribe(l, r)
	s.shared.Store(l)
	defer s.shared.Store(nil)

	transport := "udp"
	if u.TCP {
		transport = "tcp-passive"
	}
	s.bound(&defs.APIStaticSourceTypeSpecificGB28181{
		LocalAddr: l.addr, Transport: transport, Multiplex: true, SSRC: u.SSRC,
	})
	defer s.info.Store(nil)
	s.Log(logger.Info, "listening on %s (%s, SSRC %d)", l.addr, transport, *u.SSRC)

	timer := time.NewTimer(0)
	timer.Stop()
	defer timer.Stop()
	read := func() ([]byte, net.Addr, error) {
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-l.done:
			return nil, nil, l.err
		case <-timer.C:
			// A TCP connection may keep carrying other SSRCs after this one stops.
			l.mu.Lock()
			if len(r.packets) == 0 {
				r.owner = nil
			}
			l.mu.Unlock()
			return nil, nil, os.ErrDeadlineExceeded
		case buf := <-r.packets:
			if buf.data == nil {
				return nil, nil, io.EOF
			}
			return buf.data, buf.addr, nil
		}
	}
	for {
		err = s.readSession(ctx, u, read, func(deadline time.Time) error {
			timer.Reset(time.Until(deadline))
			return nil
		})
		timer.Stop()
		if !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrDeadlineExceeded) {
			return err
		}
	}
}
