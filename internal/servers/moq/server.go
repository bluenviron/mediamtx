// Package moq contains a Media over QUIC server.
package moq

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sync"

	"github.com/google/uuid"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/webtransport-go"

	"github.com/bluenviron/mediamtx/internal/certloader"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp3"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

// ErrSessionNotFound is returned when a session is not found.
var ErrSessionNotFound = errors.New("session not found")

func interfaceIsEmpty(i any) bool {
	return reflect.ValueOf(i).Kind() != reflect.Pointer || reflect.ValueOf(i).IsNil()
}

type serverPathManager interface {
	FindPathConf(req defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error)
	AddReader(req defs.PathAddReaderReq) (*defs.PathAddReaderRes, error)
	AddPublisher(req defs.PathAddPublisherReq) (*defs.PathAddPublisherRes, error)
}

type newSessionRes struct {
	sx  *session
	err error
}

type newSessionReq struct {
	pathName  string
	query     string
	userAgent string
	version   version.Version
	quicConn  *quic.Conn
	wtSession *webtransport.Session
	res       chan newSessionRes
}

type serverAPISessionsListRes struct {
	data *defs.APIMoQSessionList
}

type serverAPISessionsListReq struct {
	res chan serverAPISessionsListRes
}

type serverAPISessionsGetRes struct {
	data *defs.APIMoQSession
	err  error
}

type serverAPISessionsGetReq struct {
	uuid uuid.UUID
	res  chan serverAPISessionsGetRes
}

type serverAPISessionsKickRes struct {
	err error
}

type serverAPISessionsKickReq struct {
	uuid uuid.UUID
	res  chan serverAPISessionsKickRes
}

type serverParent interface {
	logger.Writer
	OnFatalError(context.Context, error)
}

type serverMetrics interface {
	SetMoQServer(defs.APIMoQServer)
}

// Server is a Media over QUIC server.
type Server struct {
	HTTP2Address       string
	HTTP3Address       string
	QUICAddress        string
	ServerKey          string
	ServerCert         string
	HTTP3ServerKey     string
	HTTP3ServerCert    string
	AllowOrigins       []string
	UDPReadBufferSize  uint64
	UDPWriteBufferSize uint64
	UDPMaxPayloadSize  uint64
	TrustedProxies     conf.IPNetworks
	ReadTimeout        conf.Duration
	WriteTimeout       conf.Duration
	PathManager        serverPathManager
	Metrics            serverMetrics
	Parent             serverParent

	ctx            context.Context
	ctxCancel      context.CancelFunc
	loader         *certloader.CertLoader
	loaderHTTP3    *certloader.CertLoader
	httpServer     *httpServer
	nativeListener *nativeListener
	sessions       map[*session]struct{}

	chListenError     chan error
	chNewSession      chan newSessionReq
	chCloseSession    chan *session
	chAPISessionsList chan serverAPISessionsListReq
	chAPISessionsGet  chan serverAPISessionsGetReq
	chAPISessionsKick chan serverAPISessionsKickReq
	done              chan struct{}
}

