//nolint:dupl
package moq_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
	"github.com/quic-go/webtransport-go"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/externalcmd"
	"github.com/bluenviron/mediamtx/internal/logger"
	protomoq "github.com/bluenviron/mediamtx/internal/protocols/moq"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/catalog"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/conn"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/controlmessage"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/rawconn"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
	"github.com/bluenviron/mediamtx/internal/servers/moq"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/test"
	"github.com/bluenviron/mediamtx/internal/unit"
)

func performWTSetup(ctx context.Context, t *testing.T, sx *webtransport.Session, versio version.Version) {
	t.Helper()

	setupStream, err := sx.AcceptUniStream(ctx)
	require.NoError(t, err)

	setupMsg, err := controlmessage.Read(setupStream, versio)
	require.NoError(t, err)
	require.Equal(t, &controlmessage.Setup{}, setupMsg)

	clientSetup, err := sx.OpenUniStreamSync(ctx)
	require.NoError(t, err)

	marshaled2, err := controlmessage.Setup{}.Marshal(versio)
	require.NoError(t, err)
	_, err = clientSetup.Write(marshaled2)
	require.NoError(t, err)
}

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
) (*quic.Stream, *controlmessage.SubscribeOk) {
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
	return s, msg.(*controlmessage.SubscribeOk)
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

type serverDummyPath struct{}

func (p *serverDummyPath) Name() string                                  { return "teststream" }
func (p *serverDummyPath) SafeConf() *conf.Path                          { return &conf.Path{} }
func (p *serverDummyPath) ExternalCmdEnv() externalcmd.Environment       { return externalcmd.Environment{} }
func (p *serverDummyPath) RemovePublisher(_ defs.PathRemovePublisherReq) {}
func (p *serverDummyPath) RemoveReader(_ defs.PathRemoveReaderReq)       {}

type logRecorder struct {
	mutex sync.Mutex
	logs  []string
}

func (l *logRecorder) Log(_ logger.Level, format string, args ...any) {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	l.logs = append(l.logs, fmt.Sprintf(format, args...))
}

func (l *logRecorder) OnFatalError(context.Context, error) {
}

func (l *logRecorder) contains(substr string) bool {
	l.mutex.Lock()
	defer l.mutex.Unlock()

	for _, entry := range l.logs {
		if strings.Contains(entry, substr) {
			return true
		}
	}
	return false
}

type receivedSubGroup struct {
	header  subgroup.Header
	objects subgroup.Objects
}

func TestServerReadExpiration(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{test.UniqueMediaH264()}}
	strm := &stream.Stream{
		OrigDesc:          desc,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		Parent:            test.NilLogger,
	}
	require.NoError(t, strm.Initialize())
	defer strm.Close()

	pm := &test.PathManager{
		AddReaderImpl: func(_ defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
			expiresAt := time.Now().Add(3 * time.Second)
			return &defs.PathAddReaderRes{
				Path:    &serverDummyPath{},
				Stream:  strm,
				AuthRes: &auth.Result{User: "somebody", ExpiresAt: &expiresAt},
			}, nil
		},
	}
	s := &moq.Server{
		HTTP2Address: "127.0.0.1:19895",
		HTTP3Address: "127.0.0.1:19896",
		QUICAddress:  "127.0.0.1:19897",
		ServerCert:   test.CreateTempFile(t, test.TLSCertPub),
		ServerKey:    test.CreateTempFile(t, test.TLSCertKey),
		ReadTimeout:  conf.Duration(10 * time.Second),
		WriteTimeout: conf.Duration(10 * time.Second),
		PathManager:  pm,
		Parent:       test.NilLogger,
	}
	require.NoError(t, s.Initialize())
	defer s.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	u, err := url.Parse("moqt://127.0.0.1:19896/teststream")
	require.NoError(t, err)
	client := &protomoq.Client{
		URL:             u,
		Transport:       conf.MoQTransportWebTransport,
		TLSConfig:       &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		ClientProtocols: []version.Version{version.Draft19},
		Log:             test.NilLogger,
	}
	require.NoError(t, client.Initialize(ctx))
	defer client.Close()
	require.NoError(t, client.Subscribe(ctx, "catalog",
		func(_ property.Properties) (protomoq.OnSubGroupFunc, error) {
			return func(context.Context, subgroup.Header, subgroup.Objects) error {
				return nil
			}, nil
		}))

	require.Eventually(t, func() bool {
		list, listErr := s.APISessionsList()
		return listErr == nil && len(list.Items) == 1 && list.Items[0].State == defs.APIMoQSessionStateRead
	}, time.Second, 10*time.Millisecond)
	list, err := s.APISessionsList()
	require.NoError(t, err)
	require.Equal(t, "somebody", list.Items[0].User)
	require.NotNil(t, list.Items[0].ExpiresAt)
	require.Eventually(t, func() bool {
		currentList, listErr := s.APISessionsList()
		return listErr == nil && len(currentList.Items) == 0
	}, 5*time.Second, 20*time.Millisecond)
}

func TestServerPublishExpiration(t *testing.T) {
	strm := &stream.Stream{
		OrigDesc:          &description.Session{Medias: []*description.Media{test.UniqueMediaH264()}},
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		Parent:            test.NilLogger,
	}
	require.NoError(t, strm.Initialize())
	defer strm.Close()

	subStream := &stream.SubStream{Stream: strm, UseRTPPackets: false}
	require.NoError(t, subStream.Initialize())

	pm := &test.PathManager{
		AddPublisherImpl: func(_ defs.PathAddPublisherReq) (*defs.PathAddPublisherRes, error) {
			expiresAt := time.Now().Add(2 * time.Second)
			return &defs.PathAddPublisherRes{
				Path:      &serverDummyPath{},
				SubStream: subStream,
				AuthRes:   &auth.Result{ExpiresAt: &expiresAt},
			}, nil
		},
	}
	logs := &logRecorder{}
	s := &moq.Server{
		HTTP2Address: "127.0.0.1:19895",
		HTTP3Address: "127.0.0.1:19896",
		QUICAddress:  "127.0.0.1:19897",
		ServerCert:   test.CreateTempFile(t, test.TLSCertPub),
		ServerKey:    test.CreateTempFile(t, test.TLSCertKey),
		ReadTimeout:  conf.Duration(10 * time.Second),
		WriteTimeout: conf.Duration(10 * time.Second),
		PathManager:  pm,
		Parent:       logs,
	}
	require.NoError(t, s.Initialize())
	defer s.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	u, err := url.Parse("moqt://127.0.0.1:19897/teststream")
	require.NoError(t, err)
	client := &protomoq.Client{
		URL:       u,
		Transport: conf.MoQTransportQUIC,
		TLSConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		Log:       test.NilLogger,
	}
	require.NoError(t, client.Initialize(ctx))
	defer client.Close()

	require.True(t, logs.contains("[s->c] SETUP path= authority="))

	cat, err := json.Marshal(catalog.Catalog{Version: catalog.Version, Tracks: []catalog.Track{{
		Name:      "0",
		Packaging: "loc",
		IsLive:    true,
		Codec:     "avc3.640028",
	}}})
	require.NoError(t, err)
	require.NoError(t, client.WriteSubGroup(ctx, 0, 0, nil, cat))
	require.NoError(t, client.Publish(ctx, "catalog", 0, nil))
	require.True(t, logs.contains("[s->c] REQUEST_OK"))

	require.Eventually(t, func() bool {
		list, listErr := s.APISessionsList()
		return listErr == nil && len(list.Items) == 1 && list.Items[0].State == defs.APIMoQSessionStatePublish
	}, time.Second, 10*time.Millisecond)
	require.Eventually(t, func() bool {
		return logs.contains("closed: session expired")
	}, 5*time.Second, 20*time.Millisecond)
}

