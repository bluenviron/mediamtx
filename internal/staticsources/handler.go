// Package staticsources contains static source implementations.
package staticsources

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/logger"
	ssgb28181 "github.com/bluenviron/mediamtx/internal/staticsources/gb28181"
	sshls "github.com/bluenviron/mediamtx/internal/staticsources/hls"
	ssmoq "github.com/bluenviron/mediamtx/internal/staticsources/moq"
	ssmpegts "github.com/bluenviron/mediamtx/internal/staticsources/mpegts"
	ssrpicamera "github.com/bluenviron/mediamtx/internal/staticsources/rpicamera"
	ssrtmp "github.com/bluenviron/mediamtx/internal/staticsources/rtmp"
	ssrtp "github.com/bluenviron/mediamtx/internal/staticsources/rtp"
	ssrtsp "github.com/bluenviron/mediamtx/internal/staticsources/rtsp"
	sssrt "github.com/bluenviron/mediamtx/internal/staticsources/srt"
	sswebrtc "github.com/bluenviron/mediamtx/internal/staticsources/webrtc"
)

const (
	retryPause = 5 * time.Second
)

// ErrNoStaticSource is returned when a path has no static source.
var ErrNoStaticSource = errors.New("path has no static source")

func emptyTimer() *time.Timer {
	t := time.NewTimer(0)
	<-t.C
	return t
}

func resolveSource(s string, matches []string, query string) string {
	for i := len(matches) - 1; i >= 1; i-- {
		s = strings.ReplaceAll(s, "$G"+strconv.FormatInt(int64(i), 10), matches[i])
	}

	s = strings.ReplaceAll(s, "$MTX_QUERY", query)

	return s
}

type staticSource interface {
	logger.Writer
	Run(defs.StaticSourceRunParams) error
	APISourceDescribe() *defs.APIPathSource
	Info() defs.StaticSourceInfo
}

type handlerPathManager interface {
	AddReader(req defs.PathAddReaderReq) (*defs.PathAddReaderRes, error)
}

type handlerParent interface {
	logger.Writer
	StaticSourceHandlerSetReady(context.Context, defs.PathSourceStaticSetReadyReq) defs.PathSourceStaticSetReadyRes
	StaticSourceHandlerSetNotReady(context.Context)
}

// Handler is a static source handler.
type Handler struct {
	Conf               *conf.Path
	LogLevel           conf.LogLevel
	DumpPackets        bool
	ReadTimeout        conf.Duration
	WriteTimeout       conf.Duration
	WriteQueueSize     int
	UDPReadBufferSize  uint
	UDPWriteBufferSize uint
	UDPMaxPayloadSize  int
	RTSPEncryption     conf.Encryption
	SupportsIPv6       bool
	Matches            []string
	PathManager        handlerPathManager
	GB28181Pool        *ssgb28181.Pool
	GB28181Receiver    *ssgb28181.Receiver
	Parent             handlerParent

	ctx       context.Context
	ctxCancel func()
	instance  staticSource
	running   bool
	query     string
	created   time.Time
	mutex     sync.RWMutex
	state     defs.APIStaticSourceState
	lastError string

	// in
	chReloadConf          chan *conf.Path
	chInstanceSetReady    chan defs.PathSourceStaticSetReadyReq
	chInstanceSetNotReady chan struct{}

	// out
	done chan struct{}
}

