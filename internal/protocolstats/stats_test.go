package protocolstats

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type partialWriter struct{ *httptest.ResponseRecorder }

func (w partialWriter) Write(p []byte) (int, error) {
	return len(p) / 2, io.ErrShortWrite
}

func TestHTTPAccounting(t *testing.T) {
	var r Registry
	s := Servers{Registry: &r}
	req := httptest.NewRequest(http.MethodGet, "/cam.flv", nil)
	require.Equal(t, "direct", Entry(req))
	req = WithEntry(req, "unified")
	w := &Response{ResponseWriter: partialWriter{httptest.NewRecorder()}}
	c := Connection{ID: uuid.NewString(), Type: "httpFlvConn"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	finish := r.Track(req, w, c, func() uint64 { return 2 }, cancel)
	n, err := w.Write([]byte("abcdef"))
	require.ErrorIs(t, err, io.ErrShortWrite)
	require.Equal(t, 3, n)

	active := r.Snapshot()
	require.Len(t, active.Connections, 1)
	require.Equal(t, uint64(3), active.Connections[0].OutboundBytes)
	expected := Output{
		Type: c.Type, Entry: "unified", Requests: 1, Active: 1, OutboundBytes: 3, OutboundFramesDiscarded: 2,
	}
	require.Equal(t, []Output{expected}, active.Outputs)
	require.False(t, s.Kick("httpFmp4Conn", c.ID))
	require.NoError(t, ctx.Err())
	require.True(t, s.Kick(c.Type, c.ID))
	require.ErrorIs(t, ctx.Err(), context.Canceled)
	finish()
	expected.Active = 0
	require.False(t, s.Kick(c.Type, c.ID))
	ended := r.Snapshot()
	require.Empty(t, ended.Connections)
	require.Equal(t, []Output{expected}, ended.Outputs)
}
