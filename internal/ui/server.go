// Package ui contains the MediaMTX UI server.
package ui

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp3"
)

type serverParent interface {
	logger.Writer
	OnFatalError(context.Context, error)
}

type moqServer interface {
	HTTPHandlerForWebTransport(*httpp3.Server) http.Handler
	HTTP3Handler(*httpp3.Server) http.Handler
}

// Parameters are the values passed from the server to the UI.
type Parameters struct {
	LiveProtocol string `json:"liveProtocol"`
	Host         string `json:"host"`
	RTSPPort     int    `json:"rtspPort"`
	RTMPPort     int    `json:"rtmpPort"`
	SRTPort      int    `json:"srtPort"`
	Views        []View `json:"views"`
}

// View is a named list of paths shown as a dedicated view.
type View struct {
	Name  string   `json:"name"`
	Paths []string `json:"paths"`
}

//go:embed all:build
var build embed.FS

func embeddedAssets() fs.FS {
	assets, _ := fs.Sub(build, "build")
	return assets
}

func injectParameters(index []byte, parameters Parameters) ([]byte, error) {
	encoded, err := json.Marshal(parameters)
	if err != nil {
		return nil, err
	}

	script := "<script>window.__MEDIAMTX_UI__=" + string(encoded) + ";</script>\n"
	return bytes.Replace(index, []byte("</head>"), []byte(script+"</head>"), 1), nil
}

func serveIndex(assets fs.FS, parameters Parameters, w http.ResponseWriter, r *http.Request) bool {
	index, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		return false
	}

	index, err = injectParameters(index, parameters)
	if err != nil {
		return false
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(index))
	return true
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

// AssetHandler serves a static UI build at /ui, with an index fallback for browser navigation.
func AssetHandler(assets fs.FS, parameters Parameters) http.Handler {
	_, indexErr := fs.Stat(assets, "index.html")

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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

		if name != "" && name != "index.html" && serveAsset(assets, name, w, r) {
			return
		}
		if navigation {
			if indexErr == nil && serveIndex(assets, parameters, w, r) {
				return
			}
			http.Error(w, "UI build is not embedded; copy the UI build into internal/ui/build and rebuild MediaMTX",
				http.StatusServiceUnavailable)
			return
		}
		http.NotFound(w, r)
	})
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

func mount(prefix string, handler http.Handler) http.Handler {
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

func applicationHandler(routes map[string]http.Handler, parameters Parameters) http.Handler {
	assets := AssetHandler(embeddedAssets(), parameters)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Location", "/ui")
			w.WriteHeader(http.StatusFound)
			return
		}

		segment, _, _ := strings.Cut(r.URL.Path[1:], "/")
		if segment == "ui" {
			assets.ServeHTTP(w, r)
			return
		}
		if handler := routes[segment]; handler != nil {
			handler.ServeHTTP(w, r)
			return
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
	Parameters         Parameters
	Routes             map[string]http.Handler
	MoQ                moqServer
	Parent             serverParent

	httpServer  *httpp.Server
	http3Server *httpp3.Server
}

// Initialize initializes the UI server.
func (s *Server) Initialize() error {
	routes := make(map[string]http.Handler, len(s.Routes)+1)
	for name, handler := range s.Routes {
		if name != "metrics" {
			handler = mount("/"+name, handler)
		}
		routes[name] = handler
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
		routes["moq"] = mount("/moq", s.MoQ.HTTPHandlerForWebTransport(s.http3Server))
	}

	s.httpServer = &httpp.Server{
		Address:           s.Address,
		ReadTimeout:       s.ReadTimeout,
		WriteTimeout:      s.WriteTimeout,
		DumpPackets:       s.DumpPackets,
		DumpPacketsPrefix: "ui_server_conn",
		Encryption:        true,
		AllowAutoCert:     true,
		ServerCert:        s.ServerCert,
		ServerKey:         s.ServerKey,
		PerRouteOrigins:   true,
		Handler:           applicationHandler(routes, s.Parameters),
		Parent:            s,
		OnListenError:     s.onListenError,
	}
	if err := s.httpServer.Initialize(); err != nil {
		if s.http3Server != nil {
			s.http3Server.Close()
		}
		return err
	}

	transport := "TCP/HTTPS"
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

func (s *Server) onListenError(ctx context.Context, err error) {
	s.Log(logger.Error, "%s", err)
	s.Parent.OnFatalError(ctx, err)
}