// Initialize initializes Handler.
func (s *Handler) Initialize() {
	s.chReloadConf = make(chan *conf.Path)
	s.chInstanceSetReady = make(chan defs.PathSourceStaticSetReadyReq)
	s.chInstanceSetNotReady = make(chan struct{})
	s.created = time.Now()
	s.state = defs.APIStaticSourceStateIdle

	switch {
	case strings.HasPrefix(s.Conf.Source, "rtsp://") ||
		strings.HasPrefix(s.Conf.Source, "rtsps://") ||
		strings.HasPrefix(s.Conf.Source, "rtsp+http://") ||
		strings.HasPrefix(s.Conf.Source, "rtsps+http://") ||
		strings.HasPrefix(s.Conf.Source, "rtsp+ws://") ||
		strings.HasPrefix(s.Conf.Source, "rtsps+ws://"):
		s.instance = &ssrtsp.Source{
			DumpPackets:        s.DumpPackets,
			ReadTimeout:        s.ReadTimeout,
			WriteTimeout:       s.WriteTimeout,
			WriteQueueSize:     s.WriteQueueSize,
			UDPReadBufferSize:  s.UDPReadBufferSize,
			UDPWriteBufferSize: s.UDPWriteBufferSize,
			UDPMaxPayloadSize:  s.UDPMaxPayloadSize,
			Parent:             s,
		}

	case strings.HasPrefix(s.Conf.Source, "rtmp://") ||
		strings.HasPrefix(s.Conf.Source, "rtmps://"):
		s.instance = &ssrtmp.Source{
			DumpPackets:  s.DumpPackets,
			ReadTimeout:  s.ReadTimeout,
			WriteTimeout: s.WriteTimeout,
			Parent:       s,
		}

	case strings.HasPrefix(s.Conf.Source, "hls://") ||
		strings.HasPrefix(s.Conf.Source, "hlss://") ||
		strings.HasPrefix(s.Conf.Source, "http://") ||
		strings.HasPrefix(s.Conf.Source, "https://"):
		s.instance = &sshls.Source{
			DumpPackets: s.DumpPackets,
			ReadTimeout: s.ReadTimeout,
			Parent:      s,
		}

	case strings.HasPrefix(s.Conf.Source, "udp://") ||
		strings.HasPrefix(s.Conf.Source, "udp+mpegts://") ||
		strings.HasPrefix(s.Conf.Source, "unix+mpegts://"):
		s.instance = &ssmpegts.Source{
			DumpPackets:       s.DumpPackets,
			ReadTimeout:       s.ReadTimeout,
			UDPReadBufferSize: s.UDPReadBufferSize,
			Parent:            s,
		}

	case strings.HasPrefix(s.Conf.Source, "srt://"):
		s.instance = &sssrt.Source{
			ReadTimeout: s.ReadTimeout,
			Parent:      s,
		}

	case strings.HasPrefix(s.Conf.Source, "moqt://"):
		s.instance = &ssmoq.Source{
			ReadTimeout:       s.ReadTimeout,
			WriteTimeout:      s.WriteTimeout,
			UDPMaxPayloadSize: s.UDPMaxPayloadSize,
			Parent:            s,
		}

	case strings.HasPrefix(s.Conf.Source, "whep://") ||
		strings.HasPrefix(s.Conf.Source, "wheps://"):
		s.instance = &sswebrtc.Source{
			DumpPackets:        s.DumpPackets,
			ReadTimeout:        s.ReadTimeout,
			UDPReadBufferSize:  s.UDPReadBufferSize,
			UDPWriteBufferSize: s.UDPWriteBufferSize,
			SupportsIPv6:       s.SupportsIPv6,
			Parent:             s,
		}

	case strings.HasPrefix(s.Conf.Source, "udp+gb28181://") ||
		strings.HasPrefix(s.Conf.Source, "tcp+gb28181://"):
		s.instance = &ssgb28181.Source{
			Pool:              s.GB28181Pool,
			Receiver:          s.GB28181Receiver,
			DumpPackets:       s.DumpPackets,
			ReadTimeout:       s.ReadTimeout,
			UDPReadBufferSize: s.UDPReadBufferSize,
			Parent:            s,
		}

	case strings.HasPrefix(s.Conf.Source, "udp+rtp://") ||
		strings.HasPrefix(s.Conf.Source, "unix+rtp://"):
		s.instance = &ssrtp.Source{
			DumpPackets:       s.DumpPackets,
			ReadTimeout:       s.ReadTimeout,
			UDPReadBufferSize: s.UDPReadBufferSize,
			Parent:            s,
		}

	case s.Conf.Source == "rpiCamera":
		s.instance = &ssrpicamera.Source{
			UDPMaxPayloadSize: s.UDPMaxPayloadSize,
			RTSPEncryption:    s.RTSPEncryption,
			LogLevel:          s.LogLevel,
			Parent:            s,
		}

	default:
		panic("should not happen")
	}
}

// Close closes Handler.
func (s *Handler) Close(reason string) {
	s.Stop(reason)
}

// Start starts Handler.
func (s *Handler) Start(onDemand bool, query string) {
	if s.running {
		panic("should not happen")
	}

	s.running = true
	s.query = query
	s.ctx, s.ctxCancel = context.WithCancel(context.Background())
	s.done = make(chan struct{})

	s.instance.Log(logger.Info, "started%s",
		func() string {
			if onDemand {
				return " on demand"
			}
			return ""
		}())

	go s.run()
}

// Stop stops Handler.
func (s *Handler) Stop(reason string) {
	if !s.running {
		panic("should not happen")
	}

	s.running = false

	s.instance.Log(logger.Info, "stopped: %s", reason)

	s.ctxCancel()

	// we must wait since s.ctx is not thread safe
	<-s.done

	s.mutex.Lock()
	s.state = defs.APIStaticSourceStateIdle
	s.lastError = ""
	s.mutex.Unlock()
}

