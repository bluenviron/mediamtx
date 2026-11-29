package hls_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts"
	tscodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts/codecs"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/staticsources/hls"
	"github.com/bluenviron/mediamtx/internal/test"
)

func testSource(t *testing.T, scheme string, secure bool) {
	t.Helper()
	track1 := &mpegts.Track{
		Codec: &tscodecs.H264{},
	}

	track2 := &mpegts.Track{
		Codec: &tscodecs.MPEG4Audio{
			Config: mpeg4audio.AudioSpecificConfig{
				Type:          2,
				SampleRate:    44100,
				ChannelConfig: 2,
				ChannelCount:  2, //nolint:staticcheck
			},
		},
	}

	tracks := []*mpegts.Track{
		track1,
		track2,
	}

	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/stream.m3u8":
			w.Header().Set("Content-Type", `application/vnd.apple.mpegurl`)
			w.Write([]byte("#EXTM3U\n" +
				"#EXT-X-VERSION:3\n" +
				"#EXT-X-ALLOW-CACHE:NO\n" +
				"#EXT-X-TARGETDURATION:2\n" +
				"#EXT-X-MEDIA-SEQUENCE:0\n" +
				"#EXTINF:2,\n" +
				"segment1.ts\n" +
				"#EXTINF:2,\n" +
				"segment2.ts\n" +
				"#EXTINF:2,\n" +
				"segment2.ts\n" +
				"#EXT-X-ENDLIST\n"))

		case r.Method == http.MethodGet && r.URL.Path == "/segment1.ts":
			w.Header().Set("Content-Type", `video/MP2T`)

			w := &mpegts.Writer{W: w, Tracks: tracks}
			err := w.Initialize()
			require.NoError(t, err)

			err = w.WriteMPEG4Audio(track2, 1*90000, [][]byte{{1, 2, 3, 4}})
			require.NoError(t, err)

			err = w.WriteH264(track1, 2*90000, 2*90000, [][]byte{
				{7, 1, 2, 3}, // SPS
				{8},          // PPS
			})
			require.NoError(t, err)

		case r.Method == http.MethodGet && r.URL.Path == "/segment2.ts":
			w.Header().Set("Content-Type", `video/MP2T`)

			w := &mpegts.Writer{W: w, Tracks: tracks}
			err := w.Initialize()
			require.NoError(t, err)

			err = w.WriteMPEG4Audio(track2, 3*90000, [][]byte{{1, 2, 3, 4}})
			require.NoError(t, err)
		}
	}))
	defer s.Close()

	pconf := &conf.Path{}
	if secure {
		s.StartTLS()
		pconf.SourceFingerprint = fmt.Sprintf("%x", sha256.Sum256(s.Certificate().Raw))
	} else {
		s.Start()
	}

	_, address, _ := strings.Cut(s.URL, "://")

	p := &test.StaticSourceParent{}
	p.Initialize()
	defer p.Close()

	so := &hls.Source{
		Parent: p,
	}

	done := make(chan struct{})
	defer func() { <-done }()

	ctx, ctxCancel := context.WithCancel(context.Background())
	defer ctxCancel()

	reloadConf := make(chan *conf.Path)

	go func() {
		so.Run(defs.StaticSourceRunParams{ //nolint:errcheck
			Context:        ctx,
			ResolvedSource: scheme + "://" + address + "/stream.m3u8",
			Conf:           pconf,
			ReloadConf:     reloadConf,
		})
		close(done)
	}()

	<-p.Unit

	require.Equal(t, defs.StaticSourceInfo{}, so.Info())

	// the source must be listening on ReloadConf
	reloadConf <- nil
}

func TestSource(t *testing.T) {
	for _, ca := range []struct {
		scheme string
		secure bool
	}{
		{"hls", false},
		{"hlss", true},
		{"http", false},
		{"https", true},
	} {
		t.Run(ca.scheme, func(t *testing.T) {
			testSource(t, ca.scheme, ca.secure)
		})
	}
}

func TestSourceCookie(t *testing.T) {
	track1 := &mpegts.Track{
		Codec: &tscodecs.H264{},
	}

	tracks := []*mpegts.Track{track1}

	s := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/stream.m3u8":
				w.Header().Set("Set-Cookie", "testcookie=123456; Path=/; Max-Age=3600")
				w.Header().Set("Content-Type", `application/vnd.apple.mpegurl`)
				w.Write([]byte("#EXTM3U\n" +
					"#EXT-X-VERSION:3\n" +
					"#EXT-X-ALLOW-CACHE:NO\n" +
					"#EXT-X-TARGETDURATION:2\n" +
					"#EXT-X-MEDIA-SEQUENCE:0\n" +
					"#EXTINF:2,\n" +
					"segment1.ts\n" +
					"#EXTINF:2,\n" +
					"segment2.ts\n" +
					"#EXTINF:2,\n" +
					"segment2.ts\n" +
					"#EXT-X-ENDLIST\n"))

			case r.Method == http.MethodGet && r.URL.Path == "/segment1.ts":
				require.Equal(t, "testcookie=123456", r.Header.Get("Cookie"))
				w.Header().Set("Content-Type", `video/MP2T`)

				w := &mpegts.Writer{W: w, Tracks: tracks}
				err := w.Initialize()
				require.NoError(t, err)

				err = w.WriteH264(track1, 2*90000, 2*90000, [][]byte{
					{7, 1, 2, 3}, // SPS
					{8},          // PPS
				})
				require.NoError(t, err)

			case r.Method == http.MethodGet && r.URL.Path == "/segment2.ts":
				w.Header().Set("Content-Type", `video/MP2T`)

				w := &mpegts.Writer{W: w, Tracks: tracks}
				err := w.Initialize()
				require.NoError(t, err)
			}
		}),
	}

	ln, err := net.Listen("tcp", "localhost:5780")
	require.NoError(t, err)

	go s.Serve(ln)
	defer s.Shutdown(context.Background())

	p := &test.StaticSourceParent{}
	p.Initialize()
	defer p.Close()

	so := &hls.Source{
		Parent: p,
	}

	done := make(chan struct{})
	defer func() { <-done }()

	ctx, ctxCancel := context.WithCancel(context.Background())
	defer ctxCancel()

	go func() {
		so.Run(defs.StaticSourceRunParams{ //nolint:errcheck
			Context:        ctx,
			ResolvedSource: "http://localhost:5780/stream.m3u8",
			Conf:           &conf.Path{},
		})
		close(done)
	}()

	<-p.Unit
}
