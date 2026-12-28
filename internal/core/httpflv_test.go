package core

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
)

func TestHTTPFLV(t *testing.T) {
	p, ok := newInstance(t, `
rtsp: false
rtmp: false
webrtc: false
hls: false
moq: false
srt: false
httpFLVAddress: 127.0.0.1:18081
authInternalUsers:
  - user: viewer
    pass: secret
    permissions:
      - action: read
paths:
  live/cam:
    alwaysAvailable: true
    alwaysAvailableTracks:
      - codec: H264
  unsupported:
    alwaysAvailable: true
    alwaysAvailableTracks:
      - codec: Opus
  offline:
`)
	require.True(t, ok)
	defer p.Close()
	require.Nil(t, p.httpFLVServer)

	patch := func(data string) {
		t.Helper()
		var in conf.OptionalGlobal
		require.NoError(t, json.Unmarshal([]byte(data), &in))
		require.NoError(t, p.APIConfigGlobalPatch(t.Context(), in))
	}
	patch(`{"httpFLV":true}`)

	// The API replies before the new listeners have started.
	require.Eventually(t, func() bool {
		conn, err := net.DialTimeout("tcp", "127.0.0.1:18081", time.Second)
		if err != nil {
			return false
		}
		conn.Close()
		return true
	}, 5*time.Second, 20*time.Millisecond)

	client := &http.Client{Timeout: 5 * time.Second}
	request := func(method, path string, authenticated bool, status int) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, "http://127.0.0.1:18081/"+path, nil)
		require.NoError(t, err)
		req.Header.Set("Origin", "https://example.com")
		if authenticated {
			req.SetBasicAuth("viewer", "secret")
		}
		res, err := client.Do(req)
		require.NoError(t, err)
		t.Cleanup(func() { res.Body.Close() })
		require.Equal(t, status, res.StatusCode)
		return res
	}

	const path = "live/cam.flv?example=1"
	preflight := request(http.MethodOptions, path, false, http.StatusNoContent)
	require.Equal(t, "https://example.com", preflight.Header.Get("Access-Control-Allow-Origin"))
	require.Contains(t, preflight.Header.Get("Access-Control-Allow-Headers"), "Authorization")
	unauthorized := request(http.MethodGet, path, false, http.StatusUnauthorized)
	require.Equal(t, `Basic realm="mediamtx"`, unauthorized.Header.Get("WWW-Authenticate"))
	request(http.MethodPost, path, true, http.StatusMethodNotAllowed)
	request(http.MethodGet, "live/cam", true, http.StatusNotFound)
	request(http.MethodGet, "offline.flv", true, http.StatusNotFound)
	request(http.MethodGet, "unsupported.flv", true, http.StatusUnsupportedMediaType)

	res := request(http.MethodGet, path, true, http.StatusOK)
	require.Equal(t, "video/x-flv", res.Header.Get("Content-Type"))
	buf := make([]byte, 14)
	_, err := io.ReadFull(res.Body, buf)
	require.NoError(t, err)
	require.Equal(t, []byte{'F', 'L', 'V', 1, 1, 0, 0, 0, 9, 0, 0, 0, 0, 9}, buf)
	list, err := p.pathManager.APIReadersList("live/cam")
	require.NoError(t, err)
	require.Len(t, list.Items, 1)
	require.Equal(t, defs.APIPathReaderTypeHTTPFLVConn, list.Items[0].Type)

	patch(`{"httpFLV":false}`)
	_, err = io.Copy(io.Discard, res.Body)
	require.NoError(t, err)
	list, err = p.pathManager.APIReadersList("live/cam")
	require.NoError(t, err)
	require.Empty(t, list.Items)
}
