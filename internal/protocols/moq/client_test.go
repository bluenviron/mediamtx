package moq_test

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/moq"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/controlmessage"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
	"github.com/bluenviron/mediamtx/internal/test"
)

const testVersion = version.Draft19

func protocolListToString(protocols []version.Version) []string {
	result := make([]string, len(protocols))
	for i, v := range protocols {
		result[i] = v.String()
	}
	return result
}

type controlLogRecorder struct {
	entries []string
}

func (r *controlLogRecorder) Log(_ logger.Level, format string, args ...any) {
	r.entries = append(r.entries, fmt.Sprintf(format, args...))
}

type publishRequest struct {
	message controlmessage.Publish
	header  subgroup.Header
	objects subgroup.Objects
}

type testMoqServer struct {
	address          string
	trackAlias       uint64
	subgroupAlias    uint64
	clientSetupFirst bool
	publish          chan publishRequest

	ctx       context.Context
	ctxCancel func()
	listener  *quic.Listener
	err       chan error
}

func newTestMoqServerWithProtocols(
	t *testing.T,
	trackAlias uint64,
	subgroupAlias uint64,
	protocols []version.Version,
	clientSetupFirst bool,
) *testMoqServer {
	t.Helper()

	cert, err := tls.X509KeyPair(test.TLSCertPub, test.TLSCertKey)
	require.NoError(t, err)

	listener, err := quic.ListenAddr("127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   protocolListToString(protocols),
	}, &quic.Config{EnableDatagrams: true})
	require.NoError(t, err)

	ctx, ctxCancel := context.WithCancel(context.Background())
	s := &testMoqServer{
		address:          listener.Addr().String(),
		trackAlias:       trackAlias,
		subgroupAlias:    subgroupAlias,
		clientSetupFirst: clientSetupFirst,
		ctx:              ctx,
		ctxCancel:        ctxCancel,
		listener:         listener,
		err:              make(chan error, 1),
		publish:          make(chan publishRequest, 1),
	}

	go s.run()

	return s
}

func newTestMoqServer(t *testing.T, trackAlias uint64, subgroupAlias uint64) *testMoqServer {
	t.Helper()

	return newTestMoqServerWithProtocols(t, trackAlias, subgroupAlias, []version.Version{testVersion}, false)
}

func (s *testMoqServer) run() {
	conn, err := s.listener.Accept(s.ctx)
	if err != nil {
		if s.ctx.Err() == nil {
			s.fail(err)
		}
		return
	}
	defer conn.CloseWithError(0, "") //nolint:errcheck

	err = s.performSetup(conn)
	if err != nil {
		s.fail(err)
		return
	}

	bidi, err := conn.AcceptStream(s.ctx)
	if err != nil {
		if s.ctx.Err() == nil {
			s.fail(err)
		}
		return
	}
	defer bidi.Close() //nolint:errcheck

	msg, err := controlmessage.Read(bidi, version.Draft19)
	if err != nil {
		s.fail(err)
		return
	}

	switch msg := msg.(type) {
	case *controlmessage.Subscribe:
		s.handleSubscribe(conn, bidi, msg)

	case *controlmessage.Publish:
		s.handlePublish(conn, bidi, msg)

	default:
		s.fail(fmt.Errorf("unexpected control message: %T", msg))
	}
}

func (s *testMoqServer) handleSubscribe(conn *quic.Conn, bidi *quic.Stream, sub *controlmessage.Subscribe) {
	if sub.TrackName != "test" {
		s.fail(fmt.Errorf("unexpected track name: %s", sub.TrackName))
		return
	}

	marshaled1, err := controlmessage.SubscribeOk{TrackAlias: s.trackAlias}.Marshal(version.Draft19)
	if err != nil {
		s.fail(err)
		return
	}

	_, err = bidi.Write(marshaled1)
	if err != nil {
		s.fail(err)
		return
	}
	bidi.Close() //nolint:errcheck

	uni, err := conn.OpenUniStreamSync(s.ctx)
	if err != nil {
		s.fail(err)
		return
	}
	defer uni.Close() //nolint:errcheck

	h := subgroup.Header{
		IsFirstObject: true,
		TrackAlias:    s.subgroupAlias,
	}
	objs := subgroup.Objects{{Payload: []byte("payload")}}
	marshaledHeader, err := h.Marshal(testVersion)
	if err != nil {
		s.fail(err)
		return
	}

	marshaledObjs, err := objs.Marshal(&h, testVersion)
	if err != nil {
		s.fail(err)
		return
	}

	_, err = uni.Write(append(marshaledHeader, marshaledObjs...))
	if err != nil {
		s.fail(err)
		return
	}

	_, _ = io.Copy(io.Discard, bidi)
}

