package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bluenviron/gortmplib"
	"github.com/bluenviron/gortmplib/pkg/codecs"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/test"
)

func pickUnusedTCPAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	return addr
}

type ascMockIngest struct {
	baseURL  string
	gotURI   chan string
	gotFrame chan [][]byte
	errCh    chan error
}

func startASCMockRTMPServer(t *testing.T) *ascMockIngest {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	done := make(chan struct{})
	t.Cleanup(func() {
		close(done)
		ln.Close()
	})

	m := &ascMockIngest{
		baseURL:  "rtmp://" + ln.Addr().String() + "/app/{stream_key}",
		gotURI:   make(chan string, 4),
		gotFrame: make(chan [][]byte, 16),
		errCh:    make(chan error, 8),
	}

	go func() {
		for {
			nconn, acceptErr := ln.Accept()
			if acceptErr != nil {
				select {
				case <-done:
				default:
					m.errCh <- acceptErr
				}
				return
			}

			go func(c net.Conn) {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(15 * time.Second))

				sc := &gortmplib.ServerConn{RW: c}
				if connErr := sc.Initialize(); connErr != nil {
					m.errCh <- connErr
					return
				}
				if connErr := sc.AcceptConn(); connErr != nil {
					m.errCh <- connErr
					return
				}
				if connErr := sc.AcceptAction(); connErr != nil {
					m.errCh <- connErr
					return
				}

				m.gotURI <- sc.URL.RequestURI()

				r := &gortmplib.Reader{Conn: sc}
				if connErr := r.Initialize(); connErr != nil {
					if !errors.Is(connErr, io.EOF) {
						m.errCh <- connErr
					}
					return
				}

				for _, tr := range r.Tracks() {
					if _, ok := tr.Codec.(*codecs.H264); ok {
						r.OnDataH264(tr, func(_ time.Duration, _ time.Duration, au [][]byte) {
							select {
							case m.gotFrame <- au:
							default:
							}
						})
					}
				}

				for {
					if connErr := r.Read(); connErr != nil {
						return
					}
				}
			}(nconn)
		}
	}()

	return m
}