func TestServer(t *testing.T) {
	for _, ca := range []struct {
		name            string
		clientProtocols []version.Version
		expectedVersion version.Version
		catalogName     string
	}{
		{
			name:            "draft-17",
			clientProtocols: []version.Version{version.Draft17},
			expectedVersion: version.Draft17,
		},
		{
			name:            "draft-18",
			clientProtocols: []version.Version{version.Draft18},
			expectedVersion: version.Draft18,
		},
		{
			name:            "draft-19",
			clientProtocols: []version.Version{version.Draft19},
			expectedVersion: version.Draft19,
		},
		{
			name:            "draft-20",
			clientProtocols: []version.Version{version.Draft20},
			expectedVersion: version.Draft20,
		},
		{
			name:            "draft-21",
			clientProtocols: []version.Version{version.Draft21},
			expectedVersion: version.Draft21,
		},
		{
			name:            "draft-22",
			clientProtocols: []version.Version{version.Draft22},
			expectedVersion: version.Draft22,
		},
		{
			name:            "draft-23-preferred",
			clientProtocols: []version.Version{version.Draft22, version.Draft23},
			expectedVersion: version.Draft23,
		},
		{
			name:            "draft-19-preferred",
			clientProtocols: []version.Version{version.Draft19, version.Draft18},
			expectedVersion: version.Draft19,
		},
		{
			name:            "highest-preferred",
			clientProtocols: []version.Version{version.Draft17, version.Draft18, version.Draft19},
			expectedVersion: version.Draft19,
		},
		{
			name:            "legacy-catalog",
			clientProtocols: []version.Version{version.Draft19},
			expectedVersion: version.Draft19,
			catalogName:     ".catalog",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			desc := &description.Session{Medias: []*description.Media{test.UniqueMediaH264()}}
			strm := &stream.Stream{
				OrigDesc:          desc,
				WriteQueueSize:    512,
				UDPMaxPayloadSize: 1462,
				Parent:            test.NilLogger,
			}
			err := strm.Initialize()
			require.NoError(t, err)
			defer strm.Close()

			pm := &test.PathManager{
				FindPathConfImpl: func(_ defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
					return &defs.PathFindPathConfRes{Conf: &conf.Path{}, AuthRes: &auth.Result{}}, nil
				},
				AddReaderImpl: func(_ defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
					return &defs.PathAddReaderRes{
						Path:    &serverDummyPath{},
						Stream:  strm,
						AuthRes: &auth.Result{User: "reader"},
					}, nil
				},
			}

			serverCertFile := test.CreateTempFile(t, test.TLSCertPub)
			serverKeyFile := test.CreateTempFile(t, test.TLSCertKey)

			s := &moq.Server{
				HTTP2Address:   "127.0.0.1:19895",
				HTTP3Address:   "127.0.0.1:19896",
				QUICAddress:    "127.0.0.1:19897",
				ServerCert:     serverCertFile,
				ServerKey:      serverKeyFile,
				AllowOrigins:   []string{"*"},
				TrustedProxies: conf.IPNetworks{},
				ReadTimeout:    conf.Duration(10 * time.Second),
				WriteTimeout:   conf.Duration(10 * time.Second),
				PathManager:    pm,
				Parent:         test.NilLogger,
			}
			err = s.Initialize()
			require.NoError(t, err)
			defer s.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			u, err := url.Parse("moqt://127.0.0.1:19896/teststream")
			require.NoError(t, err)

			client := &protomoq.Client{
				URL:             u,
				Transport:       conf.MoQTransportWebTransport,
				TLSConfig:       &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
				ClientProtocols: ca.clientProtocols,
				Log:             test.NilLogger,
			}
			err = client.Initialize(ctx)
			require.NoError(t, err)
			defer client.Close()

			require.Equal(t, ca.expectedVersion, client.Version())

			sessions, err := s.APISessionsList()
			require.NoError(t, err)
			require.Len(t, sessions.Items, 1)
			require.Equal(t, defs.APIMoQVersion(ca.expectedVersion.String()), sessions.Items[0].Version)
			require.Equal(t, defs.APIMoQSessionTransportWebTransport, sessions.Items[0].Transport)

			received := make(chan subgroup.Objects, 1)
			catalogName := ca.catalogName
			if catalogName == "" {
				catalogName = "catalog"
			}
			err = client.Subscribe(ctx, catalogName, func(_ property.Properties) (protomoq.OnSubGroupFunc, error) {
				return func(_ context.Context, _ subgroup.Header, objs subgroup.Objects) error {
					received <- objs
					return nil
				}, nil
			})
			require.NoError(t, err)

			select {
			case catalogObjs := <-received:
				var cat catalog.Catalog
				err = json.Unmarshal(catalogObjs[0].Payload, &cat)
				require.NoError(t, err)

				require.Equal(t, catalog.Catalog{
					Version: catalog.Version,
					Tracks: []catalog.Track{{
						Name:      "0",
						Packaging: "loc",
						IsLive:    true,
						Codec:     "avc1.640028",
						Bitrate:   200_000_000,
					}},
				}, cat)

			case <-ctx.Done():
				t.Fatal("timeout waiting for catalog")
			}

			sessions, err = s.APISessionsList()
			require.NoError(t, err)
			require.Len(t, sessions.Items, 1)
			require.Equal(t, "reader", sessions.Items[0].User)
		})
	}
}

func TestServerWebTransportSubscriptionControlStreamLifetime(t *testing.T) {
	const readTimeout = 500 * time.Millisecond

	desc := &description.Session{Medias: []*description.Media{test.UniqueMediaH264()}}
	strm := &stream.Stream{
		OrigDesc:          desc,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	subStream := &stream.SubStream{
		Stream:        strm,
		UseRTPPackets: false,
	}
	err = subStream.Initialize()
	require.NoError(t, err)

	pm := &test.PathManager{
		FindPathConfImpl: func(_ defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
			return &defs.PathFindPathConfRes{Conf: &conf.Path{}, AuthRes: &auth.Result{}}, nil
		},
		AddReaderImpl: func(_ defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
			return &defs.PathAddReaderRes{Path: &serverDummyPath{}, Stream: strm, AuthRes: &auth.Result{}}, nil
		},
	}

	serverCertFile := test.CreateTempFile(t, test.TLSCertPub)
	serverKeyFile := test.CreateTempFile(t, test.TLSCertKey)

	s := &moq.Server{
		HTTP2Address:   "127.0.0.1:19895",
		HTTP3Address:   "127.0.0.1:19896",
		QUICAddress:    "127.0.0.1:19897",
		ServerCert:     serverCertFile,
		ServerKey:      serverKeyFile,
		AllowOrigins:   []string{"*"},
		TrustedProxies: conf.IPNetworks{},
		ReadTimeout:    conf.Duration(readTimeout),
		WriteTimeout:   conf.Duration(10 * time.Second),
		PathManager:    pm,
		Parent:         test.NilLogger,
	}
	err = s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	d := &webtransport.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		QUICConfig: &quic.Config{
			EnableDatagrams:                  true,
			EnableStreamResetPartialDelivery: true,
		},
		ApplicationProtocols: []string{"moqt-19"},
	}
	defer d.Close() //nolint:errcheck

	res, sx, err := d.Dial(ctx, "https://127.0.0.1:19896/teststream", nil)
	require.NoError(t, err)
	defer sx.CloseWithError(0, "") //nolint:errcheck
	defer res.Body.Close()         //nolint:errcheck

	performWTSetup(ctx, t, sx, version.Draft19)

	subscribe := func(requestID uint64, trackName string) *webtransport.Stream {
		bidi, openErr := sx.OpenStreamSync(ctx)
		require.NoError(t, openErr)

		marshaled3, marshalErr := controlmessage.Subscribe{
			RequestID: requestID,
			TrackName: trackName,
		}.Marshal(version.Draft19)
		require.NoError(t, marshalErr)

		_, writeErr := bidi.Write(marshaled3)
		require.NoError(t, writeErr)

		msg, readErr := controlmessage.Read(bidi, version.Draft19)
		require.NoError(t, readErr)
		require.IsType(t, &controlmessage.SubscribeOk{}, msg)

		return bidi
	}

	catalogBidi := subscribe(1, "catalog")
	require.NoError(t, catalogBidi.Close())
	deadline, _ := ctx.Deadline()
	require.NoError(t, catalogBidi.SetReadDeadline(deadline))

	catalogDataStream, err := sx.AcceptUniStream(ctx)
	require.NoError(t, err)
	require.NoError(t, catalogDataStream.SetReadDeadline(deadline))

	var catalogHeader subgroup.Header
	err = catalogHeader.Read(catalogDataStream, version.Draft19)
	require.NoError(t, err)
	var catalogObjs subgroup.Objects
	err = catalogObjs.Read(catalogDataStream, &catalogHeader, version.Draft19)
	require.NoError(t, err)
	var trailing [1]byte
	n, err := catalogDataStream.Read(trailing[:])
	require.ErrorIs(t, err, io.EOF)
	require.Zero(t, n)

	msg, err := controlmessage.Read(catalogBidi, version.Draft19)
	require.NoError(t, err)
	require.Equal(t, &controlmessage.PublishDone{
		StatusCode:  controlmessage.PublishDoneStatusTrackEnded,
		StreamCount: 1,
	}, msg)
	_, err = controlmessage.Read(catalogBidi, version.Draft19)
	require.ErrorIs(t, err, io.EOF)

	var cat catalog.Catalog
	err = json.Unmarshal(catalogObjs[0].Payload, &cat)
	require.NoError(t, err)
	require.Len(t, cat.Tracks, 1)

	trackBidi := subscribe(2, "0")
	require.NoError(t, trackBidi.Close())
	trackBidi2 := subscribe(3, "0")
	defer trackBidi2.Close() //nolint:errcheck

	go func() {
		time.Sleep(2 * readTimeout)
		subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
			PTS:     0,
			Payload: unit.PayloadH264{{5, 1}},
		})
	}()

	readSubGroup := func() receivedSubGroup {
		frameStream, acceptErr := sx.AcceptUniStream(ctx)
		require.NoError(t, acceptErr)

		var frameSG receivedSubGroup
		readErr := frameSG.header.Read(frameStream, version.Draft19)
		require.NoError(t, readErr)
		readErr = frameSG.objects.Read(frameStream, &frameSG.header, version.Draft19)
		require.NoError(t, readErr)
		return frameSG
	}

	frameSG := readSubGroup()
	frameSG2 := readSubGroup()

	expectedPayload, err := h264.AVCC([][]byte{test.FormatH264.SPS, test.FormatH264.PPS, {5, 1}}).Marshal()
	require.NoError(t, err)
	require.Equal(t, expectedPayload, frameSG.objects[0].Payload)
	require.Equal(t, expectedPayload, frameSG2.objects[0].Payload)
	require.ElementsMatch(t, []uint64{2, 3}, []uint64{frameSG.header.TrackAlias, frameSG2.header.TrackAlias})

	trackBidi.CancelRead(0)
	_, err = sx.AcceptUniStream(ctx)
	require.ErrorIs(t, err, &webtransport.SessionError{Remote: true})
}