// Initialize initializes the server.
func (s *Server) Initialize() error {
	ctx, ctxCancel := context.WithCancel(context.Background())

	s.ctx = ctx
	s.ctxCancel = ctxCancel
	s.sessions = make(map[*session]struct{})
	s.chListenError = make(chan error)
	s.chNewSession = make(chan newSessionReq)
	s.chCloseSession = make(chan *session)
	s.chAPISessionsList = make(chan serverAPISessionsListReq)
	s.chAPISessionsGet = make(chan serverAPISessionsGetReq)
	s.chAPISessionsKick = make(chan serverAPISessionsKickReq)
	s.done = make(chan struct{})

	s.loader = &certloader.CertLoader{
		CertPath:  s.ServerCert,
		KeyPath:   s.ServerKey,
		AllowAuto: true,
		Parent:    s,
	}
	err := s.loader.Initialize()
	if err != nil {
		ctxCancel()
		return err
	}

	// The HTTP/3 listener does not reuse the HTTP/2 certificate automatically:
	// WebTransport certificate pinning (serverCertificateHashes) only accepts
	// ECDSA certificates valid for at most 14 days, so by default ("auto") the
	// HTTP/3 server generates a short-lived certificate and its fingerprint is
	// advertised through HTTP/2. Users that need a specific certificate on
	// HTTP/3 (for instance native clients validating it) can set
	// HTTP3ServerKey/HTTP3ServerCert to a key/certificate pair.
	var getCertificateHTTP3 func(*tls.ClientHelloInfo) (*tls.Certificate, error)
	http3KeyAuto := s.HTTP3ServerKey == "" || s.HTTP3ServerKey == "auto"
	http3CertAuto := s.HTTP3ServerCert == "" || s.HTTP3ServerCert == "auto"
	if http3KeyAuto != http3CertAuto {
		s.loader.Close()
		ctxCancel()
		return fmt.Errorf("'moqHTTP3ServerKey' and 'moqHTTP3ServerCert' must both be set to 'auto' " +
			"or both point to a key/certificate pair")
	}
	if !http3KeyAuto {
		s.loaderHTTP3 = &certloader.CertLoader{
			CertPath: s.HTTP3ServerCert,
			KeyPath:  s.HTTP3ServerKey,
			Parent:   s,
		}
		err = s.loaderHTTP3.Initialize()
		if err != nil {
			s.loader.Close()
			ctxCancel()
			return err
		}
		getCertificateHTTP3 = s.loaderHTTP3.GetCertificate
	}

	s.httpServer = &httpServer{
		http2Address:        s.HTTP2Address,
		http3Address:        s.HTTP3Address,
		getCertificate:      s.loader.GetCertificate,
		getCertificateHTTP3: getCertificateHTTP3,
		allowOrigins:        s.AllowOrigins,
		trustedProxies:      s.TrustedProxies,
		udpReadBufferSize:   s.UDPReadBufferSize,
		udpWriteBufferSize:  s.UDPWriteBufferSize,
		udpMaxPayloadSize:   s.UDPMaxPayloadSize,
		readTimeout:         s.ReadTimeout,
		writeTimeout:        s.WriteTimeout,
		pathManager:         s.PathManager,
		parent:              s,
	}
	err = s.httpServer.initialize()
	if err != nil {
		ctxCancel()
		s.httpServer.close()
		if s.loaderHTTP3 != nil {
			s.loaderHTTP3.Close()
		}
		s.loader.Close()
		return err
	}

	s.nativeListener = &nativeListener{
		address:            s.QUICAddress,
		getCertificate:     s.loader.GetCertificate,
		udpReadBufferSize:  s.UDPReadBufferSize,
		udpWriteBufferSize: s.UDPWriteBufferSize,
		udpMaxPayloadSize:  s.UDPMaxPayloadSize,
		parent:             s,
	}
	err = s.nativeListener.initialize()
	if err != nil {
		ctxCancel()
		s.httpServer.close()
		if s.loaderHTTP3 != nil {
			s.loaderHTTP3.Close()
		}
		s.loader.Close()
		return err
	}

	s.Log(logger.Info,
		"started with listeners on %s (TCP/HTTP2), %s (UDP/HTTP3), %s (UDP/QUIC)",
		s.HTTP2Address,
		s.HTTP3Address,
		s.QUICAddress)

	go s.run()

	if !interfaceIsEmpty(s.Metrics) {
		s.Metrics.SetMoQServer(s)
	}

	return nil
}

// HTTPHandlerForWebTransport returns the MoQ pages and HTTP endpoints, using listener's
// certificate for fingerprint requests. Call this on an initialized MoQ server and
// initialize listener before serving requests.
func (s *Server) HTTPHandlerForWebTransport(listener *httpp3.Server) http.Handler {
	return httpp.WithOrigins(s.httpServer.http2Handler(listener), s.AllowOrigins)
}

// HTTP3Handler returns the MoQ WebTransport CONNECT handler. Call this on an initialized
// MoQ server and install the handler before initializing listener with WebTransport
// enabled. Pass the original HTTP/3 response writer through unchanged.
func (s *Server) HTTP3Handler(listener *httpp3.Server) http.Handler {
	return s.httpServer.http3Handler(listener)
}

// Log implements logger.Writer.
func (s *Server) Log(level logger.Level, format string, args ...any) {
	s.Parent.Log(level, "[MoQ] "+format, args...)
}

// Close closes the server.
func (s *Server) Close() {
	s.Log(logger.Info, "closing")

	if !interfaceIsEmpty(s.Metrics) {
		s.Metrics.SetMoQServer(nil)
	}

	s.ctxCancel()
	<-s.done

	s.Log(logger.Debug, "closed")
}

