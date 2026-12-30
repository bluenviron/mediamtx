package moq_test

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	mediacommonh264 "github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/quic-go/quic-go"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp3"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/catalog"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/conn"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/controlmessage"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/rawconn"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
	ssmoq "github.com/bluenviron/mediamtx/internal/staticsources/moq"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/test"
	"github.com/bluenviron/mediamtx/internal/unit"
)

const (
	testVersion        = version.Draft19
	maxTestCatalogSize = 128 * 1024
)

type testMoqServer struct {
	address            string
	expectedRequestURI string
	expectedAuth       string
	fingerprint        string
	transport          conf.MoQTransport
	catalogPayload     []byte
	rawSubGroupWriter  func(c *conn.Conn, trackName string, trackAlias uint64) error

	ctx       context.Context
	ctxCancel func()
	closeFunc func()
}

func newTestMoqServer(
	t *testing.T,
	transport conf.MoQTransport,
	expectedRequestURI string,
	expectedAuth string,
	catalogPayload []byte,
) *testMoqServer {
	t.Helper()

	ctx, ctxCancel := context.WithCancel(context.Background())
	ts := &testMoqServer{
		address:            "",
		expectedRequestURI: expectedRequestURI,
		expectedAuth:       expectedAuth,
		fingerprint:        "",
		transport:          transport,
		catalogPayload:     catalogPayload,
		ctx:                ctx,
		ctxCancel:          ctxCancel,
	}

	switch transport {
	case conf.MoQTransportWebTransport:
		ts.initializeWebTransport(t)

	default:
		ts.initializeQUIC(t)
	}

	return ts
}

func (s *testMoqServer) initializeQUIC(t *testing.T) {
	t.Helper()

	cert, err := tls.X509KeyPair(test.TLSCertPub, test.TLSCertKey)
	require.NoError(t, err)

	ln, err := quic.ListenAddr("127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{testVersion.String()},
	}, &quic.Config{EnableDatagrams: true})
	require.NoError(t, err)

	s.address = ln.Addr().String()
	s.fingerprint = fingerprintFromRaw(t, cert.Certificate[0])
	s.closeFunc = func() {
		ln.Close() //nolint:errcheck
	}

	go func() {
		for {
			acceptedConn, err2 := ln.Accept(s.ctx)
			if err2 != nil {
				return
			}

			go s.runSession(&conn.Conn{
				Raw:     &rawconn.QUIC{Conn: acceptedConn},
				Server:  true,
				Version: version.Draft19,
				Log:     test.NilLogger,
			})
		}
	}()
}

func (s *testMoqServer) initializeWebTransport(t *testing.T) {
	t.Helper()

	addr := freeUDPAddress(t)

	h3s := &httpp3.Server{
		Address:            addr,
		EnableWebTransport: true,
		Parent:             test.NilLogger,
	}

	h3s.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != s.expectedRequestURI {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}

		offered := r.Header.Get("WT-Available-Protocols")
		if !strings.Contains(offered, testVersion.String()) {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}

		w.Header().Set("WT-Protocol", `"`+testVersion.String()+`"`)

		session, err := h3s.Upgrade(w, r)
		if err != nil {
			return
		}

		go s.runSession(&conn.Conn{
			Raw:     &rawconn.WebTransport{Session: session},
			Server:  true,
			Version: version.Draft19,
			Log:     test.NilLogger,
		})
	})

	err := h3s.Initialize()
	require.NoError(t, err)

	s.address = addr
	s.fingerprint = fingerprintFromRaw(t, h3s.Certificate().Certificate[0])
	s.closeFunc = h3s.Close
}

func (s *testMoqServer) runSession(c *conn.Conn) {
	defer c.CloseWithError(0, "")

	eg, egCtx := errgroup.WithContext(s.ctx)

	eg.Go(func() error {
		for {
			bidi, err := c.AcceptStream(egCtx)
			if err != nil {
				return err
			}

			eg.Go(func() error {
				return s.handleBidiStream(bidi, c)
			})
		}
	})

	eg.Go(func() error {
		for {
			uni, err := c.AcceptUniStream(egCtx)
			if err != nil {
				return err
			}

			eg.Go(func() error {
				return s.handleUniStream(uni)
			})
		}
	})

	eg.Go(func() error {
		setupWriter, err := c.OpenUniStreamSync(s.ctx)
		if err != nil {
			return err
		}

		return setupWriter.WriteMessage(&controlmessage.Setup{})
	})

	eg.Wait() //nolint:errcheck
}

