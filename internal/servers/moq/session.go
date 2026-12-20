package moq

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/google/uuid"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/webtransport-go"
	"golang.org/x/sync/errgroup"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/moq"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/catalog"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/conn"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/controlmessage"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/moqerrors"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/rawconn"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/reorderer"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
	"github.com/bluenviron/mediamtx/internal/stream"
)

const (
	maxDriftBetweenTracksAndCatalog = 5 * time.Second
	maxDriftBetweenDataAndPublish   = 5 * time.Second
	maxParkedSubGroups              = 100
)

func findAuthorizationToken(parameters []parameter.Parameter) *parameter.AuthorizationToken {
	for _, pa := range parameters {
		if auth, ok := pa.(*parameter.AuthorizationToken); ok {
			return auth
		}
	}
	return nil
}

func credentialsFromAuthorizationToken(authorization *parameter.AuthorizationToken) *auth.Credentials {
	if authorization != nil {
		if s, ok := strings.CutPrefix(string(authorization.TokenValue), "Basic "); ok {
			decoded, err := base64.StdEncoding.DecodeString(s)
			if err != nil {
				return &auth.Credentials{}
			}
			var user, pass string
			user, pass, ok = strings.Cut(string(decoded), ":")
			if !ok {
				return &auth.Credentials{}
			}
			return &auth.Credentials{
				User: user,
				Pass: pass,
			}
		}

		if s, ok := strings.CutPrefix(string(authorization.TokenValue), "Bearer "); ok {
			return &auth.Credentials{
				Token: s,
			}
		}
	}

	return &auth.Credentials{}
}

func isCatalogTrack(name string) bool {
	return name == "catalog" || name == ".catalog"
}

func setupStreamClosedCode(ver version.Version) moqerrors.Code {
	if ver >= version.Draft23 {
		return moqerrors.CodeClosedControlStream
	}
	return moqerrors.CodeProtocolViolation
}

type subGroupHandleFunc func(h subgroup.Header, objs subgroup.Objects) error

type sessionParent interface {
	closeSession(sx *session)
	logger.Writer
}

type session struct {
	quicConn     *quic.Conn
	wtSession    *webtransport.Session
	version      version.Version
	wg           *sync.WaitGroup
	pathName     string
	query        string
	userAgent    string
	readTimeout  conf.Duration
	writeTimeout conf.Duration
	pathManager  serverPathManager
	parent       sessionParent

	conn                 *conn.Conn
	ctx                  context.Context
	ctxCancel            context.CancelFunc
	created              time.Time
	uuid                 uuid.UUID
	mutex                sync.Mutex
	state                defs.APIMoQSessionState
	path                 defs.Path
	user                 string
	expiresAt            *time.Time
	stream               *stream.Stream
	outboundSetupTracks  []moq.FromStreamSetupTrackFunc
	inboundSetupTracks   map[string]moq.ToStreamSetupTrackFunc
	inboundOrchestrator  *reorderer.Orchestrator
	subGroupHandlers     map[uint64]subGroupHandleFunc
	parkedSubGroupsCount int
	parkedSubGroups      map[uint64][]chan subGroupHandleFunc

	inboundBytes  atomic.Uint64
	outboundBytes atomic.Uint64

	setupReceived    chan struct{}
	catalogProcessed chan struct{}
	done             chan struct{}
}

func (s *session) initialize() {
	if s.quicConn != nil {
		s.conn = &conn.Conn{Raw: &rawconn.QUIC{Conn: s.quicConn}, Server: true, Log: s, Version: s.version}
	} else {
		s.conn = &conn.Conn{Raw: &rawconn.WebTransport{Session: s.wtSession}, Server: true, Log: s, Version: s.version}
	}

	s.ctx, s.ctxCancel = context.WithCancel(context.Background())
	s.created = time.Now()
	s.uuid = uuid.New()
	s.state = defs.APIMoQSessionStateIdle

	s.subGroupHandlers = make(map[uint64]subGroupHandleFunc)
	s.parkedSubGroups = make(map[uint64][]chan subGroupHandleFunc)
	s.setupReceived = make(chan struct{})
	s.catalogProcessed = make(chan struct{})
	s.done = make(chan struct{})

	s.Log(logger.Info, "created by %s", s.conn.RemoteAddr())

	s.wg.Add(1)
	go s.run()
}

