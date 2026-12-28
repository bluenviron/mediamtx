// Package ui contains the MediaMTX UI server.
package ui

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/bluenviron/mediamtx/internal/api"
	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/playback"
	"github.com/bluenviron/mediamtx/internal/pprof"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp3"
	"github.com/bluenviron/mediamtx/internal/servers/hls"
	"github.com/bluenviron/mediamtx/internal/servers/moq"
	"github.com/bluenviron/mediamtx/internal/servers/webrtc"
)

type serverParent interface {
	logger.Writer
	OnFatalError(context.Context, error)
}

//go:generate go run ./mtxuidownloader

//go:embed all:build
var build embed.FS

func embeddedAssets() fs.FS {
	assets, _ := fs.Sub(build, "build")
	return assets
}

func renderIndex(assets fs.FS, params parameters) ([]byte, error) {
	index, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		return nil, err
	}

	encoded, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}

	script := "<script>window.__MEDIAMTX_UI__=" + string(encoded) + ";</script>\n"
	return bytes.Replace(index, []byte("</head>"), []byte(script+"</head>"), 1), nil
}

func serveAsset(assets fs.FS, name string, w http.ResponseWriter, r *http.Request) bool {
	file, err := assets.Open(name)
	if err != nil {
		return false
	}
	defer file.Close() //nolint:errcheck

	info, err := file.Stat()
	content, ok := file.(io.ReadSeeker)
	if err != nil || info.IsDir() || !ok {
		return false
	}

	http.ServeContent(w, r, info.Name(), info.ModTime(), content)
	return true
}

func stripPrefix(r *http.Request, prefix string) *http.Request {
	p, ok := strings.CutPrefix(r.URL.Path, prefix)
	if !ok || (p != "" && !strings.HasPrefix(p, "/")) {
		return nil
	}

	u := *r.URL
	u.Path = p
	if u.Path == "" {
		u.Path = "/"
	}
	if u.RawPath != "" {
		u.RawPath, ok = strings.CutPrefix(u.RawPath, prefix)
		if !ok || (u.RawPath != "" && !strings.HasPrefix(u.RawPath, "/")) {
			return nil
		}
	}

	r = httpp.WithPathPrefix(r, prefix)
	r.URL = &u
	return r
}

// Mount serves a handler under a prefix and rewrites its redirects.
func Mount(prefix string, handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mounted := stripPrefix(r, prefix)
		if mounted == nil {
			http.NotFound(w, r)
			return
		}
		handler.ServeHTTP(&locationWriter{ResponseWriter: w, prefix: prefix}, mounted)
	})
}

func mountMoQWebTransport(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect && strings.HasPrefix(r.URL.Path, "/moq/") {
			if mounted := stripPrefix(r, "/moq"); mounted != nil && mounted.URL.Path != "/" {
				handler.ServeHTTP(w, mounted)
				return
			}
		}
		http.NotFound(w, r)
	})
}

// Server serves the embedded UI and enabled HTTP features.
type Server struct {
	Address            string
	ServerCert         string
	ServerKey          string
	ReadTimeout        time.Duration
	WriteTimeout       time.Duration
	UDPReadBufferSize  uint
	UDPWriteBufferSize uint
	UDPMaxPayloadSize  int
	DumpPackets        bool
	LiveProtocol       string
	AvailableProtocols []string
	AllStreamsRows     int
	AllStreamsCols     int
	Host               string
	RTSPAddress        string
	RTSPEncryptedOnly  bool
	RTMPAddress        string
	RTMPEncryptedOnly  bool
	SRTAddress         string
	Views              []conf.UIView
	AuthManager        *auth.Manager
	API                *api.API
	Playback           *playback.Server
	PPROF              *pprof.PPROF
	HLS                *hls.Server
	WebRTC             *webrtc.Server
	MoQ                *moq.Server
	Parent             serverParent

	routes      map[string]http.Handler
	assets      fs.FS
	index       []byte
	indexErr    error
	httpServer  *httpp.Server
	http3Server *httpp3.Server
}

