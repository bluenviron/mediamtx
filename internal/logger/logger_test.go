package logger_test

import (
	"bytes"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/logger"
)

func TestLoggerToStdout(t *testing.T) {
	for _, ca := range []struct {
		name         string
		structured   bool
		separateTags bool
		expected     string
	}{
		{
			"plain",
			false,
			true,
			"2003/11/04 23:15:08 INF [RTSP] [RTMP] [c->s] test format 123\n",
		},
		{
			"structured legacy",
			true,
			false,
			`{"timestamp":"2003-11-04T23:15:08.000431232Z",` +
				`"level":"INF","message":"[RTSP] [RTMP] [c->s] test format 123"}` + "\n",
		},
		{
			"structured separate tags",
			true,
			true,
			`{"timestamp":"2003-11-04T23:15:08.000431232Z",` +
				`"level":"INF","tags":["RTSP","RTMP","c->s"],"message":"test format 123"}` + "\n",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			var buf bytes.Buffer

			l := &logger.Logger{
				Destinations:           []logger.Destination{logger.DestinationStdout},
				Structured:             ca.structured,
				StructuredSeparateTags: ca.separateTags,
				TimeNow:                func() time.Time { return time.Date(2003, 11, 4, 23, 15, 8, 431232, time.UTC) },
				Stdout:                 &buf,
			}
			err := l.Initialize()
			require.NoError(t, err)
			defer l.Close()

			outer := &logger.InlineWriter{Parent: l, Tag: "RTSP"}
			inner := &logger.InlineWriter{Parent: outer, Tag: "RTMP"}
			inner.Log(logger.Info, []string{"c->s"}, "test format %d", 123)

			require.Equal(t, ca.expected, buf.String())
		})
	}
}

func TestLoggerToFile(t *testing.T) {
	for _, ca := range []struct {
		name         string
		structured   bool
		separateTags bool
		expected     string
	}{
		{
			"plain",
			false,
			false,
			"2003/11/04 23:15:08 INF [path quotes\" and %] [RTSP source] test\tline\n\x1b\n",
		},
		{
			"structured legacy",
			true,
			false,
			`{"timestamp":"2003-11-04T23:15:08Z",` +
				`"level":"INF","message":"[path quotes\" and %] [RTSP source] test\tline\n\u001b"}` + "\n",
		},
		{
			"structured separate tags",
			true,
			true,
			`{"timestamp":"2003-11-04T23:15:08Z",` +
				`"level":"INF","tags":["path quotes\" and %","RTSP source"],"message":"test\tline\n\u001b"}` + "\n",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			tempFile, err := os.CreateTemp(t.TempDir(), "mtx-logger-")
			require.NoError(t, err)
			defer tempFile.Close()

			l := &logger.Logger{
				Level:                  logger.Debug,
				Destinations:           []logger.Destination{logger.DestinationFile},
				Structured:             ca.structured,
				StructuredSeparateTags: ca.separateTags,
				File:                   tempFile.Name(),
				TimeNow:                func() time.Time { return time.Date(2003, 11, 4, 23, 15, 8, 0, time.UTC) },
			}
			err = l.Initialize()
			require.NoError(t, err)
			defer l.Close()

			l.Log(logger.Info, []string{"path quotes\" and %", "RTSP source"}, "test\t%s", "line\n\x1b")

			buf, err := os.ReadFile(tempFile.Name())
			require.NoError(t, err)
			require.Equal(t, ca.expected, string(buf))
		})
	}
}

func TestLoggerReload(t *testing.T) {
	var buf bytes.Buffer

	l := &logger.Logger{
		Level:        logger.Warn,
		Destinations: []logger.Destination{logger.DestinationStdout},
		TimeNow:      func() time.Time { return time.Date(2003, 11, 4, 23, 15, 8, 431232, time.UTC) },
		Stdout:       &buf,
	}
	err := l.Initialize()
	require.NoError(t, err)
	defer l.Close()

	l.Log(logger.Info, nil, "ignored")
	require.Empty(t, buf.String())

	l.Level = logger.Info
	l.Structured = true
	err = l.Reload()
	require.NoError(t, err)

	l.Log(logger.Info, nil, "test")
	require.Equal(t, `{"timestamp":"2003-11-04T23:15:08.000431232Z","level":"INF","message":"test"}`+"\n", buf.String())

	buf.Reset()
	l.StructuredSeparateTags = true
	err = l.Reload()
	require.NoError(t, err)

	const withSeparateTags = `{"timestamp":"2003-11-04T23:15:08.000431232Z",` +
		`"level":"INF","tags":[],"message":"test"}` + "\n"
	l.Log(logger.Info, nil, "test")
	require.Equal(t, withSeparateTags, buf.String())

	// failure keeps the previous configuration
	buf.Reset()
	l.Level = logger.Debug
	l.Destinations = []logger.Destination{logger.DestinationFile}
	l.Structured = false
	l.StructuredSeparateTags = false
	l.File = "/nonexistent/dir/file.log"
	err = l.Reload()
	require.Error(t, err)

	l.Log(logger.Debug, nil, "ignored")
	require.Empty(t, buf.String())
	l.Log(logger.Info, nil, "test")
	require.Equal(t, withSeparateTags, buf.String())
}
