package httpp_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp"
)

type logEntry struct {
	tags    []string
	message string
}

type testLogger struct {
	mutex   sync.Mutex
	entries []logEntry
}

func (l *testLogger) Log(_ logger.Level, tags []string, format string, args ...any) {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	l.entries = append(l.entries, logEntry{tags: tags, message: strings.TrimSpace(fmt.Sprintf(format, args...))})
}

func TestLoggerTransport(t *testing.T) {
	const link = `<turn:relay.example>; rel="ice-server"; username="relay-user"; credential="relay-password"`
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.Equal(t, "offer", string(body))
		w.Header().Set("Content-Type", "application/sdp")
		w.Header().Set("Link", link)
		w.Header().Set("Set-Cookie", "secret")
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte("answer")) //nolint:errcheck
	}))
	defer s.Close()

	l := &testLogger{}
	c := &http.Client{Transport: &httpp.LoggerTransport{Transport: http.DefaultTransport, Log: l}}

	req, err := http.NewRequest(http.MethodPost, s.URL+"/test", strings.NewReader("offer"))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("Content-Type", "application/sdp")

	res, err := c.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()

	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	require.Equal(t, "answer", string(body))
	require.Equal(t, link, res.Header.Get("Link"))

	require.Len(t, l.entries, 2)
	require.Equal(t, []string{"c->s"}, l.entries[0].tags)
	require.Contains(t, l.entries[0].message, "POST /test HTTP/1.1")
	require.Contains(t, l.entries[0].message, "Authorization: <redacted>")
	require.NotContains(t, l.entries[0].message, "secret")
	require.Contains(t, l.entries[0].message, "offer")
	require.Equal(t, []string{"s->c"}, l.entries[1].tags)
	require.Contains(t, l.entries[1].message, "HTTP/1.1 201 Created")
	require.Contains(t, l.entries[1].message, "Set-Cookie: <redacted>")
	require.Contains(t, l.entries[1].message,
		`Link: <turn:relay.example>; rel="ice-server"; username="<redacted>"; credential="<redacted>"`)
	require.NotContains(t, l.entries[1].message, "relay-user")
	require.NotContains(t, l.entries[1].message, "relay-password")
	require.Contains(t, l.entries[1].message, "answer")
}

func TestLoggerTransportNoBody(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write(make([]byte, 100)) //nolint:errcheck
	}))
	defer s.Close()

	l := &testLogger{}
	c := &http.Client{Transport: &httpp.LoggerTransport{Transport: http.DefaultTransport, Log: l}}

	res, err := c.Get(s.URL)
	require.NoError(t, err)
	defer res.Body.Close()

	require.Len(t, l.entries, 2)
	require.Equal(t, []string{"c->s"}, l.entries[0].tags)
	require.Contains(t, l.entries[0].message, "GET / HTTP/1.1")
	require.Contains(t, l.entries[1].message, "(body of 100 bytes)")
}