func TestServerNativeQUICSubscribe(t *testing.T) {
	for _, ca := range []struct {
		name            string
		clientProtocols []version.Version
		expectedVersion version.Version
		catalogName     string
	}{
		{
			name:            "draft-17",
			clientProtocols: []version.Version{version.Draft17},
			expectedVersion: version.Draft17,
		},
		{
			name:            "draft-20",
			clientProtocols: []version.Version{version.Draft20},
			expectedVersion: version.Draft20,
		},
		{
			name:            "draft-21",
			clientProtocols: []version.Version{version.Draft21},
			expectedVersion: version.Draft21,
		},
		{
			name:            "draft-22",
			clientProtocols: []version.Version{version.Draft22},
			expectedVersion: version.Draft22,
		},
		{
			name:            "draft-23-preferred",
			clientProtocols: []version.Version{version.Draft22, version.Draft23},
			expectedVersion: version.Draft23,
		},
		{
			name:            "default",
			expectedVersion: version.Draft23,
		},
		{
			name:            "legacy-catalog",
			clientProtocols: []version.Version{version.Draft19},
			expectedVersion: version.Draft19,
			catalogName:     ".catalog",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			desc := &description.Session{Medias: []*description.Media{test.UniqueMediaH264()}}
			strm := &stream.Stream{
				OrigDesc:          desc,
				WriteQueueSize:    512,
				UDPMaxPayloadSize: 1462,
				Parent:            test.NilLogger,
			}
			err := strm.Initialize()
			require.NoError(t, err)
			defer strm.Close()

			pm := &test.PathManager{
				FindPathConfImpl: func(_ defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
					return &defs.PathFindPathConfRes{Conf: &conf.Path{}, AuthRes: &auth.Result{}}, nil
				},
				AddReaderImpl: func(_ defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
					return &defs.PathAddReaderRes{Path: &serverDummyPath{}, Stream: strm, AuthRes: &auth.Result{}}, nil
				},
			}

			serverCertFile := test.CreateTempFile(t, test.TLSCertPub)
			serverKeyFile := test.CreateTempFile(t, test.TLSCertKey)

			s := &moq.Server{
				HTTP2Address:   "127.0.0.1:19895",
				HTTP3Address:   "127.0.0.1:19896",
				QUICAddress:    "127.0.0.1:19897",
				ServerCert:     serverCertFile,
				ServerKey:      serverKeyFile,
				AllowOrigins:   []string{"*"},
				TrustedProxies: conf.IPNetworks{},
				ReadTimeout:    conf.Duration(10 * time.Second),
				WriteTimeout:   conf.Duration(10 * time.Second),
				PathManager:    pm,
				Parent:         test.NilLogger,
			}
			err = s.Initialize()
			require.NoError(t, err)
			defer s.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			u, err := url.Parse("moqt://127.0.0.1:19897/teststream")
			require.NoError(t, err)

			client := &protomoq.Client{
				URL:             u,
				Transport:       conf.MoQTransportQUIC,
				TLSConfig:       &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
				ClientProtocols: ca.clientProtocols,
				Log:             test.NilLogger,
			}
			err = client.Initialize(ctx)
			require.NoError(t, err)
			defer client.Close()

			require.Equal(t, ca.expectedVersion, client.Version())

			received := make(chan subgroup.Objects, 1)
			catalogName := ca.catalogName
			if catalogName == "" {
				catalogName = "catalog"
			}
			err = client.Subscribe(ctx, catalogName, func(_ property.Properties) (protomoq.OnSubGroupFunc, error) {
				return func(_ context.Context, _ subgroup.Header, objs subgroup.Objects) error {
					received <- objs
					return nil
				}, nil
			})
			require.NoError(t, err)

			sessions, err := s.APISessionsList()
			require.NoError(t, err)
			require.Len(t, sessions.Items, 1)
			require.Equal(t, defs.APIMoQVersion(ca.expectedVersion.String()), sessions.Items[0].Version)
			require.Equal(t, defs.APIMoQSessionTransportQUIC, sessions.Items[0].Transport)

			select {
			case catalogObjs := <-received:
				var cat catalog.Catalog
				err = json.Unmarshal(catalogObjs[0].Payload, &cat)
				require.NoError(t, err)
				require.Equal(t, catalog.Catalog{
					Version: catalog.Version,
					Tracks: []catalog.Track{{
						Name:      "0",
						Packaging: "loc",
						IsLive:    true,
						Codec:     "avc1.640028",
						Bitrate:   200_000_000,
					}},
				}, cat)

			case <-ctx.Done():
				t.Fatal("timeout waiting for catalog")
			}
		})
	}
}