func (s *Server) run() {
	defer close(s.done)

	var wg sync.WaitGroup

outer:
	for {
		select {
		case err := <-s.chListenError:
			s.Log(logger.Error, "%s", err)
			s.Parent.OnFatalError(s.ctx, err)
			break outer

		case req := <-s.chNewSession:
			sx := &session{
				version:      req.version,
				quicConn:     req.quicConn,
				wtSession:    req.wtSession,
				wg:           &wg,
				pathName:     req.pathName,
				query:        req.query,
				userAgent:    req.userAgent,
				readTimeout:  s.ReadTimeout,
				writeTimeout: s.WriteTimeout,
				pathManager:  s.PathManager,
				parent:       s,
			}
			sx.initialize()
			s.sessions[sx] = struct{}{}
			req.res <- newSessionRes{sx: sx}

		case sx := <-s.chCloseSession:
			delete(s.sessions, sx)

		case req := <-s.chAPISessionsList:
			data := &defs.APIMoQSessionList{
				Items: []defs.APIMoQSession{},
			}
			for sx := range s.sessions {
				data.Items = append(data.Items, sx.apiItem())
			}
			req.res <- serverAPISessionsListRes{data: data}

		case req := <-s.chAPISessionsGet:
			var found *session
			for sx := range s.sessions {
				if sx.uuid == req.uuid {
					found = sx
					break
				}
			}
			if found == nil {
				req.res <- serverAPISessionsGetRes{err: ErrSessionNotFound}
			} else {
				item := found.apiItem()
				req.res <- serverAPISessionsGetRes{data: &item}
			}

		case req := <-s.chAPISessionsKick:
			var found *session
			for sx := range s.sessions {
				if sx.uuid == req.uuid {
					found = sx
					break
				}
			}
			if found == nil {
				req.res <- serverAPISessionsKickRes{err: ErrSessionNotFound}
			} else {
				found.Close()
				req.res <- serverAPISessionsKickRes{}
			}

		case <-s.ctx.Done():
			break outer
		}
	}

	s.ctxCancel()

	// close sessions before closing packet listeners
	for sx := range s.sessions {
		sx.Close()
	}

	if s.nativeListener != nil {
		s.nativeListener.close()
	}

	s.httpServer.close()

	if s.loaderHTTP3 != nil {
		s.loaderHTTP3.Close()
	}

	if s.loader != nil {
		s.loader.Close()
	}

	wg.Wait()
}

func (s *Server) onListenError(ctx context.Context, err error) {
	select {
	case s.chListenError <- err:
	case <-ctx.Done():
	case <-s.ctx.Done():
	}
}

func (s *Server) newSession(req newSessionReq) newSessionRes {
	req.res = make(chan newSessionRes)

	select {
	case s.chNewSession <- req:
		return <-req.res
	case <-s.ctx.Done():
		return newSessionRes{err: fmt.Errorf("terminated")}
	}
}

// closeSession is called by session.
func (s *Server) closeSession(sx *session) {
	select {
	case s.chCloseSession <- sx:
	case <-s.ctx.Done():
	}
}

// APISessionsList implements defs.APIMoQServer.
func (s *Server) APISessionsList() (*defs.APIMoQSessionList, error) {
	req := serverAPISessionsListReq{
		res: make(chan serverAPISessionsListRes),
	}
	select {
	case s.chAPISessionsList <- req:
		res := <-req.res
		return res.data, nil
	case <-s.ctx.Done():
		return nil, fmt.Errorf("terminated")
	}
}

// APISessionsGet implements defs.APIMoQServer.
func (s *Server) APISessionsGet(id uuid.UUID) (*defs.APIMoQSession, error) {
	req := serverAPISessionsGetReq{
		uuid: id,
		res:  make(chan serverAPISessionsGetRes),
	}
	select {
	case s.chAPISessionsGet <- req:
		res := <-req.res
		return res.data, res.err
	case <-s.ctx.Done():
		return nil, fmt.Errorf("terminated")
	}
}

// APISessionsKick implements defs.APIMoQServer.
func (s *Server) APISessionsKick(id uuid.UUID) error {
	req := serverAPISessionsKickReq{
		uuid: id,
		res:  make(chan serverAPISessionsKickRes),
	}
	select {
	case s.chAPISessionsKick <- req:
		res := <-req.res
		return res.err
	case <-s.ctx.Done():
		return fmt.Errorf("terminated")
	}
}