func TestASCProxyEndToEndDualChannel(t *testing.T) {
	ingestA := startASCMockRTMPServer(t)
	ingestB := startASCMockRTMPServer(t)

	// Mock upstream ASC API serving two channels with matching ladders
	ascUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		var req map[string]any
		require.NoError(t, json.Unmarshal(raw, &req))

		authKey, _ := req["authentication"].(string)
		var urlTpl, token, cfgID string
		switch authKey {
		case "obs_primary_key":
			urlTpl = ingestA.baseURL
			token = "v1_dynamic_channel_a"
			cfgID = "cfg-channel-a"
		case "extra_channel_b_key":
			urlTpl = ingestB.baseURL
			token = "v1_dynamic_channel_b"
			cfgID = "cfg-channel-b"
		default:
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"meta": map[string]any{
				"config_id": cfgID,
			},
			"ingest_endpoints": []map[string]any{
				{
					"protocol":       "RTMP",
					"url_template":   urlTpl,
					"authentication": token,
				},
			},
			"encoder_configurations": []map[string]any{
				{
					"type":         "obs_nvenc_h264_tex",
					"width":        1920,
					"height":       1080,
					"canvas_index": 0,
					"framerate":    map[string]any{"numerator": 60, "denominator": 1},
					"settings":     map[string]any{"bitrate": 6000, "keyint_sec": 2},
				},
			},
			"audio_configurations": map[string]any{
				"live": []map[string]any{
					{
						"codec":    "aac",
						"channels": 2,
						"settings": map[string]any{"bitrate": 160},
					},
				},
			},
		})
	}))
	defer ascUpstream.Close()

	rtmpAddr := pickUnusedTCPAddr(t)
	ascAddr := pickUnusedTCPAddr(t)
	apiAddr := pickUnusedTCPAddr(t)

	runtime.GC()
	time.Sleep(50 * time.Millisecond)
	goroutinesBefore := runtime.NumGoroutine()

	cfgYaml := fmt.Sprintf(`
api: true
apiAddress: %s
rtsp: false
hls: false
webrtc: false
srt: false
moq: false
rtmp: true
rtmpAddress: %s
asc: true
ascAddress: %s
paths:
  eb/live:
    forward:
      - ascURL: %s
      - ascURL: %s
        ascKey: extra_channel_b_key
`, apiAddr, rtmpAddr, ascAddr, ascUpstream.URL, ascUpstream.URL)

	p, ok := newInstance(t, cfgYaml)
	require.True(t, ok)

	tr := &http.Transport{}
	hc := &http.Client{Transport: tr, Timeout: 5 * time.Second}

	// Step 1: OBS calls MediaMTX ASC proxy
	ascRes, err := hc.Post(
		"http://"+ascAddr+"/eb/live",
		"application/json",
		bytes.NewReader([]byte(`{"authentication":"obs_primary_key","client":{"name":"obs-studio"}}`)),
	)
	require.NoError(t, err)
	defer ascRes.Body.Close()
	require.Equal(t, http.StatusOK, ascRes.StatusCode)

	var patched struct {
		IngestEndpoints []struct {
			Protocol       string `json:"protocol"`
			URLTemplate    string `json:"url_template"`
			Authentication string `json:"authentication"`
		} `json:"ingest_endpoints"`
	}
	require.NoError(t, json.NewDecoder(ascRes.Body).Decode(&patched))
	require.NotEmpty(t, patched.IngestEndpoints)
	require.Equal(t, "rtmp://"+rtmpAddr+"/eb/{stream_key}", patched.IngestEndpoints[0].URLTemplate)
	require.Equal(t, "live", patched.IngestEndpoints[0].Authentication)

	// Step 2: Publish RTMP stream to the endpoint returned by MediaMTX ASC proxy
	pubURLStr := strings.Replace(
		patched.IngestEndpoints[0].URLTemplate,
		"/{stream_key}",
		"#"+patched.IngestEndpoints[0].Authentication,
		1,
	)
	pubURL, err := url.Parse(pubURLStr)
	require.NoError(t, err)

	pubConn := &gortmplib.Client{
		URL:     pubURL,
		Publish: true,
	}
	require.NoError(t, pubConn.Initialize(t.Context()))
	defer pubConn.Close()

	h264Track := &gortmplib.Track{
		Codec: &codecs.H264{
			SPS: test.FormatH264.SPS,
			PPS: test.FormatH264.PPS,
		},
	}
	pubWriter := &gortmplib.Writer{
		Conn:   pubConn,
		Tracks: []*gortmplib.Track{h264Track},
	}
	require.NoError(t, pubWriter.Initialize())

	// Step 3: Pump keyframes and verify BOTH downstream RTMP ingests receive frames with their dynamic keys
	var gotA, gotB, uriA, uriB bool
	var pts time.Duration
	ticker := time.NewTicker(80 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(8 * time.Second)
	defer deadline.Stop()

	for !gotA || !gotB || !uriA || !uriB {
		select {
		case u := <-ingestA.gotURI:
			require.Equal(t, "/app/v1_dynamic_channel_a?clientConfigId=cfg-channel-a", u)
			uriA = true
		case u := <-ingestB.gotURI:
			require.Equal(t, "/app/v1_dynamic_channel_b?clientConfigId=cfg-channel-b", u)
			uriB = true
		case au := <-ingestA.gotFrame:
			if slices.ContainsFunc(au, func(nalu []byte) bool { return bytes.Equal(nalu, []byte{5, 2, 3, 4}) }) {
				gotA = true
			}
		case au := <-ingestB.gotFrame:
			if slices.ContainsFunc(au, func(nalu []byte) bool { return bytes.Equal(nalu, []byte{5, 2, 3, 4}) }) {
				gotB = true
			}
		case err = <-ingestA.errCh:
			require.NoError(t, err)
		case err = <-ingestB.errCh:
			require.NoError(t, err)
		case <-ticker.C:
			require.NoError(t, pubWriter.WriteH264(h264Track, pts, pts, [][]byte{{5, 2, 3, 4}}))
			pts += 80 * time.Millisecond
		case <-deadline.C:
			t.Fatalf("timed out waiting for dual ASC forward (uriA=%v uriB=%v gotA=%v gotB=%v)", uriA, uriB, gotA, gotB)
		}
	}

	// Step 4: Verify Control API exposes both forward destinations and redacts ascKey
	var list map[string]any
	httpRequest(t, hc, http.MethodGet,
		"http://"+apiAddr+"/v3/paths/forward-dests/list?path=eb%2Flive", nil, &list)
	items := list["items"].([]any)
	require.Len(t, items, 2)

	foundRedactedKey := false
	for _, rawItem := range items {
		item := rawItem.(map[string]any)
		require.Equal(t, string(defs.APIForwardDestTypeRTMP), apiMapString(item, "type"))
		require.Equal(t, string(defs.APIForwardDestStateForwarding), apiMapString(item, "state"))
		confMap := item["conf"].(map[string]any)
		if key := apiMapString(confMap, "ascKey"); key != "" {
			require.Equal(t, "<redacted>", key)
			foundRedactedKey = true
		}
	}
	require.True(t, foundRedactedKey)

	// Step 5: Clean shutdown and verify goroutines return near baseline
	pubConn.Close()
	tr.CloseIdleConnections()
	p.Close()

	require.Eventually(t, func() bool {
		runtime.GC()
		return runtime.NumGoroutine() <= goroutinesBefore+4
	}, 3*time.Second, 50*time.Millisecond, "goroutines leaked after Core.Close()")
}