func TestServerNativeQUICSetupStream(t *testing.T) {
	for _, ca := range []version.Version{version.Draft17, version.Draft22} {
		t.Run(ca.String(), func(t *testing.T) {
			pm := &test.PathManager{
				FindPathConfImpl: func(_ defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
					return &defs.PathFindPathConfRes{Conf: &conf.Path{}, AuthRes: &auth.Result{}}, nil
				},
			}

			serverCertFile := test.CreateTempFile(t, test.TLSCertPub)
			serverKeyFile := test.CreateTempFile(t, test.TLSCertKey)

			s := &moq.Server{
				HTTP2Address:   "127.0.0.1:19895",
				HTTP3Address:   "127.0.0.1:19896",
				QUICAddress:    "127.0.0.1:19897",
				ServerCert:     serverCertFile,
				ServerKey:      serverKeyFile,
				AllowOrigins:   []string{"*"},
				TrustedProxies: conf.IPNetworks{},
				ReadTimeout:    conf.Duration(10 * time.Second),
				WriteTimeout:   conf.Duration(10 * time.Second),
				PathManager:    pm,
				Parent:         test.NilLogger,
			}
			err := s.Initialize()
			require.NoError(t, err)
			defer s.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			c, err := quic.DialAddr(ctx, "127.0.0.1:19897", &tls.Config{
				InsecureSkipVerify: true, //nolint:gosec
				NextProtos:         []string{ca.String()},
			}, nil)
			require.NoError(t, err)
			defer c.CloseWithError(0, "") //nolint:errcheck

			w, err := c.OpenUniStreamSync(ctx)
			require.NoError(t, err)
			marshaled6, err := controlmessage.Setup{Path: "/teststream"}.Marshal(ca)
			require.NoError(t, err)
			_, err = w.Write(marshaled6)
			require.NoError(t, err)

			r, err := c.AcceptUniStream(ctx)
			require.NoError(t, err)

			msg, err := controlmessage.Read(r, ca)
			require.NoError(t, err)
			require.Equal(t, &controlmessage.Setup{}, msg)

			// the SETUP stream must stay open for the whole session.
			r.SetReadDeadline(time.Now().Add(200 * time.Millisecond)) //nolint:errcheck
			_, err = r.Read(make([]byte, 1))
			require.ErrorIs(t, err, os.ErrDeadlineExceeded)

			require.NoError(t, w.Close())
			requireQUICCloseCode(ctx, t, c, 0x3)
		})
	}
}

func TestServerPublishCatalogNames(t *testing.T) {
	for _, catalogName := range []string{"catalog", ".catalog"} {
		t.Run(catalogName, func(t *testing.T) {
			serverCertFile := test.CreateTempFile(t, test.TLSCertPub)
			serverKeyFile := test.CreateTempFile(t, test.TLSCertKey)

			strm := &stream.Stream{
				OrigDesc:          &description.Session{Medias: []*description.Media{test.UniqueMediaH264()}},
				WriteQueueSize:    512,
				UDPMaxPayloadSize: 1462,
				Parent:            test.NilLogger,
			}
			err := strm.Initialize()
			require.NoError(t, err)
			defer strm.Close()

			subStream := &stream.SubStream{Stream: strm, UseRTPPackets: false}
			err = subStream.Initialize()
			require.NoError(t, err)

			published := make(chan *description.Session, 1)
			pm := &test.PathManager{
				AddPublisherImpl: func(req defs.PathAddPublisherReq) (*defs.PathAddPublisherRes, error) {
					published <- req.Desc
					return &defs.PathAddPublisherRes{
						Path:      &serverDummyPath{},
						SubStream: subStream,
						AuthRes:   &auth.Result{User: "publisher"},
					}, nil
				},
			}

			s := &moq.Server{
				HTTP2Address:   "127.0.0.1:19895",
				HTTP3Address:   "127.0.0.1:19896",
				QUICAddress:    "127.0.0.1:19897",
				ServerCert:     serverCertFile,
				ServerKey:      serverKeyFile,
				AllowOrigins:   []string{"*"},
				TrustedProxies: conf.IPNetworks{},
				ReadTimeout:    conf.Duration(10 * time.Second),
				WriteTimeout:   conf.Duration(10 * time.Second),
				PathManager:    pm,
				Parent:         test.NilLogger,
			}
			err = s.Initialize()
			require.NoError(t, err)
			defer s.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			u, err := url.Parse("moqt://127.0.0.1:19897/teststream")
			require.NoError(t, err)

			client := &protomoq.Client{
				URL:       u,
				Transport: conf.MoQTransportQUIC,
				TLSConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
				Log:       test.NilLogger,
			}
			err = client.Initialize(ctx)
			require.NoError(t, err)
			defer client.Close()

			cat, err := json.Marshal(catalog.Catalog{Version: catalog.Version, Tracks: []catalog.Track{{
				Name:      "0",
				Packaging: "loc",
				IsLive:    true,
				Codec:     "avc3.640028",
			}}})
			require.NoError(t, err)

			err = client.WriteSubGroup(ctx, 0, 0, nil, cat)
			require.NoError(t, err)
			err = client.Publish(ctx, catalogName, 0, nil)
			require.NoError(t, err)

			select {
			case desc := <-published:
				require.Len(t, desc.Medias, 1)
			case <-ctx.Done():
				t.Fatal("timeout waiting for catalog publication")
			}

			require.Eventually(t, func() bool {
				sessions, listErr := s.APISessionsList()
				return listErr == nil && len(sessions.Items) == 1 && sessions.Items[0].User == "publisher"
			}, time.Second, 10*time.Millisecond)
		})
	}
}

func TestServerPublishInvalidCatalog(t *testing.T) {
	s := &moq.Server{
		HTTP2Address: "127.0.0.1:19895",
		HTTP3Address: "127.0.0.1:19896",
		QUICAddress:  "127.0.0.1:19897",
		ServerCert:   test.CreateTempFile(t, test.TLSCertPub),
		ServerKey:    test.CreateTempFile(t, test.TLSCertKey),
		ReadTimeout:  conf.Duration(500 * time.Millisecond),
		WriteTimeout: conf.Duration(10 * time.Second),
		PathManager:  &test.PathManager{},
		Parent:       test.NilLogger,
	}
	require.NoError(t, s.Initialize())
	defer s.Close()

	deadline := time.Now().Add(5 * time.Second)
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	defer cancel()

	vers := version.Draft19
	quicConn, err := quic.DialAddr(ctx, s.QUICAddress, &tls.Config{
		InsecureSkipVerify: true, //nolint:gosec
		NextProtos:         []string{vers.String()},
	}, nil)
	require.NoError(t, err)
	client := &conn.Conn{Raw: &rawconn.QUIC{Conn: quicConn}, Version: vers, Log: test.NilLogger}
	defer client.CloseWithError(0, "")

	setup, err := client.OpenUniStreamSync(ctx)
	require.NoError(t, err)
	require.NoError(t, setup.WriteMessage(&controlmessage.Setup{Path: "/teststream"}))

	cat, err := json.Marshal(catalog.Catalog{Version: catalog.Version, Tracks: []catalog.Track{{
		Name:          "0",
		Packaging:     "loc",
		IsLive:        true,
		Codec:         "mp4a.40.2",
		ChannelConfig: "2",
	}}})
	require.NoError(t, err)
	data, err := client.OpenUniStreamSync(ctx)
	require.NoError(t, err)
	require.NoError(t, data.WriteSubGroup(
		subgroup.Header{IsFirstObject: true, TrackAlias: 0, GroupID: 0},
		subgroup.Objects{{Payload: cat}},
	))
	require.NoError(t, data.Close())

	bidi, err := client.OpenStreamSync(ctx)
	require.NoError(t, err)
	require.NoError(t, bidi.SetReadDeadline(deadline))
	require.NoError(t, bidi.WriteMessage(&controlmessage.Publish{RequestID: 1, TrackName: "catalog"}))
	msg, err := bidi.ReadMessage()
	require.NoError(t, err)
	require.Equal(t, &controlmessage.RequestError{
		Code:   controlmessage.RequestErrorCodeUninterested,
		Reason: "invalid AAC sample rate: 0",
	}, msg)

	// The server must clean up even if the client does not close its side of the request stream.
	require.Eventually(t, func() bool {
		sessions, listErr := s.APISessionsList()
		return listErr == nil && len(sessions.Items) == 0
	}, 3*time.Second, 10*time.Millisecond)
}

