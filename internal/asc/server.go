package asc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp"
	ptls "github.com/bluenviron/mediamtx/internal/protocols/tls"
)

const (
	maxBodyBytes      = 1 << 20
	upstreamTimeout   = 15 * time.Second
	defaultSessionTTL = 48 * time.Hour
)

type serverAuthManager interface {
	Authenticate(req *auth.Request) (*auth.Result, *auth.Error)
}

type serverParent interface {
	logger.Writer
	OnFatalError(context.Context, error)
}

type indexedASCDest struct {
	pos  int
	dest conf.ForwardDest
}

type upstreamResult struct {
	pos         int
	dest        conf.ForwardDest
	upstreamURL string
	statusCode  int
	contentType string
	rawBody     []byte
	parsed      *ascResponse
	err         error
}

// Server is an ASC HTTP server.
type Server struct {
	Address        string
	DumpPackets    bool
	Encryption     bool
	ServerKey      string
	ServerCert     string
	TrustedProxies conf.IPNetworks
	ReadTimeout    conf.Duration
	WriteTimeout   conf.Duration
	RTMPAddress    string
	RTMPSAddress   string
	RTMPEncryption conf.Encryption
	PathConfs      map[string]*conf.Path
	AuthManager    serverAuthManager
	Store          *Store
	Parent         serverParent

	ctx            context.Context
	ctxCancel      context.CancelFunc
	httpServer     *httpp.Server
	mutex          sync.RWMutex
	transportMutex sync.Mutex
	transports     map[string]*http.Transport
}

// Initialize initializes Server.
func (s *Server) Initialize() error {
	s.ctx, s.ctxCancel = context.WithCancel(context.Background())
	s.transports = make(map[string]*http.Transport)
	if s.Store == nil {
		s.Store = &Store{}
	}

	router := gin.New()
	err := router.SetTrustedProxies(s.TrustedProxies.ToTrustedProxies())
	if err != nil {
		s.ctxCancel()
		return err
	}

	router.POST("/*path", s.onPost)

	s.httpServer = &httpp.Server{
		Address:           s.Address,
		DumpPackets:       s.DumpPackets,
		DumpPacketsPrefix: "asc_server_conn",
		ReadTimeout:       time.Duration(s.ReadTimeout),
		WriteTimeout:      time.Duration(s.WriteTimeout),
		Encryption:        s.Encryption,
		ServerCert:        s.ServerCert,
		ServerKey:         s.ServerKey,
		Handler:           router,
		Parent:            s,
		OnListenError:     s.onListenError,
	}
	err = s.httpServer.Initialize()
	if err != nil {
		s.ctxCancel()
		return err
	}

	s.Log(logger.Info, nil, "started with listener on %s (%s)", s.Address, s.protoLabel())

	return nil
}

func (s *Server) protoLabel() string {
	if s.Encryption {
		return "TCP/HTTPS"
	}
	return "TCP/HTTP"
}

// Close closes Server.
func (s *Server) Close() {
	s.Log(logger.Info, nil, "closing")

	s.ctxCancel()
	s.httpServer.Close()

	s.transportMutex.Lock()
	for _, tr := range s.transports {
		tr.CloseIdleConnections()
	}
	s.transports = nil
	s.transportMutex.Unlock()

	s.Log(logger.Debug, nil, "closed")
}

func (s *Server) onListenError(ctx context.Context, err error) {
	s.Log(logger.Error, nil, "%s", err)
	s.Parent.OnFatalError(ctx, err)
}

// Log implements logger.Writer.
func (s *Server) Log(level logger.Level, tags []string, format string, args ...any) {
	s.Parent.Log(level, append([]string{"ASC"}, tags...), format, args...)
}

// ReloadPathConfs is called by core.
func (s *Server) ReloadPathConfs(pathConfs map[string]*conf.Path) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.PathConfs = pathConfs
}

func (s *Server) safeFindPathConf(name string) (*conf.Path, []string, error) {
	s.mutex.RLock()
	defer s.mutex.RUnlock()

	return conf.FindPathConf(s.PathConfs, name)
}

func (s *Server) getTransport(fingerprint string) *http.Transport {
	s.transportMutex.Lock()
	defer s.transportMutex.Unlock()

	if s.transports == nil {
		s.transports = make(map[string]*http.Transport)
	}

	if tr, ok := s.transports[fingerprint]; ok {
		return tr
	}

	tr := &http.Transport{
		TLSClientConfig: ptls.MakeConfig(fingerprint),
	}
	s.transports[fingerprint] = tr
	return tr
}