func (s *testMoqServer) handleBidiStream(bidi *conn.ControlStream, c *conn.Conn) error {
	msg, err := bidi.ReadMessage()
	if err != nil {
		return err
	}

	sub, ok := msg.(*controlmessage.Subscribe)
	if !ok {
		return fmt.Errorf("unexpected control message on bidi stream: %T", msg)
	}

	err = s.checkAuthorization(sub.Parameters)
	if err != nil {
		return err
	}

	var payload []byte
	switch sub.TrackName {
	case "catalog":
		payload = s.catalogPayload

	case "0":
		payload, err = mediaPayload()
		if err != nil {
			return err
		}

	default:
		return fmt.Errorf("unknown track")
	}

	reply := &controlmessage.SubscribeOk{TrackAlias: sub.RequestID}
	if sub.TrackName != "catalog" {
		reply.TrackProperties = property.Properties{new(property.Timescale(1000000))}
	}
	err = bidi.WriteMessage(reply)
	if err != nil {
		return err
	}

	go func() {
		if s.rawSubGroupWriter != nil {
			s.rawSubGroupWriter(c, sub.TrackName, sub.RequestID) //nolint:errcheck
			return
		}
		s.writeSubGroup(c, sub.TrackName, sub.RequestID, payload) //nolint:errcheck
	}()

	bidi.Close() //nolint:errcheck
	bidi.Drain() //nolint:errcheck

	return nil
}

func (s *testMoqServer) handleUniStream(uni *conn.IncomingUniStream) error {
	isSubGroup, err := uni.IsSubGroup()
	if err != nil {
		return err
	}

	if isSubGroup {
		return fmt.Errorf("unexpected sub-group stream on uni stream")
	}

	msg, err := uni.ReadMessage()
	if err != nil {
		return err
	}

	_, ok := msg.(*controlmessage.Setup)
	if !ok {
		return fmt.Errorf("unexpected control message on uni stream: %T", msg)
	}

	return nil
}

func (s *testMoqServer) checkAuthorization(params parameter.Parameters) error {
	if s.expectedAuth == "" {
		if len(params) != 0 {
			return fmt.Errorf("unexpected authorization parameter")
		}
		return nil
	}

	if len(params) != 1 {
		return fmt.Errorf("expected exactly one authorization parameter")
	}

	tok, ok := params[0].(*parameter.AuthorizationToken)
	if !ok {
		return fmt.Errorf("unexpected authorization parameter type: %T", params[0])
	}
	if tok.AliasType != parameter.AuthorizationTokenAliasTypeUseValue {
		return fmt.Errorf("unexpected authorization alias type: %d", tok.AliasType)
	}
	if tok.TokenType != 1 {
		return fmt.Errorf("unexpected authorization token type: %d", tok.TokenType)
	}
	if string(tok.TokenValue) != s.expectedAuth {
		return fmt.Errorf("unexpected authorization token: expected %q, got %q", s.expectedAuth, string(tok.TokenValue))
	}

	return nil
}

func (s *testMoqServer) writeSubGroup(c *conn.Conn, trackName string, trackAlias uint64, payload []byte) error {
	uni, err := c.OpenUniStreamSync(s.ctx)
	if err != nil {
		return err
	}
	defer uni.Close() //nolint:errcheck

	h := subgroup.Header{
		IsFirstObject: true,
		TrackAlias:    trackAlias,
		GroupID:       0,
	}

	objs := subgroup.Objects{{
		Payload: payload,
	}}

	if trackName != "catalog" {
		h.HasProperties = true
		objs[0].Properties = property.Properties{new(property.Timestamp(20000))}
	}

	return uni.WriteSubGroup(h, objs)
}

func (s *testMoqServer) Close() {
	s.ctxCancel()
	if s.closeFunc != nil {
		s.closeFunc()
	}
}

