package core_test

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/webtransport-go"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/core"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/controlmessage"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
	"github.com/bluenviron/mediamtx/internal/test"
)

const uiTestAuthConfig = `
authInternalUsers:
  - user: any
    permissions: [{action: publish}, {action: read}, {action: playback}]
  - user: any
    ips: ["127.0.0.1", "::1"]
    permissions: [{action: ui}, {action: api}, {action: pprof}, {action: metrics}]
`

func startForUI(t *testing.T, config string) {
	t.Helper()
	t.Chdir(t.TempDir())
	p, ok := core.New([]string{test.CreateTempFile(t, []byte(config))})
	require.True(t, ok)
	t.Cleanup(p.Close)
}

func clientForUI(t *testing.T) *http.Client {
	t.Helper()
	tr := &http.Transport{
		ForceAttemptHTTP2: true,
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
	}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{
		Transport: tr,
		Timeout:   2 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func requestUI(t *testing.T, hc *http.Client, method, url, body string) (*uiResponse, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	require.NoError(t, err)
	res, err := hc.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	byts, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	return &uiResponse{StatusCode: res.StatusCode, Header: res.Header, TLS: res.TLS}, byts
}

func allocateUIAddresses(t *testing.T, count int) []string {
	t.Helper()
	addresses := make([]string, count)
	for i := range addresses {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		require.NoError(t, err)
		defer ln.Close()
		addresses[i] = ln.Addr().String()
	}
	return addresses
}

func requireHTTP1Rejected(t *testing.T, url string) {
	t.Helper()
	for _, ca := range []struct {
		name       string
		nextProtos []string
	}{
		{"HTTP/1.1 ALPN", []string{"http/1.1"}},
		{"no ALPN", nil},
	} {
		t.Run(ca.name, func(t *testing.T) {
			legacy := &http.Client{
				Transport: &http.Transport{
					TLSClientConfig: &tls.Config{
						InsecureSkipVerify: true, //nolint:gosec
						NextProtos:         ca.nextProtos,
					},
				},
				Timeout: 2 * time.Second,
			}
			defer legacy.CloseIdleConnections()

			res, err := legacy.Get(url)
			if err == nil {
				res.Body.Close()
			}
			require.Error(t, err)
		})
	}
}

func TestCoreUI(t *testing.T) {
	addresses := allocateUIAddresses(t, 3)
	uiAddress, hlsAddress, apiAddress := addresses[0], addresses[1], addresses[2]
	startForUI(t, "rtsp: no\nrtmp: no\nhlsAddress: "+hlsAddress+"\n"+
		"webrtc: no\nwebrtcAddress: 127.0.0.1:0\nwebrtcLocalUDPAddress: 127.0.0.1:0\n"+
		"srt: no\nmoq: no\nui: yes\nuiLiveProtocol: hls\nuiAddress: "+uiAddress+"\napi: yes\napiAddress: "+apiAddress+"\n"+
		"pprof: yes\npprofAddress: 127.0.0.1:0\nplayback: yes\nplaybackAddress: 127.0.0.1:0\n"+
		"metrics: yes\nmetricsAddress: 127.0.0.1:0\npaths:\n  all_others:\n"+uiTestAuthConfig)
	hc := clientForUI(t)
	base := "https://" + uiAddress

	res, _ := requestUI(t, hc, http.MethodGet, base+"/?ignored=1", "")
	require.Equal(t, http.StatusFound, res.StatusCode)
	require.Equal(t, "/ui", res.Header.Get("Location"))
	require.NotNil(t, res.TLS)
	require.Equal(t, "h2", res.TLS.NegotiatedProtocol)
	require.FileExists(t, "auto.crt")
	require.FileExists(t, "auto.key")

	res, body := requestUI(t, hc, http.MethodGet, base+"/ui", "")
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.Contains(t, string(body), `"views":[]`)
	require.Contains(t, string(body), `"availableProtocols":["hls"]`)

	res, _ = requestUI(t, hc, http.MethodGet, "http://"+uiAddress+"/", "")
	require.Equal(t, http.StatusBadRequest, res.StatusCode)

	requireHTTP1Rejected(t, base+"/ui")

	for _, path := range []string{"/api/v3/info", "/pprof/debug/pprof/", "/hls/nested/cam/"} {
		res, _ = requestUI(t, hc, http.MethodGet, base+path, "")
		require.Equal(t, http.StatusOK, res.StatusCode)
	}

	res, _ = requestUI(t, hc, http.MethodGet, base+"/hls/nested/cam?x=%2F", "")
	require.Equal(t, http.StatusFound, res.StatusCode)
	require.Equal(t, "/hls/nested/cam/?x=%2F", res.Header.Get("Location"))

	res, _ = requestUI(t, hc, http.MethodGet, "http://"+hlsAddress+"/nested/cam?x=%2F", "")
	require.Equal(t, http.StatusFound, res.StatusCode)
	require.Equal(t, "/nested/cam/?x=%2F", res.Header.Get("Location"))

	res, body = requestUI(t, hc, http.MethodGet, base+"/playback/list", "")
	require.Equal(t, http.StatusBadRequest, res.StatusCode)
	require.Contains(t, string(body), "invalid path name")

	for _, path := range []string{
		"/apiary/v3/info", "/moq/nested/cam/", "/webrtc/nested/cam/", "/metrics",
	} {
		res, _ = requestUI(t, hc, http.MethodGet, base+path, "")
		require.Equal(t, http.StatusNotFound, res.StatusCode, path)
	}

	t.Run("outside admin IP allowlist", func(t *testing.T) {
		alias := "127.0.0.2"
		ln, err := net.Listen("tcp4", alias+":0")
		if err != nil {
			t.Skipf("loopback alias is not available: %v", err)
		}
		ln.Close()

		nonAdmin := clientForUI(t)
		nonAdmin.Transport.(*http.Transport).DialContext = (&net.Dialer{
			LocalAddr: &net.TCPAddr{IP: net.ParseIP(alias)},
		}).DialContext
		req, err := http.NewRequest(http.MethodGet, base+"/api/v3/info", nil)
		require.NoError(t, err)
		req.Header.Set("X-Forwarded-For", "127.0.0.1")
		nonAdminRes, err := nonAdmin.Do(req)
		require.NoError(t, err)
		defer nonAdminRes.Body.Close()
		require.Equal(t, http.StatusUnauthorized, nonAdminRes.StatusCode)
	})

	for _, patch := range []string{`{"api":false}`, `{"pprof":false}`, `{"playback":false}`} {
		rejected, rejectedBody := requestUI(t, hc, http.MethodPatch, base+"/api/v3/config/global/patch", patch)
		require.Equal(t, http.StatusBadRequest, rejected.StatusCode)
		require.Contains(t, string(rejectedBody), "'ui' requires 'api', 'pprof' and 'playback' to be enabled")
	}

	res, body = requestUI(t, hc, http.MethodPatch, base+"/api/v3/config/global/patch", `{"hls":false}`)
	require.Equal(t, http.StatusBadRequest, res.StatusCode)
	require.Contains(t, string(body), "'uiLiveProtocol' requires 'hls' to be enabled")

	res, _ = requestUI(t, hc, http.MethodPatch, base+"/api/v3/config/global/patch",
		`{"hls":false,"webrtc":true,"uiLiveProtocol":"webrtc"}`)
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.Eventually(t, func() bool {
		probe, err := hc.Get(base + "/hls/nested/cam/")
		if err != nil {
			return false
		}
		defer probe.Body.Close()
		return probe.StatusCode == http.StatusNotFound
	}, 3*time.Second, 25*time.Millisecond)
	res, body = requestUI(t, hc, http.MethodGet, base+"/ui", "")
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.Contains(t, string(body), `"availableProtocols":["webrtc"]`)

	res, _ = requestUI(t, hc, http.MethodGet, base+"/webrtc/nested/cam?x=%2F", "")
	require.Equal(t, http.StatusFound, res.StatusCode)
	require.Equal(t, "/webrtc/nested/cam/?x=%2F", res.Header.Get("Location"))

	res, _ = requestUI(t, hc, http.MethodPatch, base+"/api/v3/config/global/patch", `{"ui":false}`)
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.Eventually(t, func() bool {
		probe, err := hc.Get(base + "/")
		if err == nil {
			probe.Body.Close()
		}
		return err != nil
	}, 3*time.Second, 25*time.Millisecond)

	res, _ = requestUI(t, hc, http.MethodGet, "http://"+apiAddress+"/v3/info", "")
	require.Equal(t, http.StatusOK, res.StatusCode)
}

func TestCoreUIAuthorization(t *testing.T) {
	uiListener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	apiListener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	uiAddress, apiAddress := uiListener.Addr().String(), apiListener.Addr().String()
	require.NoError(t, uiListener.Close())
	require.NoError(t, apiListener.Close())

	startForUI(t, "rtsp: no\nrtmp: no\nwebrtc: no\nsrt: no\nmoq: no\nhlsAddress: 127.0.0.1:0\n"+
		"ui: yes\nuiLiveProtocol: hls\nuiAddress: "+uiAddress+"\napi: yes\napiAddress: "+apiAddress+"\n"+
		"pprof: yes\npprofAddress: 127.0.0.1:0\nplayback: yes\nplaybackAddress: 127.0.0.1:0\n")
	hc := clientForUI(t)
	uiURL, apiURL := "https://"+uiAddress, "http://"+apiAddress

	for _, path := range []string{"/", "/ui", "/ui/index.html", "/api/v3/info", "/pprof/debug/pprof/"} {
		res, _ := requestUI(t, hc, http.MethodGet, uiURL+path, "")
		require.Equal(t, http.StatusUnauthorized, res.StatusCode, path)
		require.Equal(t, `Basic realm="mediamtx"`, res.Header.Get("WWW-Authenticate"))
	}
	res, _ := requestUI(t, hc, http.MethodGet, apiURL+"/v3/info", "")
	require.Equal(t, http.StatusOK, res.StatusCode)

	res, _ = requestUI(t, hc, http.MethodPatch, apiURL+"/v3/config/global/patch", `{"authInternalUsers":[
		{"user":"any","permissions":[{"action":"ui"}]},
		{"user":"api-user","pass":"api-pass","permissions":[{"action":"api"}]}
	]}`)
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.Eventually(t, func() bool {
		var probe *http.Response
		probe, err = hc.Get(uiURL + "/ui")
		if err != nil {
			return false
		}
		defer probe.Body.Close()
		return probe.StatusCode == http.StatusOK
	}, 3*time.Second, 25*time.Millisecond)

	res, _ = requestUI(t, hc, http.MethodGet, uiURL+"/api/v3/info", "")
	require.Equal(t, http.StatusUnauthorized, res.StatusCode)

	req, err := http.NewRequest(http.MethodGet, uiURL+"/api/v3/info", nil)
	require.NoError(t, err)
	req.SetBasicAuth("api-user", "api-pass")
	apiRes, err := hc.Do(req)
	require.NoError(t, err)
	defer apiRes.Body.Close()
	require.Equal(t, http.StatusOK, apiRes.StatusCode)
}

func TestCoreUIEncryptedOnly(t *testing.T) {
	// Use fixed ports outside the usual Linux ephemeral range so the :0 listeners
	// cannot reclaim them during startup or reload.
	const (
		uiPort    = 18050
		rtspPort  = 18554
		rtspsPort = 18322
		rtmpPort  = 11935
		rtmpsPort = 11936
	)

	cert := test.CreateTempFile(t, test.TLSCertPub)
	key := test.CreateTempFile(t, test.TLSCertKey)
	startForUI(t, fmt.Sprintf("hlsAddress: 127.0.0.1:0\nwebrtc: no\nsrt: no\nmoq: no\n"+
		"ui: yes\nuiLiveProtocol: hls\nuiAddress: 127.0.0.1:%d\napi: yes\napiAddress: 127.0.0.1:0\n"+
		"pprof: yes\npprofAddress: 127.0.0.1:0\nplayback: yes\nplaybackAddress: 127.0.0.1:0\n"+
		"rtspTransports: [tcp]\nrtspEncryption: optional\nrtspAddress: 127.0.0.1:%d\nrtspsAddress: 127.0.0.1:%d\n"+
		"rtmpEncryption: optional\nrtmpAddress: 127.0.0.1:%d\nrtmpsAddress: 127.0.0.1:%d\n"+
		"rtspServerCert: %s\nrtspServerKey: %s\nrtmpServerCert: %s\nrtmpServerKey: %s\n",
		uiPort, rtspPort, rtspsPort, rtmpPort, rtmpsPort, cert, key, cert, key)+uiTestAuthConfig)

	hc := clientForUI(t)
	base := fmt.Sprintf("https://127.0.0.1:%d", uiPort)
	res, body := requestUI(t, hc, http.MethodGet, base+"/ui", "")
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.Contains(t, string(body), fmt.Sprintf(`"rtspPort":%d,"rtspEncryptedOnly":false`, rtspPort))
	require.Contains(t, string(body), fmt.Sprintf(`"rtmpPort":%d,"rtmpEncryptedOnly":false`, rtmpPort))

	res, _ = requestUI(t, hc, http.MethodPatch, base+"/api/v3/config/global/patch",
		`{"rtspEncryption":"strict","rtmpEncryption":"strict"}`)
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.Eventually(t, func() bool {
		probe, err := hc.Get(base + "/ui")
		if err != nil {
			return false
		}
		defer probe.Body.Close()
		payload, err := io.ReadAll(probe.Body)
		return err == nil && probe.StatusCode == http.StatusOK &&
			strings.Contains(string(payload), fmt.Sprintf(`"rtspPort":%d,"rtspEncryptedOnly":true`, rtspsPort)) &&
			strings.Contains(string(payload), fmt.Sprintf(`"rtmpPort":%d,"rtmpEncryptedOnly":true`, rtmpsPort))
	}, 3*time.Second, 25*time.Millisecond)
}

func TestCoreUIViewDimensions(t *testing.T) {
	startForUI(t, "rtsp: no\nrtmp: no\nhlsAddress: 127.0.0.1:0\nwebrtc: no\nsrt: no\nmoq: no\n"+
		"ui: yes\nuiLiveProtocol: hls\nuiAddress: 127.0.0.1:18050\nuiAllStreamsRows: 3\nuiAllStreamsCols: 4\n"+
		"api: yes\napiAddress: 127.0.0.1:0\npprof: yes\npprofAddress: 127.0.0.1:0\n"+
		"playback: yes\nplaybackAddress: 127.0.0.1:0\n"+
		"uiViews:\n"+
		"  - {name: Lobby, paths: [{name: cam1}]}\n"+
		"  - {name: Custom, cols: 5, paths: [{name: cam2, rows: 2, cols: 3}]}\n"+
		"  - {name: Empty}\n"+uiTestAuthConfig)
	hc := clientForUI(t)
	base := "https://127.0.0.1:18050"

	res, body := requestUI(t, hc, http.MethodGet, base+"/ui", "")
	require.Equal(t, http.StatusOK, res.StatusCode)
	_, script, found := strings.Cut(string(body), "window.__MEDIAMTX_UI__=")
	require.True(t, found)
	encoded, _, found := strings.Cut(script, ";</script>")
	require.True(t, found)
	var parameters struct {
		AllStreamsRows int             `json:"allStreamsRows"`
		AllStreamsCols int             `json:"allStreamsCols"`
		Views          json.RawMessage `json:"views"`
	}
	require.NoError(t, json.Unmarshal([]byte(encoded), &parameters))
	require.Equal(t, 3, parameters.AllStreamsRows)
	require.Equal(t, 4, parameters.AllStreamsCols)
	require.JSONEq(t, `[
		{"name":"Lobby","paths":[{"name":"cam1"}]},
		{"name":"Custom","cols":5,"paths":[{"name":"cam2","rows":2,"cols":3}]},
		{"name":"Empty","paths":[]}
	]`, string(parameters.Views))

	patchURL := base + "/api/v3/config/global/patch"
	for _, key := range []string{"uiAllStreamsRows", "uiAllStreamsCols"} {
		rejected, rejectedBody := requestUI(t, hc, http.MethodPatch, patchURL, fmt.Sprintf(`{"%s":0}`, key))
		require.Equal(t, http.StatusBadRequest, rejected.StatusCode)
		require.Contains(t, string(rejectedBody), key+" must be between 1 and 6")
	}

	for _, ca := range []struct {
		view  string
		error string
	}{
		{`{"name":"Lobby","rows":0,"paths":[{"name":"cam1"}]}`, "rows for view 'Lobby' must be between 1 and 6"},
		{`{"name":"Lobby","cols":0,"paths":[{"name":"cam1"}]}`, "cols for view 'Lobby' must be between 1 and 6"},
		{
			`{"name":"Lobby","paths":[{"name":"cam1","rows":3}]}`,
			"rows for path 'cam1' in view 'Lobby' must be between 1 and 2",
		},
		{
			`{"name":"Lobby","paths":[{"name":"cam1","cols":3}]}`,
			"cols for path 'cam1' in view 'Lobby' must be between 1 and 2",
		},
		{
			`{"name":"Lobby","paths":[{"name":"cam1","rows":0}]}`,
			"rows for path 'cam1' in view 'Lobby' must be between 1 and 2",
		},
		{
			`{"name":"Lobby","paths":[{"name":"cam1","cols":0}]}`,
			"cols for path 'cam1' in view 'Lobby' must be between 1 and 2",
		},
	} {
		rejected, rejectedBody := requestUI(t, hc, http.MethodPatch, patchURL,
			fmt.Sprintf(`{"uiViews":[%s]}`, ca.view))
		require.Equal(t, http.StatusBadRequest, rejected.StatusCode)
		require.Contains(t, string(rejectedBody), ca.error)
	}

	res, _ = requestUI(t, hc, http.MethodPatch, patchURL, `{"uiAllStreamsRows":5,"uiAllStreamsCols":6}`)
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.Eventually(t, func() bool {
		probe, err := hc.Get(base + "/ui")
		if err != nil {
			return false
		}
		defer probe.Body.Close()
		payload, err := io.ReadAll(probe.Body)
		return err == nil && probe.StatusCode == http.StatusOK &&
			strings.Contains(string(payload), `"allStreamsRows":5`) &&
			strings.Contains(string(payload), `"allStreamsCols":6`)
	}, 3*time.Second, 25*time.Millisecond)
}

func TestCoreUIConcurrentReload(t *testing.T) {
	addresses := allocateUIAddresses(t, 3)
	apiAddress := addresses[2]
	startForUI(t, "rtsp: no\nrtmp: no\nhlsAddress: 127.0.0.1:0\nwebrtc: no\nsrt: no\nmoq: no\n"+
		"ui: yes\nuiLiveProtocol: hls\nuiAddress: "+addresses[0]+"\napi: yes\napiAddress: "+apiAddress+"\n"+
		"pprof: yes\npprofAddress: 127.0.0.1:0\nplayback: yes\nplaybackAddress: 127.0.0.1:0\npaths:\n  test:\n"+
		uiTestAuthConfig)
	hc := clientForUI(t)
	initial, _ := requestUI(t, hc, http.MethodGet, "https://"+addresses[0]+"/", "")

	for i := range 3 {
		base := "https://" + addresses[i%2]
		newAddress := addresses[(i+1)%2]

		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				req, err := http.NewRequest(http.MethodPatch, base+"/api/v3/config/paths/patch/test",
					strings.NewReader(`{"sourceOnDemand":false}`))
				if err != nil {
					return
				}
				res, err := hc.Do(req)
				if err == nil {
					res.Body.Close()
				}
			})
		}
		res, _ := requestUI(t, hc, http.MethodPatch, base+"/api/v3/config/global/patch",
			fmt.Sprintf(`{"uiAddress":%q}`, newAddress))
		require.Equal(t, http.StatusOK, res.StatusCode)
		wg.Wait()

		newURL := "https://" + newAddress + "/api/v3/info"
		require.Eventually(t, func() bool {
			probe, err := hc.Get(newURL)
			if err != nil {
				return false
			}
			defer probe.Body.Close()
			return probe.StatusCode == http.StatusOK
		}, 3*time.Second, 25*time.Millisecond)
		res, _ = requestUI(t, hc, http.MethodGet, newURL, "")
		require.Equal(t, initial.TLS.PeerCertificates[0].Raw, res.TLS.PeerCertificates[0].Raw)
		res, _ = requestUI(t, hc, http.MethodGet, "http://"+apiAddress+"/v3/info", "")
		require.Equal(t, http.StatusOK, res.StatusCode)
	}
}