// Log implements logger.Writer.
func (s *session) Log(level logger.Level, format string, args ...any) {
	id := hex.EncodeToString(s.uuid[:4])
	s.parent.Log(level, "[session %v] "+format, append([]any{id}, args...)...)
}

// Close implements defs.Reader.
func (s *session) Close() {
	s.ctxCancel()
}

func (s *session) run() {
	defer s.wg.Done()
	defer close(s.done)

	err := s.runInner()

	switch s.state {
	case defs.APIMoQSessionStatePublish:
		if s.path != nil {
			s.path.RemovePublisher(defs.PathRemovePublisherReq{Author: s})
		}

	case defs.APIMoQSessionStateRead:
		if s.path != nil {
			s.path.RemoveReader(defs.PathRemoveReaderReq{Author: s})
		}
	}

	s.ctxCancel()

	s.parent.closeSession(s)

	s.Log(logger.Info, "closed: %v", err)
}

func (s *session) runInner() error {
	errGroup, errGroupCtx := errgroup.WithContext(context.Background())

	errGroup.Go(func() error {
		select {
		case <-s.ctx.Done():
			return fmt.Errorf("terminated")
		case <-errGroupCtx.Done():
			return fmt.Errorf("terminated")
		}
	})

	errGroup.Go(func() error {
		<-errGroupCtx.Done()

		var code moqerrors.Code
		if err, ok := errors.AsType[*moqerrors.CodedError](context.Cause(errGroupCtx)); ok {
			code = err.Code
		}

		s.conn.CloseWithError(uint64(code), "")

		return errors.New("terminated")
	})

	errGroup.Go(func() error {
		return s.writeSetup(errGroupCtx, errGroup)
	})

	return errGroup.Wait()
}

func (s *session) writeSetup(errGroupCtx context.Context, errGroup *errgroup.Group) error {
	wstream, err := s.conn.OpenUniStreamSync(context.Background())
	if err != nil {
		return err
	}

	wstream.SetWriteDeadline(time.Now().Add(time.Duration(s.writeTimeout))) //nolint:errcheck
	err = wstream.WriteMessage(&controlmessage.Setup{})
	if err != nil {
		return &moqerrors.CodedError{
			Code: setupStreamClosedCode(s.version),
			Err:  fmt.Errorf("outbound SETUP stream closed: %w", err),
		}
	}

	errGroup.Go(func() error {
		select {
		case <-wstream.Context().Done():
			return &moqerrors.CodedError{
				Code: setupStreamClosedCode(s.version),
				Err:  errors.New("outbound SETUP stream closed"),
			}
		case <-errGroupCtx.Done():
			return nil
		}
	})

	errGroup.Go(func() error {
		return s.runUniStreamAcceptor(errGroupCtx, errGroup)
	})

	errGroup.Go(func() error {
		return s.runBidiStreamAcceptor(errGroupCtx, errGroup)
	})

	return nil
}

func (s *session) runUniStreamAcceptor(errGroupCtx context.Context, errGroup *errgroup.Group) error {
	for {
		stream, err := s.conn.AcceptUniStream(context.Background())
		if err != nil {
			return fmt.Errorf("AcceptUniStream returned: %w", err)
		}

		errGroup.Go(func() error {
			return s.runUniStream(errGroupCtx, errGroup, stream)
		})
	}
}

