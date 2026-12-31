package recordstore_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/recordstore"
)

type cancelAfterChecksContext struct {
	context.Context
	cancel          context.CancelFunc
	checksRemaining atomic.Int32
}

func (ctx *cancelAfterChecksContext) Err() error {
	if ctx.checksRemaining.Add(-1) == 0 {
		ctx.cancel()
	}
	return ctx.Context.Err()
}

func TestFindAllPathsWithSegments(t *testing.T) {
	dir := t.TempDir()

	err := os.Mkdir(filepath.Join(dir, "path1"), 0o755)
	require.NoError(t, err)

	err = os.Mkdir(filepath.Join(dir, "path2"), 0o755)
	require.NoError(t, err)

	err = os.WriteFile(filepath.Join(dir, "path1", "2015-05-19_22-15-25-000427.mp4"), []byte{1}, 0o644)
	require.NoError(t, err)

	err = os.WriteFile(filepath.Join(dir, "path2", "2015-07-19_22-15-25-000427.mp4"), []byte{1}, 0o644)
	require.NoError(t, err)

	paths, err := recordstore.FindAllPathsWithSegments(t.Context(), map[string]*conf.Path{
		"~^.*$": {
			Name:         "~^.*$",
			Regexp:       regexp.MustCompile("^.*$"),
			RecordPath:   filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f"),
			RecordFormat: conf.RecordFormatFMP4,
		},
		"path2": {
			Name:         "path2",
			RecordPath:   filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f"),
			RecordFormat: conf.RecordFormatFMP4,
		},
	})
	require.NoError(t, err)
	require.Equal(t, []string{"path1", "path2"}, paths)
}

func TestFindAllPathsWithSegmentsInvalidPath(t *testing.T) {
	dir := t.TempDir()

	err := os.WriteFile(filepath.Join(dir, "_2015-05-19_22-15-25-000427.mp4"), []byte{1}, 0o644)
	require.NoError(t, err)

	paths, err := recordstore.FindAllPathsWithSegments(t.Context(), map[string]*conf.Path{
		"~^.*$": {
			Name:         "~^.*$",
			Regexp:       regexp.MustCompile("^.*$"),
			RecordPath:   filepath.Join(dir, "%path_%Y-%m-%d_%H-%M-%S-%f"),
			RecordFormat: conf.RecordFormatFMP4,
		},
	})
	require.NoError(t, err)
	require.Equal(t, []string{}, paths)
}

func TestFindAllPathsWithSegmentsCanceledDuringWalk(t *testing.T) {
	for _, ca := range []string{"fixed", "regexp"} {
		t.Run(ca, func(t *testing.T) {
			dir := t.TempDir()
			err := os.MkdirAll(filepath.Join(dir, "path1", "subdir"), 0o755)
			require.NoError(t, err)

			pathConf := &conf.Path{
				Name:         "path1",
				RecordPath:   filepath.Join(dir, "%path/%s"),
				RecordFormat: conf.RecordFormatFMP4,
			}
			if ca == "regexp" {
				pathConf.Name = "~^.*$"
				pathConf.Regexp = regexp.MustCompile("^.*$")
			}

			baseCtx, cancel := context.WithCancel(t.Context())
			defer cancel()
			ctx := &cancelAfterChecksContext{Context: baseCtx, cancel: cancel}
			ctx.checksRemaining.Store(3)

			paths, err := recordstore.FindAllPathsWithSegments(ctx, map[string]*conf.Path{pathConf.Name: pathConf})
			require.ErrorIs(t, err, context.Canceled)
			require.Nil(t, paths)
		})
	}
}

func TestFindAllPathsWithSegmentsUnreadableSubdir(t *testing.T) {
	for _, ca := range []string{"fixed", "regexp"} {
		t.Run(ca, func(t *testing.T) {
			dir := t.TempDir()

			err := os.Mkdir(filepath.Join(dir, "lost+found"), 0o000)
			require.NoError(t, err)

			err = os.WriteFile(filepath.Join(dir, "path1_2015-05-19_22-15-25-000427.mp4"), []byte{1}, 0o644)
			require.NoError(t, err)

			pathConf := &conf.Path{
				Name:         "path1",
				RecordPath:   filepath.Join(dir, "%path_%Y-%m-%d_%H-%M-%S-%f"),
				RecordFormat: conf.RecordFormatFMP4,
			}
			if ca == "regexp" {
				pathConf.Name = "~^.*$"
				pathConf.Regexp = regexp.MustCompile("^.*$")
			}

			paths, err := recordstore.FindAllPathsWithSegments(t.Context(), map[string]*conf.Path{pathConf.Name: pathConf})
			require.NoError(t, err)
			require.Equal(t, []string{"path1"}, paths)
		})
	}
}

