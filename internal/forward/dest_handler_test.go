package forward_test

import (
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/bluenviron/gortmplib"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/asc"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/forward"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/test"
	"github.com/bluenviron/mediamtx/internal/unit"
)

type forwardLogEntry struct {
	tags    []string
	message string
}

type forwardInfoLogs chan forwardLogEntry

func (l forwardInfoLogs) Log(level logger.Level, tags []string, format string, args ...any) {
	if level == logger.Info {
		select {
		case l <- forwardLogEntry{tags: tags, message: fmt.Sprintf(format, args...)}:
		default:
		}
	}
}

func TestDestProtocol(t *testing.T) {
	for _, ca := range []struct {
		name     string
		dest     string
		expected string
	}{
		{
			name:     "rtmp",
			dest:     "rtmp://example.com/live/stream",
			expected: "rtmp",
		},
		{
			name:     "rtmps",
			dest:     "rtmps://example.com/live/stream",
			expected: "rtmps",
		},
		{
			name:     "rtsp",
			dest:     "rtsp://example.com/live/stream",
			expected: "rtsp",
		},
		{
			name:     "rtsps",
			dest:     "rtsps://example.com/live/stream",
			expected: "rtsps",
		},
		{
			name:     "srt",
			dest:     "srt://example.com:9000?streamid=publish:test",
			expected: "srt",
		},
		{
			name:     "moq",
			dest:     "moqt://example.com/live/stream",
			expected: "moq",
		},
		{
			name:     "whip",
			dest:     "whip://example.com/live/stream/whip",
			expected: "whip",
		},
		{
			name:     "whips",
			dest:     "whips://example.com/live/stream/whip",
			expected: "whips",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			m := &forward.Manager{
				Forward: conf.Forward{{Dest: ca.dest}},
				Parent:  test.NilLogger,
			}
			m.Initialize()

			items := m.APIList().Items
			require.Len(t, items, 1)
			require.Equal(t, ca.expected, string(items[0].Protocol))
		})
	}
}

func TestResolveDest(t *testing.T) {
	strm := &stream.Stream{
		OrigDesc: &description.Session{Medias: []*description.Media{{
			Type:    description.MediaTypeVideo,
			Formats: []format.Format{test.FormatH264},
		}}},
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		Parent:            test.NilLogger,
	}
	require.NoError(t, strm.Initialize())
	defer strm.Close()

	for _, ca := range []struct {
		name     string
		dest     string
		pathName string
		matches  []string
		expected string
	}{
		{
			name:     "path substitution",
			dest:     "rtmp://127.0.0.1:0/live/$MTX_PATH",
			pathName: "stream",
			expected: "rtmp://127.0.0.1:0/live/stream",
		},
		{
			name:     "multi digit group substitution",
			dest:     "rtmp://127.0.0.1:0/live/$G10",
			pathName: "stream",
			matches:  []string{"full", "g1", "g2", "g3", "g4", "g5", "g6", "g7", "g8", "g9", "g10"},
			expected: "rtmp://127.0.0.1:0/live/g10",
		},
		{
			name:     "combined substitutions",
			dest:     "rtmp://$G1/live/$G10",
			pathName: "stream",
			matches:  []string{"full", "127.0.0.1:0", "g2", "g3", "g4", "g5", "g6", "g7", "g8", "g9", "tail"},
			expected: "rtmp://127.0.0.1:0/live/tail",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			logs := make(forwardInfoLogs, 1)
			m := &forward.Manager{
				PathName: ca.pathName,
				Matches:  ca.matches,
				Forward:  conf.Forward{{Dest: ca.dest}},
				Parent:   logs,
			}
			m.Initialize()
			m.Start(strm)
			defer m.Stop()

			select {
			case entry := <-logs:
				require.Len(t, entry.tags, 1)
				require.Regexp(t, `^[A-Z]+ dest [0-9]+ [0-9a-f]{8}$`, entry.tags[0])
				require.Equal(t, "forwarding to '"+ca.expected+"'", entry.message)

			case <-time.After(3 * time.Second):
				t.Fatal("forward destination did not log at Info level")
			}
		})
	}
}

