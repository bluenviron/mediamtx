package gb28181

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/protocols/udp"
)

// Receiver is only attached to API-created sources. Ready closes after the first
// successful bind/dial or an error. A failed session must never silently rebind.
type Receiver struct {
	First, Last int
	Ready       chan struct{}
	Err         error
	once        sync.Once
	source      *Source
	start       time.Time
	lastPacket  atomic.Int64
}

func (s *Source) signal(err error) {
	if r := s.Receiver; r != nil {
		r.once.Do(func() {
			r.source = s
			r.Err = err
			r.start = time.Now()
			close(r.Ready)
		})
	}
}

func (s *Source) bound(info *defs.APIStaticSourceTypeSpecificGB28181) {
	s.info.Store(info)
	s.signal(nil)
}

// Status returns the current socket after a successful open.
func (r *Receiver) Status() *defs.APIStaticSourceTypeSpecificGB28181 {
	return r.source.snapshot()
}

// Expired checks the socket and RTP activity without locking the shared listener.
func (r *Receiver) Expired(timeout time.Duration) bool {
	return r.source.info.Load() == nil ||
		(timeout > 0 && time.Since(r.start)-time.Duration(r.lastPacket.Load()) >= timeout)
}

// Bind the actual socket, without a probe-and-close race. Spread concurrent
// requests across the range and only retry ports that are already occupied.
func bind[T any](ctx context.Context, r *Receiver, address string, listen func(string) (T, error)) (T, error) {
	host, port, _ := net.SplitHostPort(address)
	if r == nil || r.First == 0 || port != "0" {
		return listen(address)
	}
	var zero T
	count := r.Last - r.First + 1
	offset := rand.IntN(count)
	for i := range count {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		n := r.First + (offset+i)%count
		result, err := listen(net.JoinHostPort(host, strconv.Itoa(n)))
		if !errors.Is(err, syscall.EADDRINUSE) {
			return result, err
		}
	}
	return zero, fmt.Errorf("GB28181 port range %d-%d exhausted", r.First, r.Last)
}

func (s *Source) listenUDP(ctx context.Context, address string, source net.IP) (*udp.Listener, error) {
	return bind(ctx, s.Receiver, address, func(addr string) (*udp.Listener, error) {
		l := s.udpListener(addr)
		if source != nil {
			l.Source = source.String()
		}
		if err := l.Initialize(); err != nil {
			return nil, err
		}
		return l, nil
	})
}
