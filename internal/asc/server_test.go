package asc

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/test"
)

type testParent struct {
	logger.Writer
}

func (testParent) OnFatalError(context.Context, error) {}

type testAuthManager struct {
	allowUser string
	allowPass string
}

func (m *testAuthManager) Authenticate(req *auth.Request) (*auth.Result, *auth.Error) {
	if m.allowUser == "" {
		return &auth.Result{}, nil
	}
	if req.Credentials.User == m.allowUser && req.Credentials.Pass == m.allowPass {
		return &auth.Result{User: m.allowUser}, nil
	}
	return nil, &auth.Error{AskCredentials: true}
}

func pickFreeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	return addr
}

func sampleUpstreamResponse(configID string, token string, width int, height int, codec string) map[string]any {
	return map[string]any{
		"meta": map[string]any{
			"config_id":      configID,
			"schema_version": "2025-01-25",
			"service":        "IVS",
		},
		"custom_extra_field": "preserve-me",
		"ingest_endpoints": []map[string]any{
			{
				"protocol":       "RTMP",
				"url_template":   "rtmp://edge.live-video.net/app/{stream_key}",
				"authentication": token,
			},
			{
				"protocol":       "RTMPS",
				"url_template":   "rtmps://edge.live-video.net/app/{stream_key}",
				"authentication": token,
			},
		},
		"encoder_configurations": []map[string]any{
			{
				"type":         codec,
				"width":        width,
				"height":       height,
				"canvas_index": 0,
				"framerate":    map[string]any{"numerator": 60, "denominator": 1},
				"settings":     map[string]any{"bitrate": 6000, "bf": 3, "keyint_sec": 2},
			},
		},
		"audio_configurations": map[string]any{
			"live": []map[string]any{
				{
					"codec":    "aac",
					"channels": 2,
					"track_id": 0,
					"settings": map[string]any{"bitrate": 160},
				},
			},
			"vod": []any{},
		},
	}
}

