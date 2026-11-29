package api_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/api"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/test"
)

func TestConfigPathDefaultsGet(t *testing.T) {
	cnf := tempConf(t, "api: yes\n"+
		"pathDefaults:\n"+
		"  record: yes\n")

	a := api.API{
		Address:      "localhost:9997",
		ReadTimeout:  conf.Duration(10 * time.Second),
		WriteTimeout: conf.Duration(10 * time.Second),
		AuthManager:  test.NilAuthManager,
		Parent:       &testParent{conf: cnf},
	}
	err := a.Initialize()
	require.NoError(t, err)
	defer a.Close()

	tr := &http.Transport{}
	defer tr.CloseIdleConnections()
	hc := &http.Client{Transport: tr}

	var out map[string]any
	httpRequest(t, hc, http.MethodGet, "http://localhost:9997/v3/config/path-defaults/get", nil, &out)
	require.Equal(t, "publisher", out["source"])
	require.Equal(t, true, out["record"])
}

func TestConfigPathDefaultsPatch(t *testing.T) {
	const getURL = "http://localhost:9997/v3/config/path-defaults/get"
	const patchURL = "http://localhost:9997/v3/config/path-defaults/patch"

	cnf := tempConf(t, "api: yes\n")
	a := api.API{
		Address:      "localhost:9997",
		ReadTimeout:  conf.Duration(10 * time.Second),
		WriteTimeout: conf.Duration(10 * time.Second),
		AuthManager:  test.NilAuthManager,
		Parent:       &testParent{conf: cnf},
	}
	require.NoError(t, a.Initialize())
	defer a.Close()

	tr := &http.Transport{}
	defer tr.CloseIdleConnections()
	hc := &http.Client{Transport: tr}

	var before map[string]any
	httpRequest(t, hc, http.MethodGet, getURL, nil, &before)
	require.Equal(t, "fmp4", before["recordFormat"])

	for _, ca := range []struct {
		body string
		err  string
	}{
		{
			`{"recordPath":"invalid","recordFormat":"mpegts"}`,
			"pathDefaults: 'recordPath' must contain %path",
		},
		{
			`{"rpiCameraExposure":"unsupported"}`,
			"pathDefaults: invalid 'rpiCameraExposure' value",
		},
		{
			`{"rpiCameraHardwareH264Profile":"unsupported"}`,
			"pathDefaults: invalid 'rpiCameraHardwareH264Profile' value",
		},
		{
			`{"rtspUDPSourcePortRange":[32768]}`,
			"pathDefaults: 'rtspUDPSourcePortRange' must contain exactly two ports",
		},
		{
			`{"forward":[{"dest":"rtmp://user:<redacted>@host/app"}]}`,
			"pathDefaults: invalid 'forward': entry 0: 'dest' cannot contain \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
	} {
		req, err := http.NewRequest(http.MethodPatch, patchURL, strings.NewReader(ca.body))
		require.NoError(t, err)
		res, err := hc.Do(req)
		require.NoError(t, err)
		defer res.Body.Close()
		require.Equal(t, http.StatusBadRequest, res.StatusCode)
		checkError(t, res.Body, ca.err)
	}

	var after map[string]any
	httpRequest(t, hc, http.MethodGet, getURL, nil, &after)
	require.Equal(t, before, after)

	httpRequest(t, hc, http.MethodPatch, patchURL, map[string]any{
		"recordFormat": "mpegts",
	}, nil)
	httpRequest(t, hc, http.MethodGet, getURL, nil, &after)
	require.Equal(t, "mpegts", after["recordFormat"])
}
