package moq

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp3"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

//go:embed publish_index.html
var publishIndex []byte

//go:embed read_index.html
var readIndex []byte

//go:embed reader.js
var readerJS []byte

//go:embed publisher.js
var publisherJS []byte

const (
	wtProtocolHeader           = "WT-Protocol"
	wtAvailableProtocolsHeader = "WT-Available-Protocols"
)

func selectMoqtVersion(header string) (version.Version, bool) {
	available := make(map[string]struct{})

	for item := range strings.SplitSeq(header, ",") {
		item = strings.TrimSpace(item)
		if i := strings.IndexByte(item, ';'); i >= 0 {
			item = item[:i]
		}
		item = strings.Trim(strings.TrimSpace(item), `"`)
		if item != "" {
			available[item] = struct{}{}
		}
	}

	for i, versio := range version.ListAsString {
		if _, ok := available[versio]; ok {
			return version.List[i], true
		}
	}

	return 0, false
}

func isUnsafeLocationPrefix(r rune) bool {
	return r == '/' || r == '\\' || unicode.IsControl(r)
}

func sanitizedLocationWithSlash(rawPath string, rawQuery string) string {
	res := path.Clean(rawPath)
	res = strings.TrimLeftFunc(res, isUnsafeLocationPrefix)
	res = "/" + res + "/"

	if rawQuery != "" {
		res += "?" + rawQuery
	}

	return res
}

func certFingerprint(cert *tls.Certificate) (string, error) {
	if len(cert.Certificate) == 0 {
		return "", fmt.Errorf("empty certificate")
	}
	sum := sha256.Sum256(cert.Certificate[0])
	return hex.EncodeToString(sum[:]), nil
}

// certCanBePinned returns whether browsers accept the certificate through
// WebTransport serverCertificateHashes, which requires an ECDSA certificate
// valid for at most 14 days.
func certCanBePinned(cert *tls.Certificate) bool {
	if cert == nil || len(cert.Certificate) == 0 {
		return false
	}

	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return false
	}

	_, isECDSA := leaf.PublicKey.(*ecdsa.PublicKey)
	return isECDSA && leaf.NotAfter.Sub(leaf.NotBefore) <= 14*24*time.Hour
}

type ginUnwrapper interface {
	Unwrap() http.ResponseWriter
}

type httpServerParent interface {
	onListenError(context.Context, error)
	newSession(req newSessionReq) newSessionRes
	logger.Writer
}

type httpServer struct {
	http2Address        string
	http3Address        string
	getCertificate      func(*tls.ClientHelloInfo) (*tls.Certificate, error)
	getCertificateHTTP3 func(*tls.ClientHelloInfo) (*tls.Certificate, error)
	allowOrigins        []string
	trustedProxies      conf.IPNetworks
	udpReadBufferSize   uint64
	udpWriteBufferSize  uint64
	udpMaxPayloadSize   uint64
	readTimeout         conf.Duration
	writeTimeout        conf.Duration
	pathManager         serverPathManager
	parent              httpServerParent

	innerHTTP2 *httpp.Server
	innerHTTP3 *httpp3.Server
}

func (s *httpServer) initialize() error {
	innerHTTP3 := &httpp3.Server{
		Address:            s.http3Address,
		UDPReadBufferSize:  s.udpReadBufferSize,
		UDPWriteBufferSize: s.udpWriteBufferSize,
		UDPMaxPayloadSize:  s.udpMaxPayloadSize,
		EnableWebTransport: true,
		GetCertificate:     s.getCertificateHTTP3,
		Parent:             s,
		OnListenError:      s.parent.onListenError,
	}
	innerHTTP3.Handler = s.http3Handler(innerHTTP3)
	err := innerHTTP3.Initialize()
	if err != nil {
		return err
	}
	s.innerHTTP3 = innerHTTP3

	innerHTTP2 := &httpp.Server{
		Address:        s.http2Address,
		AllowOrigins:   s.allowOrigins,
		ReadTimeout:    time.Duration(s.readTimeout),
		WriteTimeout:   time.Duration(s.writeTimeout),
		Encryption:     true,
		HTTP2Only:      true,
		GetCertificate: s.getCertificate,
		Handler:        s.http2Handler(innerHTTP3),
		Parent:         s,
		OnListenError:  s.parent.onListenError,
	}
	err = innerHTTP2.Initialize()
	if err != nil {
		return err
	}
	s.innerHTTP2 = innerHTTP2

	return nil
}

