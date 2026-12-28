// Package api contains the API server.
package api //nolint:revive

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"reflect"
	"sort"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp"
	"github.com/bluenviron/mediamtx/internal/protocolstats"
)

const (
	maxInboundConfigSize = 10 * 1024 * 1024
)

func interfaceIsEmpty(i any) bool {
	return reflect.ValueOf(i).Kind() != reflect.Pointer || reflect.ValueOf(i).IsNil()
}

func sortedKeys(paths map[string]*conf.Path) []string {
	ret := make([]string, len(paths))
	i := 0
	for name := range paths {
		ret[i] = name
		i++
	}
	sort.Strings(ret)
	return ret
}

func paramName(ctx *gin.Context) (string, bool) {
	name := ctx.Param("name")

	if len(name) < 2 || name[0] != '/' {
		return "", false
	}

	return name[1:], true
}

type apiAuthManager interface {
	Authenticate(req *auth.Request) (*auth.Result, *auth.Error)
	RefreshJWTJWKS()
}

type apiParent interface {
	logger.Writer
	OnFatalError(context.Context, error)
	APIConfigUnredactedSnapshot() *conf.Conf
	APIConfigRedactedSnapshot() *conf.Conf
	APIConfigGlobalPatch(context.Context, conf.OptionalGlobal) error
	APIConfigPathDefaultsPatch(context.Context, conf.OptionalPath) error
	APIConfigPathsAdd(context.Context, string, conf.OptionalPath) error
	APIConfigPathsPatch(context.Context, string, conf.OptionalPath) error
	APIConfigPathsReplace(context.Context, string, conf.OptionalPath) error
	APIConfigPathsDelete(context.Context, string) error
	APIConfigInternalUsersSnapshot() ([]defs.APIInternalUser, error)
	APIConfigInternalUsersAdd(context.Context, conf.AuthInternalUser) (uuid.UUID, error)
	APIConfigInternalUsersPatch(context.Context, uuid.UUID, conf.OptionalAuthInternalUser) error
	APIConfigInternalUsersReplace(context.Context, uuid.UUID, conf.AuthInternalUser) error
	APIConfigInternalUsersDelete(context.Context, uuid.UUID) error
}

// API is an API server.
type API struct {
	Protocols      protocolstats.Servers
	GB28181        defs.APIGB28181Manager
	Version        string
	Started        time.Time
	Address        string
	DumpPackets    bool
	Encryption     bool
	ServerKey      string
	ServerCert     string
	AllowOrigins   []string
	TrustedProxies conf.IPNetworks
	ReadTimeout    conf.Duration
	WriteTimeout   conf.Duration
	AuthManager    apiAuthManager
	PathManager    defs.APIPathManager
	RTSPServer     defs.APIRTSPServer
	RTSPSServer    defs.APIRTSPServer
	RTMPServer     defs.APIRTMPServer
	RTMPSServer    defs.APIRTMPServer
	HLSServer      defs.APIHLSServer
	WebRTCServer   defs.APIWebRTCServer
	SRTServer      defs.APISRTServer
	MoQServer      defs.APIMoQServer
	Parent         apiParent

	httpServer *httpp.Server
}