func TestFindSegments(t *testing.T) {
	for _, ca := range []string{
		"no filtering",
		"filtering",
		"start before first",
	} {
		t.Run(ca, func(t *testing.T) {
			dir := t.TempDir()

			err := os.Mkdir(filepath.Join(dir, "path1"), 0o755)
			require.NoError(t, err)

			err = os.Mkdir(filepath.Join(dir, "path2"), 0o755)
			require.NoError(t, err)

			err = os.WriteFile(filepath.Join(dir, "path1", "2015-05-19_22-15-25-000427.mp4"), []byte{1}, 0o644)
			require.NoError(t, err)

			err = os.WriteFile(filepath.Join(dir, "path1", "2016-05-19_22-15-25-000427.mp4"), []byte{1}, 0o644)
			require.NoError(t, err)

			var start *time.Time
			var end *time.Time

			switch ca {
			case "no filtering":

			case "filtering":
				start = new(time.Date(2015, 5, 19, 22, 18, 25, 427000, time.Local))
				end = new(start.Add(60 * time.Minute))

			case "start before first":
				start = new(time.Date(2014, 5, 19, 22, 18, 25, 427000, time.Local))
			}

			segments, err := recordstore.FindSegments(
				context.Background(),
				&conf.Path{
					Name:         "~^.*$",
					Regexp:       regexp.MustCompile("^.*$"),
					RecordPath:   filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f"),
					RecordFormat: conf.RecordFormatFMP4,
				},
				"path1",
				start,
				end,
			)
			require.NoError(t, err)

			switch ca {
			case "no filtering", "start before first":
				require.Equal(t, []*recordstore.Segment{
					{
						Fpath: filepath.Join(dir, "path1", "2015-05-19_22-15-25-000427.mp4"),
						Start: time.Date(2015, 5, 19, 22, 15, 25, 427000, time.Local),
					},
					{
						Fpath: filepath.Join(dir, "path1", "2016-05-19_22-15-25-000427.mp4"),
						Start: time.Date(2016, 5, 19, 22, 15, 25, 427000, time.Local),
					},
				}, segments)

			case "filtering":
				require.Equal(t, []*recordstore.Segment{
					{
						Fpath: filepath.Join(dir, "path1", "2015-05-19_22-15-25-000427.mp4"),
						Start: time.Date(2015, 5, 19, 22, 15, 25, 427000, time.Local),
					},
				}, segments)
			}
		})
	}
}

func TestFindSegmentsUnreadableSubdir(t *testing.T) {
	dir := t.TempDir()

	err := os.Mkdir(filepath.Join(dir, "lost+found"), 0o000)
	require.NoError(t, err)

	fpath := filepath.Join(dir, "path1_2015-05-19_22-15-25-000427.mp4")
	err = os.WriteFile(fpath, []byte{1}, 0o644)
	require.NoError(t, err)

	segments, err := recordstore.FindSegments(
		t.Context(),
		&conf.Path{
			Name:         "path1",
			RecordPath:   filepath.Join(dir, "%path_%Y-%m-%d_%H-%M-%S-%f"),
			RecordFormat: conf.RecordFormatFMP4,
		},
		"path1",
		nil,
		nil,
	)
	require.NoError(t, err)
	require.Equal(t, []*recordstore.Segment{{
		Fpath: fpath,
		Start: time.Date(2015, 5, 19, 22, 15, 25, 427000, time.Local),
	}}, segments)
}

func TestFindSegmentsUnreadableRootDir(t *testing.T) {
	if os.Geteuid() <= 0 {
		t.Skip("permissions are not enforced")
	}

	dir := t.TempDir()

	err := os.Mkdir(filepath.Join(dir, "path1"), 0o000)
	require.NoError(t, err)

	_, err = recordstore.FindSegments(
		t.Context(),
		&conf.Path{
			Name:         "path1",
			RecordPath:   filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f"),
			RecordFormat: conf.RecordFormatFMP4,
		},
		"path1",
		nil,
		nil,
	)
	require.ErrorIs(t, err, os.ErrPermission)
}

func TestFindSegmentsCanceledContext(t *testing.T) {
	dir := t.TempDir()

	err := os.Mkdir(filepath.Join(dir, "path1"), 0o755)
	require.NoError(t, err)

	err = os.WriteFile(filepath.Join(dir, "path1", "2015-05-19_22-15-25-000427.mp4"), []byte{1}, 0o644)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err = recordstore.FindSegments(
		ctx,
		&conf.Path{
			Name:         "~^.*$",
			Regexp:       regexp.MustCompile("^.*$"),
			RecordPath:   filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f"),
			RecordFormat: conf.RecordFormatFMP4,
		},
		"path1",
		nil,
		nil,
	)
	require.ErrorIs(t, err, context.Canceled)
}