func TestASCHotReload(t *testing.T) {
	ingest := startASCMockRTMPServer(t)

	ascUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		var req map[string]any
		require.NoError(t, json.Unmarshal(raw, &req))

		authKey, _ := req["authentication"].(string)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"meta": map[string]any{
				"config_id": "cfg-" + authKey,
			},
			"ingest_endpoints": []map[string]any{
				{
					"protocol":       "RTMP",
					"url_template":   ingest.baseURL,
					"authentication": "tok_" + authKey,
				},
			},
			"encoder_configurations": []map[string]any{
				{
					"type":         "obs_nvenc_h264_tex",
					"width":        1920,
					"height":       1080,
					"canvas_index": 0,
					"framerate":    map[string]any{"numerator": 60, "denominator": 1},
					"settings":     map[string]any{"bitrate": 6000},
				},
			},
		})
	}))
	defer ascUpstream.Close()

	rtmpAddr := pickUnusedTCPAddr(t)
	ascAddr := pickUnusedTCPAddr(t)
	apiAddr := pickUnusedTCPAddr(t)

	runtime.GC()
	time.Sleep(50 * time.Millisecond)
	goroutinesBefore := runtime.NumGoroutine()

	cfgYaml := fmt.Sprintf(`
api: true
apiAddress: %s
rtsp: false
hls: false
webrtc: false
srt: false
moq: false
rtmp: true
rtmpAddress: %s
asc: true
ascAddress: %s
paths:
  eb1:
    forward:
      - ascURL: %s
`, apiAddr, rtmpAddr, ascAddr, ascUpstream.URL)

	p, ok := newInstance(t, cfgYaml)
	require.True(t, ok)

	tr := &http.Transport{}
	hc := &http.Client{Transport: tr, Timeout: 5 * time.Second}

	postASC := func(path string, key string) (*http.Response, error) {
		body := fmt.Sprintf(`{"authentication":%q}`, key)
		return hc.Post("http://"+ascAddr+"/"+path, "application/json", strings.NewReader(body))
	}

	// Step 1: Initial handshake on eb1 succeeds
	res1, err := postASC("eb1", "key1")
	require.NoError(t, err)
	res1.Body.Close()
	require.Equal(t, http.StatusOK, res1.StatusCode)

	// Step 2: Publish RTMP stream to eb1 and confirm forwarding starts
	pubURL, err := url.Parse("rtmp://" + rtmpAddr + "#eb1")
	require.NoError(t, err)
	pubConn := &gortmplib.Client{URL: pubURL, Publish: true}
	require.NoError(t, pubConn.Initialize(t.Context()))
	defer pubConn.Close()

	h264Track := &gortmplib.Track{
		Codec: &codecs.H264{
			SPS: test.FormatH264.SPS,
			PPS: test.FormatH264.PPS,
		},
	}
	pubWriter := &gortmplib.Writer{Conn: pubConn, Tracks: []*gortmplib.Track{h264Track}}
	require.NoError(t, pubWriter.Initialize())

	var pts time.Duration
	waitForIngestURI := func(expectedURI string, msg string) {
		t.Helper()
		ticker := time.NewTicker(80 * time.Millisecond)
		defer ticker.Stop()
		deadline := time.NewTimer(8 * time.Second)
		defer deadline.Stop()
		for {
			select {
			case u := <-ingest.gotURI:
				require.Equal(t, expectedURI, u)
				return
			case err = <-ingest.errCh:
				require.NoError(t, err)
			case <-ticker.C:
				require.NoError(t, pubWriter.WriteH264(h264Track, pts, pts, [][]byte{{5, 2, 3, 4}}))
				pts += 80 * time.Millisecond
			case <-deadline.C:
				t.Fatal(msg)
			}
		}
	}

	waitForIngestURI("/app/tok_key1?clientConfigId=cfg-key1", "timed out waiting for initial ASC forward")

	// Step 3: Dynamically add path eb2 via Control API (triggers ascServer.ReloadPathConfs)
	httpRequest(t, hc, http.MethodPost, "http://"+apiAddr+"/v3/config/paths/add/eb2", map[string]any{
		"forward": []map[string]any{
			{"ascURL": ascUpstream.URL},
		},
	}, nil)

	res2, err := postASC("eb2", "key2")
	require.NoError(t, err)
	res2.Body.Close()
	require.Equal(t, http.StatusOK, res2.StatusCode)

	// Step 4: Disable ASC globally via Control API
	httpRequest(t, hc, http.MethodPatch, "http://"+apiAddr+"/v3/config/global/patch", map[string]any{
		"asc": false,
	}, nil)

	// ASC listener should close and refuse connections, and eb1 dest should return to idle
	require.Eventually(t, func() bool {
		tr.CloseIdleConnections()
		res, reqErr := postASC("eb1", "key3")
		if reqErr == nil {
			res.Body.Close()
			return false
		}
		return true
	}, 5*time.Second, 50*time.Millisecond)

	require.Eventually(t, func() bool {
		var list map[string]any
		httpRequest(t, hc, http.MethodGet,
			"http://"+apiAddr+"/v3/paths/forward-dests/list?path=eb1", nil, &list)
		items := list["items"].([]any)
		return len(items) == 1 &&
			apiMapString(items[0].(map[string]any), "state") == string(defs.APIForwardDestStateIdle)
	}, 5*time.Second, 50*time.Millisecond)

	// Step 5: Re-enable ASC globally via Control API and verify handshake + forwarding resume
	httpRequest(t, hc, http.MethodPatch, "http://"+apiAddr+"/v3/config/global/patch", map[string]any{
		"asc": true,
	}, nil)

	require.Eventually(t, func() bool {
		res, reqErr := postASC("eb1", "key4")
		if reqErr != nil {
			return false
		}
		res.Body.Close()
		return res.StatusCode == http.StatusOK
	}, 5*time.Second, 50*time.Millisecond)

	waitForIngestURI("/app/tok_key4?clientConfigId=cfg-key4", "timed out waiting for ASC forward after re-enable")

	// Step 6: Clean shutdown and verify no goroutine leaks across reloads
	pubConn.Close()
	tr.CloseIdleConnections()
	p.Close()

	require.Eventually(t, func() bool {
		runtime.GC()
		return runtime.NumGoroutine() <= goroutinesBefore+4
	}, 3*time.Second, 50*time.Millisecond, "goroutines leaked after hot-reload + Core.Close()")
}
