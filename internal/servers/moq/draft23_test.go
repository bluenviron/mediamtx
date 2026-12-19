package moq_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	protomoq "github.com/bluenviron/mediamtx/internal/protocols/moq"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/catalog"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/controlmessage"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/rawconn"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
	"github.com/bluenviron/mediamtx/internal/servers/moq"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/test"
)

func startDraft23Server(t *testing.T, pm *test.PathManager) *moq.Server {
	t.Helper()

	s := &moq.Server{
		HTTP2Address: "127.0.0.1:19895",
		HTTP3Address: "127.0.0.1:19896",
		QUICAddress:  "127.0.0.1:19897",
		ServerCert:   test.CreateTempFile(t, test.TLSCertPub),
		ServerKey:    test.CreateTempFile(t, test.TLSCertKey),
		ReadTimeout:  conf.Duration(2 * time.Second),
		WriteTimeout: conf.Duration(2 * time.Second),
		PathManager:  pm,
		Parent:       test.NilLogger,
	}
	require.NoError(t, s.Initialize())
	t.Cleanup(s.Close)
	return s
}

func startDraft23Client(
	ctx context.Context,
	t *testing.T,
	transport conf.MoQTransport,
	address string,
) *protomoq.Client {
	t.Helper()

	u, err := url.Parse("moqt://" + address + "/teststream")
	require.NoError(t, err)
	client := &protomoq.Client{
		URL:          u,
		Transport:    transport,
		TLSConfig:    &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		ReadTimeout:  2 * time.Second,
		WriteTimeout: 2 * time.Second,
		Log:          test.NilLogger,
	}
	require.NoError(t, client.Initialize(ctx))
	t.Cleanup(client.Close)
	require.Equal(t, version.Draft23, client.Version())
	return client
}