// Initialize initializes the UI server.
func (s *Server) Initialize() error {
	s.routes = map[string]http.Handler{
		"api":      Mount("/api", s.API.HTTPHandler()),
		"playback": Mount("/playback", s.Playback.HTTPHandler()),
		"pprof":    Mount("/pprof", s.PPROF.HTTPHandler()),
	}

	if s.HLS != nil {
		s.routes["hls"] = Mount("/hls", s.HLS.HTTPHandler())
	}

	if s.WebRTC != nil {
		s.routes["webrtc"] = Mount("/webrtc", s.WebRTC.HTTPHandler())
	}

	if s.MoQ != nil {
		s.http3Server = &httpp3.Server{
			Address:            s.Address,
			UDPReadBufferSize:  s.UDPReadBufferSize,
			UDPWriteBufferSize: s.UDPWriteBufferSize,
			UDPMaxPayloadSize:  s.UDPMaxPayloadSize,
			EnableWebTransport: true,
			Parent:             s,
			OnListenError:      s.onListenError,
		}
		s.http3Server.Handler = mountMoQWebTransport(s.MoQ.HTTP3Handler(s.http3Server))
		if err := s.http3Server.Initialize(); err != nil {
			return err
		}

		s.routes["moq"] = Mount("/moq", s.MoQ.HTTPHandlerForWebTransport(s.http3Server))
	}

	s.assets = embeddedAssets()

	// clone views and replace nil with []
	views := append([]conf.UIView{}, s.Views...)
	for i := range views {
		if views[i].Paths == nil {
			views[i].Paths = []conf.UIViewPath{}
		}
	}

	s.index, s.indexErr = renderIndex(s.assets, parameters{
		LiveProtocol:       s.LiveProtocol,
		AvailableProtocols: s.AvailableProtocols,
		AllStreamsRows:     s.AllStreamsRows,
		AllStreamsCols:     s.AllStreamsCols,
		Host:               s.Host,
		RTSPPort:           portOfAddress(s.RTSPAddress),
		RTSPEncryptedOnly:  s.RTSPEncryptedOnly,
		RTMPPort:           portOfAddress(s.RTMPAddress),
		RTMPEncryptedOnly:  s.RTMPEncryptedOnly,
		SRTPort:            portOfAddress(s.SRTAddress),
		Views:              views,
	})

	s.httpServer = &httpp.Server{
		Address:           s.Address,
		ReadTimeout:       s.ReadTimeout,
		WriteTimeout:      s.WriteTimeout,
		DumpPackets:       s.DumpPackets,
		DumpPacketsPrefix: "ui_server_conn",
		Encryption:        true,
		HTTP2Only:         true,
		AllowAutoCert:     true,
		ServerCert:        s.ServerCert,
		ServerKey:         s.ServerKey,
		PerRouteOrigins:   true,
		Handler:           http.HandlerFunc(s.onRequest),
		Parent:            s,
		OnListenError:     s.onListenError,
	}
	if err := s.httpServer.Initialize(); err != nil {
		if s.http3Server != nil {
			s.http3Server.Close()
		}
		return err
	}

	transport := "TCP/HTTP2"
	if s.http3Server != nil {
		transport += ", UDP/HTTP3"
	}
	s.Log(logger.Info, "started with listener on %s (%s)", s.Address, transport)

	return nil
}

// Close closes the UI server.
func (s *Server) Close() {
	s.Log(logger.Info, "closing")
	s.httpServer.Close()
	if s.http3Server != nil {
		s.http3Server.Close()
	}
}

// Log implements logger.Writer.
func (s *Server) Log(level logger.Level, format string, args ...any) {
	s.Parent.Log(level, "[UI] "+format, args...)
}

func (s *Server) onRequest(w http.ResponseWriter, r *http.Request) {
	creds := &auth.Credentials{}
	creds.FromHTTP(r)
	host, _, _ := net.SplitHostPort(r.RemoteAddr)

	_, err := s.AuthManager.Authenticate(&auth.Request{
		Action:               conf.AuthActionUI,
		Query:                r.URL.RawQuery,
		UserAgent:            r.UserAgent(),
		Credentials:          creds,
		IP:                   net.ParseIP(host),
		EnableAskCredentials: true,
	})
	if err != nil {
		if err.AskCredentials {
			w.Header().Set("WWW-Authenticate", `Basic realm="mediamtx"`)
		} else {
			auth.LogAndDelayError(&logger.InlineWriter{
				Parent: s,
				Prefix: "[conn " + r.RemoteAddr + "]",
			}, err)
		}
		http.Error(w, "authentication error", http.StatusUnauthorized)
		return
	}

	if r.URL.Path == "/" {
		w.Header().Set("Location", "/ui")
		w.WriteHeader(http.StatusFound)
		return
	}

	segment, _, _ := strings.Cut(r.URL.Path[1:], "/")
	if segment == "ui" {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		mounted := stripPrefix(r, "/ui")
		if mounted == nil {
			http.NotFound(w, r)
			return
		}

		name := strings.TrimSuffix(strings.TrimPrefix(mounted.URL.Path, "/"), "/")
		asset := name == "_app" || strings.HasPrefix(name, "_app/")
		navigation := name == "" || name == "index.html" ||
			(!asset && strings.Contains(r.Header.Get("Accept"), "text/html"))
		if name != "" && (!fs.ValidPath(name) || strings.HasPrefix(name, ".")) {
			http.NotFound(w, r)
			return
		}

		if name != "" && name != "index.html" && serveAsset(s.assets, name, w, r) {
			return
		}

		if navigation && s.indexErr == nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(s.index))
			return
		}

		http.NotFound(w, r)
		return
	}

	if route := s.routes[segment]; route != nil {
		route.ServeHTTP(w, r)
		return
	}

	http.NotFound(w, r)
}

func (s *Server) onListenError(ctx context.Context, err error) {
	s.Log(logger.Error, "%s", err)
	s.Parent.OnFatalError(ctx, err)
}