// Initialize initializes API.
func (a *API) Initialize() error {
	router := gin.New()
	router.SetTrustedProxies(a.TrustedProxies.ToTrustedProxies()) //nolint:errcheck
	router.Use(a.middlewarePreflightRequests)
	router.Use(a.middlewareAuth)

	group := router.Group(defs.ControlAPIPrefix)

	group.GET("/info", a.onInfo)
	if a.GB28181 != nil {
		group.POST("/gb28181/open", a.onGB28181Open)
		group.POST("/gb28181/close", a.onGB28181Close)
		group.GET("/gb28181/list", a.onGB28181List)
		group.GET("/gb28181/get/*name", a.onGB28181Get)
	}
	group.GET("/stats", func(ctx *gin.Context) {
		paths, err := a.PathManager.APIPathsList()
		if err != nil {
			a.writeError(ctx, http.StatusInternalServerError, err)
			return
		}
		ctx.JSON(http.StatusOK, a.Protocols.Snapshot(paths.Items))
	})
	group.POST("/stats/kick/:type/:id", func(ctx *gin.Context) {
		if !a.Protocols.Kick(ctx.Param("type"), ctx.Param("id")) {
			a.writeErrorNoLog(ctx, http.StatusNotFound, errors.New("session not found"))
			return
		}
		a.writeOK(ctx)
	})

	group.POST("/auth/jwks/refresh", a.onAuthJwksRefresh)

	group.GET("/config/global/get", a.onConfigGlobalGet)
	group.PATCH("/config/global/patch", a.onConfigGlobalPatch)

	group.GET("/config/path-defaults/get", a.onConfigPathDefaultsGet)
	group.PATCH("/config/path-defaults/patch", a.onConfigPathDefaultsPatch)

	// deprecated
	group.GET("/config/pathdefaults/get", a.onConfigPathDefaultsGet)
	group.PATCH("/config/pathdefaults/patch", a.onConfigPathDefaultsPatch)

	group.GET("/config/internal-users/list", a.onConfigInternalUsersList)
	group.GET("/config/internal-users/get/:id", a.onConfigInternalUsersGet)
	group.POST("/config/internal-users/add", a.onConfigInternalUsersAdd)
	group.PATCH("/config/internal-users/patch/:id", a.onConfigInternalUsersPatch)
	group.POST("/config/internal-users/replace/:id", a.onConfigInternalUsersReplace)
	group.DELETE("/config/internal-users/delete/:id", a.onConfigInternalUsersDelete)

	group.GET("/config/paths/list", a.onConfigPathsList)
	group.GET("/config/paths/get/*name", a.onConfigPathsGet)
	group.POST("/config/paths/add/*name", a.onConfigPathsAdd)
	group.PATCH("/config/paths/patch/*name", a.onConfigPathsPatch)
	group.POST("/config/paths/replace/*name", a.onConfigPathsReplace)
	group.DELETE("/config/paths/delete/*name", a.onConfigPathsDelete)

	group.GET("/paths/list", a.onPathsList)
	group.GET("/paths/get/*name", a.onPathsGet)
	group.GET("/paths/readers/list", a.onPathReadersList)
	group.GET("/paths/readers/get", a.onPathReadersGet)
	group.GET("/paths/forward-dests/list", a.onForwardDestsList)
	group.GET("/paths/forward-dests/get", a.onForwardDestsGet)
	group.GET("/paths/static-sources/get/*name", a.onStaticSourcesGet)

	// deprecated
	group.GET("/paths/forward/list", a.onForwardDestsList)
	group.GET("/paths/forward/get", a.onForwardDestsGet)

	if !interfaceIsEmpty(a.HLSServer) {
		group.GET("/hls/muxers/list", a.onHLSMuxersList)
		group.GET("/hls/muxers/get/*name", a.onHLSMuxersGet)
		group.GET("/hls/sessions/list", a.onHLSSessionsList)
		group.GET("/hls/sessions/get/:id", a.onHLSSessionsGet)
		group.POST("/hls/sessions/kick/:id", a.onHLSSessionsKick)

		// deprecated
		group.GET("/hlsmuxers/list", a.onHLSMuxersList)
		group.GET("/hlsmuxers/get/*name", a.onHLSMuxersGet)
		group.GET("/hlssessions/list", a.onHLSSessionsList)
		group.GET("/hlssessions/get/:id", a.onHLSSessionsGet)
		group.POST("/hlssessions/kick/:id", a.onHLSSessionsKick)
	}

	if !interfaceIsEmpty(a.RTSPServer) {
		group.GET("/rtsp/conns/list", a.onRTSPConnsList)
		group.GET("/rtsp/conns/get/:id", a.onRTSPConnsGet)
		group.POST("/rtsp/conns/kick/:id", a.onRTSPConnsKick)
		group.GET("/rtsp/sessions/list", a.onRTSPSessionsList)
		group.GET("/rtsp/sessions/get/:id", a.onRTSPSessionsGet)
		group.POST("/rtsp/sessions/kick/:id", a.onRTSPSessionsKick)

		// deprecated
		group.GET("/rtspconns/list", a.onRTSPConnsList)
		group.GET("/rtspconns/get/:id", a.onRTSPConnsGet)
		group.GET("/rtspsessions/list", a.onRTSPSessionsList)
		group.GET("/rtspsessions/get/:id", a.onRTSPSessionsGet)
		group.POST("/rtspsessions/kick/:id", a.onRTSPSessionsKick)
	}

	if !interfaceIsEmpty(a.RTSPSServer) {
		group.GET("/rtsps/conns/list", a.onRTSPSConnsList)
		group.GET("/rtsps/conns/get/:id", a.onRTSPSConnsGet)
		group.POST("/rtsps/conns/kick/:id", a.onRTSPSConnsKick)
		group.GET("/rtsps/sessions/list", a.onRTSPSSessionsList)
		group.GET("/rtsps/sessions/get/:id", a.onRTSPSSessionsGet)
		group.POST("/rtsps/sessions/kick/:id", a.onRTSPSSessionsKick)

		// deprecated
		group.GET("/rtspsconns/list", a.onRTSPSConnsList)
		group.GET("/rtspsconns/get/:id", a.onRTSPSConnsGet)
		group.GET("/rtspssessions/list", a.onRTSPSSessionsList)
		group.GET("/rtspssessions/get/:id", a.onRTSPSSessionsGet)
		group.POST("/rtspssessions/kick/:id", a.onRTSPSSessionsKick)
	}

	if !interfaceIsEmpty(a.RTMPServer) {
		group.GET("/rtmp/conns/list", a.onRTMPConnsList)
		group.GET("/rtmp/conns/get/:id", a.onRTMPConnsGet)
		group.POST("/rtmp/conns/kick/:id", a.onRTMPConnsKick)

		// deprecated
		group.GET("/rtmpconns/list", a.onRTMPConnsList)
		group.GET("/rtmpconns/get/:id", a.onRTMPConnsGet)
		group.POST("/rtmpconns/kick/:id", a.onRTMPConnsKick)
	}

	if !interfaceIsEmpty(a.RTMPSServer) {
		group.GET("/rtmps/conns/list", a.onRTMPSConnsList)
		group.GET("/rtmps/conns/get/:id", a.onRTMPSConnsGet)
		group.POST("/rtmps/conns/kick/:id", a.onRTMPSConnsKick)

		// deprecated
		group.GET("/rtmpsconns/list", a.onRTMPSConnsList)
		group.GET("/rtmpsconns/get/:id", a.onRTMPSConnsGet)
		group.POST("/rtmpsconns/kick/:id", a.onRTMPSConnsKick)
	}

	if !interfaceIsEmpty(a.WebRTCServer) {
		group.GET("/webrtc/sessions/list", a.onWebRTCSessionsList)
		group.GET("/webrtc/sessions/get/:id", a.onWebRTCSessionsGet)
		group.POST("/webrtc/sessions/kick/:id", a.onWebRTCSessionsKick)

		// deprecated
		group.GET("/webrtcsessions/list", a.onWebRTCSessionsList)
		group.GET("/webrtcsessions/get/:id", a.onWebRTCSessionsGet)
		group.POST("/webrtcsessions/kick/:id", a.onWebRTCSessionsKick)
	}

	if !interfaceIsEmpty(a.SRTServer) {
		group.GET("/srt/conns/list", a.onSRTConnsList)
		group.GET("/srt/conns/get/:id", a.onSRTConnsGet)
		group.POST("/srt/conns/kick/:id", a.onSRTConnsKick)

		// deprecated
		group.GET("/srtconns/list", a.onSRTConnsList)
		group.GET("/srtconns/get/:id", a.onSRTConnsGet)
		group.POST("/srtconns/kick/:id", a.onSRTConnsKick)
	}

	if !interfaceIsEmpty(a.MoQServer) {
		group.GET("/moq/sessions/list", a.onMoQSessionsList)
		group.GET("/moq/sessions/get/:id", a.onMoQSessionsGet)
		group.POST("/moq/sessions/kick/:id", a.onMoQSessionsKick)

		// deprecated
		group.GET("/moqsessions/list", a.onMoQSessionsList)
		group.GET("/moqsessions/get/:id", a.onMoQSessionsGet)
		group.POST("/moqsessions/kick/:id", a.onMoQSessionsKick)
	}

	group.GET("/recordings/list", a.onRecordingsList)
	group.GET("/recordings/get/*name", a.onRecordingsGet)
	group.DELETE("/recordings/segments/delete", a.onRecordingsSegmentsDelete)

	// deprecated
	group.DELETE("/recordings/deletesegment", a.onRecordingsSegmentsDelete)

	a.httpServer = &httpp.Server{
		Address:           a.Address,
		AllowOrigins:      a.AllowOrigins,
		DumpPackets:       a.DumpPackets,
		DumpPacketsPrefix: "api_server_conn",
		ReadTimeout:       time.Duration(a.ReadTimeout),
		WriteTimeout:      time.Duration(a.WriteTimeout),
		Encryption:        a.Encryption,
		ServerCert:        a.ServerCert,
		ServerKey:         a.ServerKey,
		Handler:           router,
		Parent:            a,
		OnListenError:     a.onListenError,
	}
	err := a.httpServer.Initialize()
	if err != nil {
		return err
	}

	str := "started with listener on " + a.Address
	if !a.Encryption {
		str += " (TCP/HTTP)"
	} else {
		str += " (TCP/HTTPS)"
	}
	a.Log(logger.Info, str)

	return nil
}