func (s *session) runBidiStreamAcceptor(errGroupCtx context.Context, errGroup *errgroup.Group) error {
	for {
		stream, err := s.conn.AcceptStream(context.Background())
		if err != nil {
			return fmt.Errorf("AcceptStream returned: %w", err)
		}

		errGroup.Go(func() error {
			return s.runBidiStream(errGroupCtx, errGroup, stream)
		})
	}
}

func (s *session) runUniStream(
	errGroupCtx context.Context,
	errGroup *errgroup.Group,
	stream *conn.IncomingUniStream,
) error {
	stream.SetReadDeadline(time.Now().Add(time.Duration(s.readTimeout))) //nolint:errcheck
	isSubGroup, err := stream.IsSubGroup()
	if err != nil {
		return err
	}

	if isSubGroup {
		return s.onUniSubGroup(errGroupCtx, stream)
	}

	return s.onUniMessage(errGroup, stream)
}

func (s *session) onUniSubGroup(errGroupCtx context.Context, r *conn.IncomingUniStream) error {
	h, err := r.ReadSubGroupHeader()
	if err != nil {
		return err
	}

	handler, err := s.waitSubGroupHandler(errGroupCtx, h.TrackAlias)
	if err != nil {
		return err
	}

	r.SetReadDeadline(time.Now().Add(time.Duration(s.readTimeout))) //nolint:errcheck
	objs, err := r.ReadSubGroupObjects(h)
	if err != nil {
		return err
	}

	for _, obj := range objs {
		s.inboundBytes.Add(uint64(len(obj.Payload)))
	}

	err = handler(h, objs)
	if err != nil {
		return err
	}

	r.SetReadDeadline(time.Now().Add(time.Duration(s.readTimeout))) //nolint:errcheck
	r.Drain()                                                       //nolint:errcheck

	return nil
}

func (s *session) onUniMessage(errGroup *errgroup.Group, stream *conn.IncomingUniStream) error {
	msg, err := stream.ReadMessage()
	if err != nil {
		return err
	}

	switch m := msg.(type) {
	case *controlmessage.Setup:
		return s.processSetupMessage(errGroup, stream, m)

	default:
		return fmt.Errorf("unsupported stream type: %T", msg)
	}
}

func (s *session) transport() defs.APIMoQSessionTransport {
	if s.conn.IsQUIC() {
		return defs.APIMoQSessionTransportQUIC
	}

	return defs.APIMoQSessionTransportWebTransport
}

func (s *session) processSetupMessage(
	errGroup *errgroup.Group,
	stream *conn.IncomingUniStream,
	m *controlmessage.Setup,
) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	switch s.transport() {
	case defs.APIMoQSessionTransportWebTransport:
		if m.Path != "" {
			return fmt.Errorf("received PATH setup option over WebTransport")
		}
		if m.Authority != "" {
			return fmt.Errorf("received AUTHORITY setup option over WebTransport")
		}

	case defs.APIMoQSessionTransportQUIC:
		if s.pathName == "" {
			pathWithQuery := m.Path
			if pathWithQuery == "" {
				return fmt.Errorf("missing PATH setup option")
			}

			u, err := url.ParseRequestURI(pathWithQuery)
			if err != nil {
				return fmt.Errorf("invalid PATH setup option: %w", err)
			}

			pathName := strings.Trim(u.Path, "/")
			if pathName == "" {
				return fmt.Errorf("invalid PATH setup option: empty path")
			}

			s.pathName = pathName
			s.query = u.RawQuery
		}
	}

	select {
	case <-s.setupReceived:
		return fmt.Errorf("SETUP stream is already present")
	default:
		close(s.setupReceived)
	}

	errGroup.Go(func() error {
		stream.SetReadDeadline(time.Time{}) //nolint:errcheck
		stream.Drain()                      //nolint:errcheck
		return &moqerrors.CodedError{
			Code: setupStreamClosedCode(s.version),
			Err:  errors.New("inbound SETUP stream closed"),
		}
	})

	return nil
}

