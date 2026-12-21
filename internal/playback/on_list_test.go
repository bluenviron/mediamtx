package playback_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	amp4 "github.com/abema/go-mp4"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
	mcodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/playback"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp"
	"github.com/bluenviron/mediamtx/internal/test"
)

func openListSegmentWriters(paths []string, writers []*os.File) int {
	count := 0
	for i, path := range paths {
		if writers[i] == nil {
			writers[i], _ = os.OpenFile(path, os.O_WRONLY|unix.O_NONBLOCK, 0)
		}
		if writers[i] != nil {
			count++
		}
	}
	return count
}

func closeListSegmentWriters(writers []*os.File) {
	for i, writer := range writers {
		if writer != nil {
			writer.Close()
			writers[i] = nil
		}
	}
}

func pollListSegmentReads(timeout time.Duration, check func() bool) bool {
	deadline := time.Now().Add(timeout)
	for {
		if check() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestOnList(t *testing.T) {
	for _, ca := range []string{
		"unfiltered",
		"filtered",
		"filtered and gap",
		"different init",
		"start after duration",
		"start before first",
	} {
		t.Run(ca, func(t *testing.T) {
			dir := t.TempDir()

			err := os.Mkdir(filepath.Join(dir, "mypath"), 0o755)
			require.NoError(t, err)

			switch ca {
			case "unfiltered", "filtered", "start before first":
				writeSegment1(t, filepath.Join(dir, "mypath", "2008-11-07_11-22-00-500000.mp4"))
				writeSegment2(t, filepath.Join(dir, "mypath", "2008-11-07_11-23-02-500000.mp4"))
				writeSegment2(t, filepath.Join(dir, "mypath", "2009-11-07_11-23-02-500000.mp4"))

			case "filtered and gap":
				writeSegment1(t, filepath.Join(dir, "mypath", "2008-11-07_11-22-00-500000.mp4"))
				writeSegment2(t, filepath.Join(dir, "mypath", "2008-11-07_11-24-02-500000.mp4"))

			case "different init":
				writeSegment1(t, filepath.Join(dir, "mypath", "2008-11-07_11-22-00-500000.mp4"))
				writeSegment3(t, filepath.Join(dir, "mypath", "2008-11-07_11-23-02-500000.mp4"))

			case "start after duration":
				writeSegment1(t, filepath.Join(dir, "mypath", "2008-11-07_11-22-00-500000.mp4"))
			}

			checked := false

			s := &playback.Server{
				Address:      "127.0.0.1:9996",
				ReadTimeout:  conf.Duration(10 * time.Second),
				WriteTimeout: conf.Duration(10 * time.Second),
				PathConfs: map[string]*conf.Path{
					"mypath": {
						Name:         "mypath",
						RecordPath:   filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f"),
						RecordFormat: conf.RecordFormatFMP4,
					},
				},
				AuthManager: &test.AuthManager{
					AuthenticateImpl: func(req *auth.Request) (*auth.Result, *auth.Error) {
						require.Equal(t, conf.AuthActionPlayback, req.Action)
						require.Equal(t, "myuser", req.Credentials.User)
						require.Equal(t, "mypass", req.Credentials.Pass)
						checked = true
						return &auth.Result{User: req.Credentials.User}, nil
					},
				},
				Parent: test.NilLogger,
			}
			err = s.Initialize()
			require.NoError(t, err)
			defer s.Close()

			u, err := url.Parse("http://myuser:mypass@localhost:9996/list?start=")
			require.NoError(t, err)

			v := url.Values{}
			v.Set("path", "mypath")

			switch ca {
			case "filtered":
				v.Set("start", time.Date(2008, 11, 7, 11, 22, 1, 500000000, time.Local).Format(time.RFC3339Nano))
				v.Set("end", time.Date(2009, 11, 7, 11, 23, 4, 500000000, time.Local).Format(time.RFC3339Nano))

			case "filtered and gap":
				v.Set("start", time.Date(2008, 11, 7, 11, 23, 20, 500000000, time.Local).Format(time.RFC3339Nano))
				v.Set("end", time.Date(2009, 11, 7, 11, 23, 4, 500000000, time.Local).Format(time.RFC3339Nano))

			case "start after duration":
				v.Set("start", time.Date(2010, 11, 7, 11, 23, 20, 500000000, time.Local).Format(time.RFC3339Nano))

			case "start before first":
				v.Set("start", time.Date(2007, 11, 7, 11, 23, 20, 500000000, time.Local).Format(time.RFC3339Nano))
			}

			u.RawQuery = v.Encode()

			req, err := http.NewRequest(http.MethodGet, u.String(), nil)
			require.NoError(t, err)

			res, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			defer res.Body.Close()

			if ca == "start after duration" {
				require.Equal(t, http.StatusNotFound, res.StatusCode)
				return
			}

			require.Equal(t, http.StatusOK, res.StatusCode)

			var out any
			err = json.NewDecoder(res.Body).Decode(&out)
			require.NoError(t, err)

			switch ca {
			case "unfiltered", "start before first":
				require.Equal(t, []any{
					map[string]any{
						"duration": float64(66),
						"start":    time.Date(2008, 11, 7, 11, 22, 0, 500000000, time.Local).Format(time.RFC3339Nano),
						"url": "http://localhost:9996/get?duration=66&path=mypath&start=" +
							url.QueryEscape(time.Date(2008, 11, 7, 11, 22, 0, 500000000, time.Local).Format(time.RFC3339Nano)),
					},
					map[string]any{
						"duration": float64(4),
						"start":    time.Date(2009, 11, 7, 11, 23, 2, 500000000, time.Local).Format(time.RFC3339Nano),
						"url": "http://localhost:9996/get?duration=4&path=mypath&start=" +
							url.QueryEscape(time.Date(2009, 11, 7, 11, 23, 2, 500000000, time.Local).Format(time.RFC3339Nano)),
					},
				}, out)

			case "filtered":
				require.Equal(t, []any{
					map[string]any{
						"duration": float64(65),
						"start":    time.Date(2008, 11, 7, 11, 22, 1, 500000000, time.Local).Format(time.RFC3339Nano),
						"url": "http://localhost:9996/get?duration=65&path=mypath&start=" +
							url.QueryEscape(time.Date(2008, 11, 7, 11, 22, 1, 500000000, time.Local).Format(time.RFC3339Nano)),
					},
					map[string]any{
						"duration": float64(2),
						"start":    time.Date(2009, 11, 7, 11, 23, 2, 500000000, time.Local).Format(time.RFC3339Nano),
						"url": "http://localhost:9996/get?duration=2&path=mypath&start=" +
							url.QueryEscape(time.Date(2009, 11, 7, 11, 23, 2, 500000000, time.Local).Format(time.RFC3339Nano)),
					},
				}, out)

			case "filtered and gap":
				require.Equal(t, []any{
					map[string]any{
						"duration": float64(4),
						"start":    time.Date(2008, 11, 7, 11, 24, 2, 500000000, time.Local).Format(time.RFC3339Nano),
						"url": "http://localhost:9996/get?duration=4&path=mypath&start=" +
							url.QueryEscape(time.Date(2008, 11, 7, 11, 24, 2, 500000000, time.Local).Format(time.RFC3339Nano)),
					},
				}, out)

			case "different init":
				require.Equal(t, []any{
					map[string]any{
						"duration": float64(62),
						"start":    time.Date(2008, 11, 7, 11, 22, 0, 500000000, time.Local).Format(time.RFC3339Nano),
						"url": "http://localhost:9996/get?duration=62&path=mypath&start=" +
							url.QueryEscape(time.Date(2008, 11, 7, 11, 22, 0, 500000000, time.Local).Format(time.RFC3339Nano)),
					},
					map[string]any{
						"duration": float64(1),
						"start":    time.Date(2008, 11, 7, 11, 23, 2, 500000000, time.Local).Format(time.RFC3339Nano),
						"url": "http://localhost:9996/get?duration=1&path=mypath&start=" +
							url.QueryEscape(time.Date(2008, 11, 7, 11, 23, 2, 500000000, time.Local).Format(time.RFC3339Nano)),
					},
				}, out)
			}

			require.True(t, checked)
		})
	}
}

func writeDuration(f io.ReadWriteSeeker, d time.Duration) error {
	_, err := f.Seek(0, io.SeekStart)
	if err != nil {
		return err
	}

	// check and skip ftyp header and content

	buf := make([]byte, 8)
	_, err = io.ReadFull(f, buf)
	if err != nil {
		return err
	}

	if !bytes.Equal(buf[4:], []byte{'f', 't', 'y', 'p'}) {
		return fmt.Errorf("ftyp box not found")
	}

	ftypSize := binary.BigEndian.Uint32(buf)

	_, err = f.Seek(int64(ftypSize), io.SeekStart)
	if err != nil {
		return err
	}

	// check and skip moov header

	_, err = io.ReadFull(f, buf)
	if err != nil {
		return err
	}

	if !bytes.Equal(buf[4:], []byte{'m', 'o', 'o', 'v'}) {
		return fmt.Errorf("moov box not found")
	}

	moovSize := binary.BigEndian.Uint32(buf)

	moovPos, err := f.Seek(8, io.SeekCurrent)
	if err != nil {
		return err
	}

	var mvhd amp4.Mvhd
	_, err = amp4.Unmarshal(f, uint64(moovSize-8), &mvhd, amp4.Context{})
	if err != nil {
		return err
	}

	mvhd.DurationV0 = uint32(d / time.Millisecond)

	_, err = f.Seek(moovPos, io.SeekStart)
	if err != nil {
		return err
	}

	_, err = amp4.Marshal(f, &mvhd, amp4.Context{})
	if err != nil {
		return err
	}

	return nil
}

func TestOnListInvalidPath(t *testing.T) {
	s := &playback.Server{
		Address:      "127.0.0.1:9996",
		ReadTimeout:  conf.Duration(10 * time.Second),
		WriteTimeout: conf.Duration(10 * time.Second),
		PathConfs: map[string]*conf.Path{
			"all_others": {
				Name:         "all_others",
				RecordPath:   filepath.Join(t.TempDir(), "mypath/%Y-%m-%d_%H-%M-%S-%f"),
				RecordFormat: conf.RecordFormatFMP4,
			},
		},
		AuthManager: test.NilAuthManager,
		Parent:      test.NilLogger,
	}
	err := s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	u, err := url.Parse("http://localhost:9996/list")
	require.NoError(t, err)

	for _, invalidPath := range []string{"group/../cam1", "group//cam1"} {
		v := url.Values{}
		v.Set("path", invalidPath)
		u.RawQuery = v.Encode()

		var res *http.Response
		res, err = http.Get(u.String())
		require.NoError(t, err)
		defer res.Body.Close()

		require.Equal(t, http.StatusBadRequest, res.StatusCode)
	}
}

func TestOnListCachedDuration(t *testing.T) {
	dir := t.TempDir()

	err := os.Mkdir(filepath.Join(dir, "mypath"), 0o755)
	require.NoError(t, err)

	func() {
		var f *os.File
		f, err = os.Create(filepath.Join(dir, "mypath", "2008-11-07_11-22-00-500000.mp4"))
		require.NoError(t, err)
		defer f.Close()

		init := fmp4.Init{
			Tracks: []*fmp4.InitTrack{
				{
					ID:        1,
					TimeScale: 90000,
					Codec: &mcodecs.H264{
						SPS: test.FormatH264.SPS,
						PPS: test.FormatH264.PPS,
					},
				},
			},
		}

		err = init.Marshal(f)
		require.NoError(t, err)

		err = writeDuration(f, 50*time.Second)
		require.NoError(t, err)
	}()

	s := &playback.Server{
		Address:      "127.0.0.1:9996",
		ReadTimeout:  conf.Duration(10 * time.Second),
		WriteTimeout: conf.Duration(10 * time.Second),
		PathConfs: map[string]*conf.Path{
			"mypath": {
				Name:         "mypath",
				RecordPath:   filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f"),
				RecordFormat: conf.RecordFormatFMP4,
			},
		},
		AuthManager: test.NilAuthManager,
		Parent:      test.NilLogger,
	}
	err = s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	u, err := url.Parse("http://myuser:mypass@localhost:9996/list")
	require.NoError(t, err)

	v := url.Values{}
	v.Set("path", "mypath")
	u.RawQuery = v.Encode()

	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	require.NoError(t, err)

	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()

	require.Equal(t, http.StatusOK, res.StatusCode)

	var out any
	err = json.NewDecoder(res.Body).Decode(&out)
	require.NoError(t, err)

	require.Equal(t, []any{
		map[string]any{
			"duration": float64(50),
			"start":    time.Date(2008, 11, 7, 11, 22, 0, 500000000, time.Local).Format(time.RFC3339Nano),
			"url": "http://localhost:9996/get?duration=50&path=mypath&start=" +
				url.QueryEscape(time.Date(2008, 11, 7, 11, 22, 0, 500000000, time.Local).Format(time.RFC3339Nano)),
		},
	}, out)
}

func TestOnListMounted(t *testing.T) {
	dir := t.TempDir()
	writeSegment1(t, filepath.Join(dir, "2008-11-07_11-22-00-500000.mp4"))

	s := &playback.Server{
		Address:      "127.0.0.1:0",
		ReadTimeout:  conf.Duration(10 * time.Second),
		WriteTimeout: conf.Duration(10 * time.Second),
		PathConfs: map[string]*conf.Path{
			"mypath": {
				Name:         "mypath",
				RecordPath:   filepath.Join(dir, "%Y-%m-%d_%H-%M-%S-%f"),
				RecordFormat: conf.RecordFormatFMP4,
			},
		},
		AuthManager: test.NilAuthManager,
		Parent:      test.NilLogger,
	}
	require.NoError(t, s.Initialize())
	defer s.Close()

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "https://example.com:8050/list?path=mypath", nil)
	req.Header.Set("X-Forwarded-Proto", "http")
	s.HTTPHandler().ServeHTTP(w, httpp.WithPathPrefix(req, "/playback"))
	require.Equal(t, http.StatusOK, w.Code)

	var out []struct {
		URL string `json:"url"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	require.Len(t, out, 1)
	u, err := url.Parse(out[0].URL)
	require.NoError(t, err)
	require.Equal(t, "https", u.Scheme)
	require.Equal(t, "example.com:8050", u.Host)
	require.Equal(t, "/playback/get", u.Path)
	require.Equal(t, "mypath", u.Query().Get("path"))
}

func TestOnListXForwardedProto(t *testing.T) {
	dir := t.TempDir()

	err := os.Mkdir(filepath.Join(dir, "mypath"), 0o755)
	require.NoError(t, err)

	writeSegment1(t, filepath.Join(dir, "mypath", "2008-11-07_11-22-00-500000.mp4"))

	var trustedProxies conf.IPNetworks
	err = json.Unmarshal([]byte(`["127.0.0.0/8"]`), &trustedProxies)
	require.NoError(t, err)

	s := &playback.Server{
		Address:        "127.0.0.1:9996",
		ReadTimeout:    conf.Duration(10 * time.Second),
		WriteTimeout:   conf.Duration(10 * time.Second),
		TrustedProxies: trustedProxies,
		PathConfs: map[string]*conf.Path{
			"mypath": {
				Name:         "mypath",
				RecordPath:   filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f"),
				RecordFormat: conf.RecordFormatFMP4,
			},
		},
		AuthManager: test.NilAuthManager,
		Parent:      test.NilLogger,
	}
	err = s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	u, err := url.Parse("http://localhost:9996/list")
	require.NoError(t, err)

	v := url.Values{}
	v.Set("path", "mypath")
	u.RawQuery = v.Encode()

	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	require.NoError(t, err)

	req.Header.Set("X-Forwarded-Proto", "https")

	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()

	require.Equal(t, http.StatusOK, res.StatusCode)

	var out any
	err = json.NewDecoder(res.Body).Decode(&out)
	require.NoError(t, err)

	require.Equal(t, []any{
		map[string]any{
			"duration": float64(62),
			"start":    time.Date(2008, 11, 7, 11, 22, 0, 500000000, time.Local).Format(time.RFC3339Nano),
			"url": "https://localhost:9996/get?duration=62&path=mypath&start=" +
				url.QueryEscape(time.Date(2008, 11, 7, 11, 22, 0, 500000000, time.Local).Format(time.RFC3339Nano)),
		},
	}, out)
}

func TestOnListIncompleteSegment(t *testing.T) {
	dir := t.TempDir()
	pathDir := filepath.Join(dir, "mypath")
	require.NoError(t, os.Mkdir(pathDir, 0o755))

	completePath := filepath.Join(pathDir, "2008-11-07_11-22-00-000000.mp4")
	test.WriteRecordingSegment(t, completePath, 2*time.Second, false)
	complete, err := os.ReadFile(completePath)
	require.NoError(t, err)
	boxes, err := amp4.ExtractBoxes(bytes.NewReader(complete), nil, []amp4.BoxPath{
		{amp4.BoxTypeFtyp()},
		{amp4.BoxTypeMoov()},
		{amp4.BoxTypeMoov(), amp4.BoxTypeMvhd()},
		{amp4.BoxTypeMdat()},
	})
	require.NoError(t, err)
	require.Len(t, boxes, 5)
	ftyp, moov, mvhd, firstMdat := boxes[0], boxes[1], boxes[2], boxes[3]

	s := &playback.Server{
		Address:      "127.0.0.1:9996",
		ReadTimeout:  conf.Duration(10 * time.Second),
		WriteTimeout: conf.Duration(10 * time.Second),
		PathConfs: map[string]*conf.Path{
			"mypath": {
				Name:         "mypath",
				RecordPath:   filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f"),
				RecordFormat: conf.RecordFormatFMP4,
			},
		},
		AuthManager: test.NilAuthManager,
		Parent:      test.NilLogger,
	}
	require.NoError(t, s.Initialize())
	defer s.Close()

	incompletePath := filepath.Join(pathDir, "2008-11-07_11-23-00-000000.mp4")
	client := &http.Client{Timeout: 5 * time.Second}
	for _, ca := range []struct {
		name string
		size uint64
	}{
		{"empty segment", 0},
		{"partial ftyp header", ftyp.Offset + ftyp.HeaderSize - 1},
		{"partial moov header", moov.Offset + moov.HeaderSize - 1},
		{"partial mvhd payload", mvhd.Offset + mvhd.Size - 1},
		{"partial moov payload after mvhd", moov.Offset + moov.Size - 1},
		{"partial first fragment", firstMdat.Offset + firstMdat.Size - 1},
	} {
		t.Run(ca.name, func(t *testing.T) {
			require.NoError(t, os.WriteFile(incompletePath, complete[:ca.size], 0o644))

			t.Run("with complete segment", func(t *testing.T) {
				res, requestErr := client.Get("http://127.0.0.1:9996/list?path=mypath")
				require.NoError(t, requestErr)
				defer res.Body.Close()
				require.Equal(t, http.StatusOK, res.StatusCode)

				var entries []struct {
					Start    time.Time `json:"start"`
					Duration float64   `json:"duration"`
				}
				require.NoError(t, json.NewDecoder(res.Body).Decode(&entries))
				require.Len(t, entries, 1)
				require.True(t, entries[0].Start.Equal(time.Date(2008, 11, 7, 11, 22, 0, 0, time.Local)))
				require.Equal(t, float64(2), entries[0].Duration)
			})

			t.Run("only incomplete segment", func(t *testing.T) {
				start := time.Date(2008, 11, 7, 11, 23, 0, 0, time.Local)
				res, requestErr := client.Get("http://127.0.0.1:9996/list?path=mypath&start=" +
					url.QueryEscape(start.Format(time.RFC3339)))
				require.NoError(t, requestErr)
				defer res.Body.Close()
				require.Equal(t, http.StatusNotFound, res.StatusCode)
			})
		})
	}
}

func TestOnListSegmentLookupStatus(t *testing.T) {
	dir := t.TempDir()
	blocked := filepath.Join(dir, "file")
	require.NoError(t, os.WriteFile(blocked, nil, 0o644))

	s := &playback.Server{
		Address:      "127.0.0.1:9996",
		ReadTimeout:  conf.Duration(10 * time.Second),
		WriteTimeout: conf.Duration(10 * time.Second),
		PathConfs: map[string]*conf.Path{
			"missing": {
				Name:         "missing",
				RecordPath:   filepath.Join(dir, "%path", "%Y-%m-%d_%H-%M-%S-%f"),
				RecordFormat: conf.RecordFormatFMP4,
			},
			"blocked": {
				Name:         "blocked",
				RecordPath:   filepath.Join(blocked, "%path", "%Y-%m-%d_%H-%M-%S-%f"),
				RecordFormat: conf.RecordFormatFMP4,
			},
		},
		AuthManager: test.NilAuthManager,
		Parent:      test.NilLogger,
	}
	require.NoError(t, s.Initialize())
	defer s.Close()

	client := &http.Client{Timeout: 5 * time.Second}
	for _, ca := range []struct {
		path   string
		status int
	}{
		{"missing", http.StatusNotFound},
		{"blocked", http.StatusInternalServerError},
	} {
		t.Run(ca.path, func(t *testing.T) {
			query := url.Values{"path": {ca.path}}
			res, err := client.Get("http://127.0.0.1:9996/list?" + query.Encode())
			require.NoError(t, err)
			defer res.Body.Close()
			require.Equal(t, ca.status, res.StatusCode)
		})
	}
}

func TestOnListParallelSegmentReads(t *testing.T) {
	const maxReaders = 16
	const wait = 3 * time.Second

	for _, ca := range []string{"bounded", "canceled"} {
		t.Run(ca, func(t *testing.T) {
			dir := t.TempDir()
			paths := make([]string, 2*maxReaders)
			for i := range paths {
				start := time.Date(2008, 11, 7, 11, 22, i, 0, time.UTC)
				paths[i] = filepath.Join(dir, start.Format("2006-01-02_15-04-05")+".mp4")
				require.NoError(t, unix.Mkfifo(paths[i], 0o600))
			}

			s := &playback.Server{
				Address:      "127.0.0.1:0",
				ReadTimeout:  conf.Duration(10 * time.Second),
				WriteTimeout: conf.Duration(10 * time.Second),
				PathConfs: map[string]*conf.Path{
					"mypath": {
						Name:         "mypath",
						RecordPath:   filepath.Join(dir, "%Y-%m-%d_%H-%M-%S"),
						RecordFormat: conf.RecordFormatFMP4,
					},
				},
				AuthManager: test.NilAuthManager,
				Parent:      test.NilLogger,
			}
			require.NoError(t, s.Initialize())
			t.Cleanup(s.Close)

			ctx, cancel := context.WithCancel(t.Context())
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/list?path=mypath", nil)
			res := httptest.NewRecorder()
			done := make(chan struct{})
			go func() {
				defer close(done)
				s.HTTPHandler().ServeHTTP(res, req)
			}()

			writers := make([]*os.File, len(paths))
			requestDone := func() bool {
				select {
				case <-done:
					return true
				default:
					return false
				}
			}
			drain := func() bool {
				if requestDone() {
					return true
				}
				openListSegmentWriters(paths, writers)
				closeListSegmentWriters(writers)
				return false
			}
			t.Cleanup(func() {
				cancel()
				closeListSegmentWriters(writers)
				require.True(t, pollListSegmentReads(wait, drain), "failed to drain the list request")
			})

			readyReaders := 2
			if ca == "canceled" {
				readyReaders = maxReaders
			}
			require.True(t, pollListSegmentReads(wait, func() bool {
				return openListSegmentWriters(paths, writers) >= readyReaders
			}), "expected at least %d concurrent segment reads", readyReaders)

			if ca == "canceled" {
				cancel()
				closeListSegmentWriters(writers)
				require.True(t, pollListSegmentReads(wait, requestDone), "reads continued after cancellation")
				require.Empty(t, res.Body.String())
				return
			}

			// Keep writers open while counting so readers cannot advance to another segment.
			require.False(t, pollListSegmentReads(100*time.Millisecond, func() bool {
				return openListSegmentWriters(paths, writers) > maxReaders
			}), "expected at most %d concurrent segment reads", maxReaders)
			closeListSegmentWriters(writers)
			require.True(t, pollListSegmentReads(wait, drain), "list request did not finish")
			require.Equal(t, http.StatusNotFound, res.Code)
		})
	}
}