// HTTPHandler returns the HTTP handler for a mounted listener.
func (a *API) HTTPHandler() http.Handler {
	return a.httpServer.HTTPHandler()
}

// Close closes the API.
func (a *API) Close() {
	a.Log(logger.Info, "closing")

	a.httpServer.Close()

	a.Log(logger.Debug, "closed")
}

func (a *API) onListenError(ctx context.Context, err error) {
	a.Log(logger.Error, "%s", err)
	a.Parent.OnFatalError(ctx, err)
}

// Log implements logger.Writer.
func (a *API) Log(level logger.Level, format string, args ...any) {
	a.Parent.Log(level, "[API] "+format, args...)
}

func (a *API) writeError(ctx *gin.Context, status int, err error) {
	// show error in logs
	a.Log(logger.Error, err.Error())

	// add error to response
	ctx.AbortWithStatusJSON(status, &defs.APIError{
		Status: defs.APIErrorStatusError,
		Error:  err.Error(),
	})
}

func (a *API) writeConfigWriteError(ctx *gin.Context, err error) {
	switch {
	case errors.Is(err, context.Canceled):
		a.writeError(ctx, http.StatusServiceUnavailable, err)
	case errors.Is(err, conf.ErrPathNotFound),
		errors.Is(err, conf.ErrAuthInternalUserNotFound):
		a.writeError(ctx, http.StatusNotFound, err)
	default:
		a.writeError(ctx, http.StatusBadRequest, err)
	}
}