func TestForwardDestinationLog(t *testing.T) {
	strm := &stream.Stream{
		OrigDesc: &description.Session{Medias: []*description.Media{{
			Type:    description.MediaTypeVideo,
			Formats: []format.Format{test.FormatH264},
		}}},
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		Parent:            test.NilLogger,
	}
	require.NoError(t, strm.Initialize())
	defer strm.Close()

	for _, ca := range []struct {
		name     string
		dest     string
		expected string
	}{
		{
			name:     "rtmp",
			dest:     "rtmp://user:password@127.0.0.1:0/app?option=value#stream%2Fkey",
			expected: "rtmp://127.0.0.1:0/app?option=value",
		},
		{
			name:     "rtmps",
			dest:     "rtmps://user:password@127.0.0.1:0/app#streamKey",
			expected: "rtmps://127.0.0.1:0/app",
		},
		{
			name:     "rtsp",
			dest:     "rtsp://user:password@127.0.0.1:0/stream?option=value#label",
			expected: "rtsp://127.0.0.1:0/stream?option=value#label",
		},
		{
			name:     "rtsps",
			dest:     "rtsps://user:password@127.0.0.1:0/stream?option=value#label",
			expected: "rtsps://127.0.0.1:0/stream?option=value#label",
		},
		{
			name: "srt",
			dest: "srt://127.0.0.1:0?latency=120&streamid=first&%73treamid=second" +
				"&passphrase=first&pass%70hrase=second%2Bvalue",
			expected: "srt://127.0.0.1:0?latency=120",
		},
		{
			name:     "srt only secret options",
			dest:     "srt://127.0.0.1:0?streamid=first&passphrase=second",
			expected: "srt://127.0.0.1:0",
		},
		{
			name:     "srt malformed query",
			dest:     "srt://127.0.0.1:0?latency=120&passphrase=secret%zz",
			expected: "<invalid URL>",
		},
		{
			name:     "srt standard stream id",
			dest:     "srt://127.0.0.1:0?streamid=#!::u=alice,s=secret,m=publish&latency=120",
			expected: "srt://127.0.0.1:0?latency=120",
		},
		{
			name:     "moq",
			dest:     "moqt://user:password@127.0.0.1:0/stream?option=value#label",
			expected: "moqt://127.0.0.1:0/stream?option=value#label",
		},
		{
			name:     "whip",
			dest:     "whip://user:password@127.0.0.1:0/stream/whip?option=value#label",
			expected: "whip://127.0.0.1:0/stream/whip?option=value#label",
		},
		{
			name:     "whips",
			dest:     "whips://user:password@127.0.0.1:0/stream/whip?option=value#label",
			expected: "whips://127.0.0.1:0/stream/whip?option=value#label",
		},
		{
			name:     "invalid resolved URL",
			dest:     "rtmp://user:password@127.0.0.1:0/app/$G1#streamKey",
			expected: "<invalid URL>",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			logs := make(forwardInfoLogs, 1)
			m := &forward.Manager{
				PathName:     "test",
				Matches:      []string{"test", "%zz"},
				Forward:      conf.Forward{{Dest: ca.dest}},
				Parent:       logs,
				ReadTimeout:  conf.Duration(time.Second),
				WriteTimeout: conf.Duration(time.Second),
			}
			m.Initialize()
			m.Start(strm)
			defer m.Stop()

			select {
			case entry := <-logs:
				require.Len(t, entry.tags, 1)
				require.Regexp(t, `^[A-Z]+ dest [0-9]+ [0-9a-f]{8}$`, entry.tags[0])
				require.Equal(t, "forwarding to '"+ca.expected+"'", entry.message)

			case <-time.After(3 * time.Second):
				t.Fatal("forward destination did not log at Info level")
			}
		})
	}
}

func startLocalRTMPReceiver(t *testing.T) (string, <-chan string) {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	done := make(chan struct{})
	t.Cleanup(func() {
		close(done)
		ln.Close()
	})

	connectedPaths := make(chan string, 8)
	go func() {
		for {
			nconn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				sc := &gortmplib.ServerConn{RW: c}
				if connErr := sc.Initialize(); connErr != nil {
					return
				}
				if connErr := sc.AcceptConn(); connErr != nil {
					return
				}
				if connErr := sc.AcceptAction(); connErr != nil {
					return
				}
				connectedPaths <- sc.URL.RequestURI()
				r := &gortmplib.Reader{Conn: sc}
				if connErr := r.Initialize(); connErr != nil {
					return
				}
				for {
					if connErr := r.Read(); connErr != nil {
						return
					}
				}
			}(nconn)
		}
	}()

	return "rtmp://" + ln.Addr().String(), connectedPaths
}