func (s *httpServer) http2Handler(listener *httpp3.Server) http.Handler {
	router := gin.New()
	router.SetTrustedProxies(s.trustedProxies.ToTrustedProxies()) //nolint:errcheck
	router.Use(s.middlewarePreflightRequests)
	router.Use(func(ctx *gin.Context) {
		s.onRequestHTTPS2(ctx, listener)
	})
	return router
}

func (s *httpServer) http3Handler(listener *httpp3.Server) http.Handler {
	router := gin.New()
	router.Use(func(ctx *gin.Context) {
		s.onRequestHTTPS3(ctx, listener)
	})
	return router
}

// Log implements logger.Writer.
func (s *httpServer) Log(level logger.Level, format string, args ...any) {
	s.parent.Log(level, format, args...)
}

func (s *httpServer) close() {
	if s.innerHTTP3 != nil {
		s.innerHTTP3.Close()
	}
	if s.innerHTTP2 != nil {
		s.innerHTTP2.Close()
	}
}

func (s *httpServer) middlewarePreflightRequests(ctx *gin.Context) {
	if ctx.Request.Method == http.MethodOptions &&
		ctx.Request.Header.Get("Access-Control-Request-Method") != "" {
		ctx.Header("Access-Control-Allow-Methods", "OPTIONS, GET, POST")
		ctx.AbortWithStatus(http.StatusNoContent)
		return
	}
}

func (s *httpServer) writeErrorNoLog(ctx *gin.Context, status int, err error) {
	ctx.AbortWithStatusJSON(status, &defs.APIError{
		Status: defs.APIErrorStatusError,
		Error:  err.Error(),
	})
}

func (s *httpServer) checkAuthOutsideSession(ctx *gin.Context, pathName string, publish bool) bool {
	creds := &auth.Credentials{}
	creds.FromHTTP(ctx.Request)

	_, err := s.pathManager.FindPathConf(defs.PathFindPathConfReq{
		Author: &logger.InlineWriter{
			Parent: s,
			Prefix: fmt.Sprintf("[conn %v]", httpp.RemoteAddr(ctx)),
		},
		AccessRequest: defs.PathAccessRequest{
			Name:                 pathName,
			Query:                ctx.Request.URL.RawQuery,
			Publish:              publish,
			Proto:                auth.ProtocolMoQ,
			Credentials:          creds,
			IP:                   net.ParseIP(ctx.ClientIP()),
			EnableAskCredentials: true,
		},
	})
	if err != nil {
		if terr, ok := errors.AsType[*auth.Error](err); ok {
			if terr.AskCredentials {
				ctx.Header("WWW-Authenticate", `Basic realm="mediamtx"`)
				s.writeErrorNoLog(ctx, http.StatusUnauthorized, fmt.Errorf("authentication error"))
				return false
			}

			s.writeErrorNoLog(ctx, http.StatusUnauthorized, fmt.Errorf("authentication error"))
			return false
		}

		s.writeErrorNoLog(ctx, http.StatusInternalServerError, err)
		return false
	}

	return true
}

func (s *httpServer) onPage(ctx *gin.Context, pathName string, publish bool) {
	if !s.checkAuthOutsideSession(ctx, pathName, publish) {
		return
	}

	ctx.Header("Content-Type", "text/html")
	ctx.Writer.WriteHeader(http.StatusOK)

	if publish {
		ctx.Writer.Write(publishIndex)
	} else {
		ctx.Writer.Write(readIndex)
	}
}

func (s *httpServer) onAuthMirror(ctx *gin.Context) {
	if !strings.HasPrefix(ctx.Request.Header.Get("Authorization"), "Basic ") {
		s.writeErrorNoLog(ctx, http.StatusBadRequest, fmt.Errorf("missing basic auth header"))
		return
	}

	creds, err := base64.StdEncoding.DecodeString(ctx.Request.Header.Get("Authorization")[len("Basic "):])
	if err != nil {
		s.writeErrorNoLog(ctx, http.StatusBadRequest, fmt.Errorf("invalid basic auth header: %w", err))
		return
	}

	parts := strings.SplitN(string(creds), ":", 2)
	if len(parts) != 2 {
		s.writeErrorNoLog(ctx, http.StatusBadRequest, fmt.Errorf("invalid basic auth header: missing colon"))
		return
	}

	ctx.JSON(http.StatusOK, struct {
		User string `json:"user"`
		Pass string `json:"pass"`
	}{
		User: parts[0],
		Pass: parts[1],
	})
}