func (a *API) writeErrorNoLog(ctx *gin.Context, status int, err error) {
	ctx.AbortWithStatusJSON(status, &defs.APIError{
		Status: defs.APIErrorStatusError,
		Error:  err.Error(),
	})
}

func (a *API) writeOK(ctx *gin.Context) {
	ctx.JSON(http.StatusOK, &defs.APIOK{Status: defs.APIOKStatusOK})
}

func (a *API) middlewarePreflightRequests(ctx *gin.Context) {
	if ctx.Request.Method == http.MethodOptions &&
		ctx.Request.Header.Get("Access-Control-Request-Method") != "" {
		ctx.Header("Access-Control-Allow-Methods", "OPTIONS, GET, POST, PATCH, DELETE")
		ctx.Header("Access-Control-Allow-Headers", "Authorization, Content-Type")
		ctx.AbortWithStatus(http.StatusNoContent)
		return
	}
}

func (a *API) middlewareAuth(ctx *gin.Context) {
	creds := &auth.Credentials{}
	creds.FromHTTP(ctx.Request)

	req := &auth.Request{
		Action:               conf.AuthActionAPI,
		Query:                ctx.Request.URL.RawQuery,
		Credentials:          creds,
		IP:                   net.ParseIP(ctx.ClientIP()),
		EnableAskCredentials: true,
	}

	_, err := a.AuthManager.Authenticate(req)
	if err != nil {
		if err.AskCredentials {
			ctx.Header("WWW-Authenticate", `Basic realm="mediamtx"`)
			a.writeErrorNoLog(ctx, http.StatusUnauthorized, fmt.Errorf("authentication error"))
			return
		}

		auth.LogAndDelayError(&logger.InlineWriter{
			Parent: a,
			Prefix: fmt.Sprintf("[conn %v]", httpp.RemoteAddr(ctx)),
		}, err)

		a.writeErrorNoLog(ctx, http.StatusUnauthorized, fmt.Errorf("authentication error"))
		return
	}
}

func (a *API) onInfo(ctx *gin.Context) {
	ctx.JSON(http.StatusOK, &defs.APIInfo{
		Version: a.Version,
		Started: a.Started,
	})
}

func (a *API) onAuthJwksRefresh(ctx *gin.Context) {
	a.AuthManager.RefreshJWTJWKS()
	a.writeOK(ctx)
}