func TestServerAuthError(t *testing.T) {
	serverCertFile := test.CreateTempFile(t, test.TLSCertPub)
	serverKeyFile := test.CreateTempFile(t, test.TLSCertKey)

	for _, ca := range []string{
		"read page",
		"publish page",
		"subscribe",
		"publish",
	} {
		t.Run(ca, func(t *testing.T) {
			switch ca {
			case "read page", "publish page":
				pm := &test.PathManager{
					FindPathConfImpl: func(req defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
						if req.AccessRequest.Credentials.User == "" && req.AccessRequest.Credentials.Pass == "" {
							return nil, &auth.Error{AskCredentials: true, Wrapped: fmt.Errorf("auth error")}
						}

						return nil, &auth.Error{Wrapped: fmt.Errorf("auth error")}
					},
				}
				s := &moq.Server{
					HTTP2Address:   "127.0.0.1:19895",
					HTTP3Address:   "127.0.0.1:19896",
					QUICAddress:    "127.0.0.1:19897",
					ServerCert:     serverCertFile,
					ServerKey:      serverKeyFile,
					AllowOrigins:   []string{"*"},
					TrustedProxies: conf.IPNetworks{},
					ReadTimeout:    conf.Duration(10 * time.Second),
					WriteTimeout:   conf.Duration(10 * time.Second),
					PathManager:    pm,
					Parent:         test.NilLogger,
				}
				err := s.Initialize()
				require.NoError(t, err)
				defer s.Close()

				tr := &http.Transport{
					ForceAttemptHTTP2: true,
					TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
				}
				defer tr.CloseIdleConnections()
				hc := &http.Client{Transport: tr}

				var req *http.Request

				switch ca {
				case "read page":
					req, err = http.NewRequest(http.MethodGet, "https://127.0.0.1:19895/stream/", nil)

				case "publish page":
					req, err = http.NewRequest(http.MethodGet, "https://127.0.0.1:19895/stream/publish", nil)
				}
				require.NoError(t, err)

				res, err := hc.Do(req)
				require.NoError(t, err)
				defer res.Body.Close()

				require.Equal(t, http.StatusUnauthorized, res.StatusCode)
				require.Equal(t, `Basic realm="mediamtx"`, res.Header.Get("WWW-Authenticate"))

				switch ca {
				case "read page":
					req, err = http.NewRequest(http.MethodGet, "https://myuser:mypass@127.0.0.1:19895/stream/", nil)

				case "publish page":
					req, err = http.NewRequest(http.MethodGet, "https://myuser:mypass@127.0.0.1:19895/stream/publish", nil)
				}
				require.NoError(t, err)

				res, err = hc.Do(req)
				require.NoError(t, err)
				defer res.Body.Close()

				require.Equal(t, http.StatusUnauthorized, res.StatusCode)
				require.Equal(t, ``, res.Header.Get("WWW-Authenticate"))

			case "subscribe", "publish":
				pm := &test.PathManager{}

				switch ca {
				case "subscribe":
					pm.AddReaderImpl = func(_ defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
						return nil, &auth.Error{Wrapped: fmt.Errorf("auth error")}
					}

				case "publish":
					pm.AddPublisherImpl = func(_ defs.PathAddPublisherReq) (*defs.PathAddPublisherRes, error) {
						return nil, &auth.Error{Wrapped: fmt.Errorf("auth error")}
					}
				}

				s := &moq.Server{
					HTTP2Address:   "127.0.0.1:19895",
					HTTP3Address:   "127.0.0.1:19896",
					QUICAddress:    "127.0.0.1:19897",
					ServerCert:     serverCertFile,
					ServerKey:      serverKeyFile,
					AllowOrigins:   []string{"*"},
					TrustedProxies: conf.IPNetworks{},
					ReadTimeout:    conf.Duration(10 * time.Second),
					WriteTimeout:   conf.Duration(10 * time.Second),
					PathManager:    pm,
					Parent:         test.NilLogger,
				}
				err := s.Initialize()
				require.NoError(t, err)
				defer s.Close()

				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()

				d := &webtransport.Transport{
					TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
					QUICConfig: &quic.Config{
						EnableDatagrams:                  true,
						EnableStreamResetPartialDelivery: true,
					},
					ApplicationProtocols: []string{"moqt-19"},
				}
				defer d.Close() //nolint:errcheck

				res, sx, err := d.Dial(ctx, "https://127.0.0.1:19896/teststream", nil)
				require.NoError(t, err)
				defer sx.CloseWithError(0, "") //nolint:errcheck
				defer res.Body.Close()         //nolint:errcheck

				performWTSetup(ctx, t, sx, version.Draft19)

				switch ca {
				case "subscribe":
					var catalogBidi *webtransport.Stream
					catalogBidi, err = sx.OpenStreamSync(ctx)
					require.NoError(t, err)

					marshaled7, marshalErr := controlmessage.Subscribe{
						RequestID: 1,
						TrackName: "catalog",
						Parameters: parameter.Parameters{
							&parameter.AuthorizationToken{
								AliasType:  parameter.AuthorizationTokenAliasTypeUseValue,
								TokenType:  1,
								TokenValue: []byte("Basic bXl1c2VyOm15cGFzcw=="),
							},
						},
					}.Marshal(version.Draft19)
					require.NoError(t, marshalErr)

					_, err = catalogBidi.Write(marshaled7)
					require.NoError(t, err)

					var msg controlmessage.Message
					msg, err = controlmessage.Read(catalogBidi, version.Draft19)
					require.NoError(t, err)

					require.Equal(t, &controlmessage.RequestError{
						Code:   controlmessage.RequestErrorCodeUnauthorized,
						Reason: "failed to authenticate: auth error",
					}, msg)

					catalogBidi.Close() //nolint:errcheck

				case "publish":
					var catalogData *webtransport.SendStream
					catalogData, err = sx.OpenUniStreamSync(ctx)
					require.NoError(t, err)

					var cat []byte
					cat, err = json.Marshal(catalog.Catalog{Version: catalog.Version, Tracks: []catalog.Track{{
						Name:      "0",
						Packaging: "loc",
						IsLive:    true,
						Codec:     "avc3.640028",
					}}})
					require.NoError(t, err)

					catalogHeader := subgroup.Header{IsFirstObject: true, TrackAlias: 0, GroupID: 0}
					catalogObjs := subgroup.Objects{{Payload: cat}}
					var marshaled9 []byte
					marshaled9, err = catalogHeader.Marshal(version.Draft19)
					require.NoError(t, err)
					var marshaled8 []byte
					marshaled8, err = catalogObjs.Marshal(&catalogHeader, version.Draft19)
					require.NoError(t, err)
					_, err = catalogData.Write(append(marshaled9, marshaled8...))
					require.NoError(t, err)
					catalogData.Close() //nolint:errcheck

					var catalogBidi *webtransport.Stream
					catalogBidi, err = sx.OpenStreamSync(ctx)
					require.NoError(t, err)

					marshaled10, marshalErr := controlmessage.Publish{
						RequestID:  1,
						TrackName:  "catalog",
						TrackAlias: 0,
						Parameters: parameter.Parameters{
							&parameter.AuthorizationToken{
								AliasType:  parameter.AuthorizationTokenAliasTypeUseValue,
								TokenType:  1,
								TokenValue: []byte("Basic bXl1c2VyOm15cGFzcw=="),
							},
						},
					}.Marshal(version.Draft19)
					require.NoError(t, marshalErr)

					_, err = catalogBidi.Write(marshaled10)
					require.NoError(t, err)

					var msg controlmessage.Message
					msg, err = controlmessage.Read(catalogBidi, version.Draft19)
					require.NoError(t, err)

					require.Equal(t, &controlmessage.RequestError{
						Code:   controlmessage.RequestErrorCodeUnauthorized,
						Reason: "failed to authenticate: auth error",
					}, msg)

					catalogBidi.Close() //nolint:errcheck
				}
			}
		})
	}
}

func TestServerErrorUnsupportedVersion(t *testing.T) {
	serverCertFile := test.CreateTempFile(t, test.TLSCertPub)
	serverKeyFile := test.CreateTempFile(t, test.TLSCertKey)

	s := &moq.Server{
		HTTP2Address:   "127.0.0.1:19895",
		HTTP3Address:   "127.0.0.1:19896",
		QUICAddress:    "127.0.0.1:19897",
		ServerCert:     serverCertFile,
		ServerKey:      serverKeyFile,
		AllowOrigins:   []string{"*"},
		TrustedProxies: conf.IPNetworks{},
		ReadTimeout:    conf.Duration(10 * time.Second),
		WriteTimeout:   conf.Duration(10 * time.Second),
		PathManager:    &test.PathManager{},
		Parent:         test.NilLogger,
	}
	err := s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	d := &webtransport.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		QUICConfig: &quic.Config{
			EnableDatagrams:                  true,
			EnableStreamResetPartialDelivery: true,
		},
		ApplicationProtocols: []string{"moqt-24"},
	}
	defer d.Close() //nolint:errcheck

	res, _, err := d.Dial(ctx, "https://127.0.0.1:19896/teststream", nil)
	require.Error(t, err)
	defer res.Body.Close()
}