func (s *httpServer) onFingerprint(ctx *gin.Context, listener *httpp3.Server) {
	cert := listener.Certificate()

	// A user-provided certificate usually cannot be pinned (see certCanBePinned);
	// return an empty fingerprint so that clients omit serverCertificateHashes
	// and validate the certificate normally instead.
	if !certCanBePinned(cert) {
		ctx.String(http.StatusOK, "")
		return
	}

	fp, err := certFingerprint(cert)
	if err != nil {
		s.writeErrorNoLog(ctx, http.StatusInternalServerError, err)
		return
	}

	ctx.String(http.StatusOK, fp)
}

func (s *httpServer) onRequestHTTPS2(ctx *gin.Context, listener *httpp3.Server) {
	if ctx.Request.Method == http.MethodGet {
		switch {
		case strings.HasSuffix(ctx.Request.URL.Path, "/authmirror"):
			s.onAuthMirror(ctx)

		case strings.HasSuffix(ctx.Request.URL.Path, "/fingerprint"):
			s.onFingerprint(ctx, listener)

		case strings.HasSuffix(ctx.Request.URL.Path, "/reader.js"):
			ctx.Header("Cache-Control", "max-age=3600")
			ctx.Header("Content-Type", "application/javascript")
			ctx.Writer.WriteHeader(http.StatusOK)
			ctx.Writer.Write(readerJS)

		case strings.HasSuffix(ctx.Request.URL.Path, "/publisher.js"):
			ctx.Header("Cache-Control", "max-age=3600")
			ctx.Header("Content-Type", "application/javascript")
			ctx.Writer.WriteHeader(http.StatusOK)
			ctx.Writer.Write(publisherJS)

		case ctx.Request.URL.Path == "/favicon.ico":

		case len(ctx.Request.URL.Path) >= 2:
			switch {
			case len(ctx.Request.URL.Path) > len("/publish") && strings.HasSuffix(ctx.Request.URL.Path, "/publish"):
				s.onPage(ctx, ctx.Request.URL.Path[1:len(ctx.Request.URL.Path)-len("/publish")], true)

			case ctx.Request.URL.Path[len(ctx.Request.URL.Path)-1] != '/':
				ctx.Header("Location", sanitizedLocationWithSlash(ctx.Request.URL.Path, ctx.Request.URL.RawQuery))
				ctx.Writer.WriteHeader(http.StatusFound)

			default:
				s.onPage(ctx, ctx.Request.URL.Path[1:len(ctx.Request.URL.Path)-1], false)
			}
		}
	}
}

func (s *httpServer) onRequestHTTPS3(ctx *gin.Context, listener *httpp3.Server) {
	if ctx.Request.Method != http.MethodConnect {
		return
	}

	pathName := strings.TrimPrefix(ctx.Request.URL.Path, "/")

	// support legacy /moq suffix
	if strings.HasSuffix(pathName, "/moq") && len(pathName) > len("/moq") {
		pathName = strings.TrimSuffix(pathName, "/moq")
	}

	if pathName == "" {
		return
	}

	offered := ctx.Request.Header.Get(wtAvailableProtocolsHeader)
	if offered == "" {
		s.writeErrorNoLog(ctx, http.StatusBadRequest,
			fmt.Errorf("missing %s header", wtAvailableProtocolsHeader))
		return
	}

	version, ok := selectMoqtVersion(offered)
	if !ok {
		s.writeErrorNoLog(ctx, http.StatusBadRequest,
			fmt.Errorf("no supported MoQ version in %s", wtAvailableProtocolsHeader))
		return
	}

	w := ctx.Writer.(ginUnwrapper).Unwrap()
	w.Header().Set(wtProtocolHeader, `"`+version.String()+`"`)

	wt, err := listener.Upgrade(w, ctx.Request)
	if err != nil {
		s.writeErrorNoLog(ctx, http.StatusBadRequest, fmt.Errorf("webtransport upgrade failed: %w", err))
		return
	}

	res := s.parent.newSession(newSessionReq{
		pathName:  pathName,
		query:     ctx.Request.URL.RawQuery,
		userAgent: ctx.Request.Header.Get("User-Agent"),
		version:   version,
		wtSession: wt,
	})
	if res.err != nil {
		wt.CloseWithError(0, res.err.Error()) //nolint:errcheck
		return
	}
}