func TestServerDualChannelAndMismatch(t *testing.T) {
	// Mock upstream ASC server returning matching tracks for keyA/keyB, and 720p for keyMismatch
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		var req map[string]any
		require.NoError(t, json.Unmarshal(raw, &req))

		authKey, _ := req["authentication"].(string)
		w.Header().Set("Content-Type", "application/json")
		switch authKey {
		case "keyA?bandwidthtest=true":
			_ = json.NewEncoder(w).Encode(sampleUpstreamResponse("cfg-a", "v1_tok_a", 1920, 1080, "obs_nvenc_h264_tex"))
		case "keyB?bandwidthtest=true":
			_ = json.NewEncoder(w).Encode(sampleUpstreamResponse("cfg-b", "v1_tok_b", 1920, 1080, "obs_nvenc_h264_tex"))
		case "keyMismatch?bandwidthtest=true":
			_ = json.NewEncoder(w).Encode(sampleUpstreamResponse("cfg-m", "v1_tok_m", 1280, 720, "obs_nvenc_h264_tex"))
		default:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"bad key"}`))
		}
	}))
	defer upstream.Close()

	destPrimary := conf.ForwardDest{ASCURL: upstream.URL}
	destSecondOK := conf.ForwardDest{ASCURL: upstream.URL, ASCKey: "keyB"}
	destSecondMismatch := conf.ForwardDest{ASCURL: upstream.URL, ASCKey: "keyMismatch"}

	store := &Store{}
	addr := pickFreeAddr(t)
	srv := &Server{
		Address:        addr,
		ReadTimeout:    conf.Duration(5 * time.Second),
		WriteTimeout:   conf.Duration(5 * time.Second),
		RTMPAddress:    ":19350",
		RTMPSAddress:   ":19360",
		RTMPEncryption: conf.EncryptionNo,
		PathConfs: map[string]*conf.Path{
			"dual": {
				Name:    "dual",
				Forward: conf.Forward{destPrimary, destSecondOK, destSecondMismatch},
			},
		},
		AuthManager: &testAuthManager{allowUser: "admin", allowPass: "pass123"},
		Store:       store,
		Parent:      testParent{Writer: test.NilLogger},
	}
	require.NoError(t, srv.Initialize())
	defer srv.Close()

	client := &http.Client{Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()

	postBody := []byte(`{"authentication":"keyA?bandwidthtest=true","client":{"name":"obs-studio"}}`)

	// Unauthenticated request must return 401
	unauthRes, err := client.Post("http://"+addr+"/dual", "application/json", bytes.NewReader(postBody))
	require.NoError(t, err)
	unauthRes.Body.Close()
	require.Equal(t, http.StatusUnauthorized, unauthRes.StatusCode)

	// Authenticated via query params must succeed and preserve creds in returned url_template
	res, err := client.Post(
		"http://"+addr+"/dual?user=admin&pass=pass123",
		"application/json",
		bytes.NewReader(postBody),
	)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, http.StatusOK, res.StatusCode)

	var out map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&out))
	require.Equal(t, "preserve-me", out["custom_extra_field"])

	eps := out["ingest_endpoints"].([]any)
	require.Len(t, eps, 2)
	ep0 := eps[0].(map[string]any)
	require.Equal(t, "rtmp://127.0.0.1:19350/{stream_key}?pass=pass123&user=admin", ep0["url_template"])
	require.Equal(t, "dual", ep0["authentication"])

	// Primary and matching secondary must both be stored with bandwidthtest preserved
	eA, okA, _, cancelA := store.Watch("dual", destPrimary)
	defer cancelA()
	require.True(t, okA)
	require.Equal(t, "cfg-a", eA.ConfigID)
	require.Equal(t, "rtmps://edge.live-video.net/app#v1_tok_a?bandwidthtest=true&clientConfigId=cfg-a", eA.URL)

	eB, okB, _, cancelB := store.Watch("dual", destSecondOK)
	defer cancelB()
	require.True(t, okB)
	require.Equal(t, "cfg-b", eB.ConfigID)
	require.Equal(t, "rtmps://edge.live-video.net/app#v1_tok_b?bandwidthtest=true&clientConfigId=cfg-b", eB.URL)

	// Mismatched secondary must NOT be stored
	_, okM, _, cancelM := store.Watch("dual", destSecondMismatch)
	defer cancelM()
	require.False(t, okM)

	// Upstream error on primary clears previous entries and forwards status to OBS
	badRes, err := client.Post(
		"http://"+addr+"/dual?user=admin&pass=pass123",
		"application/json",
		bytes.NewReader([]byte(`{"authentication":"wrong"}`)),
	)
	require.NoError(t, err)
	badRes.Body.Close()
	require.Equal(t, http.StatusUnauthorized, badRes.StatusCode)

	_, okAAfterErr, _, cancelA2 := store.Watch("dual", destPrimary)
	defer cancelA2()
	require.False(t, okAAfterErr)
}

func TestServerNoGoroutineLeak(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(sampleUpstreamResponse("cfg-1", "v1_tok", 1920, 1080, "obs_nvenc_h264_tex"))
	}))
	defer upstream.Close()

	runtime.GC()
	time.Sleep(50 * time.Millisecond)
	before := runtime.NumGoroutine()

	addr := pickFreeAddr(t)
	srv := &Server{
		Address:      addr,
		ReadTimeout:  conf.Duration(5 * time.Second),
		WriteTimeout: conf.Duration(5 * time.Second),
		RTMPAddress:  ":19350",
		PathConfs: map[string]*conf.Path{
			"live": {
				Name:    "live",
				Forward: conf.Forward{{ASCURL: upstream.URL}},
			},
		},
		AuthManager: &testAuthManager{},
		Store:       &Store{},
		Parent:      testParent{Writer: test.NilLogger},
	}
	require.NoError(t, srv.Initialize())

	tr := &http.Transport{}
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	for range 5 {
		res, err := client.Post(
			"http://"+addr+"/live",
			"application/json",
			bytes.NewReader([]byte(`{"authentication":"live_key"}`)),
		)
		require.NoError(t, err)
		_, _ = io.Copy(io.Discard, res.Body)
		res.Body.Close()
		require.Equal(t, http.StatusOK, res.StatusCode)
	}
	tr.CloseIdleConnections()
	srv.Close()

	require.Eventually(t, func() bool {
		runtime.GC()
		return runtime.NumGoroutine() <= before+2
	}, 3*time.Second, 50*time.Millisecond, "goroutine count did not return near baseline")
}

func TestServerErrorAndEdgePaths(t *testing.T) {
	// Closed upstream server to trigger network error
	deadUpstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	deadURL := deadUpstream.URL
	deadUpstream.Close()

	// Configurable mock upstream responding according to authentication key
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, readErr := io.ReadAll(r.Body)
		require.NoError(t, readErr)
		var req map[string]any
		require.NoError(t, json.Unmarshal(raw, &req))
		authKey, _ := req["authentication"].(string)

		w.Header().Set("Content-Type", "application/json")
		switch authKey {
		case "ok_primary":
			_ = json.NewEncoder(w).Encode(sampleUpstreamResponse("cfg-ok", "v1_ok", 1920, 1080, "obs_nvenc_h264_tex"))
		case "err_status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": map[string]any{"result": "error", "html_en_us": "unsupported"},
			})
		case "no_endpoints":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"meta":             map[string]any{"config_id": "cfg-empty"},
				"ingest_endpoints": []any{},
			})
		case "bad_scheme":
			resp := sampleUpstreamResponse("cfg-bad", "v1_bad", 1920, 1080, "obs_nvenc_h264_tex")
			resp["ingest_endpoints"] = []map[string]any{
				{"protocol": "RTMPS", "url_template": "https://edge.example.com/app/{stream_key}"},
			}
			_ = json.NewEncoder(w).Encode(resp)
		case "bad_json":
			_, _ = w.Write([]byte("{not-json"))
		case "http_500":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"boom"}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer upstream.Close()

	store := &Store{}
	addr := pickFreeAddr(t)
	srv := &Server{
		Address:      addr,
		ReadTimeout:  conf.Duration(5 * time.Second),
		WriteTimeout: conf.Duration(5 * time.Second),
		RTMPAddress:  ":19350",
		PathConfs: map[string]*conf.Path{
			"static_only": {
				Name:    "static_only",
				Forward: conf.Forward{{Dest: "rtmp://127.0.0.1:1935/live#k"}},
			},
			"primary_only": {
				Name:    "primary_only",
				Forward: conf.Forward{{ASCURL: upstream.URL}},
			},
			"dead_primary": {
				Name:    "dead_primary",
				Forward: conf.Forward{{ASCURL: deadURL}},
			},
			"secondary_errors": {
				Name: "secondary_errors",
				Forward: conf.Forward{
					{ASCURL: upstream.URL},
					{ASCURL: deadURL, ASCKey: "sec_dead"},
					{ASCURL: upstream.URL, ASCKey: "http_500"},
					{ASCURL: upstream.URL, ASCKey: "err_status"},
					{ASCURL: upstream.URL, ASCKey: "no_endpoints"},
					{ASCURL: upstream.URL, ASCKey: "bad_scheme"},
				},
			},
		},
		AuthManager: &testAuthManager{},
		Store:       store,
		Parent:      testParent{Writer: test.NilLogger},
	}
	require.NoError(t, srv.Initialize())
	defer srv.Close()

	client := &http.Client{Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()

	post := func(path string, body string) int {
		t.Helper()
		res, err := client.Post("http://"+addr+"/"+path, "application/json", strings.NewReader(body))
		require.NoError(t, err)
		_, _ = io.Copy(io.Discard, res.Body)
		res.Body.Close()
		return res.StatusCode
	}

	require.Equal(t, http.StatusBadRequest, post("bad path!", `{}`))
	require.Equal(t, http.StatusNotFound, post("nonexistent", `{}`))
	require.Equal(t, http.StatusNotFound, post("static_only", `{}`))
	require.Equal(t, http.StatusBadRequest, post("primary_only", `{not-json`))
	require.Equal(t, http.StatusRequestEntityTooLarge, post("primary_only", strings.Repeat("a", maxBodyBytes+10)))

	// Primary upstream error variants
	require.Equal(t, http.StatusBadGateway, post("dead_primary", `{"authentication":"ok_primary"}`))
	require.Equal(t, http.StatusBadGateway, post("primary_only", `{"authentication":"bad_json"}`))
	require.Equal(t, http.StatusBadGateway, post("primary_only", `{"authentication":"bad_scheme"}`))
	require.Equal(t, http.StatusOK, post("primary_only", `{"authentication":"err_status"}`))
	require.Equal(t, http.StatusOK, post("primary_only", `{"authentication":"no_endpoints"}`))

	// Secondary upstream failures must all be skipped cleanly while primary still succeeds
	require.Equal(t, http.StatusOK, post("secondary_errors", `{"authentication":"ok_primary"}`))
	entry, ok, _, cancel := store.Watch("secondary_errors", conf.ForwardDest{ASCURL: upstream.URL})
	defer cancel()
	require.True(t, ok)
	require.Equal(t, "cfg-ok", entry.ConfigID)

	// ReloadPathConfs dynamically exposes a new path
	srv.ReloadPathConfs(map[string]*conf.Path{
		"reloaded": {
			Name:    "reloaded",
			Forward: conf.Forward{{ASCURL: upstream.URL}},
		},
	})
	require.Equal(t, http.StatusOK, post("reloaded", `{"authentication":"ok_primary"}`))

	// Server.Initialize returns error on invalid listen address
	badSrv := &Server{
		Address:      "127.0.0.1:99999",
		ReadTimeout:  conf.Duration(5 * time.Second),
		WriteTimeout: conf.Duration(5 * time.Second),
		AuthManager:  &testAuthManager{},
		Parent:       testParent{Writer: test.NilLogger},
	}
	require.Error(t, badSrv.Initialize())
}
