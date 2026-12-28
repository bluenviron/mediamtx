package core

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp"
	"github.com/bluenviron/mediamtx/internal/protocolstats"
	"github.com/bluenviron/mediamtx/internal/servers/httpflv"
	"github.com/bluenviron/mediamtx/internal/servers/httpfmp4"
	"github.com/bluenviron/mediamtx/internal/servers/httplive"
	"github.com/bluenviron/mediamtx/internal/ui"
)

func flvConfig(c *conf.Conf) httplive.Config {
	return httplive.Config{
		Enabled:        c.HTTPFLV,
		Address:        c.HTTPFLVAddress,
		Encryption:     c.HTTPFLVEncryption,
		ServerKey:      c.HTTPFLVServerKey,
		ServerCert:     c.HTTPFLVServerCert,
		AllowOrigins:   c.HTTPFLVAllowOrigins,
		TrustedProxies: c.HTTPFLVTrustedProxies,
	}
}

func fmp4Config(c *conf.Conf) httplive.Config {
	return httplive.Config{
		Enabled:        c.HTTPFMP4,
		Address:        c.HTTPFMP4Address,
		Encryption:     c.HTTPFMP4Encryption,
		ServerKey:      c.HTTPFMP4ServerKey,
		ServerCert:     c.HTTPFMP4ServerCert,
		AllowOrigins:   c.HTTPFMP4AllowOrigins,
		TrustedProxies: c.HTTPFMP4TrustedProxies,
	}
}

func (p *Core) startLiveFormats() error {
	start := func(server **httplive.Server, format httplive.Format, cfg httplive.Config) error {
		if !cfg.Enabled || *server != nil {
			return nil
		}
		s := &httplive.Server{
			Config:          cfg,
			Stats:           &p.stats,
			Format:          format,
			ReadTimeout:     p.conf.ReadTimeout,
			WriteTimeout:    p.conf.WriteTimeout,
			DumpPackets:     p.conf.DumpPackets,
			ExternalCmdPool: p.externalCmdPool,
			PathManager:     p.pathManager,
			Parent:          p,
		}
		if err := s.Initialize(); err != nil {
			return err
		}
		*server = s
		return nil
	}
	// Read the mode once per playback session so mode changes do not disconnect existing clients.
	flvFormat := httpflv.NewFormat(func() string { return p.apiConfigSnapshot().HTTPFLVHEVCMode })
	if err := start(&p.httpFLVServer, flvFormat, flvConfig(p.conf)); err != nil {
		return err
	}
	return start(&p.httpFMP4Server, httpfmp4.Format, fmp4Config(p.conf))
}

// Both listeners mount the original protocol handlers, including their read
// permissions, trusted proxy settings, CORS policies and session redirects.
func (p *Core) liveHandler(prefix string) http.Handler {
	routes := make(map[string]http.Handler)
	if p.httpFLVServer != nil {
		routes["flv"] = ui.Mount(prefix+"/flv", p.httpFLVServer.HTTPHandler())
	}
	if p.httpFMP4Server != nil {
		routes["fmp4"] = ui.Mount(prefix+"/fmp4", p.httpFMP4Server.HTTPHandler())
	}
	if p.hlsServer != nil {
		routes["hls"] = ui.Mount(prefix+"/hls", p.hlsServer.HTTPHandler())
	}
	if p.webRTCServer != nil {
		routes["webrtc"] = ui.Mount(prefix+"/webrtc", p.webRTCServer.HTTPHandler())
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tail, ok := strings.CutPrefix(r.URL.Path, prefix+"/")
		kind, path, _ := strings.Cut(tail, "/")
		handler := routes[kind]
		if !ok || handler == nil || path == "" ||
			(kind == "webrtc" && (strings.Contains("/"+path+"/", "/whip/") || strings.HasSuffix(path, "/publish") ||
				strings.HasSuffix(path, "/publisher.js"))) {
			http.NotFound(w, r)
			return
		}
		entry := "unified"
		if prefix != "" {
			entry = "dashboard"
		}
		handler.ServeHTTP(w, protocolstats.WithEntry(r, entry))
	})
}

func (p *Core) startHTTPLive() error {
	c := p.conf
	log := &logger.InlineWriter{Parent: p, Prefix: "[HTTP live]"}
	s := &httpp.Server{
		Address:         c.HTTPLiveAddress,
		Encryption:      c.HTTPLiveEncryption,
		ServerKey:       c.HTTPLiveServerKey,
		ServerCert:      c.HTTPLiveServerCert,
		ReadTimeout:     time.Duration(c.ReadTimeout),
		WriteTimeout:    time.Duration(c.WriteTimeout),
		PerRouteOrigins: true,
		Handler:         p.liveHandler(""),
		Parent:          log,
		OnListenError: func(ctx context.Context, err error) {
			log.Log(logger.Error, "%s", err)
			p.OnFatalError(ctx, err)
		},
	}
	if err := s.Initialize(); err != nil {
		return err
	}
	p.httpLiveServer = s
	log.Log(logger.Info, "started with listener on %s", c.HTTPLiveAddress)
	return nil
}