func (s *session) runBidiStream(
	errGroupCtx context.Context,
	errGroup *errgroup.Group,
	wstream *conn.ControlStream,
) error {
	select {
	case <-s.setupReceived:
	case <-errGroupCtx.Done():
		return fmt.Errorf("terminated")
	}

	wstream.SetReadDeadline(time.Now().Add(time.Duration(s.readTimeout))) //nolint:errcheck
	msg, err := wstream.ReadMessage()
	if err != nil {
		return err
	}

	switch m := msg.(type) {
	case *controlmessage.Subscribe:
		if isCatalogTrack(m.TrackName) {
			return s.onSubscribeCatalog(errGroupCtx, errGroup, wstream, m)
		}

		return s.onSubscribeTrack(errGroupCtx, errGroup, wstream, m)

	case *controlmessage.Publish:
		if isCatalogTrack(m.TrackName) {
			return s.onPublishCatalog(errGroupCtx, errGroup, wstream, m)
		}

		return s.onPublishTrack(errGroupCtx, wstream, m)

	case *controlmessage.PublishNamespace, *controlmessage.TrackStatus, *controlmessage.Fetch,
		*controlmessage.SubscribeNamespace, *controlmessage.SubscribeTracks:
		return s.rejectRequest(wstream, controlmessage.RequestErrorCodeNotSupported, errors.New("not supported"))

	default:
		return fmt.Errorf("unsupported message type: %T", msg)
	}
}

func (s *session) getPathNameAndQuery() (string, string) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	return s.pathName, s.query
}

// rejectRequest refuses a request and releases its stream, without closing the session.
func (s *session) rejectRequest(
	wstream *conn.ControlStream,
	code controlmessage.RequestErrorCode,
	reason error,
) error {
	wstream.SetWriteDeadline(time.Now().Add(time.Duration(s.writeTimeout))) //nolint:errcheck
	err := wstream.WriteMessage(&controlmessage.RequestError{
		Code:   code,
		Reason: reason.Error(),
	})
	if err != nil {
		return err
	}

	err = wstream.Close()
	if err != nil {
		return err
	}

	wstream.SetReadDeadline(time.Now().Add(time.Duration(s.readTimeout))) //nolint:errcheck
	wstream.Drain()                                                       //nolint:errcheck

	return nil
}