func TestServerNonDefaultParametersReachReader(t *testing.T) {
	for _, ca := range []struct {
		version version.Version
		filter  []byte
	}{
		{version.Draft20, []byte{0x21, 0x02, 0x00, 0x00}},
		{version.Draft21, []byte{0x21, 0x02, 0x00, 0x00}},
		{version.Draft22, []byte{0x21, 0x05}},
		{version.Draft22, []byte{0x23, 0x00}},
		{version.Draft22, []byte{0x35, 0x01}},
		{version.Draft22, []byte{0x23, 0x02, 0x0a, 0x02}},
	} {
		t.Run(ca.version.String()+fmt.Sprintf("-%x", ca.filter), func(t *testing.T) {
			var readerCalled atomic.Bool
			s := &moq.Server{
				HTTP2Address: "127.0.0.1:19895",
				HTTP3Address: "127.0.0.1:19896",
				QUICAddress:  "127.0.0.1:19897",
				ServerCert:   test.CreateTempFile(t, test.TLSCertPub),
				ServerKey:    test.CreateTempFile(t, test.TLSCertKey),
				ReadTimeout:  conf.Duration(10 * time.Second),
				WriteTimeout: conf.Duration(10 * time.Second),
				PathManager: &test.PathManager{AddReaderImpl: func(_ defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
					readerCalled.Store(true)
					return nil, fmt.Errorf("reader unavailable")
				}},
				Parent: test.NilLogger,
			}
			require.NoError(t, s.Initialize())
			defer s.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			d := &webtransport.Transport{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
				QUICConfig: &quic.Config{
					EnableDatagrams:                  true,
					EnableStreamResetPartialDelivery: true,
				},
				ApplicationProtocols: []string{ca.version.String()},
			}
			defer d.Close() //nolint:errcheck
			res, sx, err := d.Dial(ctx, "https://127.0.0.1:19896/teststream", nil)
			require.NoError(t, err)
			defer sx.CloseWithError(0, "") //nolint:errcheck
			defer res.Body.Close()         //nolint:errcheck
			performWTSetup(ctx, t, sx, ca.version)

			bidi, err := sx.OpenStreamSync(ctx)
			require.NoError(t, err)
			defer bidi.Close() //nolint:errcheck
			body := append([]byte{0x01, 0x00, 0x07}, []byte("catalog")...)
			body = append(body, 0x01)
			body = append(body, ca.filter...)
			_, err = bidi.Write(append([]byte{0x03, 0x00, byte(len(body))}, body...))
			require.NoError(t, err)
			msg, err := controlmessage.Read(bidi, ca.version)
			require.NoError(t, err)
			require.IsType(t, &controlmessage.RequestError{}, msg)
			require.Equal(t, "reader unavailable", msg.(*controlmessage.RequestError).Reason)
			require.True(t, readerCalled.Load())
		})
	}
}

func TestServerForbiddenParameter(t *testing.T) {
	s := &moq.Server{
		HTTP2Address: "127.0.0.1:0",
		HTTP3Address: "127.0.0.1:19896",
		QUICAddress:  "127.0.0.1:0",
		ServerCert:   test.CreateTempFile(t, test.TLSCertPub),
		ServerKey:    test.CreateTempFile(t, test.TLSCertKey),
		ReadTimeout:  conf.Duration(3 * time.Second),
		WriteTimeout: conf.Duration(3 * time.Second),
		PathManager: &test.PathManager{AddReaderImpl: func(_ defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
			return nil, fmt.Errorf("reader unavailable")
		}},
		Parent: test.NilLogger,
	}
	require.NoError(t, s.Initialize())
	defer s.Close()

	for _, ver := range version.List {
		for _, ca := range []struct {
			name  string
			since version.Version
			param parameter.Parameter
		}{
			{"top-level", version.Draft17, &parameter.Expires{Value: 5}},
			{"nested", version.Draft20, &parameter.FillParameters{
				Parameters: parameter.Parameters{&parameter.Expires{Value: 5}},
			}},
		} {
			if ver < ca.since {
				continue
			}

			t.Run(ver.String()+"/"+ca.name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				d := &webtransport.Transport{
					TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
					QUICConfig: &quic.Config{
						EnableDatagrams:                  true,
						EnableStreamResetPartialDelivery: true,
					},
					ApplicationProtocols: []string{ver.String()},
				}
				defer d.Close() //nolint:errcheck
				res, sx, err := d.Dial(ctx, "https://127.0.0.1:19896/teststream", nil)
				require.NoError(t, err)
				defer res.Body.Close()         //nolint:errcheck
				defer sx.CloseWithError(0, "") //nolint:errcheck
				performWTSetup(ctx, t, sx, ver)

				bidi, err := sx.OpenStreamSync(ctx)
				require.NoError(t, err)
				defer bidi.Close() //nolint:errcheck
				buf, err := (controlmessage.Subscribe{
					TrackName:  "catalog",
					Parameters: parameter.Parameters{ca.param},
				}).Marshal(ver)
				require.NoError(t, err)
				_, err = bidi.Write(buf)
				require.NoError(t, err)

				_, acceptErr := sx.AcceptStream(ctx)
				code := webtransport.SessionErrorCode(0x3)
				if ver >= version.Draft23 {
					code = 0x305
				}
				require.ErrorIs(t, acceptErr, &webtransport.SessionError{Remote: true, ErrorCode: code})
			})
		}
	}
}

func TestServerCatalogLimits(t *testing.T) {
	const maxCatalogSize = 128 * 1024

	var addPublisherCalled atomic.Bool
	pm := &test.PathManager{
		AddPublisherImpl: func(_ defs.PathAddPublisherReq) (*defs.PathAddPublisherRes, error) {
			addPublisherCalled.Store(true)
			return nil, nil
		},
	}

	s := &moq.Server{
		HTTP2Address: "127.0.0.1:0",
		HTTP3Address: "127.0.0.1:19896",
		QUICAddress:  "127.0.0.1:0",
		ServerCert:   test.CreateTempFile(t, test.TLSCertPub),
		ServerKey:    test.CreateTempFile(t, test.TLSCertKey),
		ReadTimeout:  conf.Duration(10 * time.Second),
		WriteTimeout: conf.Duration(10 * time.Second),
		PathManager:  pm,
		Parent:       test.NilLogger,
	}
	require.NoError(t, s.Initialize())
	defer s.Close()

	tracks := make([]catalog.Track, 51)
	for i := range tracks {
		tracks[i] = catalog.Track{
			Name:      fmt.Sprintf("%d", i),
			Packaging: "loc",
			IsLive:    true,
			Codec:     "avc3.640028",
		}
	}
	cat, err := json.Marshal(catalog.Catalog{Version: catalog.Version, Tracks: tracks})
	require.NoError(t, err)

	for _, ca := range []struct {
		name    string
		payload []byte
		wantErr string
	}{
		{
			name:    "too many tracks at size limit",
			payload: append(cat, strings.Repeat(" ", maxCatalogSize-len(cat))...),
			wantErr: "too many catalog tracks: 51",
		},
		{
			name:    "oversized malformed JSON",
			payload: []byte(strings.Repeat(" ", maxCatalogSize+1)),
			wantErr: "catalog payload too large: 131073",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()

			var u *url.URL
			u, err = url.Parse("moqt://" + s.HTTP3Address + "/teststream")
			require.NoError(t, err)

			client := &protomoq.Client{
				URL:       u,
				Transport: conf.MoQTransportWebTransport,
				TLSConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
				Log:       test.NilLogger,
			}
			require.NoError(t, client.Initialize(ctx))
			defer client.Close()

			require.NoError(t, client.WriteSubGroup(ctx, 0, 0, nil, ca.payload))
			require.EqualError(t, client.Publish(ctx, "catalog", 0, nil), "publish failed: "+ca.wantErr)
			require.False(t, addPublisherCalled.Load())
		})
	}
}

