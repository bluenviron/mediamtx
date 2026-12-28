package core

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
)

func TestDashboard(t *testing.T) {
	p, ok := newInstance(t, `
rtsp: false
rtmp: false
hls: false
webrtc: false
moq: false
srt: false
dashboard: true
dashboardAddress: 127.0.0.1:18082
httpFLV: true
httpFLVAddress: 127.0.0.1:18083
authInternalUsers:
  - user: viewer
    pass: secret
    permissions:
      - action: api
      - action: read
  - user: admin
    pass: secret
    permissions: [{action: api}, {action: dashboardConfig}]
  - user: observer
    pass: secret
    permissions:
      - action: api
paths:
  live/cam:
    alwaysAvailable: true
    alwaysAvailableTracks:
      - codec: H264
`)
	require.True(t, ok)
	defer p.Close()
	require.Nil(t, p.api)

	client := &http.Client{Timeout: 8 * time.Second}
	type response struct {
		Header http.Header
		Body   io.Reader
	}
	request := func(method, path, user, origin string, status int) response {
		t.Helper()
		req, err := http.NewRequest(method, "http://127.0.0.1:18082"+path, nil)
		require.NoError(t, err)
		if user != "" {
			req.SetBasicAuth(user, "secret")
		}
		req.Header.Set("Origin", origin)
		if path != "/kick" {
			req.Header.Set("X-MediaMTX-Kick", "1")
		}
		res, err := client.Do(req)
		require.NoError(t, err)
		t.Cleanup(func() { res.Body.Close() })
		require.Equal(t, status, res.StatusCode)
		return response{Header: res.Header, Body: res.Body}
	}

	unauthorized := request(http.MethodGet, "/status", "", "", http.StatusUnauthorized)
	require.Equal(t, `Basic realm="mediamtx"`, unauthorized.Header.Get("WWW-Authenticate"))
	request(http.MethodGet, "/status", "viewer", "https://example.com", http.StatusForbidden)
	request(http.MethodPost, "/status", "viewer", "", http.StatusMethodNotAllowed)
	request(http.MethodGet, "/v3/config/global/get", "viewer", "", http.StatusNotFound)
	index := request(http.MethodGet, "/", "viewer", "", http.StatusOK)
	body, err := io.ReadAll(index.Body)
	require.NoError(t, err)
	require.Contains(t, string(body), "MediaMTX")

	status := request(http.MethodGet, "/status", "observer", "", http.StatusOK)
	var data struct {
		Paths []struct {
			Name      string `json:"name"`
			Available bool   `json:"available"`
		} `json:"paths"`
		Endpoints map[string]string `json:"endpoints"`
	}
	require.NoError(t, json.NewDecoder(status.Body).Decode(&data))
	require.Len(t, data.Paths, 1)
	require.Equal(t, "live/cam", data.Paths[0].Name)
	require.True(t, data.Paths[0].Available)
	require.Equal(t, map[string]string{"HTTP-FLV": "http://{host}:18083"}, data.Endpoints)

	const preview = "/media/flv/live/cam.flv"
	request(http.MethodGet, preview, "observer", "", http.StatusUnauthorized)
	res := request(http.MethodGet, preview, "viewer", "", http.StatusOK)
	header := make([]byte, 14)
	_, err = io.ReadFull(res.Body, header)
	require.NoError(t, err)
	require.Equal(t, "FLV", string(header[:3]))

	require.Eventually(t, func() bool {
		return len(p.stats.Snapshot().Connections) == 1
	}, time.Second, 10*time.Millisecond)
	current := p.stats.Snapshot().Connections[0]
	require.Equal(t, "dashboard", current.Entry)
	require.GreaterOrEqual(t, current.OutboundBytes, uint64(len(header)))
	kick := "/kick?type=" + current.Type + "&id=" + current.ID
	require.Empty(t, status.Header.Get("X-MediaMTX-Can-Kick"))
	request(http.MethodPost, kick, "viewer", "", http.StatusForbidden)
	request(http.MethodPost, "/kick", "admin", "", http.StatusForbidden)
	request(http.MethodPost, kick, "admin", "https://example.com", http.StatusForbidden)
	admin := request(http.MethodGet, "/status", "admin", "", http.StatusOK)
	require.Equal(t, "1", admin.Header.Get("X-MediaMTX-Can-Kick"))
	request(http.MethodPost, kick, "admin", "", http.StatusNoContent)
	_, err = io.Copy(io.Discard, res.Body)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		return len(p.stats.Snapshot().Connections) == 0
	}, time.Second, 10*time.Millisecond)
	request(http.MethodPost, kick, "admin", "", http.StatusNotFound)
	res = request(http.MethodGet, preview, "viewer", "", http.StatusOK)
	var change conf.OptionalGlobal
	require.NoError(t, json.Unmarshal([]byte(`{"dashboard":false}`), &change))
	require.NoError(t, p.APIConfigGlobalPatch(t.Context(), change))
	_, err = io.Copy(io.Discard, res.Body)
	require.NoError(t, err)
}
