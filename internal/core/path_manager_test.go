package core

import (
	"context"
	"net/http"
	"regexp"
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/test"
)

type dummyPublisher struct{}

func (d *dummyPublisher) Close() {}

func (d *dummyPublisher) Log(_ logger.Level, _ string, _ ...any) {}

func (d *dummyPublisher) APISourceDescribe() *defs.APIPathSource {
	return nil
}

type dummyReader struct{}

func (d *dummyReader) Close() {}

func (d *dummyReader) Log(_ logger.Level, _ string, _ ...any) {}

func (d *dummyReader) APIReaderDescribe() *defs.APIPathReader {
	return nil
}

func TestPathManagerDynamicPathAutoDeletion(t *testing.T) {
	for _, ca := range []string{"describe", "add reader"} {
		t.Run(ca, func(t *testing.T) {
			pathConfs := map[string]*conf.Path{
				"all_others": {
					Regexp: regexp.MustCompile("^.*$"),
					Name:   "all_others",
					Source: "publisher",
				},
			}

			pm := &pathManager{
				authManager: test.NilAuthManager,
				pathConfs:   pathConfs,
				parent:      test.NilLogger,
			}
			pm.initialize()
			defer pm.close()

			func() {
				if ca == "describe" {
					_, err := pm.Describe(defs.PathDescribeReq{
						AccessRequest: defs.PathAccessRequest{
							Name: "mypath",
						},
					})
					require.EqualError(t, err, "no stream is available on path 'mypath'")
				} else {
					_, err := pm.AddReader(defs.PathAddReaderReq{
						Author: &dummyReader{},
						AccessRequest: defs.PathAccessRequest{
							Name: "mypath",
						},
					})
					require.EqualError(t, err, "no stream is available on path 'mypath'")
				}
			}()

			time.Sleep(100 * time.Millisecond)

			data, err := pm.APIPathsList(context.Background())
			require.NoError(t, err)

			require.Empty(t, data.Items)
		})
	}
}

func TestPathManagerDynamicPathDescribeAndPublish(t *testing.T) {
	pathConfs := map[string]*conf.Path{
		"all_others": {
			Regexp: regexp.MustCompile("^.*$"),
			Name:   "all_others",
			Source: "publisher",
		},
	}

	pm := &pathManager{
		authManager: test.NilAuthManager,
		pathConfs:   pathConfs,
		parent:      test.NilLogger,
	}
	pm.initialize()
	defer pm.close()

	go func() {
		for range 10 {
			pm.Describe(defs.PathDescribeReq{ //nolint:errcheck
				AccessRequest: defs.PathAccessRequest{
					Name: "mypath",
				},
			})
		}
	}()

	_, err := pm.AddPublisher(defs.PathAddPublisherReq{
		Author: &dummyPublisher{},
		Desc:   &description.Session{},
		AccessRequest: defs.PathAccessRequest{
			Name: "mypath",
		},
	})
	require.NoError(t, err)
}

func TestPathManagerAuthExpiration(t *testing.T) {
	expiresAt := time.Now().Add(time.Hour)
	pm := &pathManager{
		authManager: &test.AuthManager{
			AuthenticateImpl: func(_ *auth.Request) (*auth.Result, *auth.Error) {
				return &auth.Result{User: "somebody", ExpiresAt: &expiresAt}, nil
			},
		},
		pathConfs: map[string]*conf.Path{
			"mypath": {Name: "mypath", Source: "publisher"},
		},
		parent: test.NilLogger,
	}
	pm.initialize()
	defer pm.close()

	confRes, err := pm.FindPathConf(defs.PathFindPathConfReq{
		AccessRequest: defs.PathAccessRequest{Name: "mypath", Publish: true},
	})
	require.NoError(t, err)
	require.Equal(t, "somebody", confRes.AuthRes.User)
	require.Equal(t, &expiresAt, confRes.AuthRes.ExpiresAt)

	res, err := pm.AddPublisher(defs.PathAddPublisherReq{
		Author: &dummyPublisher{},
		Desc:   &description.Session{},
		AccessRequest: defs.PathAccessRequest{
			Name: "mypath", Publish: true,
		},
	})
	require.NoError(t, err)
	require.Equal(t, "somebody", res.AuthRes.User)
	require.Equal(t, &expiresAt, res.AuthRes.ExpiresAt)
}

func TestPathManagerAPICanceledRequest(t *testing.T) {
	authStarted := make(chan struct{})
	authDone := make(chan struct{})

	pm := &pathManager{
		authManager: &test.AuthManager{
			AuthenticateImpl: func(_ *auth.Request) (*auth.Result, *auth.Error) {
				close(authStarted)
				<-authDone
				return &auth.Result{}, nil
			},
		},
		pathConfs: map[string]*conf.Path{
			"mypath": {Name: "mypath", Source: "publisher"},
		},
		parent: test.NilLogger,
	}
	pm.initialize()
	defer pm.close()

	// keep the path manager busy with a slow authentication
	findDone := make(chan struct{})
	go func() {
		defer close(findDone)
		pm.FindPathConf(defs.PathFindPathConfReq{ //nolint:errcheck
			AccessRequest: defs.PathAccessRequest{Name: "mypath"},
		})
	}()
	<-authStarted
	defer func() {
		close(authDone)
		<-findDone
	}()

	for _, ca := range []string{
		"paths list",
		"paths get",
		"static sources get",
	} {
		t.Run(ca, func(t *testing.T) {
			ctx, ctxCancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer ctxCancel()

			var err error

			switch ca {
			case "paths list":
				_, err = pm.APIPathsList(ctx)

			case "paths get":
				_, err = pm.APIPathsGet(ctx, "mypath")

			case "static sources get":
				_, err = pm.APIStaticSourcesGet(ctx, "mypath")
			}

			require.ErrorIs(t, err, context.DeadlineExceeded)
		})
	}
}

