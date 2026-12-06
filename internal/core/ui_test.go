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
	"strconv"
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

func startForUI(t *testing.T, config string) {
	t.Helper()
	t.Chdir(t.TempDir())
	p, ok := core.New([]string{test.CreateTempFile(t, []byte(config))})
	require.True(t, ok)
	t.Cleanup(p.Close)
}

func clientForUI(t *testing.T) *http.Client {
	t.Helper()
	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} //nolint:gosec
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

func TestCoreUI(t *testing.T) {
	startForUI(t, "rtsp: no\nrtmp: no\nwebrtc: no\nsrt: no\nmoq: no\n"+
		"ui: yes\nuiAddress: 127.0.0.1:18050\napi: yes\npprof: yes\nplayback: yes\npaths:\n  all_others:\n")
	hc := clientForUI(t)
	base := "https://127.0.0.1:18050"

	res, _ := requestUI(t, hc, http.MethodGet, base+"/?ignored=1", "")
	require.Equal(t, http.StatusFound, res.StatusCode)
	require.Equal(t, "/ui", res.Header.Get("Location"))
	require.NotNil(t, res.TLS)
	require.FileExists(t, "auto.crt")
	require.FileExists(t, "auto.key")

	res, _ = requestUI(t, hc, http.MethodGet, "http://127.0.0.1:18050/", "")
	require.Equal(t, http.StatusBadRequest, res.StatusCode)

	for _, path := range []string{"/api/v3/info", "/pprof/debug/pprof/", "/hls/nested/cam/"} {
		res, _ = requestUI(t, hc, http.MethodGet, base+path, "")
		require.Equal(t, http.StatusOK, res.StatusCode)
	}

	res, _ = requestUI(t, hc, http.MethodGet, base+"/hls/nested/cam?x=%2F", "")
	require.Equal(t, http.StatusFound, res.StatusCode)
	require.Equal(t, "/hls/nested/cam/?x=%2F", res.Header.Get("Location"))

	res, _ = requestUI(t, hc, http.MethodGet, "http://127.0.0.1:8888/nested/cam?x=%2F", "")
	require.Equal(t, http.StatusFound, res.StatusCode)
	require.Equal(t, "/nested/cam/?x=%2F", res.Header.Get("Location"))

	res, body := requestUI(t, hc, http.MethodGet, base+"/playback/list", "")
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

	res, _ = requestUI(t, hc, http.MethodPatch, base+"/api/v3/config/global/patch", `{"hls":false}`)
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.Eventually(t, func() bool {
		probe, err := hc.Get(base + "/hls/nested/cam/")
		if err != nil {
			return false
		}
		defer probe.Body.Close()
		return probe.StatusCode == http.StatusNotFound
	}, 3*time.Second, 25*time.Millisecond)

	res, _ = requestUI(t, hc, http.MethodPatch, base+"/api/v3/config/global/patch", `{"ui":false}`)
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.Eventually(t, func() bool {
		probe, err := hc.Get(base + "/")
		if err == nil {
			probe.Body.Close()
		}
		return err != nil
	}, 3*time.Second, 25*time.Millisecond)

	res, _ = requestUI(t, hc, http.MethodGet, "http://127.0.0.1:9997/v3/info", "")
	require.Equal(t, http.StatusOK, res.StatusCode)
}

func TestCoreUIConcurrentReload(t *testing.T) {
	startForUI(t, "rtsp: no\nrtmp: no\nhls: no\nwebrtc: no\nsrt: no\nmoq: no\n"+
		"ui: yes\nuiAddress: 127.0.0.1:18050\napi: yes\npprof: yes\nplayback: yes\npaths:\n  test:\n")
	hc := clientForUI(t)
	initial, _ := requestUI(t, hc, http.MethodGet, "https://127.0.0.1:18050/", "")

	for i := range 3 {
		oldPort := strconv.Itoa(18050 + i%2)
		newPort := strconv.Itoa(18050 + (i+1)%2)
		base := "https://127.0.0.1:" + oldPort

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
			fmt.Sprintf(`{"uiAddress":"127.0.0.1:%s"}`, newPort))
		require.Equal(t, http.StatusOK, res.StatusCode)
		wg.Wait()

		newURL := "https://127.0.0.1:" + newPort + "/api/v3/info"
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
		res, _ = requestUI(t, hc, http.MethodGet, "http://127.0.0.1:9997/v3/info", "")
		require.Equal(t, http.StatusOK, res.StatusCode)
	}
}

func TestCoreUIMoQ(t *testing.T) {
	startForUI(t, "rtsp: no\nrtmp: no\nhls: no\nwebrtc: no\nsrt: no\n"+
		"ui: yes\nuiAddress: 127.0.0.1:18050\napi: yes\npprof: yes\nplayback: yes\n"+
		"moqHTTP2Address: 127.0.0.1:18892\nmoqHTTP3Address: 127.0.0.1:18892\nmoqQUICAddress: 127.0.0.1:0\n")
	hc := clientForUI(t)
	base := "https://127.0.0.1:18050"
	res, fingerprint := requestUI(t, hc, http.MethodGet, base+"/moq/nested/cam/fingerprint", "")
	require.Equal(t, http.StatusOK, res.StatusCode)
	uiTLSCert := res.TLS.PeerCertificates[0].Raw
	require.FileExists(t, "auto.crt")
	require.FileExists(t, "auto.key")

	res, standaloneFingerprint := requestUI(t, hc, http.MethodGet, "https://127.0.0.1:18892/nested/cam/fingerprint", "")
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.Equal(t, uiTLSCert, res.TLS.PeerCertificates[0].Raw)
	require.NotEqual(t, string(standaloneFingerprint), string(fingerprint))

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
