package moq_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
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
	"github.com/bluenviron/mediamtx/internal/protocols/moq/rawconn"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
	"github.com/bluenviron/mediamtx/internal/servers/moq"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/test"
	"github.com/bluenviron/mediamtx/internal/unit"
)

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

func performWTSetup(ctx context.Context, t *testing.T, sx *webtransport.Session, versio version.Version) {
	t.Helper()

	if versio == version.Draft16 {
		setupBidi, err := sx.OpenStreamSync(ctx)
		require.NoError(t, err)

		marshaled1, err := controlmessage.ClientSetup(controlmessage.Setup{}).Marshal(version.Draft16)
		require.NoError(t, err)
		_, err = setupBidi.Write(marshaled1)
		require.NoError(t, err)

		setupMsg, err := controlmessage.Read(setupBidi, version.Draft16)
		require.NoError(t, err)
		require.Equal(t, &controlmessage.ServerSetup{}, setupMsg)
		return
	}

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
		func(_ context.Context, _ subgroup.Header, _ subgroup.Objects) error { return nil }))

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

	cat, err := json.Marshal(catalog.Catalog{Version: 1, Tracks: []catalog.Track{{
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
			name:            "draft-16",
			clientProtocols: []version.Version{version.Draft16},
			expectedVersion: version.Draft16,
		},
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
			name:            "draft-19-preferred",
			clientProtocols: []version.Version{version.Draft19, version.Draft18},
			expectedVersion: version.Draft19,
		},
		{
			name:            "highest-preferred",
			clientProtocols: []version.Version{version.Draft16, version.Draft17, version.Draft18, version.Draft19},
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
			err = client.Subscribe(ctx, catalogName, func(_ context.Context, _ subgroup.Header, objs subgroup.Objects) error {
				received <- objs
				return nil
			})
			require.NoError(t, err)

			select {
			case catalogObjs := <-received:
				var cat catalog.Catalog
				err = json.Unmarshal(catalogObjs[0].Payload, &cat)
				require.NoError(t, err)

				require.Equal(t, catalog.Catalog{
					Version: 1,
					Tracks: []catalog.Track{{
						Name:      "0",
						Packaging: "loc",
						IsLive:    true,
						Codec:     "avc1.640028",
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
	defer catalogBidi.Close() //nolint:errcheck

	catalogDataStream, err := sx.AcceptUniStream(ctx)
	require.NoError(t, err)

	var catalogHeader subgroup.Header
	err = catalogHeader.Read(catalogDataStream, version.Draft19)
	require.NoError(t, err)
	var catalogObjs subgroup.Objects
	err = catalogObjs.Read(catalogDataStream, &catalogHeader, version.Draft19)
	require.NoError(t, err)

	var cat catalog.Catalog
	err = json.Unmarshal(catalogObjs[0].Payload, &cat)
	require.NoError(t, err)
	require.Len(t, cat.Tracks, 1)

	trackBidi := subscribe(2, "0")
	defer trackBidi.Close() //nolint:errcheck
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
}

func TestServerNativeQUICSubscribe(t *testing.T) {
	for _, ca := range []struct {
		name            string
		clientProtocols []version.Version
		expectedVersion version.Version
		catalogName     string
	}{
		{
			name:            "draft-16",
			clientProtocols: []version.Version{version.Draft16},
			expectedVersion: version.Draft16,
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
			name:            "default",
			expectedVersion: version.Draft22,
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
			err = client.Subscribe(ctx, catalogName, func(_ context.Context, _ subgroup.Header, objs subgroup.Objects) error {
				received <- objs
				return nil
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
					Version: 1,
					Tracks: []catalog.Track{{
						Name:      "0",
						Packaging: "loc",
						IsLive:    true,
						Codec:     "avc1.640028",
					}},
				}, cat)

			case <-ctx.Done():
				t.Fatal("timeout waiting for catalog")
			}
		})
	}
}

func TestServerNativeQUICSetupStream(t *testing.T) {
	for _, ca := range []version.Version{version.Draft16, version.Draft22} {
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

			var setupReader interface {
				io.Reader
				SetReadDeadline(time.Time) error
			}
			var setupWriter io.Closer

			if ca == version.Draft16 {
				var bidi *quic.Stream
				bidi, err = c.OpenStreamSync(ctx)
				require.NoError(t, err)
				var marshaled5 []byte
				marshaled5, err = controlmessage.ClientSetup{Path: "/teststream"}.Marshal(ca)
				require.NoError(t, err)
				_, err = bidi.Write(marshaled5)
				require.NoError(t, err)

				var msg controlmessage.Message
				msg, err = controlmessage.Read(bidi, ca)
				require.NoError(t, err)
				require.Equal(t, &controlmessage.ServerSetup{}, msg)
				setupReader = bidi
				setupWriter = bidi
			} else {
				var w *quic.SendStream
				w, err = c.OpenUniStreamSync(ctx)
				require.NoError(t, err)
				var marshaled6 []byte
				marshaled6, err = controlmessage.Setup{Path: "/teststream"}.Marshal(ca)
				require.NoError(t, err)
				_, err = w.Write(marshaled6)
				require.NoError(t, err)

				var r *quic.ReceiveStream
				r, err = c.AcceptUniStream(ctx)
				require.NoError(t, err)

				var msg controlmessage.Message
				msg, err = controlmessage.Read(r, ca)
				require.NoError(t, err)
				require.Equal(t, &controlmessage.Setup{}, msg)
				setupReader = r
				setupWriter = w
			}

			// the SETUP stream must stay open for the whole session.
			setupReader.SetReadDeadline(time.Now().Add(200 * time.Millisecond)) //nolint:errcheck
			_, err = setupReader.Read(make([]byte, 1))
			require.ErrorIs(t, err, os.ErrDeadlineExceeded)

			// closing the SETUP stream must terminate the session.
			setupWriter.Close() //nolint:errcheck

			select {
			case <-c.Context().Done():
			case <-ctx.Done():
				t.Fatal("session was not terminated")
			}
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

			cat, err := json.Marshal(catalog.Catalog{Version: 1, Tracks: []catalog.Track{{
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

	cat, err := json.Marshal(catalog.Catalog{Version: 1, Tracks: []catalog.Track{{
		Name:      "0",
		Packaging: "loc",
		IsLive:    true,
		Codec:     "mp4a.40.2",
		Channels:  2,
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
					TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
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
					cat, err = json.Marshal(catalog.Catalog{Version: 1, Tracks: []catalog.Track{{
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
		ApplicationProtocols: []string{"moqt-23"},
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
		{version.Draft22, []byte{0x23, 0x02, 0x01, 0x02}},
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

func TestServerErrorTooManyTracks(t *testing.T) {
	serverCertFile := test.CreateTempFile(t, test.TLSCertPub)
	serverKeyFile := test.CreateTempFile(t, test.TLSCertKey)

	var addPublisherCalled atomic.Bool
	pm := &test.PathManager{
		AddPublisherImpl: func(_ defs.PathAddPublisherReq) (*defs.PathAddPublisherRes, error) {
			addPublisherCalled.Store(true)
			return nil, nil
		},
	}

	parent := &logRecorder{}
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
		Parent:         parent,
	}
	err := s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	u, err := url.Parse("moqt://127.0.0.1:19896/teststream")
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

	tracks := make([]catalog.Track, 51)
	for i := range tracks {
		tracks[i] = catalog.Track{
			Name:      fmt.Sprintf("%d", i),
			Packaging: "loc",
			IsLive:    true,
			Codec:     "avc3.640028",
		}
	}

	cat, err := json.Marshal(catalog.Catalog{Version: 1, Tracks: tracks})
	require.NoError(t, err)

	err = client.WriteSubGroup(ctx, 0, 0, nil, cat)
	require.NoError(t, err)

	err = client.Publish(ctx, "catalog", 0, nil)
	require.Error(t, err)

	require.Eventually(t, func() bool {
		return parent.contains("too many catalog tracks: 51")
	}, time.Second, 50*time.Millisecond)
	require.False(t, addPublisherCalled.Load())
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

func TestServerRefuseUnsupportedRequest(t *testing.T) {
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

	for _, ca := range []version.Version{version.Draft16, version.Draft22} {
		t.Run(ca.String(), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			c, err2 := quic.DialAddr(ctx, "127.0.0.1:19897", &tls.Config{
				InsecureSkipVerify: true, //nolint:gosec
				NextProtos:         []string{ca.String()},
			}, nil)
			require.NoError(t, err2)
			defer c.CloseWithError(0, "") //nolint:errcheck

			if ca == version.Draft16 {
				setupBidi, err3 := c.OpenStreamSync(ctx)
				require.NoError(t, err3)
				marshaled, err3 := controlmessage.ClientSetup{Path: "/teststream"}.Marshal(ca)
				require.NoError(t, err3)
				_, err3 = setupBidi.Write(marshaled)
				require.NoError(t, err3)

				msg, err3 := controlmessage.Read(setupBidi, ca)
				require.NoError(t, err3)
				require.Equal(t, &controlmessage.ServerSetup{}, msg)
			} else {
				setupWriter, err3 := c.OpenUniStreamSync(ctx)
				require.NoError(t, err3)
				marshaled, err3 := controlmessage.Setup{Path: "/teststream"}.Marshal(ca)
				require.NoError(t, err3)
				_, err3 = setupWriter.Write(marshaled)
				require.NoError(t, err3)
			}

			// refusals must not end the session, and must release their stream.
			// 101 requests exceed the default limit of concurrent incoming streams (100).
			for i := range 101 {
				bidi, err3 := c.OpenStreamSync(ctx)
				require.NoError(t, err3)

				expected := &controlmessage.RequestError{
					Code:   controlmessage.RequestErrorCodeNotSupported,
					Reason: "not supported",
				}

				var req []byte
				if ca == version.Draft16 {
					req = []byte{
						0x11,       // type = SUBSCRIBE_NAMESPACE
						0x00, 0x05, // length = 5
						0x40, byte(i * 2), // Request ID
						0x00, // Track Namespace Prefix = empty
						0x00, // Subscribe Options = PUBLISH
						0x00, // Number of Parameters = 0
					}
					expected.RequestID = uint64(i * 2)
				} else {
					req = []byte{
						0x50,       // type = SUBSCRIBE_NAMESPACE
						0x00, 0x04, // length = 4
						0x80, byte(i * 2), // Request ID
						0x00, // Track Namespace Prefix = empty
						0x00, // Number of Parameters = 0
					}
				}

				_, err3 = bidi.Write(req)
				require.NoError(t, err3)

				msg, err3 := controlmessage.Read(bidi, ca)
				require.NoError(t, err3)
				require.Equal(t, expected, msg)

				require.NoError(t, bidi.Close())
			}
		})
	}
}