// Log implements logger.Writer.
func (s *Handler) Log(level logger.Level, format string, args ...any) {
	s.Parent.Log(level, format, args...)
}

func (s *Handler) run() {
	defer close(s.done)

	var runCtx context.Context
	var runCtxCancel func()
	runErr := make(chan error)
	runReloadConf := make(chan *conf.Path)

	recreate := func() {
		resolvedSource := resolveSource(s.Conf.Source, s.Matches, s.query)

		s.mutex.Lock()
		s.state = defs.APIStaticSourceStateRunning
		s.lastError = ""
		s.mutex.Unlock()

		runCtx, runCtxCancel = context.WithCancel(context.Background())
		go func() {
			runErr <- s.instance.Run(defs.StaticSourceRunParams{
				Context:        runCtx,
				ResolvedSource: resolvedSource,
				Conf:           s.Conf,
				ReloadConf:     runReloadConf,
			})
		}()
	}

	recreate()

	type runState int

	const (
		runStateStarting runState = iota
		runStateReady
		runStateRecreating
	)

	state := runStateStarting
	recreateTimer := emptyTimer()

	for {
		select {
		case err := <-runErr:
			runCtxCancel()
			s.instance.Log(logger.Error, err.Error())

			s.mutex.Lock()
			s.state = defs.APIStaticSourceStateError
			s.lastError = err.Error()
			s.mutex.Unlock()

			if state == runStateReady {
				s.Parent.StaticSourceHandlerSetNotReady(s.ctx)
			}

			state = runStateRecreating
			// Only configured sources retry. API receivers must keep the advertised port.
			if s.GB28181Receiver == nil {
				recreateTimer = time.NewTimer(retryPause)
			}

		case req := <-s.chInstanceSetReady:
			res := s.Parent.StaticSourceHandlerSetReady(s.ctx, req)
			if res.Err == nil {
				state = runStateReady
			}
			req.Res <- res

		case <-s.chInstanceSetNotReady:
			if state == runStateReady {
				s.Parent.StaticSourceHandlerSetNotReady(s.ctx)
				state = runStateStarting
			}

		case newConf := <-s.chReloadConf:
			s.Conf = newConf
			if state != runStateRecreating {
				cReloadConf := runReloadConf
				cInnerCtx := runCtx
				go func() {
					select {
					case cReloadConf <- newConf:
					case <-cInnerCtx.Done():
					}
				}()
			}

		case <-recreateTimer.C:
			recreate()
			state = runStateStarting

		case <-s.ctx.Done():
			if state != runStateRecreating {
				runCtxCancel()
				<-runErr //nolint:errcheck
			}
			return
		}
	}
}

// ReloadConf is called by path.
func (s *Handler) ReloadConf(newConf *conf.Path) {
	ctx := s.ctx

	if !s.running {
		return
	}

	go func() {
		select {
		case s.chReloadConf <- newConf:
		case <-ctx.Done():
		}
	}()
}

// APISourceDescribe instanceements source.
func (s *Handler) APISourceDescribe() *defs.APIPathSource {
	return s.instance.APISourceDescribe()
}

// APIItem returns an API item.
func (s *Handler) APIItem() *defs.APIStaticSource {
	s.mutex.RLock()
	defer s.mutex.RUnlock()

	info := s.instance.Info()

	return &defs.APIStaticSource{
		Type:         s.instance.APISourceDescribe().Type,
		State:        s.state,
		LastError:    s.lastError,
		Created:      s.created,
		TypeSpecific: info.TypeSpecific,
	}
}

// SetReady is called by a staticSource.
func (s *Handler) SetReady(req defs.PathSourceStaticSetReadyReq) defs.PathSourceStaticSetReadyRes {
	req.Res = make(chan defs.PathSourceStaticSetReadyRes)
	select {
	case s.chInstanceSetReady <- req:
		return <-req.Res

	case <-s.ctx.Done():
		return defs.PathSourceStaticSetReadyRes{Err: fmt.Errorf("terminated")}
	}
}

// SetNotReady ends a session while keeping the source listener open.
func (s *Handler) SetNotReady() {
	select {
	case s.chInstanceSetNotReady <- struct{}{}:
	case <-s.ctx.Done():
	}
}

// AddReader is called by a staticSource.
func (s *Handler) AddReader(req defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
	return s.PathManager.AddReader(req)
}