func (s *testMoqServer) handlePublish(conn *quic.Conn, bidi *quic.Stream, pub *controlmessage.Publish) {
	marshaled4, err := controlmessage.RequestOk{}.Marshal(version.Draft19)
	if err != nil {
		s.fail(err)
		return
	}

	_, err = bidi.Write(marshaled4)
	if err != nil {
		s.fail(err)
		return
	}
	bidi.Close() //nolint:errcheck

	uni, err := conn.AcceptUniStream(s.ctx)
	if err != nil {
		s.fail(err)
		return
	}

	var h subgroup.Header
	err = h.Read(uni, testVersion)
	if err != nil {
		s.fail(err)
		return
	}

	var objs subgroup.Objects
	err = objs.Read(uni, &h, testVersion)
	if err != nil {
		s.fail(err)
		return
	}

	select {
	case s.publish <- publishRequest{message: *pub, header: h, objects: objs}:
	case <-s.ctx.Done():
	}

	_, _ = io.Copy(io.Discard, bidi)
}

func (s *testMoqServer) performSetup(conn *quic.Conn) error {
	if !s.clientSetupFirst {
		err := s.writeSetup(conn)
		if err != nil {
			return err
		}
	}

	setupReader, err := conn.AcceptUniStream(s.ctx)
	if err != nil {
		return err
	}

	msg, err := controlmessage.Read(setupReader, version.Draft19)
	if err != nil {
		return err
	}

	setup, ok := msg.(*controlmessage.Setup)
	if !ok {
		return fmt.Errorf("unexpected setup message: %T", msg)
	}
	if setup.Path != "/test" {
		return fmt.Errorf("unexpected setup path: %s", setup.Path)
	}

	if s.clientSetupFirst {
		return s.writeSetup(conn)
	}

	return nil
}

func (s *testMoqServer) writeSetup(conn *quic.Conn) error {
	setupWriter, err := conn.OpenUniStreamSync(s.ctx)
	if err != nil {
		return err
	}

	marshaled5, err := controlmessage.Setup{}.Marshal(version.Draft19)
	if err != nil {
		return err
	}

	_, err = setupWriter.Write(marshaled5)
	return err
}

func (s *testMoqServer) fail(err error) {
	select {
	case s.err <- err:
	default:
	}
}

func (s *testMoqServer) Close() {
	s.ctxCancel()
	s.listener.Close() //nolint:errcheck
}

func (s *testMoqServer) Check(t *testing.T) {
	t.Helper()

	select {
	case err := <-s.err:
		if !strings.Contains(err.Error(), "Application error 0x0") {
			require.NoError(t, err)
		}
	default:
	}
}

func newClient(t *testing.T, server *testMoqServer) *moq.Client {
	t.Helper()

	u, err := url.Parse("moqt://" + server.address + "/test")
	require.NoError(t, err)

	client := &moq.Client{
		URL: u,
		TLSConfig: &tls.Config{
			InsecureSkipVerify: true, //nolint:gosec
		},
		Log: test.NilLogger,
	}
	require.NoError(t, client.Initialize(context.Background()))

	return client
}

func bindNoopOnSubGroupFunc(property.Properties) (moq.OnSubGroupFunc, error) {
	return func(context.Context, subgroup.Header, subgroup.Objects) error {
		return nil
	}, nil
}

func TestClientSetupFirst(t *testing.T) {
	server := newTestMoqServerWithProtocols(t, 7, 7, []version.Version{testVersion}, true)
	defer func() {
		server.Close()
		server.Check(t)
	}()

	u, err := url.Parse("moqt://" + server.address + "/test")
	require.NoError(t, err)

	client := &moq.Client{
		URL:       u,
		TLSConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		Log:       test.NilLogger,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, client.Initialize(ctx))
	defer client.Close()
}