func TestCoreUIMoQ(t *testing.T) {
	startForUI(t, "rtsp: no\nrtmp: no\nhls: no\nwebrtc: no\nsrt: no\n"+
		"ui: yes\nuiLiveProtocol: moq\nuiAddress: 127.0.0.1:18050\napi: yes\napiAddress: 127.0.0.1:0\n"+
		"pprof: yes\npprofAddress: 127.0.0.1:0\nplayback: yes\nplaybackAddress: 127.0.0.1:0\n"+
		"moqHTTP2Address: 127.0.0.1:18892\nmoqHTTP3Address: 127.0.0.1:18892\nmoqQUICAddress: 127.0.0.1:0\n"+uiTestAuthConfig)
	hc := clientForUI(t)
	base := "https://127.0.0.1:18050"
	res, fingerprint := requestUI(t, hc, http.MethodGet, base+"/moq/nested/cam/fingerprint", "")
	require.Equal(t, http.StatusOK, res.StatusCode)
	uiTLSCert := res.TLS.PeerCertificates[0].Raw
	require.FileExists(t, "auto.crt")
	require.FileExists(t, "auto.key")

	standaloneURL := "https://127.0.0.1:18892/nested/cam/fingerprint"
	res, standaloneFingerprint := requestUI(t, hc, http.MethodGet, standaloneURL, "")
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.Equal(t, "h2", res.TLS.NegotiatedProtocol)
	require.Equal(t, uiTLSCert, res.TLS.PeerCertificates[0].Raw)
	require.NotEqual(t, string(standaloneFingerprint), string(fingerprint))
	requireHTTP1Rejected(t, standaloneURL)

	wt := &webtransport.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true, //nolint:gosec
			VerifyConnection: func(cs tls.ConnectionState) error {
				fingerprintSum := sha256.Sum256(cs.PeerCertificates[0].Raw)
				if hex.EncodeToString(fingerprintSum[:]) != string(fingerprint) {
					return fmt.Errorf("MoQ certificate fingerprint mismatch")
				}
				return nil
			},
		},
		QUICConfig: &quic.Config{
			EnableDatagrams:                  true,
			EnableStreamResetPartialDelivery: true,
		},
		ApplicationProtocols: []string{"moqt-19"},
	}
	defer wt.Close() //nolint:errcheck
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wtRes, session, err := wt.Dial(ctx, base+"/moq/nested/cam/moq?key=a%2Fb", nil)
	require.NoError(t, err)
	defer wtRes.Body.Close()
	defer session.CloseWithError(0, "") //nolint:errcheck

	setup, err := session.AcceptUniStream(ctx)
	require.NoError(t, err)
	require.NoError(t, setup.SetReadDeadline(time.Now().Add(5*time.Second)))
	message, err := controlmessage.Read(setup, version.Draft19)
	require.NoError(t, err)
	require.Equal(t, &controlmessage.Setup{}, message)

	res, byts := requestUI(t, hc, http.MethodGet, base+"/api/v3/moq/sessions/list", "")
	require.Equal(t, http.StatusOK, res.StatusCode)
	var sessions defs.APIMoQSessionList
	require.NoError(t, json.Unmarshal(byts, &sessions))
	require.Len(t, sessions.Items, 1)
	require.Equal(t, "nested/cam", sessions.Items[0].Path)
	require.Equal(t, "key=a%2Fb", sessions.Items[0].Query)
	require.Equal(t, defs.APIMoQSessionTransportWebTransport, sessions.Items[0].Transport)
}

type uiResponse struct {
	StatusCode int
	Header     http.Header
	TLS        *tls.ConnectionState
}
