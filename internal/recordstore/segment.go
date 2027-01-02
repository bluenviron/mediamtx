package recordstore

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/bluenviron/mediamtx/internal/conf"
)

// ErrNoSegmentsFound is returned when no recording segments have been found.
var ErrNoSegmentsFound = errors.New("no recording segments found")

var errFound = errors.New("found")

// canSkipDir checks whether a subdirectory can be skipped after an error.
// This happens when it is not accessible, like "lost+found", or has been deleted in the meanwhile.
func canSkipDir(err error) bool {
	return errors.Is(err, fs.ErrPermission) || errors.Is(err, fs.ErrNotExist)
}

// PathHasSegments checks whether a path has at least one recording segment.
func PathHasSegments(ctx context.Context, pathConf *conf.Path, pathName string) (bool, error) {
	if err := conf.IsValidPathName(pathName); err != nil {
		return false, fmt.Errorf("invalid path name: %w (%s)", err, pathName)
	}

	recordPath := PathAddExtension(
		strings.ReplaceAll(pathConf.RecordPath, "%path", pathName),
		pathConf.RecordFormat,
	)

	// we have to convert to absolute paths
	// otherwise, recordPath and fpath inside Walk() won't have common elements
	recordPath, _ = filepath.Abs(recordPath)

	commonPath := CommonPath(recordPath)

	err := filepath.WalkDir(commonPath, func(fpath string, info fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) || (fpath != commonPath && canSkipDir(err)) {
				return nil
			}
			return err
		}

		if errCtx := ctx.Err(); errCtx != nil {
			return errCtx
		}

		if !info.IsDir() {
			var pa Path
			if pa.Decode(recordPath, fpath) {
				return errFound
			}
		}

		return nil
	})
	if errors.Is(err, errFound) {
		return true, nil
	}
	return false, err
}

func regexpPathFindPathsWithSegments(ctx context.Context, pathConf *conf.Path) map[string]struct{} {
	recordPath := PathAddExtension(
		pathConf.RecordPath,
		pathConf.RecordFormat,
	)

	// we have to convert to absolute paths
	// otherwise, recordPath and fpath inside Walk() won't have common elements
	recordPath, _ = filepath.Abs(recordPath)

	commonPath := CommonPath(recordPath)

	ret := make(map[string]struct{})

	filepath.WalkDir(commonPath, func(fpath string, info fs.DirEntry, err error) error { //nolint:errcheck
		if errCtx := ctx.Err(); errCtx != nil {
			return errCtx
		}

		if err != nil {
			if fpath != commonPath && canSkipDir(err) {
				return nil
			}
			return err
		}

		if !info.IsDir() {
			var pa Path
			if ok := pa.Decode(recordPath, fpath); ok {
				if err = conf.IsValidPathName(pa.Path); err == nil {
					if pathConf.Regexp.FindStringSubmatch(pa.Path) != nil {
						ret[pa.Path] = struct{}{}
					}
				}
			}
		}

		return nil
	})

	return ret
}

// FindAllPathsWithSegments returns all paths that have at least one segment.
// It returns a context error instead of partial results if scanning is canceled.
func FindAllPathsWithSegments(ctx context.Context, pathConfs map[string]*conf.Path) ([]string, error) {
	pathNames := make(map[string]struct{})

	for _, pathConf := range pathConfs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		if pathConf.Regexp == nil {
			if found, _ := PathHasSegments(ctx, pathConf, pathConf.Name); found {
				pathNames[pathConf.Name] = struct{}{}
			}
		} else {
			for name := range regexpPathFindPathsWithSegments(ctx, pathConf) {
				if err := ctx.Err(); err != nil {
					return nil, err
				}

				effectiveConf, _, _ := conf.FindPathConf(pathConfs, name)
				if effectiveConf == pathConf {
					pathNames[name] = struct{}{}
				}
			}
		}
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	out := make([]string, len(pathNames))
	n := 0
	for k := range pathNames {
		out[n] = k
		n++
	}
	sort.Strings(out)

	return out, nil
}

// FindSegments returns all segments of a path.
// Segments can be filtered by start date and end date.
func FindSegments(
	ctx context.Context,
	pathConf *conf.Path,
	pathName string,
	start *time.Time,
	end *time.Time,
) ([]*Segment, error) {
	// double protection against directory traversal attacks
	if err := conf.IsValidPathName(pathName); err != nil {
		return nil, fmt.Errorf("invalid path name: %w (%s)", err, pathName)
	}

	recordPath := PathAddExtension(
		strings.ReplaceAll(pathConf.RecordPath, "%path", pathName),
		pathConf.RecordFormat,
	)

	// we have to convert to absolute paths
	// otherwise, recordPath and fpath inside Walk() won't have common elements
	recordPath, _ = filepath.Abs(recordPath)

	commonPath := CommonPath(recordPath)
	var segments []*Segment

	err := filepath.WalkDir(commonPath, func(fpath string, info fs.DirEntry, err error) error {
		if err != nil {
			if fpath != commonPath && canSkipDir(err) {
				return nil
			}
			if errors.Is(err, fs.ErrNotExist) {
				return ErrNoSegmentsFound
			}

			return err
		}

		if errCtx := ctx.Err(); errCtx != nil {
			return errCtx
		}

		if !info.IsDir() {
			var pa Path
			ok := pa.Decode(recordPath, fpath)

			// gather all segments that start before the end of the playback
			if ok && (end == nil || !end.Before(pa.Start)) {
				segments = append(segments, &Segment{
					Fpath: fpath,
					Start: pa.Start,
				})
			}
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	if segments == nil {
		return nil, ErrNoSegmentsFound
	}

	sort.Slice(segments, func(i, j int) bool {
		return segments[i].Start.Before(segments[j].Start)
	})

	if start != nil {
		if start.Before(segments[0].Start) {
			return segments, nil
		}

		// find the segment that may contain the start of the playback and remove all previous ones
		found := false
		for i := 0; i < len(segments)-1; i++ {
			if !start.Before(segments[i].Start) && start.Before(segments[i+1].Start) {
				segments = segments[i:]
				found = true
				break
			}
		}

		// otherwise, keep the last segment only and check if it may contain the start of the playback
		if !found {
			segments = segments[len(segments)-1:]
			if segments[len(segments)-1].Start.After(*start) {
				return nil, ErrNoSegmentsFound
			}
		}
	}

	return segments, nil
}

// Segment is a recording segment.
type Segment struct {
	Fpath string
	Start time.Time
}
