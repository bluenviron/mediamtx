// Package httplive serves continuous live media over HTTP.
package httplive

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/externalcmd"
	"github.com/bluenviron/mediamtx/internal/formatlabel"
	"github.com/bluenviron/mediamtx/internal/hooks"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp"
	"github.com/bluenviron/mediamtx/internal/protocolstats"
	"github.com/bluenviron/mediamtx/internal/stream"
)

type serverPathManager interface {
	AddReader(defs.PathAddReaderReq) (*defs.PathAddReaderRes, error)
}

type serverParent interface {
	logger.Writer
	OnFatalError(context.Context, error)
}

// Muxer registers per-connection media callbacks and starts the response.
type Muxer interface {
	Initialize(*description.Session, *stream.Reader) error
	WriteHeader() error
}

// Format describes the media format and its reader identity.
type Format struct {
	Name       string
	Extension  string
	Protocol   auth.Protocol
	ReaderType defs.APIPathReaderType
	NewMuxer   func(http.ResponseWriter) Muxer
}

// Config holds the protocol-specific settings of one listener.
type Config struct {
	Enabled        bool
	Address        string
	Encryption     bool
	ServerKey      string
	ServerCert     string
	AllowOrigins   []string
	TrustedProxies conf.IPNetworks
}

// Server handles authentication, hooks and reader lifetimes for one format.
type Server struct {
	Stats  *protocolstats.Registry
	Format Format
	Config
	ReadTimeout     conf.Duration
	WriteTimeout    conf.Duration
	DumpPackets     bool
	ExternalCmdPool *externalcmd.Pool
	PathManager     serverPathManager
	Parent          serverParent

	inner *httpp.Server
}

// Initialize initializes the server.
func (s *Server) Initialize() error {
	router := gin.New()
	if err := router.SetTrustedProxies(s.TrustedProxies.ToTrustedProxies()); err != nil {
		return err
	}
	router.Any("/*path", s.onRequest)

	s.inner = &httpp.Server{
		Address:           s.Address,
		Encryption:        s.Encryption,
		ServerKey:         s.ServerKey,
		ServerCert:        s.ServerCert,
		AllowOrigins:      s.AllowOrigins,
		ReadTimeout:       time.Duration(s.ReadTimeout),
		WriteTimeout:      time.Duration(s.WriteTimeout),
		DumpPackets:       s.DumpPackets,
		DumpPacketsPrefix: string(s.Format.Protocol) + "_server_conn",
		Handler:           router,
		Parent:            s,
		OnListenError: func(ctx context.Context, err error) {
			s.Log(logger.Error, "%s", err)
			s.Parent.OnFatalError(ctx, err)
		},
	}
	if err := s.inner.Initialize(); err != nil {
		return err
	}
	s.Log(logger.Info, "started with listener on %s", s.Address)
	return nil
}

// HTTPHandler returns the HTTP handler for a mounted listener.
func (s *Server) HTTPHandler() http.Handler {
	return s.inner.HTTPHandler()
}

// Close closes the server and its active readers.
func (s *Server) Close() {
	s.Log(logger.Info, "closing")
	s.inner.Close()
}

// Log implements logger.Writer.
func (s *Server) Log(level logger.Level, format string, args ...any) {
	s.Parent.Log(level, "["+s.Format.Name+"] "+format, args...)
}

type conn struct {
	*logger.InlineWriter
	readerType defs.APIPathReaderType
	id         uuid.UUID
	cancel     context.CancelFunc
}

func (c *conn) Close() {
	c.cancel()
}

func (c *conn) APIReaderDescribe() *defs.APIPathReader {
	return &defs.APIPathReader{Type: c.readerType, ID: c.id.String()}
}