func basicAuthToken(user string, pass string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
}

func catalogPayload(t *testing.T, trackCount int) []byte {
	t.Helper()

	tracks := make([]catalog.Track, trackCount)
	for i := range tracks {
		tracks[i] = catalog.Track{
			Name:      fmt.Sprint(i),
			Packaging: "loc",
			IsLive:    true,
			Codec:     "avc3.640028",
		}
	}

	payload, err := json.Marshal(catalog.Catalog{Version: catalog.Version, Tracks: tracks})
	require.NoError(t, err)
	return payload
}

func paddedCatalogPayload(t *testing.T, size int) []byte {
	t.Helper()

	payload := catalogPayload(t, 1)
	return append(payload, strings.Repeat(" ", size-len(payload))...)
}

func mediaPayload() ([]byte, error) {
	return mediacommonh264.AVCC{test.FormatH264.SPS, test.FormatH264.PPS, {5, 1}}.Marshal()
}

func fingerprintFromRaw(t *testing.T, raw []byte) string {
	t.Helper()

	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func freeUDPAddress(t *testing.T) string {
	t.Helper()

	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := pc.LocalAddr().String()
	pc.Close() //nolint:errcheck
	return addr
}

type notReadyParent struct{}

func (*notReadyParent) Log(_ logger.Level, _ string, _ ...any) {}

func (*notReadyParent) SetReady(_ defs.PathSourceStaticSetReadyReq) defs.PathSourceStaticSetReadyRes {
	panic("should not happen")
}

func TestSource(t *testing.T) {
	for _, ca := range []struct {
		name      string
		transport conf.MoQTransport
		withAuth  bool
		withQuery bool
	}{
		{
			name:      "quic",
			transport: conf.MoQTransportQUIC,
		},
		{
			name:      "quic_auth_query",
			transport: conf.MoQTransportQUIC,
			withAuth:  true,
			withQuery: true,
		},
		{
			name:      "webtransport",
			transport: conf.MoQTransportWebTransport,
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			expectedRequestURI := "/teststream"
			if ca.withQuery {
				expectedRequestURI += "?key=value"
			}

			expectedAuth := ""
			if ca.withAuth {
				expectedAuth = basicAuthToken("myuser", "mypass")
			}

			server := newTestMoqServer(t, ca.transport, expectedRequestURI, expectedAuth,
				paddedCatalogPayload(t, maxTestCatalogSize))
			defer server.Close()

			p := &test.StaticSourceParent{}
			p.Initialize()

			so := &ssmoq.Source{
				ReadTimeout: conf.Duration(10 * time.Second),
				Parent:      p,
			}

			resolved := "moqt://" + server.address + "/teststream"
			if ca.withAuth {
				resolved = "moqt://myuser:mypass@" + server.address + "/teststream"
			}
			if ca.withQuery {
				resolved += "?key=value"
			}

			reloadConf := make(chan *conf.Path)

			sourceErr := make(chan error, 1)
			go func() {
				sourceErr <- so.Run(defs.StaticSourceRunParams{
					Context:        ctx,
					ResolvedSource: resolved,
					Conf: &conf.Path{
						MoQTransport:         ca.transport,
						SourceFingerprint:    server.fingerprint,
						UseAbsoluteTimestamp: true,
					},
					ReloadConf: reloadConf,
				})
			}()

			select {
			case u := <-p.Unit:
				require.Equal(t, unit.PayloadH264{test.FormatH264.SPS, test.FormatH264.PPS, {5, 1}}, u.Payload)
				require.True(t, u.NTP.IsZero())
				require.Equal(t, int64(1800), u.PTS)

				require.Eventually(t, func() bool {
					info := so.Info()
					typeSpecific, ok := info.TypeSpecific.(*defs.APIStaticSourceTypeSpecificMoQ)
					return ok && typeSpecific.RemoteAddr != "" && typeSpecific.Transport != "" && typeSpecific.InboundBytes > 0
				}, 5*time.Second, 10*time.Millisecond)

			case err := <-sourceErr:
				t.Fatalf("source exited before sending a unit: %v", err)

			case <-ctx.Done():
				t.Fatal("timeout waiting for unit")
			}

			// the source must be listening on ReloadConf
			// and must not exit when the configuration is reloaded
			reloadConf <- nil

			select {
			case err := <-sourceErr:
				t.Fatalf("source exited after a configuration reload: %v", err)
			case <-time.After(500 * time.Millisecond):
			}

			cancel()
			require.NoError(t, <-sourceErr)
			p.Close()
		})
	}
}

