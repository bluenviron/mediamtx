package playback

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
	mcodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"
	"github.com/gin-gonic/gin"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp"
	"github.com/bluenviron/mediamtx/internal/recordstore"
)

func parseDuration(raw string) (time.Duration, error) {
	// seconds
	if secs, err := strconv.ParseFloat(raw, 64); err == nil {
		return time.Duration(secs * float64(time.Second)), nil
	}

	// deprecated, golang format
	return time.ParseDuration(raw)
}

func seekAndMux(
	ctx context.Context,
	recordFormat conf.RecordFormat,
	segments []*recordstore.Segment,
	start time.Time,
	duration time.Duration,
	m muxer,
) error {
	if recordFormat == conf.RecordFormatFMP4 {
		var f *os.File
		var firstInit *fmp4.Init

		for len(segments) != 0 {
			var err error
			f, err = os.Open(segments[0].Fpath)
			if err != nil {
				return err
			}

			firstInit, _, err = recordstore.SegmentFMP4ReadHeader(f)
			if err == nil {
				break
			}
			f.Close()

			if !errors.Is(err, recordstore.ErrNoCompleteFragments) {
				return err
			}

			segments = segments[1:]
		}

		if len(segments) == 0 {
			return recordstore.ErrNoSegmentsFound
		}

		defer f.Close()

		for _, track := range firstInit.Tracks {
			// The reader populates deprecated fields that would override the exact values during muxing.
			switch codec := track.Codec.(type) {
			case *mcodecs.MPEG4Audio:
				codec.Config.ChannelCount = 0 //nolint:staticcheck

			case *mcodecs.AC3:
				codec.SampleRate = 0   //nolint:staticcheck
				codec.ChannelCount = 0 //nolint:staticcheck

			case *mcodecs.EAC3:
				codec.SampleRate = 0   //nolint:staticcheck
				codec.ChannelCount = 0 //nolint:staticcheck
			}
		}

		m.writeInit(&fmp4.Init{
			Tracks: firstInit.Tracks,
		})

		firstMtxi := findMtxi(firstInit.UserData)
		startOffset := segments[0].Start.Sub(start)
		dts := startOffset
		prevInit := firstInit

		segmentDuration, err := segmentFMP4MuxParts(ctx, f, dts, duration, firstInit.Tracks, m)
		if err != nil {
			return err
		}

		segmentEnd := segments[0].Start.Add(segmentDuration)

		for _, seg := range segments[1:] {
			f, err = os.Open(seg.Fpath)
			if err != nil {
				return err
			}

			var init *fmp4.Init
			init, _, err = recordstore.SegmentFMP4ReadHeader(f)
			if err != nil {
				f.Close()
				if errors.Is(err, recordstore.ErrNoCompleteFragments) {
					break
				}
				return err
			}
			defer f.Close()

			if !segmentFMP4CanBeConcatenated(prevInit, segmentEnd, init, seg.Start) {
				break
			}

			if firstMtxi != nil {
				mtxi := findMtxi(init.UserData)
				dts = time.Duration(mtxi.DTS-firstMtxi.DTS) + startOffset
			} else { // legacy method
				dts = seg.Start.Sub(start) // this is positive
			}

			segmentDuration, err = segmentFMP4MuxParts(ctx, f, dts, duration, firstInit.Tracks, m)
			if err != nil {
				return err
			}

			segmentEnd = seg.Start.Add(segmentDuration)
			prevInit = init
		}

		err = m.flush()
		if err != nil {
			return err
		}

		return nil
	}

	return fmt.Errorf("MPEG-TS format is not supported yet")
}

type writerWrapper struct {
	ctx     *gin.Context
	written bool
}

func (w *writerWrapper) Write(p []byte) (int, error) {
	if !w.written {
		w.written = true
		w.ctx.Header("Accept-Ranges", "none")
		w.ctx.Header("Content-Type", "video/mp4")
	}
	return w.ctx.Writer.Write(p)
}

func (s *Server) onGet(ctx *gin.Context) {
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

	start, err := time.Parse(time.RFC3339, ctx.Query("start"))
	if err != nil {
		s.writeError(ctx, http.StatusBadRequest, fmt.Errorf("invalid start: %w", err))
		return
	}

	duration, err := parseDuration(ctx.Query("duration"))
	if err != nil {
		s.writeError(ctx, http.StatusBadRequest, fmt.Errorf("invalid duration: %w", err))
		return
	}

	ww := &writerWrapper{ctx: ctx}
	var m muxer

	format := ctx.Query("format")
	switch format {
	case "", "fmp4":
		m = &muxerFMP4{w: ww}

	case "mp4":
		m = &muxerMP4{w: ww}

	default:
		s.writeError(ctx, http.StatusBadRequest, fmt.Errorf("invalid format: %s", format))
		return
	}

	pathConf, err := s.safeFindPathConf(pathName)
	if err != nil {
		s.writeError(ctx, http.StatusBadRequest, err)
		return
	}

	end := start.Add(duration)
	segments, err := recordstore.FindSegments(ctx.Request.Context(), pathConf, pathName, &start, &end)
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

	// browsers stop reading when they have buffered enough data
	// and resume when they need more.
	// Write timeout needs to be disabled.
	httpp.DisableWriteTimeout(ctx.Writer)

	err = seekAndMux(ctx.Request.Context(), pathConf.RecordFormat, segments, start, duration, m)
	if err != nil {
		// user aborted the download
		if _, ok := errors.AsType[*net.OpError](err); ok {
			return
		}
		if errors.Is(err, context.Canceled) {
			return
		}

		// nothing has been written yet; send back JSON
		if !ww.written {
			if errors.Is(err, recordstore.ErrNoSegmentsFound) {
				s.writeErrorNoLog(ctx, http.StatusNotFound, err)
			} else {
				s.writeError(ctx, http.StatusInternalServerError, err)
			}
			return
		}

		// something has already been written: abort and write logs only
		s.Log(logger.Error, err.Error())
		return
	}
}