func TestServerPreAuthTrackDataNotRead(t *testing.T) {
	serverCertFile := test.CreateTempFile(t, test.TLSCertPub)
	serverKeyFile := test.CreateTempFile(t, test.TLSCertKey)

	s := &moq.Server{
		HTTP2Address:   "127.0.0.1:19901",
		HTTP3Address:   "127.0.0.1:19902",
		QUICAddress:    "127.0.0.1:19903",
		ServerCert:     serverCertFile,
		ServerKey:      serverKeyFile,
		AllowOrigins:   []string{"*"},
		TrustedProxies: conf.IPNetworks{},
		ReadTimeout:    conf.Duration(10 * time.Second),
		WriteTimeout:   conf.Duration(10 * time.Second),
		PathManager:    &test.PathManager{},
		Parent:         test.NilLogger,
	}
	err := s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	u, err := url.Parse("moqt://127.0.0.1:19902/teststream")
	require.NoError(t, err)

	client := &protomoq.Client{
		URL:       u,
		Transport: conf.MoQTransportWebTransport,
		TLSConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		Log:       test.NilLogger,
	}
	err = client.Initialize(ctx)
	require.NoError(t, err)
	defer client.Close()

	written := make(chan struct{})
	go func() {
		defer close(written)
		client.WriteSubGroup(ctx, 1, 0, nil, make([]byte, 10*1024*1024)) //nolint:errcheck
	}()

	select {
	case <-written:
		t.Fatal("server consumed track data before the publisher was authorized")
	case <-time.After(time.Second):
	}
}

func TestServerHTTP3ConfiguredCertificate(t *testing.T) {
	// test that a certificate configured through the dedicated HTTP/3
	// parameters is served by the HTTP/3 listener, instead of the
	// auto-generated WebTransport one, and that no fingerprint is
	// advertised for it since it cannot be pinned by browsers
	s := &moq.Server{
		HTTP2Address:    "127.0.0.1:19895",
		HTTP3Address:    "127.0.0.1:19896",
		QUICAddress:     "127.0.0.1:19897",
		ServerCert:      test.CreateTempFile(t, test.TLSCertPub),
		ServerKey:       test.CreateTempFile(t, test.TLSCertKey),
		HTTP3ServerCert: test.CreateTempFile(t, test.TLSCertPub),
		HTTP3ServerKey:  test.CreateTempFile(t, test.TLSCertKey),
		ReadTimeout:     conf.Duration(10 * time.Second),
		WriteTimeout:    conf.Duration(10 * time.Second),
		PathManager:     &test.PathManager{},
		Parent:          test.NilLogger,
	}
	err := s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	tr := &http3.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true, //nolint:gosec
		},
	}
	defer tr.Close() //nolint:errcheck
	hc := &http.Client{Transport: tr}

	res, err := hc.Get("https://127.0.0.1:19896/")
	require.NoError(t, err)
	defer res.Body.Close()

	require.NotNil(t, res.TLS)
	require.Len(t, res.TLS.PeerCertificates, 1)

	block, _ := pem.Decode(test.TLSCertPub)
	require.NotNil(t, block)
	require.Equal(t, block.Bytes, res.TLS.PeerCertificates[0].Raw)

	hc2 := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: true, //nolint:gosec
			},
		},
	}

	res2, err := hc2.Get("https://127.0.0.1:19895/teststream/fingerprint")
	require.NoError(t, err)
	defer res2.Body.Close()

	body, err := io.ReadAll(res2.Body)
	require.NoError(t, err)
	require.Empty(t, body)
}

func TestServerHTTP3AutoCertificate(t *testing.T) {
	// test that with the default "auto" HTTP/3 parameters, the HTTP/2
	// certificate is not reused on HTTP/3: a short-lived auto-generated
	// certificate is served instead and its fingerprint is advertised
	s := &moq.Server{
		HTTP2Address:    "127.0.0.1:19895",
		HTTP3Address:    "127.0.0.1:19896",
		QUICAddress:     "127.0.0.1:19897",
		ServerCert:      test.CreateTempFile(t, test.TLSCertPub),
		ServerKey:       test.CreateTempFile(t, test.TLSCertKey),
		HTTP3ServerCert: "auto",
		HTTP3ServerKey:  "auto",
		ReadTimeout:     conf.Duration(10 * time.Second),
		WriteTimeout:    conf.Duration(10 * time.Second),
		PathManager:     &test.PathManager{},
		Parent:          test.NilLogger,
	}
	err := s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	tr := &http3.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true, //nolint:gosec
		},
	}
	defer tr.Close() //nolint:errcheck
	hc := &http.Client{Transport: tr}

	res, err := hc.Get("https://127.0.0.1:19896/")
	require.NoError(t, err)
	defer res.Body.Close()

	require.NotNil(t, res.TLS)
	require.Len(t, res.TLS.PeerCertificates, 1)

	block, _ := pem.Decode(test.TLSCertPub)
	require.NotNil(t, block)
	require.NotEqual(t, block.Bytes, res.TLS.PeerCertificates[0].Raw)

	hc2 := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: true, //nolint:gosec
			},
		},
	}

	res2, err := hc2.Get("https://127.0.0.1:19895/teststream/fingerprint")
	require.NoError(t, err)
	defer res2.Body.Close()

	body, err := io.ReadAll(res2.Body)
	require.NoError(t, err)
	require.NotEmpty(t, body)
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

			cat := catalog.Catalog{Version: catalog.Version, Tracks: []catalog.Track{{
				Name:          "0",
				Packaging:     "loc",
				IsLive:        true,
				Codec:         "opus",
				Samplerate:    48000,
				ChannelConfig: "2",
			}}}
			const catalogAlias = 42
			encodedCatalog, err := json.Marshal(cat)
			require.NoError(t, err)
			require.NoError(t, publisher.WriteSubGroup(ctx, catalogAlias, 0, nil, encodedCatalog))
			require.NoError(t, publisher.Publish(ctx, "catalog", catalogAlias, nil))
			cat.Tracks[0].Bitrate = 10_000_000
			expectedCatalog, err := json.Marshal(cat)
			require.NoError(t, err)

			const publisherAlias = 0
			publisherTimescale := 1000000
			readerTrackProps := property.Properties{new(property.Timescale(48000))}
			packet := []byte{0xf8, 0xff, 0xfe}
			publisherProps := property.Properties{new(property.Timescale(48000)), new(property.Timestamp(20000))}
			readerProps := property.Properties{new(property.Timestamp(960))}
			if transport == conf.MoQTransportQUIC {
				peer := dialDraft23QUIC(ctx, t, address)
				performDraft23QUICSetup(ctx, t, peer, address)

				catalogRequest, catalogOK := subscribeDraft23QUIC(ctx, t, peer, 0, "catalog")
				catalogSG := readDraft23QUICSubGroup(ctx, t, peer)
				require.Equal(t, catalogOK.TrackAlias, catalogSG.header.TrackAlias)
				require.Empty(t, catalogOK.TrackProperties)
				require.JSONEq(t, string(expectedCatalog), string(catalogSG.objects[0].Payload))
				require.Equal(t, &controlmessage.PublishDone{
					StatusCode:  controlmessage.PublishDoneStatusTrackEnded,
					StreamCount: 1,
				}, readDraft23Message(ctx, t, catalogRequest))
				_, err = controlmessage.Read(catalogRequest, version.Draft23)
				require.ErrorIs(t, err, io.EOF)

				trackRequest, trackOK := subscribeDraft23QUIC(ctx, t, peer, 2, "0")
				require.Equal(t, readerTrackProps, trackOK.TrackProperties)
				require.NoError(t, publisher.WriteSubGroup(ctx, publisherAlias, 0, publisherProps, packet))
				require.NoError(t, publisher.Publish(ctx, "0", publisherAlias, &publisherTimescale))
				mediaSG := readDraft23QUICSubGroup(ctx, t, peer)
				require.Equal(t, trackOK.TrackAlias, mediaSG.header.TrackAlias)
				require.Equal(t, readerProps, mediaSG.objects[0].Properties)
				require.Equal(t, packet, mediaSG.objects[0].Payload)

				require.NoError(t, trackRequest.SetReadDeadline(time.Now().Add(50*time.Millisecond)))
				_, err = controlmessage.Read(trackRequest, version.Draft23)
				require.ErrorIs(t, err, os.ErrDeadlineExceeded)
				return
			}

			reader := startDraft23Client(ctx, t, transport, address)
			received := make(chan subgroup.Objects, 1)
			var trackProps property.Properties
			bindHandler := func(props property.Properties) (protomoq.OnSubGroupFunc, error) {
				trackProps = props
				return func(_ context.Context, _ subgroup.Header, objs subgroup.Objects) error {
					received <- objs
					return nil
				}, nil
			}
			require.NoError(t, reader.Subscribe(ctx, "catalog", bindHandler))
			require.Empty(t, trackProps)
			select {
			case objs := <-received:
				require.JSONEq(t, string(expectedCatalog), string(objs[0].Payload))
			case <-ctx.Done():
				t.Fatal("timed out waiting for catalog")
			}
			require.NoError(t, reader.Subscribe(ctx, "0", bindHandler))
			require.Equal(t, readerTrackProps, trackProps)
			require.NoError(t, publisher.WriteSubGroup(ctx, publisherAlias, 0, publisherProps, packet))
			require.NoError(t, publisher.Publish(ctx, "0", publisherAlias, &publisherTimescale))
			select {
			case objs := <-received:
				require.Equal(t, readerProps, objs[0].Properties)
				require.Equal(t, packet, objs[0].Payload)
			case <-ctx.Done():
				t.Fatal("timed out waiting for media")
			}
		})
	}
}