func dialDraft23QUIC(ctx context.Context, t *testing.T, address string) *quic.Conn {
	t.Helper()

	peer, err := quic.DialAddr(ctx, address, &tls.Config{
		InsecureSkipVerify: true, //nolint:gosec
		NextProtos:         []string{"moqt-23"},
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { peer.CloseWithError(0, "") }) //nolint:errcheck
	return peer
}

func readDraft23Message(ctx context.Context, t *testing.T, s rawconn.ReceiveStream) controlmessage.Message {
	t.Helper()

	deadline, _ := ctx.Deadline()
	require.NoError(t, s.SetReadDeadline(deadline))
	msg, err := controlmessage.Read(s, version.Draft23)
	require.NoError(t, err)
	return msg
}

func performDraft23QUICSetup(ctx context.Context, t *testing.T, peer *quic.Conn, authority string) *quic.SendStream {
	t.Helper()

	outgoing, err := peer.OpenUniStreamSync(ctx)
	require.NoError(t, err)
	setup, err := controlmessage.Setup{Path: "/teststream", Authority: authority}.Marshal(version.Draft23)
	require.NoError(t, err)
	_, err = outgoing.Write(setup)
	require.NoError(t, err)

	incoming, err := peer.AcceptUniStream(ctx)
	require.NoError(t, err)
	require.IsType(t, &controlmessage.Setup{}, readDraft23Message(ctx, t, incoming))
	return outgoing
}

func requireQUICCloseCode(ctx context.Context, t *testing.T, peer *quic.Conn, code quic.ApplicationErrorCode) {
	t.Helper()

	select {
	case <-peer.Context().Done():
		err := context.Cause(peer.Context())
		var appErr *quic.ApplicationError
		require.ErrorAs(t, err, &appErr)
		require.True(t, appErr.Remote)
		require.Equal(t, code, appErr.ErrorCode)
	case <-ctx.Done():
		t.Fatalf("timed out waiting for close code %#x", code)
	}
}

func subscribeDraft23QUIC(
	ctx context.Context,
	t *testing.T,
	peer *quic.Conn,
	requestID uint64,
	trackName string,
) (*quic.Stream, uint64) {
	t.Helper()

	s, err := peer.OpenStreamSync(ctx)
	require.NoError(t, err)
	subscribe, err := controlmessage.Subscribe{RequestID: requestID, TrackName: trackName}.Marshal(version.Draft23)
	require.NoError(t, err)
	_, err = s.Write(subscribe)
	require.NoError(t, err)
	require.NoError(t, s.Close())

	msg := readDraft23Message(ctx, t, s)
	require.IsType(t, &controlmessage.SubscribeOk{}, msg)
	return s, msg.(*controlmessage.SubscribeOk).TrackAlias
}

func readDraft23QUICSubGroup(ctx context.Context, t *testing.T, peer *quic.Conn) receivedSubGroup {
	t.Helper()

	s, err := peer.AcceptUniStream(ctx)
	require.NoError(t, err)
	deadline, _ := ctx.Deadline()
	require.NoError(t, s.SetReadDeadline(deadline))

	var sg receivedSubGroup
	require.NoError(t, sg.header.Read(s, version.Draft23))
	require.NoError(t, sg.objects.Read(s, &sg.header, version.Draft23))
	var b [1]byte
	_, err = s.Read(b[:])
	require.ErrorIs(t, err, io.EOF)
	return sg
}

func draft23PublishingPathManager(t *testing.T) *test.PathManager {
	t.Helper()

	var published atomic.Pointer[stream.Stream]
	t.Cleanup(func() {
		if strm := published.Load(); strm != nil {
			strm.Close()
		}
	})

	return &test.PathManager{
		AddPublisherImpl: func(req defs.PathAddPublisherReq) (*defs.PathAddPublisherRes, error) {
			strm := &stream.Stream{
				OrigDesc:          req.Desc,
				ReplaceNTP:        req.ReplaceNTP,
				WriteQueueSize:    512,
				UDPMaxPayloadSize: 1462,
				Parent:            test.NilLogger,
			}
			if err := strm.Initialize(); err != nil {
				return nil, err
			}
			subStream := &stream.SubStream{Stream: strm, UseRTPPackets: req.UseRTPPackets}
			if err := subStream.Initialize(); err != nil {
				strm.Close()
				return nil, err
			}
			published.Store(strm)
			return &defs.PathAddPublisherRes{Path: &serverDummyPath{}, SubStream: subStream, AuthRes: &auth.Result{}}, nil
		},
		AddReaderImpl: func(req defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
			strm := published.Load()
			if strm == nil {
				return nil, &defs.PathNoStreamAvailableError{PathName: req.AccessRequest.Name}
			}
			return &defs.PathAddReaderRes{Path: &serverDummyPath{}, Stream: strm, AuthRes: &auth.Result{}}, nil
		},
	}
}

func TestServerDraft23PublishSubscribe(t *testing.T) {
	for _, transport := range []conf.MoQTransport{conf.MoQTransportQUIC, conf.MoQTransportWebTransport} {
		t.Run(string(transport), func(t *testing.T) {
			s := startDraft23Server(t, draft23PublishingPathManager(t))
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			address := s.QUICAddress
			if transport == conf.MoQTransportWebTransport {
				address = s.HTTP3Address
			}
			publisher := startDraft23Client(ctx, t, transport, address)

			cat := catalog.Catalog{Version: 1, Tracks: []catalog.Track{{
				Name:       "0",
				Packaging:  "loc",
				IsLive:     true,
				Codec:      "opus",
				Samplerate: 48000,
				Channels:   2,
			}}}
			encodedCatalog, err := json.Marshal(cat)
			require.NoError(t, err)
			require.NoError(t, publisher.WriteSubGroup(ctx, 0, 0, nil, encodedCatalog))
			require.NoError(t, publisher.Publish(ctx, "catalog", 0, nil))
			require.NoError(t, publisher.Publish(ctx, "0", 1, nil))

			packet := []byte{0xf8, 0xff, 0xfe}
			props := property.Properties{new(property.Timestamp(960))}
			if transport == conf.MoQTransportQUIC {
				peer := dialDraft23QUIC(ctx, t, address)
				performDraft23QUICSetup(ctx, t, peer, address)

				catalogRequest, catalogAlias := subscribeDraft23QUIC(ctx, t, peer, 0, "catalog")
				catalogSG := readDraft23QUICSubGroup(ctx, t, peer)
				require.Equal(t, catalogAlias, catalogSG.header.TrackAlias)
				require.JSONEq(t, string(encodedCatalog), string(catalogSG.objects[0].Payload))
				require.Equal(t, &controlmessage.PublishDone{
					StatusCode:  controlmessage.PublishDoneStatusTrackEnded,
					StreamCount: 1,
				}, readDraft23Message(ctx, t, catalogRequest))
				_, err = controlmessage.Read(catalogRequest, version.Draft23)
				require.ErrorIs(t, err, io.EOF)

				trackRequest, trackAlias := subscribeDraft23QUIC(ctx, t, peer, 2, "0")
				require.NoError(t, publisher.WriteSubGroup(ctx, 1, 0, props, packet))
				mediaSG := readDraft23QUICSubGroup(ctx, t, peer)
				require.Equal(t, trackAlias, mediaSG.header.TrackAlias)
				require.Equal(t, props, mediaSG.objects[0].Properties)
				require.Equal(t, packet, mediaSG.objects[0].Payload)

				require.NoError(t, trackRequest.SetReadDeadline(time.Now().Add(50*time.Millisecond)))
				_, err = controlmessage.Read(trackRequest, version.Draft23)
				require.ErrorIs(t, err, os.ErrDeadlineExceeded)
				return
			}

			reader := startDraft23Client(ctx, t, transport, address)
			received := make(chan subgroup.Objects, 1)
			onSubGroup := func(_ context.Context, _ subgroup.Header, objs subgroup.Objects) error {
				received <- objs
				return nil
			}
			require.NoError(t, reader.Subscribe(ctx, "catalog", onSubGroup))
			select {
			case objs := <-received:
				require.JSONEq(t, string(encodedCatalog), string(objs[0].Payload))
			case <-ctx.Done():
				t.Fatal("timed out waiting for catalog")
			}
			require.NoError(t, reader.Subscribe(ctx, "0", onSubGroup))
			require.NoError(t, publisher.WriteSubGroup(ctx, 1, 0, props, packet))
			select {
			case objs := <-received:
				require.Equal(t, props, objs[0].Properties)
				require.Equal(t, packet, objs[0].Payload)
			case <-ctx.Done():
				t.Fatal("timed out waiting for media")
			}
		})
	}
}

func TestServerDraft23CloseCodes(t *testing.T) {
	for _, op := range []string{"setup FIN", "setup reset", "oversized setup", "oversized request"} {
		t.Run(op, func(t *testing.T) {
			s := startDraft23Server(t, &test.PathManager{})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			peer := dialDraft23QUIC(ctx, t, s.QUICAddress)

			if op == "oversized setup" {
				setup, err := peer.OpenUniStreamSync(ctx)
				require.NoError(t, err)
				_, err = setup.Write([]byte{0xaf, 0x00, 0xc1, 0x00, 0x00}) // SETUP length 65,536, no body.
				require.NoError(t, err)
				requireQUICCloseCode(ctx, t, peer, 0x401)
				return
			}

			setup := performDraft23QUICSetup(ctx, t, peer, s.QUICAddress)
			switch op {
			case "setup FIN", "setup reset":
				require.Eventually(t, func() bool {
					list, err := s.APISessionsList()
					return err == nil && len(list.Items) == 1 && list.Items[0].Path == "teststream"
				}, time.Second, 10*time.Millisecond)
				if op == "setup FIN" {
					require.NoError(t, setup.Close())
				} else {
					setup.CancelWrite(0)
				}
				requireQUICCloseCode(ctx, t, peer, 0x306)

			case "oversized request":
				request, err := peer.OpenStreamSync(ctx)
				require.NoError(t, err)
				_, err = request.Write([]byte{0x03, 0xc1, 0x00, 0x00}) // SUBSCRIBE length 65,536, no body.
				require.NoError(t, err)
				requireQUICCloseCode(ctx, t, peer, 0x401)
			}
		})
	}
}

func TestServerDraft23InvalidParameter(t *testing.T) {
	for _, ca := range []struct {
		name   string
		params []byte
	}{
		{"unknown", []byte{0x7e, 0x00}},
		{"invalid paused value", []byte{0x11, 0x02}},
	} {
		t.Run(ca.name, func(t *testing.T) {
			s := startDraft23Server(t, &test.PathManager{})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			peer := dialDraft23QUIC(ctx, t, s.QUICAddress)
			performDraft23QUICSetup(ctx, t, peer, s.QUICAddress)

			request, err := peer.OpenStreamSync(ctx)
			require.NoError(t, err)
			wire := append([]byte{0x03, byte(5 + len(ca.params)), 0x00, 0x00, 0x01, 't', 0x01}, ca.params...)
			_, err = request.Write(wire)
			require.NoError(t, err)
			requireQUICCloseCode(ctx, t, peer, 0x305)
		})
	}
}

func TestDraft23PublishOnlyClientSetupFIN(t *testing.T) {
	const setupTimeout = time.Second
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	cert, err := tls.X509KeyPair(test.TLSCertPub, test.TLSCertKey)
	require.NoError(t, err)
	listener, err := quic.ListenAddr("127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{"moqt-23"},
	}, nil)
	require.NoError(t, err)
	defer listener.Close() //nolint:errcheck

	u, err := url.Parse("moqt://user:pass@" + listener.Addr().String() + "/teststream?x=1")
	require.NoError(t, err)
	client := &protomoq.Client{
		URL:          u,
		TLSConfig:    &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		ReadTimeout:  setupTimeout,
		WriteTimeout: 2 * time.Second,
		Log:          test.NilLogger,
	}
	result := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		err2 := client.Initialize(ctx)
		if err2 == nil {
			err2 = client.Publish(ctx, "0", 1, nil)
		}
		if err2 == nil {
			err2 = client.Publish(ctx, "1", 2, nil)
		}
		result <- err2
	}()
	t.Cleanup(func() {
		<-finished
		client.Close()
	})

	peer, err := listener.Accept(ctx)
	require.NoError(t, err)
	defer peer.CloseWithError(0, "") //nolint:errcheck

	clientSetup, err := peer.AcceptUniStream(ctx)
	require.NoError(t, err)
	setup := readDraft23Message(ctx, t, clientSetup)
	require.Equal(t, &controlmessage.Setup{Path: "/teststream?x=1", Authority: u.Host}, setup)

	serverSetup, err := peer.OpenUniStreamSync(ctx)
	require.NoError(t, err)
	serverSetupMsg, err := controlmessage.Setup{}.Marshal(version.Draft23)
	require.NoError(t, err)
	_, err = serverSetup.Write(serverSetupMsg)
	require.NoError(t, err)

	for _, id := range []uint64{0, 2} {
		request, acceptErr := peer.AcceptStream(ctx)
		require.NoError(t, acceptErr)
		msg := readDraft23Message(ctx, t, request)
		require.IsType(t, &controlmessage.Publish{}, msg)
		require.Equal(t, id, msg.(*controlmessage.Publish).RequestID)
		requestOk, marshalErr := controlmessage.RequestOk{}.Marshal(version.Draft23)
		require.NoError(t, marshalErr)
		_, err = request.Write(requestOk)
		require.NoError(t, err)
	}
	select {
	case err = <-result:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("timed out waiting for publish acknowledgment")
	}

	require.NoError(t, clientSetup.SetReadDeadline(time.Now().Add(setupTimeout+100*time.Millisecond)))
	_, err = controlmessage.Read(clientSetup, version.Draft23)
	require.ErrorIs(t, err, os.ErrDeadlineExceeded)

	require.NoError(t, serverSetup.Close())
	requireQUICCloseCode(ctx, t, peer, 0x306)
	waitErr := make(chan error, 1)
	go func() { waitErr <- client.Wait() }()
	select {
	case err = <-waitErr:
		require.Error(t, err)
	case <-ctx.Done():
		t.Fatal("timed out waiting for client error")
	}
}