func TestSourceCatalogLimits(t *testing.T) {
	for _, ca := range []struct {
		name    string
		payload []byte
		wantErr string
	}{
		{"too_large", paddedCatalogPayload(t, maxTestCatalogSize+1), "catalog payload too large: 131073"},
		{"too_many_tracks", catalogPayload(t, 51), "too many catalog tracks: 51"},
	} {
		for _, transport := range []conf.MoQTransport{conf.MoQTransportQUIC, conf.MoQTransportWebTransport} {
			t.Run(ca.name+"/"+string(transport), func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()

				server := newTestMoqServer(t, transport, "/teststream", "", ca.payload)
				defer server.Close()

				so := &ssmoq.Source{
					ReadTimeout: conf.Duration(5 * time.Second),
					Parent:      &notReadyParent{},
				}
				err := so.Run(defs.StaticSourceRunParams{
					Context:        ctx,
					ResolvedSource: "moqt://" + server.address + "/teststream",
					Conf: &conf.Path{
						MoQTransport:      transport,
						SourceFingerprint: server.fingerprint,
					},
					ReloadConf: make(chan *conf.Path),
				})
				require.EqualError(t, err, ca.wantErr)
			})
		}
	}
}

func TestSourceWebTransportFingerprintError(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	server := newTestMoqServer(t, conf.MoQTransportWebTransport, "/teststream", "", nil)
	defer server.Close()

	so := &ssmoq.Source{Parent: &notReadyParent{}}

	err := so.Run(defs.StaticSourceRunParams{
		Context:        ctx,
		ResolvedSource: "moqt://" + server.address + "/teststream",
		Conf: &conf.Path{
			MoQTransport:      conf.MoQTransportWebTransport,
			SourceFingerprint: strings.Repeat("0", 64),
		},
		ReloadConf: make(chan *conf.Path),
	})
	require.ErrorContains(t, err, "source fingerprint does not match")
}

func TestSourceFingerprintError(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	server := newTestMoqServer(t, conf.MoQTransportQUIC, "/teststream", "", nil)
	defer server.Close()

	so := &ssmoq.Source{Parent: &notReadyParent{}}

	err := so.Run(defs.StaticSourceRunParams{
		Context:        ctx,
		ResolvedSource: "moqt://" + server.address + "/teststream",
		Conf: &conf.Path{
			MoQTransport:      conf.MoQTransportQUIC,
			SourceFingerprint: strings.Repeat("0", 64),
		},
		ReloadConf: make(chan *conf.Path),
	})
	require.ErrorContains(t, err, "source fingerprint does not match")
}

type multiUnitParent struct {
	strm   *stream.Stream
	reader *stream.Reader
	units  chan *unit.Unit
}

func (*multiUnitParent) Log(_ logger.Level, _ string, _ ...any) {}

func (p *multiUnitParent) SetReady(req defs.PathSourceStaticSetReadyReq) defs.PathSourceStaticSetReadyRes {
	p.strm = &stream.Stream{
		OrigDesc:          req.Desc,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		ReplaceNTP:        req.ReplaceNTP,
		Parent:            p,
	}
	if err := p.strm.Initialize(); err != nil {
		panic(err)
	}

	subStream := &stream.SubStream{
		Stream:        p.strm,
		UseRTPPackets: req.UseRTPPackets,
	}
	if err := subStream.Initialize(); err != nil {
		panic(err)
	}

	p.reader = &stream.Reader{Parent: test.NilLogger}
	p.reader.OnData(req.Desc.Medias[0], req.Desc.Medias[0].Formats[0], func(u *unit.Unit) error {
		p.units <- u
		return nil
	})
	p.strm.AddReader(p.reader)

	return defs.PathSourceStaticSetReadyRes{SubStream: subStream}
}

