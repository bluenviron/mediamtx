package staticsources_test

import (
	"context"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/staticsources"
	"github.com/bluenviron/mediamtx/internal/test"
)

const testSDP = "v=0\n" +
	"o=- 123456789 123456789 IN IP4 192.168.1.100\n" +
	"s=H264 Video Stream\n" +
	"c=IN IP4 192.168.1.100\n" +
	"t=0 0\n" +
	"m=video 5004 RTP/AVP 96\n" +
	"a=rtpmap:96 H264/90000\n" +
	"a=fmtp:96 profile-level-id=42e01e;packetization-mode=1\n"

func freeUDPPort(t *testing.T) int {
	t.Helper()

	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)
	defer pc.Close() //nolint:errcheck

	return pc.LocalAddr().(*net.UDPAddr).Port
}

func sendRTPPacket(t *testing.T, port int) {
	t.Helper()

	conn, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	require.NoError(t, err)
	defer conn.Close() //nolint:errcheck

	buf, err := (&rtp.Packet{
		Version:     2,
		PayloadType: 97,
		Payload:     []byte{1},
	}).Marshal()
	require.NoError(t, err)

	_, err = conn.Write(buf)
	require.NoError(t, err)
}

type notReadyEvent struct {
	state     defs.APIStaticSourceState
	lastError string
}

type lifecycleParent struct {
	test.StaticSourceParent

	handler  *staticsources.Handler
	ready    chan struct{}
	notReady chan notReadyEvent
}

func (p *lifecycleParent) StaticSourceHandlerSetReady(
	_ context.Context,
	req defs.PathSourceStaticSetReadyReq,
) defs.PathSourceStaticSetReadyRes {
	res := p.SetReady(req)
	close(p.ready)
	return res
}

func (p *lifecycleParent) StaticSourceHandlerSetNotReady(context.Context) {
	item := p.handler.APIItem()
	p.notReady <- notReadyEvent{state: item.State, lastError: item.LastError}
}

func newLifecycleHandler(
	t *testing.T,
	readTimeout time.Duration,
) (*staticsources.Handler, *lifecycleParent, int) {
	t.Helper()

	port := freeUDPPort(t)

	p := &lifecycleParent{
		ready:    make(chan struct{}),
		notReady: make(chan notReadyEvent, 1),
	}
	p.Initialize()

	h := &staticsources.Handler{
		Conf: &conf.Path{
			Source:           "udp+rtp://127.0.0.1:" + strconv.Itoa(port),
			SourceRetryPause: conf.Duration(5 * time.Second),
			RTPSDP:           testSDP,
		},
		ReadTimeout: conf.Duration(readTimeout),
		Parent:      p,
	}
	h.Initialize()
	p.handler = h

	return h, p, port
}

func TestHandlerErrorAfterReady(t *testing.T) {
	h, p, port := newLifecycleHandler(t, 300*time.Millisecond)

	h.Start(false, "")
	defer h.Stop("terminated")

	time.Sleep(100 * time.Millisecond)
	sendRTPPacket(t, port)

	select {
	case <-p.ready:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for ready")
	}

	select {
	case ev := <-p.notReady:
		require.Equal(t, defs.APIStaticSourceStateError, ev.state)
		require.NotEmpty(t, ev.lastError)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for not ready")
	}
}

func TestHandlerErrorBeforeReady(t *testing.T) {
	h, p, _ := newLifecycleHandler(t, 300*time.Millisecond)

	h.Start(false, "")
	defer h.Stop("terminated")

	require.Eventually(t, func() bool {
		return h.APIItem().State == defs.APIStaticSourceStateError
	}, 5*time.Second, 20*time.Millisecond)

	select {
	case <-p.notReady:
		t.Fatal("not ready must not be sent when the source was never ready")
	case <-time.After(200 * time.Millisecond):
	}
}

func TestHandlerStopWhileReady(t *testing.T) {
	h, p, port := newLifecycleHandler(t, 30*time.Second)

	h.Start(false, "")

	time.Sleep(100 * time.Millisecond)
	sendRTPPacket(t, port)

	select {
	case <-p.ready:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for ready")
	}

	stopped := make(chan struct{})
	go func() {
		h.Stop("terminated")
		close(stopped)
	}()

	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop() deadlocked")
	}
}

func TestHandlerResolveSource(t *testing.T) {
	port := freeUDPPort(t)

	p := &lifecycleParent{
		ready:    make(chan struct{}),
		notReady: make(chan notReadyEvent, 1),
	}
	p.Initialize()

	h := &staticsources.Handler{
		Conf: &conf.Path{
			Source:           "udp+rtp://127.0.0.1:$G1?source=$MTX_QUERY",
			SourceRetryPause: conf.Duration(5 * time.Second),
			RTPSDP:           testSDP,
		},
		ReadTimeout: conf.Duration(30 * time.Second),
		Matches:     []string{"path_" + strconv.Itoa(port), strconv.Itoa(port)},
		Parent:      p,
	}
	h.Initialize()
	p.handler = h

	h.Start(false, "127.0.0.1")
	defer h.Stop("terminated")

	time.Sleep(100 * time.Millisecond)
	sendRTPPacket(t, port)

	select {
	case <-p.ready:
	case <-time.After(5 * time.Second):
		t.Fatal("source did not connect to the resolved address")
	}
}
