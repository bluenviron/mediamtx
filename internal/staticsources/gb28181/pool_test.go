package gb28181

import (
	"net"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/protocols/gb28181"
)

func TestListenerCounters(t *testing.T) {
	s := &Source{}
	s.info.Store(&defs.APIStaticSourceTypeSpecificGB28181{Multiplex: true})
	r := &route{source: s, url: &gb28181.URL{PayloadType: 96}, packets: make(chan packet, 2)}
	l := &listener{routes: map[uint32]*route{1: r}}
	s.shared.Store(l)
	addr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}
	buf := []byte{0x80, 96, 0, 1, 0, 0, 0, 0, 0, 0, 0, 2, 1}
	require.False(t, l.dispatch(buf[:4], addr, addr.IP, nil))
	require.False(t, l.dispatch(buf, addr, addr.IP, nil))
	buf[11], buf[1] = 1, 97
	require.False(t, l.dispatch(buf, addr, addr.IP, nil))
	buf[1] = 96
	require.True(t, l.dispatch(buf, addr, addr.IP, nil))
	before := s.snapshot()
	// One remaining queue slot is reserved for a TCP session boundary.
	require.True(t, l.dispatch(buf, addr, addr.IP, nil))
	require.Zero(t, before.Listener.QueueDrops)
	after := s.snapshot()
	require.Equal(t, uint64(1), after.QueueDrops)
	require.Equal(t, &defs.APISharedListener{
		Packets: 5, Bytes: 56, InvalidPackets: 1, UnknownSSRC: 1, FilteredPackets: 1, QueueDrops: 1, Routes: 1,
	}, after.Listener)
}