func (s *Server) logConn(ctx *gin.Context, level logger.Level, format string, args ...any) {
	s.Log(level, []string{"conn " + httpp.RemoteAddr(ctx)}, format, args...)
}

func (s *Server) writeError(ctx *gin.Context, status int, err error) {
	s.logConn(ctx, logger.Error, "%s", err.Error())

	ctx.AbortWithStatusJSON(status, &defs.APIError{
		Status: defs.APIErrorStatusError,
		Error:  err.Error(),
	})
}

func (s *Server) writeErrorNoLog(ctx *gin.Context, status int, err error) {
	ctx.AbortWithStatusJSON(status, &defs.APIError{
		Status: defs.APIErrorStatusError,
		Error:  err.Error(),
	})
}

func (s *Server) doAuth(ctx *gin.Context, pathName string) (*auth.Credentials, bool) {
	creds := &auth.Credentials{}
	creds.FromHTTP(ctx.Request)
	if creds.User == "" && creds.Pass == "" && creds.Token == "" {
		creds.User = ctx.Query("user")
		creds.Pass = ctx.Query("pass")
	}

	req := &auth.Request{
		Action:               conf.AuthActionPublish,
		Path:                 pathName,
		Query:                ctx.Request.URL.RawQuery,
		Protocol:             auth.ProtocolRTMP,
		UserAgent:            ctx.Request.Header.Get("User-Agent"),
		Credentials:          creds,
		IP:                   net.ParseIP(ctx.ClientIP()),
		EnableAskCredentials: true,
	}

	_, err := s.AuthManager.Authenticate(req)
	if err != nil {
		if err.AskCredentials {
			ctx.Header("WWW-Authenticate", `Basic realm="mediamtx"`)
			s.writeErrorNoLog(ctx, http.StatusUnauthorized, fmt.Errorf("authentication error"))
			return nil, false
		}

		auth.LogAndDelayError(&logger.InlineWriter{
			Parent: s,
			Tag:    "conn " + httpp.RemoteAddr(ctx),
		}, err)

		s.writeErrorNoLog(ctx, http.StatusUnauthorized, fmt.Errorf("authentication error"))
		return nil, false
	}

	return creds, true
}

func (s *Server) callUpstream(
	ctx context.Context,
	pos int,
	dest conf.ForwardDest,
	upstreamURL string,
	rawBody []byte,
	incomingMap map[string]any,
	incomingAuth string,
	userAgent string,
) upstreamResult {
	res := upstreamResult{
		pos:         pos,
		dest:        dest,
		upstreamURL: upstreamURL,
	}

	payload := rawBody
	if dest.ASCKey != "" {
		patched := maps.Clone(incomingMap)
		if patched == nil {
			patched = make(map[string]any, 1)
		}
		patched["authentication"] = mergeAuthQuery(dest.ASCKey, incomingAuth)

		var err error
		payload, err = json.Marshal(patched)
		if err != nil {
			res.err = err
			return res
		}
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, upstreamURL, bytes.NewReader(payload))
	if err != nil {
		res.err = err
		return res
	}

	httpReq.Header.Set("Accept", "*/*")
	httpReq.Header.Set("Content-Type", "application/json")
	if userAgent != "" {
		httpReq.Header.Set("User-Agent", userAgent)
	}

	client := &http.Client{
		Transport: s.getTransport(dest.DestFingerprint),
	}

	httpRes, err := client.Do(httpReq)
	if err != nil {
		res.err = err
		return res
	}
	defer httpRes.Body.Close()

	res.statusCode = httpRes.StatusCode
	res.contentType = httpRes.Header.Get("Content-Type")
	if res.contentType == "" {
		res.contentType = "application/json"
	}

	bodyBytes, err := io.ReadAll(io.LimitReader(httpRes.Body, maxBodyBytes+1))
	if err != nil {
		res.err = err
		return res
	}
	if len(bodyBytes) > maxBodyBytes {
		res.err = fmt.Errorf("upstream response too large")
		return res
	}
	res.rawBody = bodyBytes

	if httpRes.StatusCode < 200 || httpRes.StatusCode >= 300 {
		return res
	}

	var parsed ascResponse
	err = json.Unmarshal(bodyBytes, &parsed)
	if err != nil {
		res.err = fmt.Errorf("invalid JSON from upstream: %w", err)
		return res
	}
	res.parsed = &parsed

	return res
}

