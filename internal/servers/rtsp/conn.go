package rtsp

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	rtspauth "github.com/bluenviron/gortsplib/v5/pkg/auth"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/liberrors"
	"github.com/google/uuid"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/externalcmd"
	"github.com/bluenviron/mediamtx/internal/hooks"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/rtsp"
)

func absoluteURL(req *base.Request, v string) string {
	if strings.HasPrefix(v, "/") {
		ur := base.URL{
			Scheme: req.URL.Scheme,
			Host:   req.URL.Host,
			Path:   v,
		}
		return ur.String()
	}

	return v
}

func tunnelLabel(t gortsplib.Tunnel) string {
	switch t {
	case gortsplib.TunnelHTTP:
		return "http"
	case gortsplib.TunnelWebSocket:
		return "websocket"
	case gortsplib.TunnelNone:
		return "none"
	}
	return "unknown"
}

type connParent interface {
	logger.Writer
	getSessionByRSessionUnsafe(rsession *gortsplib.ServerSession) *session
}

type conn struct {
	encryption          bool
	rtspAddress         string
	authMethods         []rtspauth.Method
	readTimeout         conf.Duration
	runOnConnect        string
	runOnConnectRestart bool
	runOnDisconnect     string
	externalCmdPool     *externalcmd.Pool
	pathManager         serverPathManager
	rconn               *gortsplib.ServerConn
	rserver             *gortsplib.Server
	parent              connParent

	uuid             uuid.UUID
	created          time.Time
	onDisconnectHook func()
}

func (c *conn) initialize() {
	c.uuid = uuid.New()
	c.created = time.Now()

	c.Log(logger.Info, nil, "opened")

	c.onDisconnectHook = hooks.OnConnect(hooks.OnConnectParams{
		Logger:              c,
		ExternalCmdPool:     c.externalCmdPool,
		RunOnConnect:        c.runOnConnect,
		RunOnConnectRestart: c.runOnConnectRestart,
		RunOnDisconnect:     c.runOnDisconnect,
		RTSPAddress:         c.rtspAddress,
		Desc: defs.APIPathReader{
			Type: func() defs.APIPathReaderType {
				if c.encryption {
					return defs.APIPathReaderTypeRTSPSConn
				}
				return defs.APIPathReaderTypeRTSPConn
			}(),
			ID: c.uuid.String(),
		},
	})
}

// Log implements logger.Writer.
func (c *conn) Log(level logger.Level, tags []string, format string, args ...any) {
	c.parent.Log(level, append([]string{fmt.Sprintf("conn %v", c.rconn.NetConn().RemoteAddr())}, tags...), format, args...)
}

// Conn returns the RTSP connection.
func (c *conn) Conn() *gortsplib.ServerConn {
	return c.rconn
}

func (c *conn) remoteAddr() net.Addr {
	return c.rconn.NetConn().RemoteAddr()
}

func (c *conn) ip() net.IP {
	return c.rconn.NetConn().RemoteAddr().(*net.TCPAddr).IP
}

// onClose is called by rtspServer.
func (c *conn) onClose(err error) {
	c.Log(logger.Info, nil, "closed: %v", err)

	c.onDisconnectHook()
}

// onRequest is called by rtspServer.
func (c *conn) onRequest(req *base.Request) {
	c.Log(logger.Debug, []string{"c->s"}, "%s", rtsp.RequestForLog(req))
}

// OnResponse is called by rtspServer.
func (c *conn) OnResponse(res *base.Response) {
	c.Log(logger.Debug, []string{"s->c"}, "%v", res)
}

// onDescribe is called by rtspServer.
func (c *conn) onDescribe(ctx *gortsplib.ServerHandlerOnDescribeCtx,
) (*base.Response, *gortsplib.ServerStream, error) {
	if len(ctx.Path) == 0 || ctx.Path[0] != '/' {
		return &base.Response{
			StatusCode: base.StatusBadRequest,
		}, nil, fmt.Errorf("invalid path")
	}
	ctx.Path = ctx.Path[1:]

	// CustomVerifyFunc prevents hashed credentials from working.
	// Use it only when strictly needed.
	var customVerifyFunc func(expectedUser, expectedPass string) bool
	if slices.Contains(c.authMethods, rtspauth.MethodDigestMD5) {
		customVerifyFunc = func(expectedUser, expectedPass string) bool {
			return c.rconn.VerifyCredentials(ctx.Request, expectedUser, expectedPass)
		}
	}

	res, err := c.pathManager.Describe(defs.PathDescribeReq{
		Author: c,
		AccessRequest: defs.PathAccessRequest{
			Name:                 ctx.Path,
			Query:                ctx.Query,
			Proto:                auth.ProtocolRTSP,
			ID:                   &c.uuid,
			Credentials:          rtsp.Credentials(ctx.Request),
			IP:                   c.ip(),
			CustomVerifyFunc:     customVerifyFunc,
			EnableAskCredentials: true,
		},
	})
	if err != nil {
		if terr, ok := errors.AsType[*auth.Error](err); ok {
			res, err2 := c.handleAuthError(terr)
			return res, nil, err2
		}

		if _, ok := errors.AsType[*defs.PathNoStreamAvailableError](err); ok {
			return &base.Response{
				StatusCode: base.StatusNotFound,
			}, nil, err
		}

		return &base.Response{
			StatusCode: base.StatusBadRequest,
		}, nil, err
	}

	if res.Redirect != "" {
		return &base.Response{
			StatusCode: base.StatusFound,
			Header: base.Header{
				"Location": base.HeaderValue{absoluteURL(ctx.Request, res.Redirect)},
			},
		}, nil, nil
	}

	var strm *gortsplib.ServerStream
	if !c.encryption {
		strm, err = res.Stream.RTSPStream(c.rserver)
	} else {
		strm, err = res.Stream.RTSPSStream(c.rserver)
	}

	if err != nil {
		return &base.Response{
			StatusCode: base.StatusBadRequest,
		}, nil, err
	}

	return &base.Response{
		StatusCode: base.StatusOK,
	}, strm, nil
}

func (c *conn) handleAuthError(err *auth.Error) (*base.Response, error) {
	if err.AskCredentials {
		return &base.Response{
			StatusCode: base.StatusUnauthorized,
		}, liberrors.ErrServerAuth{}
	}

	return &base.Response{
		StatusCode: base.StatusUnauthorized,
	}, err
}

func (c *conn) apiItem() *defs.APIRTSPConn {
	stats := c.rconn.Stats()

	return &defs.APIRTSPConn{
		ID:         c.uuid,
		Created:    c.created,
		RemoteAddr: c.remoteAddr().String(),
		Session: func() *uuid.UUID {
			sx := c.parent.getSessionByRSessionUnsafe(c.rconn.Session())
			if sx != nil {
				return &sx.uuid
			}
			return nil
		}(),
		Tunnel:        tunnelLabel(c.rconn.Transport().Tunnel),
		InboundBytes:  stats.InboundBytes,
		OutboundBytes: stats.OutboundBytes,
		BytesReceived: stats.InboundBytes,
		BytesSent:     stats.OutboundBytes,
	}
}