func TestServerDraft23CatalogSubGroupRoutingErrors(t *testing.T) {
	const catalogAlias = 42
	encodedCatalog, err := json.Marshal(catalog.Catalog{
		Version: catalog.Version,
		Tracks: []catalog.Track{{
			Name:          "audio",
			Packaging:     "loc",
			IsLive:        true,
			Codec:         "opus",
			Samplerate:    48000,
			ChannelConfig: "2",
		}},
	})
	require.NoError(t, err)

	for _, ca := range []struct {
		name    string
		alias   uint64
		wantErr string
	}{
		{"duplicate catalog", catalogAlias, "catalog already received"},
		{"unannounced alias", catalogAlias + 1, "max drift between data and PUBLISH exceeded"},
	} {
		t.Run(ca.name, func(t *testing.T) {
			logs := &logRecorder{}
			s := &moq.Server{
				HTTP2Address: "127.0.0.1:0",
				HTTP3Address: "127.0.0.1:0",
				QUICAddress:  "127.0.0.1:19897",
				ServerCert:   test.CreateTempFile(t, test.TLSCertPub),
				ServerKey:    test.CreateTempFile(t, test.TLSCertKey),
				ReadTimeout:  conf.Duration(2 * time.Second),
				WriteTimeout: conf.Duration(2 * time.Second),
				PathManager:  draft23PublishingPathManager(t),
				Parent:       logs,
			}
			require.NoError(t, s.Initialize())
			t.Cleanup(s.Close)

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			publisher := startDraft23Client(ctx, t, conf.MoQTransportQUIC, s.QUICAddress)
			require.NoError(t, publisher.WriteSubGroup(ctx, catalogAlias, 0, nil, encodedCatalog))
			require.NoError(t, publisher.Publish(ctx, "catalog", catalogAlias, nil))
			require.NoError(t, publisher.WriteSubGroup(ctx, ca.alias, 1, nil, encodedCatalog))

			require.Eventually(t, func() bool {
				return logs.contains("closed: " + ca.wantErr)
			}, 8*time.Second, 10*time.Millisecond)
		})
	}
}

func TestServerDraft23DuplicateTrackAlias(t *testing.T) {
	for _, establishedTrack := range []string{"catalog", "media"} {
		t.Run(establishedTrack, func(t *testing.T) {
			s := startDraft23Server(t, draft23PublishingPathManager(t))
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			publisher := startDraft23Client(ctx, t, conf.MoQTransportQUIC, s.QUICAddress)

			firstTrack := catalog.Track{
				Name:          "first",
				Packaging:     "loc",
				IsLive:        true,
				Codec:         "opus",
				Samplerate:    48000,
				ChannelConfig: "2",
			}
			secondTrack := firstTrack
			secondTrack.Name = "second"
			encodedCatalog, err := json.Marshal(catalog.Catalog{
				Version: catalog.Version,
				Tracks:  []catalog.Track{firstTrack, secondTrack},
			})
			require.NoError(t, err)

			const catalogAlias = 42
			require.NoError(t, publisher.WriteSubGroup(ctx, catalogAlias, 0, nil, encodedCatalog))
			require.NoError(t, publisher.Publish(ctx, "catalog", catalogAlias, nil))

			timescale := 48000
			alias := uint64(catalogAlias)
			if establishedTrack == "media" {
				alias = 0
				require.NoError(t, publisher.Publish(ctx, firstTrack.Name, alias, &timescale))
			}

			err = publisher.Publish(ctx, secondTrack.Name, alias, &timescale)
			var closeErr *quic.ApplicationError
			require.ErrorAs(t, err, &closeErr)
			require.True(t, closeErr.Remote)
			require.Equal(t, quic.ApplicationErrorCode(0x5), closeErr.ErrorCode)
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

func TestServerDraft23SetupStopSending(t *testing.T) {
	s := startDraft23Server(t, &test.PathManager{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	peer := dialDraft23QUIC(ctx, t, s.QUICAddress)
	incoming, err := peer.AcceptUniStream(ctx)
	require.NoError(t, err)
	require.IsType(t, &controlmessage.Setup{}, readDraft23Message(ctx, t, incoming))

	incoming.CancelRead(0)
	requireQUICCloseCode(ctx, t, peer, 0x306)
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
	requireQUICCloseCode(ctx, t, peer, 0)
	waitErr := make(chan error, 1)
	go func() { waitErr <- client.Wait() }()
	select {
	case err = <-waitErr:
		require.EqualError(t, err, "inbound SETUP stream closed")
	case <-ctx.Done():
		t.Fatal("timed out waiting for client error")
	}
}

func TestServerRefuseUnsupportedRequest(t *testing.T) {
	s := &moq.Server{
		HTTP2Address: "127.0.0.1:0",
		HTTP3Address: "127.0.0.1:0",
		QUICAddress:  "127.0.0.1:19897",
		ServerCert:   test.CreateTempFile(t, test.TLSCertPub),
		ServerKey:    test.CreateTempFile(t, test.TLSCertKey),
		ReadTimeout:  conf.Duration(10 * time.Second),
		WriteTimeout: conf.Duration(10 * time.Second),
		PathManager:  &test.PathManager{},
		Parent:       test.NilLogger,
	}
	require.NoError(t, s.Initialize())
	defer s.Close()

	for _, ver := range version.List {
		t.Run(ver.String(), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()

			peer, err := quic.DialAddr(ctx, "127.0.0.1:19897", &tls.Config{
				InsecureSkipVerify: true, //nolint:gosec
				NextProtos:         []string{ver.String()},
			}, nil)
			require.NoError(t, err)
			defer peer.CloseWithError(0, "") //nolint:errcheck

			setup, err := peer.OpenUniStreamSync(ctx)
			require.NoError(t, err)
			buf, err := controlmessage.Setup{Path: "/teststream"}.Marshal(ver)
			require.NoError(t, err)
			_, err = setup.Write(buf)
			require.NoError(t, err)

			reqs := []controlmessage.Message{
				&controlmessage.PublishNamespace{},
				&controlmessage.TrackStatus{TrackName: "0"},
				&controlmessage.Fetch{Type: controlmessage.FetchTypeStandalone, TrackName: "0"},
				&controlmessage.SubscribeNamespace{},
			}
			if ver >= version.Draft18 {
				reqs = append(reqs, &controlmessage.SubscribeTracks{})
			}

			// refusals must not close the session and must release their stream.
			// 101 requests exceed the default limit of concurrent incoming streams (100).
			for i := range 101 {
				request, err2 := peer.OpenStreamSync(ctx)
				require.NoError(t, err2)

				buf, err2 = reqs[i%len(reqs)].Marshal(ver)
				require.NoError(t, err2)
				_, err2 = request.Write(buf)
				require.NoError(t, err2)

				msg, err2 := controlmessage.Read(request, ver)
				require.NoError(t, err2)
				require.Equal(t, &controlmessage.RequestError{
					Code:   controlmessage.RequestErrorCodeNotSupported,
					Reason: "not supported",
				}, msg)

				require.NoError(t, request.Close())
			}
		})
	}
}
