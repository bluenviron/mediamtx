package gb28181

import (
	"net"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseURL(t *testing.T) {
	u, err := ParseURL("udp+gb28181://0.0.0.0:30000?ssrc=0100000001&source=192.0.2.1&pt=100")
	require.NoError(t, err)
	require.Equal(t, &URL{
		Address: "0.0.0.0:30000", SSRC: new(uint32(100000001)), Source: net.ParseIP("192.0.2.1"), PayloadType: 100,
	}, u)

	u, err = ParseURL("tcp+gb28181://[::1]:30000?mode=active")
	require.NoError(t, err)
	require.Equal(t, &URL{Address: "[::1]:30000", TCP: true, Active: true, PayloadType: 96}, u)

	for _, raw := range []string{
		"udp+gb28181://localhost", "tcp+gb28181://localhost:65536", "tcp+gb28181://localhost:0?mode=active",
		"udp+gb28181://localhost:30000?ssrc=4294967296", "udp+gb28181://localhost:30000?pt=128",
		"tcp+gb28181://localhost:30000?pt=95", "udp+gb28181://localhost:30000?source=invalid",
		"udp+gb28181://localhost:30000?mode=active", "tcp+gb28181://localhost:30000?mode=unknown",
		"tcp+gb28181://localhost:30000?mode=active&source=127.0.0.1", "tcp+gb28181://localhost:30000?sscr=1",
		"tcp+gb28181://localhost:30000?ssrc=1&ssrc=2", "tcp+gb28181://localhost:30000/path",
	} {
		_, err = ParseURL(raw)
		require.Error(t, err, raw)
	}
}