func (s *Server) onRequest(ctx *gin.Context) {
	req := ctx.Request
	name, ok := strings.CutSuffix(strings.TrimPrefix(req.URL.Path, "/"), s.Format.Extension)
	if !ok || conf.IsValidPathName(name) != nil {
		ctx.Status(http.StatusNotFound)
		return
	}

	switch req.Method {
	case http.MethodOptions:
		ctx.Header("Access-Control-Allow-Methods", "OPTIONS, GET")
		ctx.Header("Access-Control-Allow-Headers", "Authorization, Range")
		ctx.Status(http.StatusNoContent)
		return
	case http.MethodGet:
	default:
		ctx.Header("Allow", "OPTIONS, GET")
		ctx.Status(http.StatusMethodNotAllowed)
		return
	}

	readerCtx, cancel := context.WithCancel(req.Context())
	defer cancel()
	c := &conn{
		InlineWriter: &logger.InlineWriter{Parent: s, Prefix: fmt.Sprintf("[conn %s]", httpp.RemoteAddr(ctx))},
		readerType:   s.Format.ReaderType,
		id:           uuid.New(),
		cancel:       cancel,
	}
	creds := &auth.Credentials{}
	creds.FromHTTP(req)
	res, err := s.PathManager.AddReader(defs.PathAddReaderReq{
		Author: c,
		AccessRequest: defs.PathAccessRequest{
			Name:                 name,
			Query:                req.URL.RawQuery,
			UserAgent:            req.UserAgent(),
			Proto:                s.Format.Protocol,
			ID:                   &c.id,
			Credentials:          creds,
			IP:                   net.ParseIP(ctx.ClientIP()),
			EnableAskCredentials: true,
		},
	})
	if err != nil {
		if ae, isAuth := errors.AsType[*auth.Error](err); isAuth {
			if ae.AskCredentials {
				ctx.Header("WWW-Authenticate", `Basic realm="mediamtx"`)
			}
			ctx.Status(http.StatusUnauthorized)
		} else if _, noStream := errors.AsType[*defs.PathNoStreamAvailableError](err); noStream {
			ctx.Status(http.StatusNotFound)
		} else {
			c.Log(logger.Warn, "%v", err)
			ctx.Status(http.StatusServiceUnavailable)
		}
		return
	}
	defer res.Path.RemoveReader(defs.PathRemoveReaderReq{Author: c})

	if res.AuthRes.ExpiresAt != nil {
		var cancelExpiry context.CancelFunc
		readerCtx, cancelExpiry = context.WithDeadline(readerCtx, *res.AuthRes.ExpiresAt)
		defer cancelExpiry()
	}
	if readerCtx.Err() != nil {
		ctx.Status(http.StatusUnauthorized)
		return
	}

	r := &stream.Reader{Parent: c}
	writer := &protocolstats.Response{ResponseWriter: ctx.Writer}
	m := s.Format.NewMuxer(writer)
	if err = m.Initialize(res.Stream.OrigDesc, r); err != nil {
		c.Log(logger.Warn, "%v", err)
		ctx.Status(http.StatusUnsupportedMediaType)
		return
	}

	ctx.Header("Cache-Control", "no-store")
	ctx.Header("X-Accel-Buffering", "no")
	if err = m.WriteHeader(); err != nil {
		return
	}

	c.Log(logger.Info, "is reading from path '%s', %s", name, defs.FormatsInfo(r.Formats()))
	onUnread := hooks.OnRead(hooks.OnReadParams{
		Logger:          c,
		ExternalCmdPool: s.ExternalCmdPool,
		Conf:            res.Path.SafeConf(),
		ExternalCmdEnv:  res.Path.ExternalCmdEnv(),
		Reader:          *c.APIReaderDescribe(),
		Query:           req.URL.RawQuery,
	})
	defer onUnread()

	info := protocolstats.Connection{
		ID: c.id.String(), Type: string(c.readerType), Path: name, State: "read",
		Created: time.Now(), RemoteAddr: httpp.RemoteAddr(ctx), Kickable: true,
	}
	for _, codec := range formatlabel.FormatsToLabels(r.Formats()) {
		info.Codecs = append(info.Codecs, string(codec))
		if codec == formatlabel.H265 {
			if h, supportsMode := m.(interface{ HEVCMode() string }); supportsMode {
				info.HEVCMode = h.HEVCMode()
			}
		}
	}
	res.Stream.AddReader(r)
	defer s.Stats.Track(req, writer, info, r.OutboundFramesDiscarded, cancel)()
	defer res.Stream.RemoveReader(r)

	select {
	case <-readerCtx.Done():
	case err = <-r.Error():
		c.Log(logger.Warn, "stream ended: %v", err)
	}
}