func TestClientSetupReadTimeout(t *testing.T) {
	cert, err := tls.X509KeyPair(test.TLSCertPub, test.TLSCertKey)
	require.NoError(t, err)
	listener, err := quic.ListenAddr("127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{testVersion.String()},
	}, nil)
	require.NoError(t, err)
	defer listener.Close() //nolint:errcheck

	u, err := url.Parse("moqt://" + listener.Addr().String() + "/test")
	require.NoError(t, err)
	client := &moq.Client{
		URL:         u,
		TLSConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		ReadTimeout: 500 * time.Millisecond,
		Log:         test.NilLogger,
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		result <- client.Initialize(ctx)
	}()

	peer, err := listener.Accept(ctx)
	require.NoError(t, err)
	defer peer.CloseWithError(0, "") //nolint:errcheck

	setup, err2 := peer.OpenUniStreamSync(ctx)
	require.NoError(t, err2)
	encoded, err := controlmessage.Setup{}.Marshal(testVersion)
	require.NoError(t, err)
	_, err2 = setup.Write(encoded[:len(encoded)-1])
	require.NoError(t, err2)

	select {
	case err = <-result:
		defer client.Close()
		require.NoError(t, ctx.Err())
		require.ErrorIs(t, err, os.ErrDeadlineExceeded)
	case <-ctx.Done():
		t.Fatal("client did not time out waiting for setup")
	}
}

func TestClientSetupStream(t *testing.T) {
	for _, ca := range []struct {
		name        string
		version     version.Version
		stopSending bool
	}{
		{name: "draft17 FIN", version: version.Draft17},
		{name: "FIN", version: testVersion},
		{name: "STOP_SENDING", version: testVersion, stopSending: true},
	} {
		t.Run(ca.name, func(t *testing.T) {
			cert, err := tls.X509KeyPair(test.TLSCertPub, test.TLSCertKey)
			require.NoError(t, err)
			listener, err := quic.ListenAddr("127.0.0.1:0", &tls.Config{
				Certificates: []tls.Certificate{cert},
				NextProtos:   []string{ca.version.String()},
			}, nil)
			require.NoError(t, err)
			defer listener.Close() //nolint:errcheck

			u, err := url.Parse("moqt://" + listener.Addr().String() + "/test")
			require.NoError(t, err)
			client := &moq.Client{
				URL:       u,
				TLSConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
				Log:       test.NilLogger,
			}

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			result := make(chan error, 1)
			go func() {
				result <- client.Initialize(ctx)
			}()

			peer, err := listener.Accept(ctx)
			require.NoError(t, err)
			defer peer.CloseWithError(0, "") //nolint:errcheck

			w, err := peer.OpenUniStreamSync(ctx)
			require.NoError(t, err)
			marshaled7, err := controlmessage.Setup{}.Marshal(ca.version)
			require.NoError(t, err)
			_, err = w.Write(marshaled7)
			require.NoError(t, err)

			r, err := peer.AcceptUniStream(ctx)
			require.NoError(t, err)
			msg, err := controlmessage.Read(r, ca.version)
			require.NoError(t, err)

			require.NoError(t, <-result)
			defer client.Close()

			setup, ok := msg.(*controlmessage.Setup)
			require.True(t, ok)
			require.Equal(t, u.Host, setup.Authority)

			// the SETUP stream must stay open for the whole session.
			r.SetReadDeadline(time.Now().Add(200 * time.Millisecond)) //nolint:errcheck
			_, err = r.Read(make([]byte, 1))
			require.ErrorIs(t, err, os.ErrDeadlineExceeded)

			wantErr := "inbound SETUP stream closed"
			if ca.stopSending {
				r.CancelRead(0)
				wantErr = "outbound SETUP stream closed"
			} else {
				require.NoError(t, w.Close())
			}

			waitErr := make(chan error, 1)
			go func() { waitErr <- client.Wait() }()

			select {
			case err = <-waitErr:
				require.EqualError(t, err, wantErr)
			case <-ctx.Done():
				t.Fatal("client did not terminate")
			}
		})
	}
}

