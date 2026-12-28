// Package dashboard serves the embedded, read-only MediaMTX dashboard.
package dashboard

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp"
	"github.com/bluenviron/mediamtx/internal/servers/hls"
	"github.com/bluenviron/mediamtx/internal/servers/httpflv"
	"github.com/bluenviron/mediamtx/internal/servers/webrtc"
	"github.com/bluenviron/mediamtx/internal/ui"
)

//go:generate npm --prefix ../../dashboard ci --no-audit --no-fund
//go:generate npm --prefix ../../dashboard run build

//go:embed dist
var assets embed.FS

type parent interface {
	logger.Writer
	OnFatalError(context.Context, error)
}

type pathManager interface {
	APIPathsList() (*defs.APIPathList, error)
}

// Server exposes monitoring data and the enabled playback handlers.
type Server struct {
	Conf        *conf.Conf
	Started     time.Time
	Version     string
	AuthManager *auth.Manager
	PathManager pathManager
	HTTPFLV     *httpflv.Server
	HLS         *hls.Server
	WebRTC      *webrtc.Server
	Parent      parent

	inner     *httpp.Server
	files     http.Handler
	media     map[string]http.Handler
	endpoints map[string]string
	stats     sampler
}

func (s *Server) addEndpoint(name, scheme, address string) {
	_, port, err := net.SplitHostPort(address)
	if err == nil && port != "0" {
		s.endpoints[name] = scheme + "://{host}:" + port
	}
}

func httpScheme(encrypted bool) string {
	if encrypted {
		return "https"
	}
	return "http"
}

// Initialize starts the dashboard listener.
func (s *Server) Initialize() error {
	c := s.Conf
	dist, err := fs.Sub(assets, "dist")
	if err != nil {
		return err
	}
	s.files = http.FileServerFS(dist)
	s.media = make(map[string]http.Handler)
	s.endpoints = make(map[string]string)
	if s.HTTPFLV != nil {
		s.media["flv"] = ui.Mount("/media/flv", s.HTTPFLV.HTTPHandler())
		s.addEndpoint("HTTP-FLV", httpScheme(c.HTTPFLVEncryption), c.HTTPFLVAddress)
	}
	if s.HLS != nil {
		s.media["hls"] = ui.Mount("/media/hls", s.HLS.HTTPHandler())
		s.addEndpoint("HLS", httpScheme(c.HLSEncryption), c.HLSAddress)
	}
	if s.WebRTC != nil {
		s.media["webrtc"] = ui.Mount("/media/webrtc", s.WebRTC.HTTPHandler())
		s.addEndpoint("WebRTC", httpScheme(c.WebRTCEncryption), c.WebRTCAddress)
	}
	if c.RTMP && c.RTMPEncryption != conf.EncryptionStrict {
		s.addEndpoint("RTMP", "rtmp", c.RTMPAddress)
	}
	if c.RTMP && c.RTMPEncryption != conf.EncryptionNo {
		s.addEndpoint("RTMPS", "rtmps", c.RTMPSAddress)
	}
	if c.RTSP && c.RTSPEncryption != conf.EncryptionStrict {
		s.addEndpoint("RTSP", "rtsp", c.RTSPAddress)
	}
	if c.RTSP && c.RTSPEncryption != conf.EncryptionNo {
		s.addEndpoint("RTSPS", "rtsps", c.RTSPSAddress)
	}
	if c.SRT {
		s.addEndpoint("SRT", "srt", c.SRTAddress)
	}

	s.inner = &httpp.Server{
		Address:      c.DashboardAddress,
		Encryption:   c.DashboardEncryption,
		ServerKey:    c.DashboardServerKey,
		ServerCert:   c.DashboardServerCert,
		ReadTimeout:  time.Duration(c.ReadTimeout),
		WriteTimeout: time.Duration(c.WriteTimeout),
		Parent:       s,
		Handler:      http.HandlerFunc(s.serve),
		OnListenError: func(ctx context.Context, err error) {
			s.Log(logger.Error, "%s", err)
			s.Parent.OnFatalError(ctx, err)
		},
	}
	if err = s.inner.Initialize(); err != nil {
		return err
	}
	s.Log(logger.Info, "started with listener on %s (%s)", c.DashboardAddress, httpScheme(c.DashboardEncryption))
	return nil
}

// Close stops the dashboard and waits for active handlers.
func (s *Server) Close() {
	s.inner.Close()
}

// Log implements logger.Writer.
func (s *Server) Log(level logger.Level, format string, args ...any) {
	s.Parent.Log(level, "[dashboard] "+format, args...)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Cache-Control", "no-store")
	// Media handlers can have a more permissive CORS policy on their own port.
	if origin := r.Header.Get("Origin"); origin != "" && origin != httpScheme(r.TLS != nil)+"://"+r.Host {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	creds := &auth.Credentials{}
	creds.FromHTTP(r)
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	_, authErr := s.AuthManager.Authenticate(&auth.Request{
		Action:               conf.AuthActionAPI,
		Credentials:          creds,
		IP:                   net.ParseIP(host),
		UserAgent:            r.UserAgent(),
		EnableAskCredentials: true,
	})
	if authErr != nil {
		if authErr.AskCredentials {
			w.Header().Set("WWW-Authenticate", `Basic realm="mediamtx"`)
		} else {
			auth.LogAndDelayError(&logger.InlineWriter{Parent: s, Prefix: fmt.Sprintf("[conn %s]", r.RemoteAddr)}, authErr)
		}
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	if tail, ok := strings.CutPrefix(r.URL.Path, "/media/"); ok {
		kind, path, _ := strings.Cut(tail, "/")
		handler := s.media[kind]
		if handler == nil || path == "" ||
			(kind == "webrtc" && (strings.Contains("/"+path+"/", "/whip/") || strings.HasSuffix(path, "/publish"))) {
			http.NotFound(w, r)
			return
		}
		handler.ServeHTTP(w, r)
		return
	}

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path == "/status" {
		data, err := s.stats.snapshot(s)
		if err != nil {
			http.Error(w, "status unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(data)
		return
	}
	s.files.ServeHTTP(w, r)
}