func (s *session) onSubscribeCatalog(
	errGroupCtx context.Context,
	errGroup *errgroup.Group,
	wstream *conn.ControlStream,
	m *controlmessage.Subscribe,
) error {
	s.mutex.Lock()
	if s.state != defs.APIMoQSessionStateIdle {
		s.mutex.Unlock()
		return fmt.Errorf("unexpected SUBSCRIBE in state %s", s.state)
	}
	s.state = defs.APIMoQSessionStateRead
	s.mutex.Unlock()

	pathName, query := s.getPathNameAndQuery()

	remoteHost, _, _ := net.SplitHostPort(s.conn.RemoteAddr().String())
	addRes, err := s.pathManager.AddReader(defs.PathAddReaderReq{
		Author: s,
		AccessRequest: defs.PathAccessRequest{
			Name:                 pathName,
			Query:                query,
			Proto:                auth.ProtocolMoQ,
			ID:                   &s.uuid,
			Credentials:          credentialsFromAuthorizationToken(findAuthorizationToken(m.Parameters)),
			IP:                   net.ParseIP(remoteHost),
			UserAgent:            s.userAgent,
			EnableAskCredentials: false,
		},
	})
	if err != nil {
		var code controlmessage.RequestErrorCode
		if _, ok := errors.AsType[*auth.Error](err); ok {
			code = controlmessage.RequestErrorCodeUnauthorized
		} else if _, ok = errors.AsType[*defs.PathNoStreamAvailableError](err); ok {
			code = controlmessage.RequestErrorCodeDoesNotExist
		} else {
			code = controlmessage.RequestErrorCodeNotSupported
		}

		writeErr := s.rejectRequest(wstream, code, err)
		if writeErr != nil {
			return writeErr
		}

		return err
	}

	if addRes.AuthRes.ExpiresAt != nil {
		errGroup.Go(func() error {
			select {
			case <-time.After(time.Until(*addRes.AuthRes.ExpiresAt)):
				return fmt.Errorf("session expired")
			case <-errGroupCtx.Done():
				return nil
			}
		})
	}

	cat, outboundSetupTracks, err := moq.FromStream(addRes.Stream.OrigDesc)
	if err != nil {
		addRes.Path.RemoveReader(defs.PathRemoveReaderReq{Author: s})
		return err
	}

	s.mutex.Lock()
	s.path = addRes.Path
	s.user = addRes.AuthRes.User
	s.stream = addRes.Stream
	s.outboundSetupTracks = outboundSetupTracks
	s.expiresAt = addRes.AuthRes.ExpiresAt
	s.mutex.Unlock()

	s.Log(logger.Info, "is reading from path %s", pathName)

	wstream.SetWriteDeadline(time.Now().Add(time.Duration(s.writeTimeout))) //nolint:errcheck
	err = wstream.WriteMessage(&controlmessage.SubscribeOk{TrackAlias: m.RequestID})
	if err != nil {
		return err
	}

	enc, err := json.Marshal(cat)
	if err != nil {
		return err
	}

	dataWStream, err := s.conn.OpenUniStreamSync(context.Background())
	if err != nil {
		return err
	}

	dataWStream.SetWriteDeadline(time.Now().Add(time.Duration(s.writeTimeout))) //nolint:errcheck
	err = dataWStream.WriteSubGroup(
		subgroup.Header{
			HasProperties: false,
			IsFirstObject: true,
			TrackAlias:    m.RequestID,
			GroupID:       0,
		},
		subgroup.Objects{{
			Payload: enc,
		}},
	)
	if err != nil {
		dataWStream.Close() //nolint:errcheck
		return err
	}

	err = dataWStream.Close()
	if err != nil {
		return err
	}

	wstream.SetWriteDeadline(time.Now().Add(time.Duration(s.writeTimeout))) //nolint:errcheck
	err = wstream.WriteMessage(&controlmessage.PublishDone{
		StatusCode:  controlmessage.PublishDoneStatusTrackEnded,
		StreamCount: 1,
	})
	if err != nil {
		return err
	}

	err = wstream.Close()
	if err != nil {
		return err
	}

	wstream.SetReadDeadline(time.Now().Add(time.Duration(s.readTimeout))) //nolint:errcheck
	wstream.Drain()                                                       //nolint:errcheck

	return nil
}

