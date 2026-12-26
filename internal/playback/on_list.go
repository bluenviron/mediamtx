package playback

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
	"github.com/gin-gonic/gin"
	"golang.org/x/sync/errgroup"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp"
	"github.com/bluenviron/mediamtx/internal/recordstore"
)

// maxParallelSegmentReads is the maximum number of segments read at once.
// Each read blocks an OS thread while the file is opened, therefore an
// unbounded number of reads can exhaust OS threads when storage is slow.
const maxParallelSegmentReads = 16

func parseSegment(ctx context.Context, seg *recordstore.Segment) (*parsedSegment, error) {
	init, duration, err := recordstore.SegmentFMP4ReadHeaderAndDuration(ctx, seg.Fpath)
	if err != nil {
		return nil, err
	}

	return &parsedSegment{
		start:    seg.Start,
		init:     init,
		duration: duration,
	}, nil
}

func parseSegments(ctx context.Context, segments []*recordstore.Segment) ([]*parsedSegment, error) {
	// process segments in parallel.
	// parallel random access should improve performance in most cases.
	// ref: https://pkolaczk.github.io/disk-parallelism/

	workerCount := min(maxParallelSegmentReads, len(segments))
	parsed := make([]*parsedSegment, len(segments))
	group, workerCtx := errgroup.WithContext(ctx)

	for worker := range workerCount {
		group.Go(func() error {
			for i := worker; i < len(segments); i += workerCount {
				if err := workerCtx.Err(); err != nil {
					return err
				}

				seg, err := parseSegment(workerCtx, segments[i])
				if err != nil {
					if errors.Is(err, recordstore.ErrNoCompleteFragments) {
						continue
					}

					return err
				}
				parsed[i] = seg
			}
			return nil
		})
	}

	if err := group.Wait(); err != nil {
		return nil, err
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	return parsed, nil
}

func urlScheme(ctx *gin.Context, trustedProxies conf.IPNetworks) string {
	if trustedProxies.Contains(net.ParseIP(ctx.RemoteIP())) {
		xForwardedProto := ctx.Request.Header.Get("X-Forwarded-Proto")
		if xForwardedProto != "" {
			return xForwardedProto
		}
	}

	if ctx.Request.TLS != nil {
		return "https"
	}

	return "http"
}

func concatenateSegments(parsed []*parsedSegment) []listEntry {
	out := []listEntry{}
	var prevInit *fmp4.Init

	for _, parsed := range parsed {
		if parsed == nil {
			continue
		}

		if len(out) != 0 && segmentFMP4CanBeConcatenated(
			prevInit,
			out[len(out)-1].Start.Add(time.Duration(out[len(out)-1].Duration)),
			parsed.init,
			parsed.start) {
			prevStart := out[len(out)-1].Start
			curEnd := parsed.start.Add(parsed.duration)
			out[len(out)-1].Duration = listEntryDuration(curEnd.Sub(prevStart))
		} else {
			out = append(out, listEntry{
				Start:    parsed.start,
				Duration: listEntryDuration(parsed.duration),
			})
		}

		prevInit = parsed.init
	}

	return out
}

func parseAndConcatenate(
	ctx context.Context,
	recordFormat conf.RecordFormat,
	segments []*recordstore.Segment,
) ([]listEntry, error) {
	if recordFormat == conf.RecordFormatFMP4 {
		parsed, err := parseSegments(ctx, segments)
		if err != nil {
			return nil, err
		}

		out := concatenateSegments(parsed)
		return out, nil
	}

	return nil, fmt.Errorf("MPEG-TS format is not supported yet")
}

type listEntryDuration time.Duration

func (d listEntryDuration) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Duration(d).Seconds())
}

type parsedSegment struct {
	start    time.Time
	init     *fmp4.Init
	duration time.Duration
}

type listEntry struct {
	Start    time.Time         `json:"start"`
	Duration listEntryDuration `json:"duration"`
	URL      string            `json:"url"`
}