func TestClientProtocols(t *testing.T) {
	server := newTestMoqServerWithProtocols(t, 7, 7, []version.Version{version.Draft18}, false)
	defer func() {
		server.Close()
		server.Check(t)
	}()

	u, err := url.Parse("moqt://" + server.address + "/test")
	require.NoError(t, err)

	client := &moq.Client{
		URL:             u,
		TLSConfig:       &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		ClientProtocols: []version.Version{version.Draft18},
		Log:             test.NilLogger,
	}
	err = client.Initialize(context.Background())
	require.NoError(t, err)
	defer client.Close()

	require.Equal(t, version.Draft18, client.Version())

	received := make(chan struct{}, 1)
	err = client.Subscribe(
		context.Background(), "test",
		func(_ property.Properties) (moq.OnSubGroupFunc, error) {
			return func(_ context.Context, _ subgroup.Header, _ subgroup.Objects) error {
				received <- struct{}{}
				return nil
			}, nil
		})
	require.NoError(t, err)

	select {
	case <-received:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for subgroup")
	}
}

func TestClientSubscribe(t *testing.T) {
	server := newTestMoqServer(t, 7, 7)
	defer func() {
		server.Close()
		server.Check(t)
	}()

	client := newClient(t, server)
	defer client.Close()

	type receivedSubGroup struct {
		header  subgroup.Header
		objects subgroup.Objects
	}

	received := make(chan receivedSubGroup, 1)
	err := client.Subscribe(
		context.Background(), "test",
		func(_ property.Properties) (moq.OnSubGroupFunc, error) {
			return func(_ context.Context, h subgroup.Header, objs subgroup.Objects) error {
				received <- receivedSubGroup{header: h, objects: objs}
				return nil
			}, nil
		})
	require.NoError(t, err)

	select {
	case sg := <-received:
		require.Equal(t, uint64(7), sg.header.TrackAlias)
		require.Equal(t, []byte("payload"), sg.objects[0].Payload)

	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for subgroup")
	}
}

func TestClientControlMessageLogs(t *testing.T) {
	for _, ca := range []struct {
		name     string
		publish  bool
		messages []string
	}{
		{
			name: "subscribe",
			messages: []string{
				"[s->c] SETUP path= authority=",
				"[c->s] SUBSCRIBE requestID=0 namespace=[] trackName=test",
				"[s->c] SUBSCRIBE_OK trackAlias=7",
			},
		},
		{
			name:    "publish",
			publish: true,
			messages: []string{
				"[s->c] SETUP path= authority=",
				"[c->s] PUBLISH requestID=0 namespace=[] trackName=test trackAlias=7",
				"[s->c] REQUEST_OK",
			},
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			server := newTestMoqServer(t, 7, 7)
			defer func() {
				server.Close()
				server.Check(t)
			}()

			address, err := url.Parse("moqt://" + server.address + "/test")
			require.NoError(t, err)
			logs := &controlLogRecorder{}
			client := &moq.Client{
				URL:       address,
				TLSConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
				Log:       logs,
			}
			require.NoError(t, client.Initialize(context.Background()))
			defer client.Close()

			if ca.publish {
				require.NoError(t, client.Publish(context.Background(), "test", 7, nil))
				require.NoError(t, client.WriteSubGroup(context.Background(), 7, 0, nil, []byte("payload")))
				select {
				case <-server.publish:
				case <-time.After(5 * time.Second):
					t.Fatal("timeout waiting for published subgroup")
				}
			} else {
				require.NoError(t, client.Subscribe(
					context.Background(), "test",
					bindNoopOnSubGroupFunc))
			}

			expected := append([]string{"[c->s] SETUP path=/test authority=" + address.Host}, ca.messages...)
			require.Equal(t, expected, logs.entries)
		})
	}
}

func TestClientSubscribeUnknownTrackAlias(t *testing.T) {
	server := newTestMoqServer(t, 7, 8)
	defer func() {
		server.Close()
		server.Check(t)
	}()

	client := newClient(t, server)
	defer client.Close()

	err := client.Subscribe(context.Background(), "test", bindNoopOnSubGroupFunc)
	require.NoError(t, err)

	waitErr := make(chan error, 1)
	go func() { waitErr <- client.Wait() }()

	select {
	case err = <-waitErr:
		require.EqualError(t, err, "received subgroup with unknown track alias: 8")

	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for client error")
	}
}