func (s *session) onSubscribeTrack(
	errGroupCtx context.Context,
	errGroup *errgroup.Group,
	wstream *conn.ControlStream,
	m *controlmessage.Subscribe,
) error {
	trackID, err := strconv.Atoi(m.TrackName)
	if err != nil || trackID < 0 {
		return fmt.Errorf("invalid track name: %s", m.TrackName)
	}

	err = func() error {
		s.mutex.Lock()
		defer s.mutex.Unlock()

		if s.state != defs.APIMoQSessionStateRead {
			return fmt.Errorf("unexpected SUBSCRIBE in state %s", s.state)
		}

		if s.stream == nil {
			return fmt.Errorf("stream not ready")
		}

		if trackID >= len(s.outboundSetupTracks) {
			return fmt.Errorf("track index %d out of range", trackID)
		}

		return nil
	}()
	if err != nil {
		return err
	}

	r := &stream.Reader{Parent: s}

	groupID := uint64(0)

	writeData := func(payload []byte, pts int64) error {
		wstream, err2 := s.conn.OpenUniStreamSync(context.Background())
		if err2 != nil {
			return err2
		}
		defer wstream.Close() //nolint:errcheck

		h := subgroup.Header{
			HasProperties: true,
			IsFirstObject: true,
			TrackAlias:    m.RequestID,
			GroupID:       groupID,
		}

		objs := subgroup.Objects{{
			Properties: property.Properties{
				new(property.Timestamp(pts)),
			},
			Payload: payload,
		}}
		groupID++

		wstream.SetWriteDeadline(time.Now().Add(time.Duration(s.writeTimeout))) //nolint:errcheck
		err2 = wstream.WriteSubGroup(h, objs)
		if err2 == nil {
			s.outboundBytes.Add(uint64(len(payload)))
		}
		return err2
	}

	setupTrack := s.outboundSetupTracks[trackID]

	clockRate := setupTrack(r, writeData)

	s.stream.AddReader(r)
	defer s.stream.RemoveReader(r)

	wstream.SetWriteDeadline(time.Now().Add(time.Duration(s.writeTimeout))) //nolint:errcheck
	err = wstream.WriteMessage(&controlmessage.SubscribeOk{
		TrackAlias:      m.RequestID,
		TrackProperties: property.Properties{new(property.Timescale(clockRate))},
	})
	if err != nil {
		return err
	}

	errGroup.Go(func() error {
		wstream.SetReadDeadline(time.Time{}) //nolint:errcheck
		wstream.Drain()                      //nolint:errcheck
		return nil
	})

	select {
	case err = <-r.Error():
		return err

	case <-wstream.Context().Done(): // peer sent a STOP_SENDING
		// tear down the session in case the client unsubscribes from a track.
		// For the moment we do not support unsubscribing.
		// this is a MediaMTX policy, not backed by the specification.
		return fmt.Errorf("SUBSCRIBE track stream closed")

	case <-errGroupCtx.Done():
		return fmt.Errorf("terminated")
	}
}

func (s *session) onPublishCatalog(
	errGroupCtx context.Context,
	errGroup *errgroup.Group,
	wstream *conn.ControlStream,
	m *controlmessage.Publish,
) error {
	s.mutex.Lock()
	if s.state != defs.APIMoQSessionStateIdle {
		s.mutex.Unlock()
		return fmt.Errorf("unexpected PUBLISH in state %s", s.state)
	}
	s.state = defs.APIMoQSessionStatePublish
	s.mutex.Unlock()

	pathName, query := s.getPathNameAndQuery()

	catalogCh := make(chan subgroup.Objects)
	var catalogAccepted atomic.Bool

	s.mutex.Lock()
	s.setSubGroupHandler(errGroupCtx, m.TrackAlias, func(_ subgroup.Header, objs subgroup.Objects) error {
		if !catalogAccepted.CompareAndSwap(false, true) {
			return fmt.Errorf("catalog already received")
		}

		select {
		case catalogCh <- objs:
		case <-errGroupCtx.Done():
		}

		return nil
	})
	s.mutex.Unlock()

	select {
	case objs := <-catalogCh:
		var cat catalog.Catalog
		err := cat.Unmarshal(objs[0].Payload)
		if err != nil {
			writeErr := s.rejectRequest(wstream, controlmessage.RequestErrorCodeUninterested, err)
			if writeErr != nil {
				return writeErr
			}

			return err
		}

		var subStream *stream.SubStream

		medias, inboundSetupTracks, err := moq.ToStream(&cat, &subStream)
		if err != nil {
			writeErr := s.rejectRequest(wstream, controlmessage.RequestErrorCodeUninterested, err)
			if writeErr != nil {
				return writeErr
			}

			return err
		}

		s.inboundOrchestrator = &reorderer.Orchestrator{Parent: s}
		s.inboundOrchestrator.Initialize()

		s.inboundSetupTracks = inboundSetupTracks

		remoteHost, _, _ := net.SplitHostPort(s.conn.RemoteAddr().String())
		addRes, err := s.pathManager.AddPublisher(defs.PathAddPublisherReq{
			Author:        s,
			Desc:          &description.Session{Medias: medias},
			UseRTPPackets: false,
			ReplaceNTP:    true,
			AccessRequest: defs.PathAccessRequest{
				Name:                 pathName,
				Query:                query,
				Publish:              true,
				Proto:                auth.ProtocolMoQ,
				ID:                   &s.uuid,
				Credentials:          credentialsFromAuthorizationToken(findAuthorizationToken(m.Parameters)),
				IP:                   net.ParseIP(remoteHost),
				UserAgent:            s.userAgent,
				EnableAskCredentials: false,
			},
		})
		if err != nil {
			var code controlmessage.RequestErrorCode
			if _, ok := errors.AsType[*auth.Error](err); ok {
				code = controlmessage.RequestErrorCodeUnauthorized
			} else {
				code = controlmessage.RequestErrorCodeUninterested
			}

			writeErr := s.rejectRequest(wstream, code, err)
			if writeErr != nil {
				return writeErr
			}

			return err
		}

		if addRes.AuthRes.ExpiresAt != nil {
			errGroup.Go(func() error {
				select {
				case <-time.After(time.Until(*addRes.AuthRes.ExpiresAt)):
					return fmt.Errorf("session expired")
				case <-errGroupCtx.Done():
					return nil
				}
			})
		}

		s.mutex.Lock()
		s.path = addRes.Path
		s.user = addRes.AuthRes.User
		s.expiresAt = addRes.AuthRes.ExpiresAt
		s.mutex.Unlock()

		subStream = addRes.SubStream

		close(s.catalogProcessed)

	case <-time.After(time.Duration(s.readTimeout)):
		return fmt.Errorf("timed out while waiting for catalog data")

	case <-errGroupCtx.Done():
		return fmt.Errorf("terminated")
	}

	var ack controlmessage.Message
	if s.conn.Version == version.Draft17 {
		ack = &controlmessage.PublishOk{}
	} else {
		ack = &controlmessage.RequestOk{}
	}

	wstream.SetWriteDeadline(time.Now().Add(time.Duration(s.writeTimeout))) //nolint:errcheck
	err := wstream.WriteMessage(ack)
	if err != nil {
		return err
	}

	wstream.SetReadDeadline(time.Time{}) //nolint:errcheck
	wstream.Drain()                      //nolint:errcheck
	wstream.Close()                      //nolint:errcheck

	return fmt.Errorf("PUBLISH catalog stream closed")
}

