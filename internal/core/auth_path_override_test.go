package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bluenviron/gortmplib"
	"github.com/bluenviron/gortmplib/pkg/codecs"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/test"
)

func TestCoreAuthHTTPPathOverride(t *testing.T) {
	authServ := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Action string `json:"action"`
			Path   string `json:"path"`
		}
		err := json.NewDecoder(r.Body).Decode(&in)
		require.NoError(t, err)

		if in.Action == "publish" && in.Path == "live/secret_stream_key" {
			_, _ = w.Write([]byte(`{"path":"live/public_channel"}`))
		}
	}))
	defer authServ.Close()

	envFile := filepath.Join(t.TempDir(), "mtx_path")

	p, ok := newInstance(t, "rtsp: no\n"+
		"hls: no\n"+
		"webrtc: no\n"+
		"srt: no\n"+
		"rtmp: yes\n"+
		"rtmpAddress: 127.0.0.1:1941\n"+
		"authMethod: http\n"+
		"authHTTPAddress: "+authServ.URL+"\n"+
		"paths:\n"+
		"  all_others:\n"+
		"    runOnAvailable: sh -c \"echo $MTX_PATH > "+envFile+"\"\n")
	require.Equal(t, true, ok)
	defer p.Close()

	u, err := url.Parse("rtmp://127.0.0.1:1941/live/secret_stream_key")
	require.NoError(t, err)

	conn := &gortmplib.Client{URL: u, Publish: true}
	require.NoError(t, conn.Initialize(context.Background()))
	defer conn.Close()

	w := &gortmplib.Writer{
		Conn: conn,
		Tracks: []*gortmplib.Track{
			{Codec: &codecs.H264{
				SPS: test.FormatH264.SPS,
				PPS: test.FormatH264.PPS,
			}},
		},
	}
	require.NoError(t, w.Initialize())
	require.NoError(t, w.WriteH264(w.Tracks[0], 2*time.Second, 2*time.Second, [][]byte{{5, 2, 3, 4}}))

	require.Eventually(t, func() bool {
		byts, err2 := os.ReadFile(envFile)
		return err2 == nil && strings.TrimSpace(string(byts)) == "live/public_channel"
	}, 5*time.Second, 10*time.Millisecond)

	data, err := p.pathManager.APIPathsList()
	require.NoError(t, err)
	require.Len(t, data.Items, 1)
	require.Equal(t, "live/public_channel", data.Items[0].Name)
	require.NotNil(t, data.Items[0].Source)

	conns, err := p.rtmpServer.APIConnsList()
	require.NoError(t, err)
	require.Len(t, conns.Items, 1)
	require.Equal(t, "live/public_channel", conns.Items[0].Path)
}
