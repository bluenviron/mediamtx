package core_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/core"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/test"
)

func TestAPIForwardDestsRedacted(t *testing.T) {
	socketPath := filepath.Join(t.TempDir(), "api.sock")
	configPath := test.CreateTempFile(t, []byte(`api: yes
apiAddress: unix://`+socketPath+`
rtsp: no
rtmp: no
hls: no
webrtc: no
srt: no
moq: no
authInternalUsers:
  - user: any
    permissions:
      - action: api
paths:
  cam:
    forward:
      - dest: rtsp://relay:relay-password@localhost/upstream
      - dest: srt://localhost:9000?passphrase=secret1234&streamid=publish:cam:relay:password&latency=200
      - dest: whip://localhost/upstream/whip
        whipBearerToken: test-token
      - dest: rtmp://relay:relay-password@localhost/live#push%23key
      - dest: rtmps://localhost/live?option=value#secure-key
      - dest: 'rtmp://localhost/live#'
`))
	p, ok := core.New([]string{configPath})
	require.True(t, ok)
	t.Cleanup(p.Close)

	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
		},
	}
	t.Cleanup(tr.CloseIdleConnections)
	hc := &http.Client{Transport: tr, Timeout: 2 * time.Second}
	get := func(t *testing.T, path string, out any) {
		t.Helper()
		res, err := hc.Get("http://localhost/v3/paths/" + path)
		require.NoError(t, err)
		defer res.Body.Close()
		require.Equal(t, http.StatusOK, res.StatusCode)
		require.NoError(t, json.NewDecoder(res.Body).Decode(out))
	}

	want := []struct {
		dest  string
		token string
	}{
		{dest: "rtsp://<redacted>:<redacted>@localhost/upstream"},
		{dest: "srt://localhost:9000?passphrase=<redacted>&streamid=<redacted>&latency=200"},
		{dest: "whip://localhost/upstream/whip", token: "<redacted>"},
		{dest: "rtmp://<redacted>:<redacted>@localhost/live#<redacted>"},
		{dest: "rtmps://localhost/live?option=value#<redacted>"},
		{dest: "rtmp://localhost/live#"},
	}

	for _, route := range []string{"forward-dests", "forward"} {
		t.Run(route, func(t *testing.T) {
			var list defs.APIForwardDestList
			get(t, route+"/list?path=cam", &list)
			require.Len(t, list.Items, len(want))

			for i, listed := range list.Items {
				require.Equal(t, want[i].dest, listed.Conf.Dest)
				require.Equal(t, want[i].token, listed.Conf.WHIPBearerToken)

				var item defs.APIForwardDest
				get(t, route+"/get?path=cam&id="+listed.ID.String(), &item)
				require.Equal(t, listed.Conf, item.Conf)
			}
		})
	}
}