func (s *session) onPublishTrack(
	errGroupCtx context.Context,
	wstream *conn.ControlStream,
	m *controlmessage.Publish,
) error {
	s.mutex.Lock()
	if s.state != defs.APIMoQSessionStatePublish {
		s.mutex.Unlock()
		return fmt.Errorf("unexpected PUBLISH in state %s", s.state)
	}
	s.mutex.Unlock()

	select {
	case <-s.catalogProcessed:

	case <-time.After(maxDriftBetweenTracksAndCatalog):
		return fmt.Errorf("timed out waiting for catalog")

	case <-errGroupCtx.Done():
		return fmt.Errorf("terminated")
	}

	s.mutex.Lock()

	setupTrack, ok := s.inboundSetupTracks[m.TrackName]
	if !ok {
		s.mutex.Unlock()
		err := fmt.Errorf("unknown or already published track %q", m.TrackName)

		writeErr := s.rejectRequest(wstream, controlmessage.RequestErrorCodeUninterested, err)
		if writeErr != nil {
			return writeErr
		}

		return err
	}

	if _, ok = s.subGroupHandlers[m.TrackAlias]; ok {
		s.mutex.Unlock()
		return &moqerrors.CodedError{
			Code: moqerrors.CodeDuplicateTrackAlias,
			Err:  fmt.Errorf("track alias %d already in use", m.TrackAlias),
		}
	}

	writeObjects, err := setupTrack(m.TrackProperties)
	if err != nil {
		s.mutex.Unlock()

		writeErr := s.rejectRequest(wstream, controlmessage.RequestErrorCodeUninterested, err)
		if writeErr != nil {
			return writeErr
		}

		return err
	}

	track := &inboundTrack{
		writeObjects: writeObjects,
		orchestrator: s.inboundOrchestrator,
	}
	track.initialize()

	delete(s.inboundSetupTracks, m.TrackName)

	s.setSubGroupHandler(errGroupCtx, m.TrackAlias, func(h subgroup.Header, objs subgroup.Objects) error {
		return track.push(h, objs)
	})

	s.mutex.Unlock()

	var ack controlmessage.Message
	if s.conn.Version == version.Draft17 {
		ack = &controlmessage.PublishOk{}
	} else {
		ack = &controlmessage.RequestOk{}
	}

	wstream.SetWriteDeadline(time.Now().Add(time.Duration(s.writeTimeout))) //nolint:errcheck
	err = wstream.WriteMessage(ack)
	if err != nil {
		return err
	}

	wstream.SetReadDeadline(time.Time{}) //nolint:errcheck
	wstream.Drain()                      //nolint:errcheck
	wstream.Close()                      //nolint:errcheck

	return fmt.Errorf("PUBLISH track stream closed")
}