func TestPathManagerConfigHotReload(t *testing.T) {
	// Start MediaMTX with basic configuration
	p, ok := newInstance(t, "api: yes\n"+
		"paths:\n"+
		"  all:\n"+
		"    record: no\n")
	require.Equal(t, true, ok)
	defer p.Close()

	// Set up HTTP client for API calls
	tr := &http.Transport{}
	defer tr.CloseIdleConnections()
	hc := &http.Client{Transport: tr}

	// Create a publisher that will use the "all" configuration
	media0 := test.UniqueMediaH264()
	source := gortsplib.Client{}
	err := source.StartRecording(
		"rtsp://localhost:8554/undefined_stream",
		&description.Session{Medias: []*description.Media{media0}})
	require.NoError(t, err)
	defer source.Close()

	// Send some data to establish the stream
	err = source.WritePacketRTP(media0, &rtp.Packet{
		Version:     2,
		PayloadType: 96,
		Payload:     []byte{5, 1, 2, 3, 4},
	})
	require.NoError(t, err)

	time.Sleep(100 * time.Millisecond)

	// Verify the path exists and is using the "all" configuration
	pathData, err := p.pathManager.APIPathsGet(context.Background(), "undefined_stream")
	require.NoError(t, err)
	require.Equal(t, "undefined_stream", pathData.Name)
	require.Equal(t, "all", pathData.ConfName)

	// Check the current configuration via API
	var allConfig map[string]any
	httpRequest(t, hc, http.MethodGet, "http://localhost:9997/v3/config/paths/get/all", nil, &allConfig)
	require.Equal(t, false, allConfig["record"]) // Should be false from "all" config

	// Add a new specific configuration for "undefined_stream" with record enabled
	httpRequest(t, hc, http.MethodPost, "http://localhost:9997/v3/config/paths/add/undefined_stream",
		map[string]any{
			"record": true,
		}, nil)

	// Give the system time to process the configuration change
	time.Sleep(200 * time.Millisecond)

	// Verify the path now uses the new specific configuration
	pathData, err = p.pathManager.APIPathsGet(context.Background(), "undefined_stream")
	require.NoError(t, err)
	require.Equal(t, "undefined_stream", pathData.Name)
	require.Equal(t, "undefined_stream", pathData.ConfName) // Should now use the specific config

	// Check the new configuration via API
	var newConfig map[string]any
	httpRequest(t, hc, http.MethodGet, "http://localhost:9997/v3/config/paths/get/undefined_stream", nil, &newConfig)
	require.Equal(t, true, newConfig["record"]) // Should be true from new config

	// Verify the stream is still active and working
	err = source.WritePacketRTP(media0, &rtp.Packet{
		Version:        2,
		PayloadType:    96,
		SequenceNumber: 2,
		Payload:        []byte{5, 1, 2, 3, 4},
	})
	require.NoError(t, err)

	// Verify the path is still ready and functional
	require.Equal(t, true, pathData.Ready)

	// revert configuration
	httpRequest(t, hc, http.MethodDelete, "http://localhost:9997/v3/config/paths/delete/undefined_stream",
		nil, nil)

	// Give the system time to process the configuration change
	time.Sleep(200 * time.Millisecond)

	// Verify the path now uses the old configuration
	pathData, err = p.pathManager.APIPathsGet(context.Background(), "undefined_stream")
	require.NoError(t, err)
	require.Equal(t, "undefined_stream", pathData.Name)
	require.Equal(t, "all", pathData.ConfName)
}

func TestPathManagerRecreateAlwaysRemuxPath(t *testing.T) {
	p, ok := newInstance(t, "rtsp: no\nrtmp: no\nwebrtc: no\nsrt: no\nmoq: no\n"+
		"hlsAlwaysRemux: yes\npaths:\n  test:\n    alwaysAvailable: yes\n"+
		"    alwaysAvailableTracks:\n    - codec: H264\n")
	require.True(t, ok)
	defer p.Close()

	var created time.Time
	waitForMuxer := func() {
		t.Helper()
		require.Eventually(t, func() bool {
			mx, err := p.hlsServer.APIMuxersGet("test")
			if err != nil || !mx.Created.After(created) {
				return false
			}
			created = mx.Created
			return true
		}, 3*time.Second, 10*time.Millisecond)
	}
	waitForMuxer()
	for i := uint64(1); i <= 20; i++ {
		pathConf := p.conf.Paths["test"].Clone()
		pathConf.MaxReaders = i
		p.pathManager.ReloadPathConfs(map[string]*conf.Path{"test": pathConf})
		waitForMuxer()
	}
}