func (s *Server) onList(ctx *gin.Context) {
	pathName := ctx.Query("path")

	// validate path name before passing it to the authentication manager
	err := conf.IsValidPathName(pathName)
	if err != nil {
		s.writeError(ctx, http.StatusBadRequest, fmt.Errorf("invalid path name: %w (%s)", err, pathName))
		return
	}

	if !s.doAuth(ctx, pathName) {
		return
	}

	pathConf, err := s.safeFindPathConf(pathName)
	if err != nil {
		s.writeError(ctx, http.StatusBadRequest, err)
		return
	}

	var start *time.Time
	rawStart := ctx.Query("start")
	if rawStart != "" {
		var tmp time.Time
		tmp, err = time.Parse(time.RFC3339, rawStart)
		if err != nil {
			s.writeError(ctx, http.StatusBadRequest, fmt.Errorf("invalid start: %w", err))
			return
		}
		start = &tmp
	}

	var end *time.Time
	rawEnd := ctx.Query("end")
	if rawEnd != "" {
		var tmp time.Time
		tmp, err = time.Parse(time.RFC3339, rawEnd)
		if err != nil {
			s.writeError(ctx, http.StatusBadRequest, fmt.Errorf("invalid end: %w", err))
			return
		}
		end = &tmp
	}

	segments, err := recordstore.FindSegments(ctx.Request.Context(), pathConf, pathName, start, end)
	if err != nil {
		// user aborted the request
		if errors.Is(err, context.Canceled) {
			return
		}

		if errors.Is(err, recordstore.ErrNoSegmentsFound) {
			s.writeErrorNoLog(ctx, http.StatusNotFound, err)
		} else {
			s.writeError(ctx, http.StatusInternalServerError, err)
		}
		return
	}

	entries, err := parseAndConcatenate(ctx.Request.Context(), pathConf.RecordFormat, segments)
	if err != nil {
		// user aborted the request
		if errors.Is(err, context.Canceled) {
			return
		}

		s.writeError(ctx, http.StatusInternalServerError, err)
		return
	}

	if len(entries) == 0 {
		s.writeErrorNoLog(ctx, http.StatusNotFound, recordstore.ErrNoSegmentsFound)
		return
	}

	if start != nil {
		firstEntry := entries[0]

		// when start is placed in a gap between the first and second segment,
		// or when there's no second segment,
		// the first segment is erroneously included with a negative duration.
		// remove it.
		if firstEntry.Start.Add(time.Duration(firstEntry.Duration)).Before(*start) {
			entries = entries[1:]

			if len(entries) == 0 {
				s.writeErrorNoLog(ctx, http.StatusNotFound, recordstore.ErrNoSegmentsFound)
				return
			}
		} else if firstEntry.Start.Before(*start) {
			entries[0].Duration -= listEntryDuration(start.Sub(firstEntry.Start))
			entries[0].Start = *start
		}
	}

	if end != nil {
		lastEntry := entries[len(entries)-1]
		if lastEntry.Start.Add(time.Duration(lastEntry.Duration)).After(*end) {
			entries[len(entries)-1].Duration = listEntryDuration(end.Sub(lastEntry.Start))
		}
	}

	scheme := urlScheme(ctx, s.TrustedProxies)
	getPath := httpp.PathPrefix(ctx.Request) + "/get"

	_, err = httpp.ParseURL(scheme + "://" + ctx.Request.Host)
	if err != nil {
		s.writeError(ctx, http.StatusBadRequest, fmt.Errorf("invalid request URL: %w", err))
		return
	}

	for i := range entries {
		v := url.Values{}
		v.Add("path", pathName)
		v.Add("start", entries[i].Start.Format(time.RFC3339Nano))
		v.Add("duration", strconv.FormatFloat(time.Duration(entries[i].Duration).Seconds(), 'f', -1, 64))
		u := &url.URL{
			Scheme:   scheme,
			Host:     ctx.Request.Host,
			Path:     getPath,
			RawQuery: v.Encode(),
		}
		entries[i].URL = u.String()
	}

	ctx.JSON(http.StatusOK, entries)
}