func (s *session) setSubGroupHandler(errGroupCtx context.Context, trackAlias uint64, cb subGroupHandleFunc) {
	s.subGroupHandlers[trackAlias] = cb

	parked := s.parkedSubGroups[trackAlias]

	for _, el := range parked {
		select {
		case el <- cb:
		case <-errGroupCtx.Done():
			return
		}
	}

	s.parkedSubGroupsCount -= len(parked)

	delete(s.parkedSubGroups, trackAlias)
}

func (s *session) waitSubGroupHandler(errGroupCtx context.Context, trackAlias uint64) (subGroupHandleFunc, error) {
	s.mutex.Lock()

	handler, ok := s.subGroupHandlers[trackAlias]
	if ok {
		s.mutex.Unlock()
		return handler, nil
	}

	if s.parkedSubGroupsCount >= maxParkedSubGroups {
		s.mutex.Unlock()
		return nil, fmt.Errorf("too many parked subgroups")
	}

	s.parkedSubGroupsCount++

	handlerCh := make(chan subGroupHandleFunc)
	s.parkedSubGroups[trackAlias] = append(s.parkedSubGroups[trackAlias], handlerCh)

	s.mutex.Unlock()

	select {
	case handler = <-handlerCh:
		return handler, nil

	case <-time.After(maxDriftBetweenDataAndPublish):
		return nil, fmt.Errorf("max drift between data and PUBLISH exceeded")

	case <-errGroupCtx.Done():
		return nil, fmt.Errorf("terminated")
	}
}

func (s *session) apiItem() defs.APIMoQSession {
	s.mutex.Lock()
	state := s.state
	pathName := s.pathName
	query := s.query
	user := s.user
	expiresAt := s.expiresAt
	s.mutex.Unlock()

	return defs.APIMoQSession{
		ID:            s.uuid,
		Created:       s.created,
		RemoteAddr:    s.conn.RemoteAddr().String(),
		State:         state,
		Path:          pathName,
		Query:         query,
		User:          user,
		ExpiresAt:     expiresAt,
		UserAgent:     s.userAgent,
		Transport:     s.transport(),
		Version:       defs.APIMoQVersion(s.conn.Version.String()),
		InboundBytes:  s.inboundBytes.Load(),
		OutboundBytes: s.outboundBytes.Load(),
	}
}

// APIReaderDescribe implements defs.Reader.
func (s *session) APIReaderDescribe() *defs.APIPathReader {
	return &defs.APIPathReader{
		Type: defs.APIPathReaderTypeMoQSession,
		ID:   s.uuid.String(),
	}
}

// APISourceDescribe implements defs.Source.
func (s *session) APISourceDescribe() *defs.APIPathSource {
	return &defs.APIPathSource{
		Type: defs.APIPathSourceTypeMoQSession,
		ID:   s.uuid.String(),
	}
}