func TestClientWriteSubGroupTimeout(t *testing.T) {
	server := newTestMoqServer(t, 0, 0)
	defer server.Close()

	u, err := url.Parse("moqt://" + server.address + "/test")
	require.NoError(t, err)

	client := &moq.Client{
		URL:          u,
		TLSConfig:    &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		WriteTimeout: 500 * time.Millisecond,
		Log:          test.NilLogger,
	}
	require.NoError(t, client.Initialize(t.Context()))
	defer client.Close()

	stopServer := time.AfterFunc(5*time.Second, server.Close)
	defer stopServer.Stop()

	// Without a PUBLISH request, the server never reads the subgroup to free up receive window space.
	err = client.WriteSubGroup(t.Context(), 7, 8, nil, make([]byte, 1024*1024))
	require.ErrorIs(t, err, os.ErrDeadlineExceeded)
}

func TestClientPublish(t *testing.T) {
	server := newTestMoqServer(t, 0, 0)
	defer func() {
		server.Close()
		server.Check(t)
	}()

	client := newClient(t, server)
	defer client.Close()

	timescale := property.Timescale(48000)
	err := client.Publish(context.Background(), "test", 7, new(int(timescale)))
	require.NoError(t, err)

	ts := property.Timestamp(123)
	err = client.WriteSubGroup(
		context.Background(),
		7,
		8,
		property.Properties{&ts},
		[]byte("payload"),
	)
	require.NoError(t, err)

	select {
	case req := <-server.publish:
		require.Equal(t, uint64(0), req.message.RequestID)
		require.Equal(t, "test", req.message.TrackName)
		require.Equal(t, uint64(7), req.message.TrackAlias)
		require.Equal(t, property.Properties{&timescale}, req.message.TrackProperties)
		require.True(t, req.header.HasProperties)
		require.True(t, req.header.IsFirstObject)
		require.Equal(t, uint64(7), req.header.TrackAlias)
		require.Equal(t, uint64(8), req.header.GroupID)
		require.Equal(t, property.Properties{&ts}, req.objects[0].Properties)
		require.Equal(t, []byte("payload"), req.objects[0].Payload)

	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for published subgroup")
	}
}

func TestClientRequestIDs(t *testing.T) {
	cert, err := tls.X509KeyPair(test.TLSCertPub, test.TLSCertKey)
	require.NoError(t, err)
	listener, err := quic.ListenAddr("127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{testVersion.String()},
	}, nil)
	require.NoError(t, err)
	defer listener.Close() //nolint:errcheck

	u, err := url.Parse("moqt://" + listener.Addr().String() + "/test")
	require.NoError(t, err)
	client := &moq.Client{
		URL:       u,
		TLSConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		Log:       test.NilLogger,
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	initialized := make(chan error, 1)
	go func() {
		initialized <- client.Initialize(ctx)
	}()

	peer, err := listener.Accept(ctx)
	require.NoError(t, err)
	defer peer.CloseWithError(0, "") //nolint:errcheck

	setupWriter, err := peer.OpenUniStreamSync(ctx)
	require.NoError(t, err)
	marshaled8, err := controlmessage.Setup{}.Marshal(testVersion)
	require.NoError(t, err)
	_, err = setupWriter.Write(marshaled8)
	require.NoError(t, err)

	require.NoError(t, <-initialized)
	defer client.Close() //nolint:errcheck

	// a client uses even request IDs, starting at 0 and increasing by 2.
	for _, ca := range []struct {
		requestID uint64
		response  controlmessage.RequestError
		wantErr   string
	}{
		{
			0,
			controlmessage.RequestError{Code: controlmessage.RequestErrorCodeNotSupported, Reason: "test"},
			"subscribe failed: test",
		},
		{
			2,
			controlmessage.RequestError{Code: controlmessage.RequestErrorCodeUnsupportedExtension},
			"subscribe failed: unsupported track properties",
		},
		{
			4,
			controlmessage.RequestError{Code: controlmessage.RequestErrorCodeUnsupportedExtension, Reason: "test"},
			"subscribe failed: unsupported track properties: test",
		},
	} {
		subscribed := make(chan error, 1)
		go func() {
			subscribed <- client.Subscribe(ctx, "test", bindNoopOnSubGroupFunc)
		}()

		bidi, err2 := peer.AcceptStream(ctx)
		require.NoError(t, err2)
		msg, err2 := controlmessage.Read(bidi, testVersion)
		require.NoError(t, err2)
		require.Equal(t, ca.requestID, msg.(*controlmessage.Subscribe).RequestID)

		response, err2 := ca.response.Marshal(testVersion)
		require.NoError(t, err2)

		_, err2 = bidi.Write(response)
		require.NoError(t, err2)
		require.EqualError(t, <-subscribed, ca.wantErr)
	}
}

