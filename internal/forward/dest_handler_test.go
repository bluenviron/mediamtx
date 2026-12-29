package forward_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/forward"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/test"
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
