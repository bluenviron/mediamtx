package core

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
)

func TestHTTPFMP4(t *testing.T) {
	p, ok := newInstance(t, `
rtsp: false
rtmp: false
hls: false
webrtc: true
webrtcAddress: 127.0.0.1:0
webrtcLocalUDPAddress: 127.0.0.1:0
moq: false
srt: false
httpFLV: true
httpFLVAddress: 127.0.0.1:0
httpFMP4: true
httpFMP4Address: 127.0.0.1:18084
httpFMP4AllowOrigins: ["https://viewer.example"]
httpLive: true
httpLiveAddress: 127.0.0.1:18085
dashboard: true
dashboardAddress: 127.0.0.1:18086
authInternalUsers:
  - user: viewer
    pass: secret
    permissions:
      - action: read
  - user: admin
    pass: secret
    permissions:
      - action: api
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
	const direct = "http://127.0.0.1:18084"
	const live = "http://127.0.0.1:18085"
	const dashboard = "http://127.0.0.1:18086"
	client := &http.Client{Timeout: 12 * time.Second}
	request := func(method, url, user string, status int) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, url, nil)
		require.NoError(t, err)
		if user != "" {
			req.SetBasicAuth(user, "secret")
		}
		if method == http.MethodOptions {
			req.Header.Set("Origin", "https://viewer.example")
		}
		res, err := client.Do(req)
		require.NoError(t, err)
		t.Cleanup(func() { res.Body.Close() })
		require.Equal(t, status, res.StatusCode, url)
		return res
	}
	for _, url := range []string{direct + "/live/cam.mp4", live + "/fmp4/live/cam.mp4"} {
		preflight := request(http.MethodOptions, url, "", http.StatusNoContent)
		require.Equal(t, "https://viewer.example", preflight.Header.Get("Access-Control-Allow-Origin"))
		request(http.MethodGet, url, "", http.StatusUnauthorized)
		request(http.MethodPost, url, "viewer", http.StatusMethodNotAllowed)
	}
	request(http.MethodGet, direct+"/unsupported.mp4", "viewer", http.StatusUnsupportedMediaType)
	request(http.MethodGet, direct+"/offline.mp4", "viewer", http.StatusNotFound)
	request(http.MethodGet, direct+"/live/cam.flv", "viewer", http.StatusNotFound)
	for _, route := range []string{
		"/status", "/api/v3/config/global/get", "/pprof/", "/hls/live/cam/", "/webrtc/live/cam/publish",
	} {
		request(http.MethodGet, live+route, "admin", http.StatusNotFound)
	}
	request(http.MethodPost, live+"/webrtc/live/cam/whip", "admin", http.StatusNotFound)
	request(http.MethodGet, live+"/webrtc/live/cam/", "viewer", http.StatusOK)
	request(http.MethodGet, dashboard+"/media/fmp4/live/cam.mp4", "", http.StatusUnauthorized)
	res := request(http.MethodGet, dashboard+"/status", "admin", http.StatusOK)
	var data struct {
		Endpoints map[string]string `json:"endpoints"`
	}
	require.NoError(t, json.NewDecoder(res.Body).Decode(&data))
	require.Equal(t, "http://{host}:18085/fmp4", data.Endpoints["HTTP-fMP4"])

	readMP4 := func(url, user string) *http.Response {
		t.Helper()
		stream := request(http.MethodGet, url, user, http.StatusOK)
		require.Contains(t, stream.Header.Get("Content-Type"), "video/mp4")
		header := make([]byte, 8)
		_, err := io.ReadFull(stream.Body, header)
		require.NoError(t, err)
		require.Equal(t, "ftyp", string(header[4:]))
		return stream
	}
	shared := readMP4(live+"/fmp4/live/cam.mp4?x=1", "viewer")
	list, err := p.pathManager.APIReadersList("live/cam")
	require.NoError(t, err)
	require.Len(t, list.Items, 1)
	require.Equal(t, defs.APIPathReaderTypeHTTPFMP4Conn, list.Items[0].Type)
	preview := readMP4(dashboard+"/media/fmp4/live/cam.mp4", "admin")
	preview.Body.Close()
	flv := request(http.MethodGet, live+"/flv/live/cam.flv", "viewer", http.StatusOK)
	require.Equal(t, "video/x-flv", flv.Header.Get("Content-Type"))
	flv.Body.Close()

	var change conf.OptionalGlobal
	require.NoError(t, json.Unmarshal([]byte(`{"httpLive":false}`), &change))
	require.NoError(t, p.APIConfigGlobalPatch(t.Context(), change))
	_, err = io.Copy(io.Discard, shared.Body)
	require.NoError(t, err)
	// Disabling the unified listener leaves the direct listener available.
	readMP4(direct+"/live/cam.mp4", "viewer").Body.Close()
	require.Eventually(t, func() bool {
		snap := p.stats.Snapshot()
		if len(snap.Outputs) != 4 || len(snap.Connections) != 0 {
			return false
		}
		for _, o := range snap.Outputs {
			if o.Requests != 1 || o.Active != 0 || o.OutboundBytes == 0 {
				return false
			}
		}
		return true
	}, 2*time.Second, 10*time.Millisecond)
}