func TestForwardASCDestLifecycleAndSupersede(t *testing.T) {
	media := &description.Media{
		Type:    description.MediaTypeVideo,
		Formats: []format.Format{test.FormatH264},
	}
	strm := &stream.Stream{
		OrigDesc:          &description.Session{Medias: []*description.Media{media}},
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		Parent:            test.NilLogger,
	}
	require.NoError(t, strm.Initialize())
	defer strm.Close()

	sub := &stream.SubStream{Stream: strm}
	require.NoError(t, sub.Initialize())

	store := &asc.Store{}
	destConf := conf.ForwardDest{ASCURL: "https://example.com/asc"}

	m := &forward.Manager{
		PathName:     "live",
		Forward:      conf.Forward{destConf},
		ASCStore:     store,
		ReadTimeout:  conf.Duration(2 * time.Second),
		WriteTimeout: conf.Duration(2 * time.Second),
		Parent:       test.NilLogger,
	}
	m.Initialize()
	m.Start(strm)
	defer m.Stop()

	// Without an ASC handshake, state must stay idle (no error spam)
	time.Sleep(150 * time.Millisecond)
	items := m.APIList().Items
	require.Len(t, items, 1)
	require.Equal(t, defs.APIForwardDestStateIdle, items[0].State)
	require.Empty(t, items[0].LastError)

	// Pump periodic IDR frames so gortmplib.Reader finishes analyzing cleanly
	pumpStop := make(chan struct{})
	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		ticker := time.NewTicker(40 * time.Millisecond)
		defer ticker.Stop()
		var pts int64
		for {
			select {
			case <-ticker.C:
				sub.WriteUnit(media, test.FormatH264, &unit.Unit{
					PTS:     pts,
					Payload: unit.PayloadH264{{5, 2, 3, 4}},
				})
				pts += 3600
			case <-pumpStop:
				return
			}
		}
	}()
	defer func() {
		close(pumpStop)
		<-pumpDone
	}()

	srv1, paths1 := startLocalRTMPReceiver(t)
	srv2, paths2 := startLocalRTMPReceiver(t)

	// First ASC handshake wakes the handler and connects to srv1
	store.ReplacePath("live", map[conf.ForwardDest]asc.ResolvedDest{
		destConf: {URL: srv1 + "/app#tok1?clientConfigId=cfg1", ConfigID: "cfg1"},
	}, time.Minute)

	select {
	case reqURI := <-paths1:
		require.Equal(t, "/app/tok1?clientConfigId=cfg1", reqURI)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for first ASC forward connection")
	}

	// Second ASC handshake supersedes srv1 and switches immediately to srv2
	store.ReplacePath("live", map[conf.ForwardDest]asc.ResolvedDest{
		destConf: {URL: srv2 + "/app#tok2?clientConfigId=cfg2", ConfigID: "cfg2"},
	}, time.Minute)

	select {
	case reqURI := <-paths2:
		require.Equal(t, "/app/tok2?clientConfigId=cfg2", reqURI)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for superseded ASC forward connection")
	}
}

func TestForwardASCDestErrorRetryAndClear(t *testing.T) {
	media := &description.Media{
		Type:    description.MediaTypeVideo,
		Formats: []format.Format{test.FormatH264},
	}
	strm := &stream.Stream{
		OrigDesc:          &description.Session{Medias: []*description.Media{media}},
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		Parent:            test.NilLogger,
	}
	require.NoError(t, strm.Initialize())
	defer strm.Close()

	sub := &stream.SubStream{Stream: strm}
	require.NoError(t, sub.Initialize())

	destConf := conf.ForwardDest{ASCURL: "https://example.com/asc"}

	// Manager with nil ASCStore stays idle and stops cleanly
	nilStoreMgr := &forward.Manager{
		PathName:     "live",
		Forward:      conf.Forward{destConf},
		ReadTimeout:  conf.Duration(time.Second),
		WriteTimeout: conf.Duration(time.Second),
		Parent:       test.NilLogger,
	}
	nilStoreMgr.Initialize()
	nilStoreMgr.Start(strm)
	time.Sleep(50 * time.Millisecond)
	nilStoreMgr.Stop()

	// Allocate and immediately close a local port to force dial error
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	closedAddr := ln.Addr().String()
	require.NoError(t, ln.Close())

	store := &asc.Store{}
	store.ReplacePath("live", map[conf.ForwardDest]asc.ResolvedDest{
		destConf: {URL: "rtmp://" + closedAddr + "/app#tok_dead"},
	}, time.Minute)

	m := &forward.Manager{
		PathName:     "live",
		Forward:      conf.Forward{destConf},
		ASCStore:     store,
		ReadTimeout:  conf.Duration(time.Second),
		WriteTimeout: conf.Duration(time.Second),
		Parent:       test.NilLogger,
	}
	m.Initialize()
	m.Start(strm)
	defer m.Stop()

	// Handler hits error state when dial fails
	require.Eventually(t, func() bool {
		items := m.APIList().Items
		return len(items) == 1 && items[0].State == defs.APIForwardDestStateError && items[0].LastError != ""
	}, 5*time.Second, 50*time.Millisecond)

	// Start pumping frames and replace with a reachable server; retry wait must wake immediately
	pumpStop := make(chan struct{})
	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		ticker := time.NewTicker(40 * time.Millisecond)
		defer ticker.Stop()
		var pts int64
		for {
			select {
			case <-ticker.C:
				sub.WriteUnit(media, test.FormatH264, &unit.Unit{
					PTS:     pts,
					Payload: unit.PayloadH264{{5, 2, 3, 4}},
				})
				pts += 3600
			case <-pumpStop:
				return
			}
		}
	}()
	defer func() {
		close(pumpStop)
		<-pumpDone
	}()

	srv, paths := startLocalRTMPReceiver(t)
	store.ReplacePath("live", map[conf.ForwardDest]asc.ResolvedDest{
		destConf: {URL: srv + "/app#tok_live"},
	}, time.Minute)

	select {
	case reqURI := <-paths:
		require.Equal(t, "/app/tok_live", reqURI)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for immediate ASC recovery after retry wakeup")
	}

	// Clearing ASC config while forwarding transitions handler back to idle
	store.ClearPath("live")
	require.Eventually(t, func() bool {
		items := m.APIList().Items
		return len(items) == 1 && items[0].State == defs.APIForwardDestStateIdle
	}, 5*time.Second, 50*time.Millisecond)
}