func TestClientSubscribeMultipleObjectsWithoutEndOfGroup(t *testing.T) {
	cert, err := tls.X509KeyPair(test.TLSCertPub, test.TLSCertKey)
	require.NoError(t, err)
	listener, err := quic.ListenAddr("127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{testVersion.String()},
	}, nil)
	require.NoError(t, err)
	defer listener.Close() //nolint:errcheck

	u, err := url.Parse("moqt://" + listener.Addr().String() + "/test")
	require.NoError(t, err)
	client := &moq.Client{
		URL:       u,
		TLSConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		Log:       test.NilLogger,
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	initialized := make(chan error, 1)
	go func() {
		initialized <- client.Initialize(ctx)
	}()

	peer, err := listener.Accept(ctx)
	require.NoError(t, err)
	defer peer.CloseWithError(0, "") //nolint:errcheck

	setupWriter, err := peer.OpenUniStreamSync(ctx)
	require.NoError(t, err)
	setupEnc, err := controlmessage.Setup{}.Marshal(testVersion)
	require.NoError(t, err)
	_, err = setupWriter.Write(setupEnc)
	require.NoError(t, err)

	require.NoError(t, <-initialized)
	defer client.Close()

	received := make(chan subgroup.Objects, 1)
	subscribed := make(chan error, 1)
	go func() {
		subscribed <- client.Subscribe(ctx, "test", func(_ property.Properties) (moq.OnSubGroupFunc, error) {
			return func(_ context.Context, _ subgroup.Header, objs subgroup.Objects) error {
				received <- objs
				return nil
			}, nil
		})
	}()

	bidi, err := peer.AcceptStream(ctx)
	require.NoError(t, err)
	_, err = controlmessage.Read(bidi, testVersion)
	require.NoError(t, err)
	subOkEnc, err := controlmessage.SubscribeOk{TrackAlias: 3}.Marshal(testVersion)
	require.NoError(t, err)
	_, err = bidi.Write(subOkEnc)
	require.NoError(t, err)
	require.NoError(t, <-subscribed)

	uni, err := peer.OpenUniStreamSync(ctx)
	require.NoError(t, err)

	h := subgroup.Header{HasProperties: true, IsFirstObject: true, TrackAlias: 3, GroupID: 1}
	headerEnc, err := h.Marshal(testVersion)
	require.NoError(t, err)

	obj1 := subgroup.Object{
		Properties: property.Properties{new(property.Timestamp(100))},
		Payload:    []byte("frame1"),
	}
	obj2 := subgroup.Object{
		IDDelta:    0,
		Properties: property.Properties{new(property.Timestamp(200))},
		Payload:    []byte("frame2"),
	}
	buf := make([]byte, obj1.MarshalSize(&h, testVersion)+obj2.MarshalSize(&h, testVersion))
	n1, err := obj1.MarshalTo(buf, &h, testVersion)
	require.NoError(t, err)
	_, err = obj2.MarshalTo(buf[n1:], &h, testVersion)
	require.NoError(t, err)

	_, err = uni.Write(append(headerEnc, buf...))
	require.NoError(t, err)
	require.NoError(t, uni.Close())

	select {
	case objs := <-received:
		require.Equal(t, subgroup.Objects{obj1, obj2}, objs)
	case <-ctx.Done():
		t.Fatal("timeout waiting for subgroup objects")
	}
}