func (p *multiUnitParent) close() {
	if p.strm != nil {
		p.strm.RemoveReader(p.reader)
		p.strm.Close()
	}
}

func TestSourceSubgroupMultipleObjectsWithoutEndOfGroup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	catBytes := catalogPayload(t, 1)
	frame1, err := mediacommonh264.AVCC{test.FormatH264.SPS, test.FormatH264.PPS, {5, 1}}.Marshal()
	require.NoError(t, err)
	frame2, err := mediacommonh264.AVCC{{1, 2}}.Marshal()
	require.NoError(t, err)

	server := newTestMoqServer(t, conf.MoQTransportQUIC, "/teststream", "", catBytes)
	server.rawSubGroupWriter = func(c *conn.Conn, trackName string, trackAlias uint64) error {
		uni, err2 := c.Raw.OpenUniStreamSync(ctx)
		if err2 != nil {
			return err2
		}
		defer uni.Close() //nolint:errcheck

		if trackName == "catalog" {
			h := subgroup.Header{IsFirstObject: true, TrackAlias: trackAlias, GroupID: 0}
			hEnc, err3 := h.Marshal(testVersion)
			if err3 != nil {
				return err3
			}
			obj := subgroup.Object{Payload: catBytes}
			objBuf := make([]byte, obj.MarshalSize(&h, testVersion))
			if _, err3 = obj.MarshalTo(objBuf, &h, testVersion); err3 != nil {
				return err3
			}
			_, err3 = uni.Write(append(hEnc, objBuf...))
			return err3
		}

		h := subgroup.Header{HasProperties: true, IsFirstObject: true, TrackAlias: trackAlias, GroupID: 0}
		hEnc, err2 := h.Marshal(testVersion)
		if err2 != nil {
			return err2
		}
		obj1 := subgroup.Object{
			Properties: property.Properties{new(property.Timestamp(0))},
			Payload:    frame1,
		}
		obj2 := subgroup.Object{
			IDDelta:    0,
			Properties: property.Properties{new(property.Timestamp(20000))},
			Payload:    frame2,
		}
		objBuf := make([]byte, obj1.MarshalSize(&h, testVersion)+obj2.MarshalSize(&h, testVersion))
		n1, err2 := obj1.MarshalTo(objBuf, &h, testVersion)
		if err2 != nil {
			return err2
		}
		if _, err2 = obj2.MarshalTo(objBuf[n1:], &h, testVersion); err2 != nil {
			return err2
		}
		_, err2 = uni.Write(append(hEnc, objBuf...))
		return err2
	}
	defer server.Close()

	p := &multiUnitParent{units: make(chan *unit.Unit, 2)}
	defer p.close()

	so := &ssmoq.Source{
		ReadTimeout: conf.Duration(10 * time.Second),
		Parent:      p,
	}

	sourceErr := make(chan error, 1)
	go func() {
		sourceErr <- so.Run(defs.StaticSourceRunParams{
			Context:        ctx,
			ResolvedSource: "moqt://" + server.address + "/teststream",
			Conf: &conf.Path{
				MoQTransport:      conf.MoQTransportQUIC,
				SourceFingerprint: server.fingerprint,
			},
			ReloadConf: make(chan *conf.Path),
		})
	}()

	select {
	case u1 := <-p.units:
		require.Equal(t, int64(0), u1.PTS)
		require.Equal(t, unit.PayloadH264{test.FormatH264.SPS, test.FormatH264.PPS, {5, 1}}, u1.Payload)
	case err = <-sourceErr:
		t.Fatalf("source exited early: %v", err)
	case <-ctx.Done():
		t.Fatal("timeout waiting for first unit")
	}

	select {
	case u2 := <-p.units:
		require.Equal(t, int64(1800), u2.PTS)
		require.Equal(t, unit.PayloadH264{{1, 2}}, u2.Payload)
	case err = <-sourceErr:
		t.Fatalf("source exited early: %v", err)
	case <-ctx.Done():
		t.Fatal("timeout waiting for second unit")
	}

	cancel()
	require.NoError(t, <-sourceErr)
}