func (s *Server) onPost(ctx *gin.Context) {
	pathName := strings.TrimPrefix(ctx.Param("path"), "/")
	if err := conf.IsValidPathName(pathName); err != nil {
		s.writeError(ctx, http.StatusBadRequest, fmt.Errorf("invalid path name: %w", err))
		return
	}

	creds, ok := s.doAuth(ctx, pathName)
	if !ok {
		return
	}

	pathConf, matches, err := s.safeFindPathConf(pathName)
	if err != nil {
		s.writeError(ctx, http.StatusNotFound, err)
		return
	}

	var ascDests []indexedASCDest
	for idx, d := range pathConf.Forward {
		if d.ASCURL != "" {
			ascDests = append(ascDests, indexedASCDest{
				pos:  idx + 1,
				dest: d,
			})
		}
	}

	if len(ascDests) == 0 {
		s.writeError(ctx, http.StatusNotFound,
			fmt.Errorf("no ASC forward destinations configured for path '%s'", pathName))
		return
	}

	rawBody, err := io.ReadAll(io.LimitReader(ctx.Request.Body, maxBodyBytes+1))
	if err != nil {
		s.writeError(ctx, http.StatusBadRequest, err)
		return
	}
	if len(rawBody) > maxBodyBytes {
		s.writeError(ctx, http.StatusRequestEntityTooLarge, fmt.Errorf("request body too large"))
		return
	}

	var incomingMap map[string]any
	err = json.Unmarshal(rawBody, &incomingMap)
	if err != nil {
		s.writeError(ctx, http.StatusBadRequest, fmt.Errorf("invalid JSON body: %w", err))
		return
	}

	incomingAuth, _ := incomingMap["authentication"].(string)
	userAgent := ctx.Request.Header.Get("User-Agent")

	s.logConn(ctx, logger.Info, "requested configuration for path '%s' (%s)", pathName, s.protoLabel())

	reqCtx, reqCancel := context.WithTimeout(ctx.Request.Context(), upstreamTimeout)
	defer reqCancel()

	stopCancel := context.AfterFunc(s.ctx, reqCancel)
	defer stopCancel()

	results := make([]upstreamResult, len(ascDests))
	var wg sync.WaitGroup
	for i, item := range ascDests {
		upstreamURL := resolveURLPlaceholders(item.dest.ASCURL, pathName, matches)
		wg.Go(func() {
			results[i] = s.callUpstream(
				reqCtx, item.pos, item.dest, upstreamURL, rawBody, incomingMap, incomingAuth, userAgent)
		})
	}
	wg.Wait()

	primary := results[0]
	primarySafeURL := sanitizeURLForLog(primary.upstreamURL)
	if primary.err != nil {
		s.Store.ClearPath(pathName)
		s.logConn(ctx, logger.Error, "path '%s': dest %d failed to fetch configuration from '%s': %v",
			pathName, primary.pos, primarySafeURL, primary.err)
		s.writeErrorNoLog(ctx, http.StatusBadGateway, primary.err)
		return
	}

	if primary.statusCode < 200 || primary.statusCode >= 300 {
		s.Store.ClearPath(pathName)
		s.logConn(ctx, logger.Warn, "path '%s': dest %d upstream '%s' returned HTTP %d",
			pathName, primary.pos, primarySafeURL, primary.statusCode)
		ctx.Data(primary.statusCode, primary.contentType, primary.rawBody)
		return
	}

	if primary.parsed.Status != nil && strings.EqualFold(primary.parsed.Status.Result, "error") {
		s.Store.ClearPath(pathName)
		s.logConn(ctx, logger.Warn, "path '%s': dest %d upstream '%s' returned error status",
			pathName, primary.pos, primarySafeURL)
		ctx.Data(http.StatusOK, primary.contentType, primary.rawBody)
		return
	}

	primaryEndpoint, hasEndpoint := selectIngestEndpoint(primary.parsed.IngestEndpoints)
	if !hasEndpoint {
		s.Store.ClearPath(pathName)
		s.logConn(ctx, logger.Warn, "path '%s': dest %d upstream '%s' returned no RTMP/RTMPS endpoints",
			pathName, primary.pos, primarySafeURL)
		ctx.Data(http.StatusOK, primary.contentType, primary.rawBody)
		return
	}

	primaryAuth := incomingAuth
	if primary.dest.ASCKey != "" {
		primaryAuth = mergeAuthQuery(primary.dest.ASCKey, incomingAuth)
	}

	primaryForwardURL, err := buildForwardRTMPURL(primaryEndpoint, primaryAuth, primary.parsed.Meta.ConfigID)
	if err != nil {
		s.Store.ClearPath(pathName)
		s.logConn(ctx, logger.Error, "path '%s': dest %d invalid ingest URL from '%s': %v",
			pathName, primary.pos, primarySafeURL, err)
		s.writeErrorNoLog(ctx, http.StatusBadGateway, err)
		return
	}

	s.logConn(ctx, logger.Info, "path '%s': dest %d received configuration from '%s' (%s)",
		pathName, primary.pos, primarySafeURL,
		summarizeASCConfig(primary.parsed, hasBandwidthTest(primaryAuth)))
	s.logConn(ctx, logger.Debug, "path '%s': dest %d tracks: %s",
		pathName, primary.pos, formatASCTrackDetails(primary.parsed))

	resolved := map[conf.ForwardDest]ResolvedDest{
		primary.dest: {
			URL:      primaryForwardURL,
			ConfigID: primary.parsed.Meta.ConfigID,
		},
	}

	for i := 1; i < len(results); i++ {
		sec := results[i]
		secSafeURL := sanitizeURLForLog(sec.upstreamURL)
		if sec.err != nil {
			s.logConn(ctx, logger.Warn,
				"path '%s': dest %d failed to fetch configuration from '%s': %v (skipped)",
				pathName, sec.pos, secSafeURL, sec.err)
			continue
		}
		if sec.statusCode < 200 || sec.statusCode >= 300 {
			s.logConn(ctx, logger.Warn, "path '%s': dest %d upstream '%s' returned HTTP %d (skipped)",
				pathName, sec.pos, secSafeURL, sec.statusCode)
			continue
		}
		if sec.parsed.Status != nil && strings.EqualFold(sec.parsed.Status.Result, "error") {
			s.logConn(ctx, logger.Warn, "path '%s': dest %d upstream '%s' returned error status (skipped)",
				pathName, sec.pos, secSafeURL)
			continue
		}
		if err2 := tracksCompatible(primary.parsed, sec.parsed); err2 != nil {
			s.logConn(ctx, logger.Warn, "path '%s': dest %d skipped: %v",
				pathName, sec.pos, err2)
			continue
		}
		secEndpoint, ok2 := selectIngestEndpoint(sec.parsed.IngestEndpoints)
		if !ok2 {
			s.logConn(ctx, logger.Warn,
				"path '%s': dest %d upstream '%s' returned no RTMP/RTMPS endpoints (skipped)",
				pathName, sec.pos, secSafeURL)
			continue
		}
		secAuth := incomingAuth
		if sec.dest.ASCKey != "" {
			secAuth = mergeAuthQuery(sec.dest.ASCKey, incomingAuth)
		}
		secForwardURL, err2 := buildForwardRTMPURL(secEndpoint, secAuth, sec.parsed.Meta.ConfigID)
		if err2 != nil {
			s.logConn(ctx, logger.Warn, "path '%s': dest %d invalid ingest URL from '%s': %v (skipped)",
				pathName, sec.pos, secSafeURL, err2)
			continue
		}
		s.logConn(ctx, logger.Info, "path '%s': dest %d received configuration from '%s' (%s)",
			pathName, sec.pos, secSafeURL,
			summarizeASCConfig(sec.parsed, hasBandwidthTest(secAuth)))
		s.logConn(ctx, logger.Debug, "path '%s': dest %d tracks: %s",
			pathName, sec.pos, formatASCTrackDetails(sec.parsed))
		resolved[sec.dest] = ResolvedDest{
			URL:      secForwardURL,
			ConfigID: sec.parsed.Meta.ConfigID,
		}
	}

	s.Store.ReplacePath(pathName, resolved, defaultSessionTTL)

	var outMap map[string]any
	err = json.Unmarshal(primary.rawBody, &outMap)
	if err != nil {
		s.writeError(ctx, http.StatusBadGateway, err)
		return
	}

	outMap["ingest_endpoints"] = buildClientIngestEndpoints(
		ctx.Request.Host,
		pathName,
		s.RTMPAddress,
		s.RTMPSAddress,
		s.RTMPEncryption,
		creds.User,
		creds.Pass,
	)

	patchedBody, err := json.Marshal(outMap)
	if err != nil {
		s.writeError(ctx, http.StatusInternalServerError, err)
		return
	}

	ctx.Data(http.StatusOK, "application/json", patchedBody)
}
