package webrtc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/google/uuid"
	"github.com/pion/rtp"
	"github.com/pion/sdp/v3"
	pwebrtc "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/externalcmd"
	"github.com/bluenviron/mediamtx/internal/protocols/webrtc"
	"github.com/bluenviron/mediamtx/internal/protocols/whip"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/test"
	"github.com/bluenviron/mediamtx/internal/unit"
)

func whipAnswer(body []byte) *pwebrtc.SessionDescription {
	return &pwebrtc.SessionDescription{
		Type: pwebrtc.SDPTypeAnswer,
		SDP:  string(body),
	}
}

func checkClose(t *testing.T, closeFunc func() error) {
	t.Helper()

	require.NoError(t, closeFunc())
}

func TestServerListenError(t *testing.T) {
	for _, notify := range []bool{false, true} {
		t.Run(fmt.Sprintf("notify=%v", notify), func(t *testing.T) {
			expected := fmt.Errorf("listener failed")
			received := make(chan error, 1)
			s := &Server{
				Address:      "127.0.0.1:0",
				ReadTimeout:  conf.Duration(time.Second),
				WriteTimeout: conf.Duration(time.Second),
				Parent:       test.NilLogger,
			}
			if notify {
				s.Parent = &test.ServerParent{
					OnFatalErrorImpl: func(ctx context.Context, err error) {
						require.Equal(t, s.ctx, ctx)
						received <- err
					},
				}
			}
			require.NoError(t, s.Initialize())
			defer s.Close()

			s.onListenError(context.Background(), expected)
			select {
			case <-s.done:
			case <-time.After(3 * time.Second):
				t.Fatal("server did not close after listener failure")
			}
			require.Error(t, s.ctx.Err())
			if notify {
				require.ErrorIs(t, <-received, expected)
			}
		})
	}
}

func TestServerListenErrorCanceled(t *testing.T) {
	for _, cancelSource := range []bool{false, true} {
		t.Run(fmt.Sprintf("source=%v", cancelSource), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := &Server{ctx: ctx, chListenError: make(chan error)}
			sourceCtx, sourceCancel := context.WithCancel(context.Background())
			defer sourceCancel()
			if cancelSource {
				sourceCancel()
			} else {
				cancel()
			}
			done := make(chan struct{})
			go func() {
				s.onListenError(sourceCtx, fmt.Errorf("listener failed"))
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("listener error delivery blocked after cancellation")
			}
		})
	}
}

type dummyPath struct{}

func (p *dummyPath) Name() string {
	return "teststream"
}

func (p *dummyPath) SafeConf() *conf.Path {
	return &conf.Path{}
}

func (p *dummyPath) ExternalCmdEnv() externalcmd.Environment {
	return externalcmd.Environment{}
}

func (p *dummyPath) RemovePublisher(_ defs.PathRemovePublisherReq) {
}

func (p *dummyPath) RemoveReader(_ defs.PathRemoveReaderReq) {
}

func initializeTestServer(t *testing.T) *Server {
	t.Helper()

	pm := &test.PathManager{
		FindPathConfImpl: func(req defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
			return &defs.PathFindPathConfRes{
				Conf:    &conf.Path{},
				AuthRes: &auth.Result{User: req.AccessRequest.Credentials.User},
			}, nil
		},
	}

	s := &Server{
		Address:               "127.0.0.1:8886",
		AllowOrigins:          []string{"*"},
		TrustedProxies:        conf.IPNetworks{},
		ReadTimeout:           conf.Duration(10 * time.Second),
		WriteTimeout:          conf.Duration(10 * time.Second),
		LocalUDPAddress:       "127.0.0.1:8887",
		LocalTCPAddress:       "127.0.0.1:8887",
		IPsFromInterfaces:     true,
		IPsFromInterfacesList: []string{},
		AdditionalHosts:       []string{},
		ICEServers:            []conf.WebRTCICEServer{},
		HandshakeTimeout:      conf.Duration(10 * time.Second),
		TrackGatherTimeout:    conf.Duration(2 * time.Second),
		STUNGatherTimeout:     conf.Duration(5 * time.Second),
		PathManager:           pm,
		Parent:                test.NilLogger,
	}
	err := s.Initialize()
	require.NoError(t, err)

	return s
}

func TestServerStaticPages(t *testing.T) {
	s := initializeTestServer(t)
	defer s.Close()

	tr := &http.Transport{}
	defer tr.CloseIdleConnections()
	hc := &http.Client{Transport: tr}

	for _, path := range []string{"/stream", "/stream/publish", "/publish"} {
		func() {
			req, err := http.NewRequest(http.MethodGet, "http://myuser:mypass@localhost:8886"+path, nil)
			require.NoError(t, err)

			res, err := hc.Do(req)
			require.NoError(t, err)
			defer res.Body.Close()

			require.Equal(t, http.StatusOK, res.StatusCode)
		}()
	}
}

func TestPreflightRequest(t *testing.T) {
	s := initializeTestServer(t)
	defer s.Close()

	tr := &http.Transport{}
	defer tr.CloseIdleConnections()
	hc := &http.Client{Transport: tr}

	req, err := http.NewRequest(http.MethodOptions, "http://localhost:8886", nil)
	require.NoError(t, err)

	req.Header.Add("Origin", "http://example.com")
	req.Header.Add("Access-Control-Request-Method", "GET")

	res, err := hc.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()

	require.Equal(t, http.StatusNoContent, res.StatusCode)

	byts, err := io.ReadAll(res.Body)
	require.NoError(t, err)

	require.Equal(t, "http://example.com", res.Header.Get("Access-Control-Allow-Origin"))
	require.Equal(t, "OPTIONS, GET, POST, PATCH, DELETE", res.Header.Get("Access-Control-Allow-Methods"))
	require.Equal(t, "Authorization, Content-Type, If-Match", res.Header.Get("Access-Control-Allow-Headers"))
	require.Equal(t, byts, []byte{})
}

func TestServerIndexNotConfigured(t *testing.T) {
	pathManager := &test.PathManager{
		FindPathConfImpl: func(req defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
			require.Equal(t, "nonconfigured", req.AccessRequest.Name)
			return nil, fmt.Errorf("path is not configured")
		},
	}

	s := &Server{
		Address:               "127.0.0.1:8886",
		ReadTimeout:           conf.Duration(10 * time.Second),
		WriteTimeout:          conf.Duration(10 * time.Second),
		LocalUDPAddress:       "127.0.0.1:8887",
		LocalTCPAddress:       "127.0.0.1:8887",
		IPsFromInterfaces:     true,
		IPsFromInterfacesList: []string{},
		AdditionalHosts:       []string{},
		ICEServers:            []conf.WebRTCICEServer{},
		STUNGatherTimeout:     conf.Duration(5 * time.Second),
		HandshakeTimeout:      conf.Duration(10 * time.Second),
		TrackGatherTimeout:    conf.Duration(10 * time.Second),
		PathManager:           pathManager,
		Parent:                test.NilLogger,
	}
	err := s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:8886/nonconfigured/", nil)
	require.NoError(t, err)

	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()

	require.Equal(t, http.StatusInternalServerError, res.StatusCode)
	require.Contains(t, res.Header.Get("Content-Type"), "application/json")

	byts, err := io.ReadAll(res.Body)
	require.NoError(t, err)

	var payload defs.APIError
	err = json.Unmarshal(byts, &payload)
	require.NoError(t, err)
	require.Equal(t, defs.APIError{
		Status: defs.APIErrorStatusError,
		Error:  "path is not configured",
	}, payload)
}

func TestServerIndexRedirect(t *testing.T) {
	s := initializeTestServer(t)
	defer s.Close()

	client := &http.Client{
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	res, err := client.Get("http://127.0.0.1:8886/stream")
	require.NoError(t, err)
	defer res.Body.Close()

	require.Equal(t, http.StatusFound, res.StatusCode)
	require.Equal(t, "/stream/", res.Header.Get("Location"))
}

func TestServerIndexRedirectNoXSS(t *testing.T) {
	for _, ca := range []struct {
		name     string
		path     string
		expected string
	}{
		{"double slash", "//double/slash", "/double/slash/"},
		{"protocol-relative open redirect", "//evil.com", "/evil.com/"},
		{"backslash bypass", "/%5Cevil.com", "/evil.com/"},
		{"tab bypass", "/%09/evil.com", "/evil.com/"},
	} {
		t.Run(ca.name, func(t *testing.T) {
			pathManager := &test.PathManager{
				FindPathConfImpl: func(req defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
					return &defs.PathFindPathConfRes{
						Conf:    &conf.Path{},
						AuthRes: &auth.Result{User: req.AccessRequest.Credentials.User},
					}, nil
				},
			}

			s := &Server{
				Address:               "127.0.0.1:8886",
				ReadTimeout:           conf.Duration(10 * time.Second),
				WriteTimeout:          conf.Duration(10 * time.Second),
				LocalUDPAddress:       "127.0.0.1:8887",
				LocalTCPAddress:       "127.0.0.1:8887",
				IPsFromInterfaces:     true,
				IPsFromInterfacesList: []string{},
				AdditionalHosts:       []string{},
				ICEServers:            []conf.WebRTCICEServer{},
				STUNGatherTimeout:     conf.Duration(5 * time.Second),
				HandshakeTimeout:      conf.Duration(10 * time.Second),
				TrackGatherTimeout:    conf.Duration(2 * time.Second),
				PathManager:           pathManager,
				Parent:                test.NilLogger,
			}
			err := s.Initialize()
			require.NoError(t, err)
			defer s.Close()

			tr := &http.Transport{}
			defer tr.CloseIdleConnections()
			hc := &http.Client{
				Transport: tr,
				CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
					return http.ErrUseLastResponse
				},
			}

			req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:8886"+ca.path, nil)
			require.NoError(t, err)

			res, err := hc.Do(req)
			require.NoError(t, err)
			defer res.Body.Close()

			require.Equal(t, http.StatusFound, res.StatusCode)
			require.Equal(t, ca.expected, res.Header.Get("Location"))
		})
	}
}

func TestServerOptionsICEServer(t *testing.T) {
	pathManager := &test.PathManager{
		FindPathConfImpl: func(req defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
			return &defs.PathFindPathConfRes{
				Conf:    &conf.Path{},
				AuthRes: &auth.Result{User: req.AccessRequest.Credentials.User},
			}, nil
		},
	}

	s := &Server{
		Address:               "127.0.0.1:8886",
		TrustedProxies:        conf.IPNetworks{},
		ReadTimeout:           conf.Duration(10 * time.Second),
		WriteTimeout:          conf.Duration(10 * time.Second),
		LocalUDPAddress:       "127.0.0.1:8887",
		LocalTCPAddress:       "127.0.0.1:8887",
		IPsFromInterfaces:     true,
		IPsFromInterfacesList: []string{},
		AdditionalHosts:       []string{},
		ICEServers: []conf.WebRTCICEServer{{
			URL:      "example.com",
			Username: "myuser",
			Password: "mypass",
		}},
		STUNGatherTimeout:  conf.Duration(5 * time.Second),
		HandshakeTimeout:   conf.Duration(10 * time.Second),
		TrackGatherTimeout: conf.Duration(2 * time.Second),
		PathManager:        pathManager,
		Parent:             test.NilLogger,
	}
	err := s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	tr := &http.Transport{}
	defer tr.CloseIdleConnections()
	hc := &http.Client{Transport: tr}

	req, err := http.NewRequest(http.MethodOptions,
		"http://myuser:mypass@localhost:8886/nonexisting/whep", nil)
	require.NoError(t, err)

	res, err := hc.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()

	require.Equal(t, http.StatusNoContent, res.StatusCode)

	var iceServers whip.LinkHeader
	err = iceServers.Unmarshal(res.Header["Link"])
	require.NoError(t, err)

	require.Equal(t, whip.LinkHeader{{
		URLs:       []string{"example.com"},
		Username:   "myuser",
		Credential: "mypass",
	}}, iceServers)
}

func TestServerPublishExpiration(t *testing.T) {
	pathManager := &test.PathManager{
		FindPathConfImpl: func(_ defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
			expiresAt := time.Now().Add(4 * time.Second)
			return &defs.PathFindPathConfRes{
				Conf: &conf.Path{},
				AuthRes: &auth.Result{
					User:      "somebody",
					ExpiresAt: &expiresAt,
				},
			}, nil
		},
		AddPublisherImpl: func(req defs.PathAddPublisherReq) (*defs.PathAddPublisherRes, error) {
			require.True(t, req.AccessRequest.SkipAuth)
			strm := &stream.Stream{
				OrigDesc:          req.Desc,
				WriteQueueSize:    512,
				UDPMaxPayloadSize: 1462,
				Parent:            test.NilLogger,
			}
			require.NoError(t, strm.Initialize())
			subStream := &stream.SubStream{Stream: strm, UseRTPPackets: true}
			require.NoError(t, subStream.Initialize())
			return &defs.PathAddPublisherRes{Path: &dummyPath{}, SubStream: subStream}, nil
		},
	}
	s := &Server{
		Address:            "127.0.0.1:8886",
		ReadTimeout:        conf.Duration(10 * time.Second),
		WriteTimeout:       conf.Duration(10 * time.Second),
		LocalUDPAddress:    "127.0.0.1:8887",
		LocalTCPAddress:    "127.0.0.1:8887",
		IPsFromInterfaces:  true,
		STUNGatherTimeout:  conf.Duration(5 * time.Second),
		HandshakeTimeout:   conf.Duration(10 * time.Second),
		TrackGatherTimeout: conf.Duration(2 * time.Second),
		PathManager:        pathManager,
		Parent:             test.NilLogger,
	}
	require.NoError(t, s.Initialize())
	defer s.Close()

	u, err := url.Parse("http://localhost:8886/teststream/whip")
	require.NoError(t, err)
	track := &webrtc.OutboundTrack{Caps: pwebrtc.RTPCodecCapability{
		MimeType:    pwebrtc.MimeTypeH264,
		ClockRate:   90000,
		SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f",
	}}
	client := &whip.Client{
		HTTPClient:     http.DefaultClient,
		URL:            u,
		Publish:        true,
		OutboundTracks: []*webrtc.OutboundTrack{track},
		Log:            test.NilLogger,
	}
	require.NoError(t, client.Initialize(context.Background()))
	defer client.Close() //nolint:errcheck
	require.NoError(t, track.WriteRTP(&rtp.Packet{
		Version: 2, Marker: true, PayloadType: 96, SequenceNumber: 1, Payload: []byte{1},
	}))

	require.Eventually(t, func() bool {
		list, listErr := s.APISessionsList()
		return listErr == nil && len(list.Items) == 1 && list.Items[0].State == defs.APIWebRTCSessionStatePublish
	}, 2*time.Second, 20*time.Millisecond)
	list, err := s.APISessionsList()
	require.NoError(t, err)
	require.Equal(t, "somebody", list.Items[0].User)
	require.NotNil(t, list.Items[0].ExpiresAt)
	require.Never(t, func() bool {
		currentList, listErr := s.APISessionsList()
		return listErr != nil || len(currentList.Items) == 0
	}, time.Second, 20*time.Millisecond)
	require.Eventually(t, func() bool {
		currentList, listErr := s.APISessionsList()
		return listErr == nil && len(currentList.Items) == 0
	}, 6*time.Second, 20*time.Millisecond)
}

func TestServerPublish(t *testing.T) {
	var strm *stream.Stream
	defer func() {
		strm.Close()
	}()

	var reader *stream.Reader
	defer func() {
		strm.RemoveReader(reader)
	}()

	dataReceived := make(chan struct{})

	pathManager := &test.PathManager{
		FindPathConfImpl: func(req defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
			require.Equal(t, "teststream", req.AccessRequest.Name)
			require.Equal(t, "param=value", req.AccessRequest.Query)
			require.Equal(t, "myuser", req.AccessRequest.Credentials.User)
			require.Equal(t, "mypass", req.AccessRequest.Credentials.Pass)
			return &defs.PathFindPathConfRes{
				Conf:    &conf.Path{},
				AuthRes: &auth.Result{User: req.AccessRequest.Credentials.User},
			}, nil
		},
		AddPublisherImpl: func(req defs.PathAddPublisherReq) (*defs.PathAddPublisherRes, error) {
			require.Equal(t, "teststream", req.AccessRequest.Name)
			require.Equal(t, "param=value", req.AccessRequest.Query)
			require.True(t, req.AccessRequest.SkipAuth)

			strm = &stream.Stream{
				OrigDesc:          req.Desc,
				WriteQueueSize:    512,
				UDPMaxPayloadSize: 1462,
				Parent:            test.NilLogger,
			}
			err := strm.Initialize()
			require.NoError(t, err)

			subStream := &stream.SubStream{
				Stream:        strm,
				UseRTPPackets: true,
			}
			err = subStream.Initialize()
			require.NoError(t, err)

			reader = &stream.Reader{Parent: test.NilLogger}

			reader.OnData(
				strm.OrigDesc.Medias[0],
				strm.OrigDesc.Medias[0].Formats[0],
				func(u *unit.Unit) error {
					/* select {
					case <-recv:
						return nil
					default:
					} */
					require.Equal(t, unit.PayloadH264{
						{1},
					}, u.Payload)
					close(dataReceived)
					return nil
				})

			strm.AddReader(reader)

			return &defs.PathAddPublisherRes{Path: &dummyPath{}, SubStream: subStream}, nil
		},
	}

	s := &Server{
		Address:               "127.0.0.1:8886",
		TrustedProxies:        conf.IPNetworks{},
		ReadTimeout:           conf.Duration(10 * time.Second),
		WriteTimeout:          conf.Duration(10 * time.Second),
		LocalUDPAddress:       "127.0.0.1:8887",
		LocalTCPAddress:       "127.0.0.1:8887",
		UDPReadBufferSize:     100000,
		UDPWriteBufferSize:    100000,
		IPsFromInterfaces:     true,
		IPsFromInterfacesList: []string{},
		AdditionalHosts:       []string{},
		ICEServers:            []conf.WebRTCICEServer{},
		STUNGatherTimeout:     conf.Duration(5 * time.Second),
		HandshakeTimeout:      conf.Duration(10 * time.Second),
		TrackGatherTimeout:    conf.Duration(2 * time.Second),
		PathManager:           pathManager,
		Parent:                test.NilLogger,
	}
	err := s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	tr := &http.Transport{}
	defer tr.CloseIdleConnections()
	hc := &http.Client{Transport: tr}

	su, err := url.Parse("http://myuser:mypass@localhost:8886/teststream/whip?param=value")
	require.NoError(t, err)

	track := &webrtc.OutboundTrack{
		Caps: pwebrtc.RTPCodecCapability{
			MimeType:    pwebrtc.MimeTypeH264,
			ClockRate:   90000,
			SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f",
		},
	}

	wc := &whip.Client{
		HTTPClient:     hc,
		URL:            su,
		Publish:        true,
		OutboundTracks: []*webrtc.OutboundTrack{track},
		Log:            test.NilLogger,
	}

	err = wc.Initialize(context.Background())
	require.NoError(t, err)
	defer checkClose(t, wc.Close)

	err = track.WriteRTP(&rtp.Packet{
		Version:        2,
		Marker:         true,
		PayloadType:    96,
		SequenceNumber: 123,
		Timestamp:      45343,
		SSRC:           563423,
		Payload:        []byte{1},
	})
	require.NoError(t, err)

	<-dataReceived

	list, err := s.APISessionsList()
	require.NoError(t, err)
	require.Equal(t, &defs.APIWebRTCSessionList{ //nolint:dupl
		Items: []defs.APIWebRTCSession{
			{
				ID:                        list.Items[0].ID,
				Created:                   list.Items[0].Created,
				RemoteAddr:                list.Items[0].RemoteAddr,
				State:                     "publish",
				Path:                      "teststream",
				Query:                     "param=value",
				User:                      "myuser",
				UserAgent:                 list.Items[0].UserAgent,
				InboundBytes:              list.Items[0].InboundBytes,
				InboundRTPPackets:         list.Items[0].InboundRTPPackets,
				InboundRTPPacketsLost:     list.Items[0].InboundRTPPacketsLost,
				InboundRTPPacketsJitter:   list.Items[0].InboundRTPPacketsJitter,
				InboundRTCPPackets:        list.Items[0].InboundRTCPPackets,
				OutboundBytes:             list.Items[0].OutboundBytes,
				OutboundRTPPackets:        list.Items[0].OutboundRTPPackets,
				OutboundRTCPPackets:       list.Items[0].OutboundRTCPPackets,
				OutboundFramesDiscarded:   list.Items[0].OutboundFramesDiscarded,
				BytesReceived:             list.Items[0].BytesReceived,
				BytesSent:                 list.Items[0].BytesSent,
				RTPPacketsReceived:        list.Items[0].RTPPacketsReceived,
				RTPPacketsSent:            list.Items[0].RTPPacketsSent,
				RTCPPacketsReceived:       list.Items[0].RTCPPacketsReceived,
				RTCPPacketsSent:           list.Items[0].RTCPPacketsSent,
				PeerConnectionEstablished: true,
				LocalCandidate:            list.Items[0].LocalCandidate,
				RemoteCandidate:           list.Items[0].RemoteCandidate,
			},
		},
	}, list)
}

func TestServerRead(t *testing.T) {
	for _, ca := range []struct {
		name          string
		medias        []*description.Media
		unit          *unit.Unit
		outRTPPayload []byte
	}{
		{
			"av1",
			[]*description.Media{{
				Type: description.MediaTypeVideo,
				Formats: []format.Format{&format.AV1{
					PayloadTyp: 96,
				}},
			}},
			&unit.Unit{
				Payload: unit.PayloadAV1{{1, 2}},
			},
			[]byte{0x10, 0x01, 0x02},
		},
		{
			"vp9",
			[]*description.Media{{
				Type: description.MediaTypeVideo,
				Formats: []format.Format{&format.VP9{
					PayloadTyp: 96,
				}},
			}},
			&unit.Unit{
				Payload: unit.PayloadVP9{0x82, 0x49, 0x83, 0x42, 0x0, 0x77, 0xf0, 0x32, 0x34},
			},
			[]byte{
				0x8f, 0xa0, 0xfd, 0x18, 0x07, 0x80, 0x03, 0x24,
				0x01, 0x14, 0x01, 0x82, 0x49, 0x83, 0x42, 0x00,
				0x77, 0xf0, 0x32, 0x34,
			},
		},
		{
			"vp8",
			[]*description.Media{{
				Type: description.MediaTypeVideo,
				Formats: []format.Format{&format.VP8{
					PayloadTyp: 96,
				}},
			}},
			&unit.Unit{
				Payload: unit.PayloadVP8{1, 2},
			},
			[]byte{0x10, 1, 2},
		},
		{
			"h264",
			[]*description.Media{test.MediaH264},
			&unit.Unit{
				Payload: unit.PayloadH264{
					{5, 1},
				},
			},
			[]byte{
				0x18, 0x00, 0x19, 0x67, 0x42, 0xc0, 0x28, 0xd9,
				0x00, 0x78, 0x02, 0x27, 0xe5, 0x84, 0x00, 0x00,
				0x03, 0x00, 0x04, 0x00, 0x00, 0x03, 0x00, 0xf0,
				0x3c, 0x60, 0xc9, 0x20, 0x00, 0x04, 0x68, 0xce,
				0x3c, 0x80, 0x00, 0x02, 0x05, 0x01,
			},
		},
		{
			"opus",
			[]*description.Media{{
				Type: description.MediaTypeAudio,
				Formats: []format.Format{&format.Opus{
					PayloadTyp:   96,
					ChannelCount: 2,
				}},
			}},
			&unit.Unit{
				Payload: unit.PayloadOpus{{1, 2}},
			},
			[]byte{1, 2},
		},
		{
			"g722",
			[]*description.Media{{
				Type:    description.MediaTypeAudio,
				Formats: []format.Format{&format.G722{}},
			}},
			&unit.Unit{
				RTPPackets: []*rtp.Packet{{
					Version:        2,
					Marker:         true,
					PayloadType:    9,
					SequenceNumber: 1123,
					Timestamp:      45343,
					SSRC:           563423,
					Payload:        []byte{1, 2},
				}},
			},
			[]byte{1, 2},
		},
		{
			"g711 8khz mono",
			[]*description.Media{{
				Type: description.MediaTypeAudio,
				Formats: []format.Format{&format.G711{
					MULaw:        true,
					SampleRate:   8000,
					ChannelCount: 1,
				}},
			}},
			&unit.Unit{
				Payload: unit.PayloadG711{1, 2, 3},
			},
			[]byte{1, 2, 3},
		},
		{
			"g711 16khz stereo",
			[]*description.Media{{
				Type: description.MediaTypeAudio,
				Formats: []format.Format{&format.G711{
					MULaw:        true,
					SampleRate:   16000,
					ChannelCount: 2,
				}},
			}},
			&unit.Unit{
				Payload: unit.PayloadG711{1, 2, 3, 4},
			},
			[]byte{0x86, 0x84, 0x8a, 0x84, 0x8e, 0x84, 0x92, 0x84},
		},
		{
			"lpcm",
			[]*description.Media{{
				Type: description.MediaTypeAudio,
				Formats: []format.Format{&format.LPCM{
					PayloadTyp:   96,
					BitDepth:     16,
					SampleRate:   48000,
					ChannelCount: 2,
				}},
			}},
			&unit.Unit{
				Payload: unit.PayloadLPCM{1, 2, 3, 4},
			},
			[]byte{1, 2, 3, 4},
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			desc := &description.Session{Medias: ca.medias}

			strm := &stream.Stream{
				OrigDesc:          desc,
				WriteQueueSize:    512,
				UDPMaxPayloadSize: 1462,
				Parent:            test.NilLogger,
			}
			err := strm.Initialize()
			require.NoError(t, err)

			subStream := &stream.SubStream{
				Stream:        strm,
				UseRTPPackets: (ca.unit.Payload == nil),
			}
			err = subStream.Initialize()
			require.NoError(t, err)

			pathManager := &test.PathManager{
				FindPathConfImpl: func(req defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
					require.Equal(t, "teststream", req.AccessRequest.Name)
					require.Equal(t, "param=value", req.AccessRequest.Query)
					require.Equal(t, "myuser", req.AccessRequest.Credentials.User)
					require.Equal(t, "mypass", req.AccessRequest.Credentials.Pass)
					return &defs.PathFindPathConfRes{
						Conf:    &conf.Path{},
						AuthRes: &auth.Result{User: req.AccessRequest.Credentials.User},
					}, nil
				},
				AddReaderImpl: func(req defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
					require.Equal(t, "teststream", req.AccessRequest.Name)
					require.Equal(t, "param=value", req.AccessRequest.Query)
					require.Equal(t, "myuser", req.AccessRequest.Credentials.User)
					require.Equal(t, "mypass", req.AccessRequest.Credentials.Pass)
					return &defs.PathAddReaderRes{
						Path:    &dummyPath{},
						AuthRes: &auth.Result{User: req.AccessRequest.Credentials.User},
						Stream:  strm,
					}, nil
				},
			}

			s := &Server{
				Address:               "127.0.0.1:8886",
				ReadTimeout:           conf.Duration(10 * time.Second),
				WriteTimeout:          conf.Duration(10 * time.Second),
				LocalUDPAddress:       "127.0.0.1:8887",
				LocalTCPAddress:       "127.0.0.1:8887",
				IPsFromInterfaces:     true,
				IPsFromInterfacesList: []string{},
				AdditionalHosts:       []string{},
				ICEServers:            []conf.WebRTCICEServer{},
				STUNGatherTimeout:     conf.Duration(5 * time.Second),
				HandshakeTimeout:      conf.Duration(10 * time.Second),
				TrackGatherTimeout:    conf.Duration(2 * time.Second),
				PathManager:           pathManager,
				Parent:                test.NilLogger,
			}
			err = s.Initialize()
			require.NoError(t, err)
			defer s.Close()

			u, err := url.Parse("http://myuser:mypass@localhost:8886/teststream/whep?param=value")
			require.NoError(t, err)

			tr := &http.Transport{}
			defer tr.CloseIdleConnections()
			hc := &http.Client{Transport: tr}

			wc := &whip.Client{
				HTTPClient: hc,
				URL:        u,
				Log:        test.NilLogger,
			}

			writerDone := make(chan struct{})

			go func() {
				defer close(writerDone)

				time.Sleep(500 * time.Millisecond)

				r := reflect.New(reflect.TypeOf(ca.unit).Elem())
				r.Elem().Set(reflect.ValueOf(ca.unit).Elem())

				if ca.unit.Payload == nil {
					clone := *ca.unit.RTPPackets[0]
					subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
						PTS:        0,
						NTP:        time.Time{},
						RTPPackets: []*rtp.Packet{&clone},
					})
				} else {
					subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], r.Interface().(*unit.Unit))
				}
			}()

			err = wc.Initialize(context.Background())
			require.NoError(t, err)
			defer checkClose(t, wc.Close)

			done := make(chan struct{})

			wc.InboundTracks()[0].OnPacketRTP = func(pkt *rtp.Packet) {
				select {
				case <-done:
				default:
					require.Equal(t, ca.outRTPPayload, pkt.Payload)
					close(done)
				}
			}

			wc.StartReading()

			<-writerDone
			<-done

			list, err := s.APISessionsList()
			require.NoError(t, err)
			require.Equal(t, &defs.APIWebRTCSessionList{ //nolint:dupl
				Items: []defs.APIWebRTCSession{
					{
						ID:                        list.Items[0].ID,
						Created:                   list.Items[0].Created,
						RemoteAddr:                list.Items[0].RemoteAddr,
						State:                     "read",
						Path:                      "teststream",
						Query:                     "param=value",
						User:                      "myuser",
						UserAgent:                 list.Items[0].UserAgent,
						InboundBytes:              list.Items[0].InboundBytes,
						InboundRTPPackets:         list.Items[0].InboundRTPPackets,
						InboundRTPPacketsLost:     list.Items[0].InboundRTPPacketsLost,
						InboundRTPPacketsJitter:   list.Items[0].InboundRTPPacketsJitter,
						InboundRTCPPackets:        list.Items[0].InboundRTCPPackets,
						OutboundBytes:             list.Items[0].OutboundBytes,
						OutboundRTPPackets:        list.Items[0].OutboundRTPPackets,
						OutboundRTCPPackets:       list.Items[0].OutboundRTCPPackets,
						OutboundFramesDiscarded:   list.Items[0].OutboundFramesDiscarded,
						BytesReceived:             list.Items[0].BytesReceived,
						BytesSent:                 list.Items[0].BytesSent,
						RTPPacketsReceived:        list.Items[0].RTPPacketsReceived,
						RTPPacketsSent:            list.Items[0].RTPPacketsSent,
						RTCPPacketsReceived:       list.Items[0].RTCPPacketsReceived,
						RTCPPacketsSent:           list.Items[0].RTCPPacketsSent,
						PeerConnectionEstablished: true,
						LocalCandidate:            list.Items[0].LocalCandidate,
						RemoteCandidate:           list.Items[0].RemoteCandidate,
					},
				},
			}, list)
		})
	}
}

func TestServerReadNotFound(t *testing.T) {
	pm := &test.PathManager{
		FindPathConfImpl: func(req defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
			return &defs.PathFindPathConfRes{
				Conf:    &conf.Path{},
				AuthRes: &auth.Result{User: req.AccessRequest.Credentials.User},
			}, nil
		},
		AddReaderImpl: func(_ defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
			return nil, &defs.PathNoStreamAvailableError{}
		},
	}

	s := &Server{
		Address:               "127.0.0.1:8886",
		TrustedProxies:        conf.IPNetworks{},
		ReadTimeout:           conf.Duration(10 * time.Second),
		WriteTimeout:          conf.Duration(10 * time.Second),
		LocalUDPAddress:       "127.0.0.1:8887",
		LocalTCPAddress:       "127.0.0.1:8887",
		IPsFromInterfaces:     true,
		IPsFromInterfacesList: []string{},
		AdditionalHosts:       []string{},
		ICEServers:            []conf.WebRTCICEServer{},
		STUNGatherTimeout:     conf.Duration(5 * time.Second),
		HandshakeTimeout:      conf.Duration(10 * time.Second),
		TrackGatherTimeout:    conf.Duration(2 * time.Second),
		PathManager:           pm,
		Parent:                test.NilLogger,
	}
	err := s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	tr := &http.Transport{}
	defer tr.CloseIdleConnections()
	hc := &http.Client{Transport: tr}

	pc, err := pwebrtc.NewPeerConnection(pwebrtc.Configuration{})
	require.NoError(t, err)
	defer pc.GracefulClose() //nolint:errcheck

	_, err = pc.AddTransceiverFromKind(pwebrtc.RTPCodecTypeVideo)
	require.NoError(t, err)

	offer, err := pc.CreateOffer(nil)
	require.NoError(t, err)

	req, err := http.NewRequest(http.MethodPost,
		"http://myuser:mypass@localhost:8886/nonexisting/whep", bytes.NewReader([]byte(offer.SDP)))
	require.NoError(t, err)

	req.Header.Set("Content-Type", "application/sdp")

	res, err := hc.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()

	require.Equal(t, http.StatusNotFound, res.StatusCode)
}

func TestServerPatchNotFound(t *testing.T) {
	s := initializeTestServer(t)
	defer s.Close()

	tr := &http.Transport{}
	defer tr.CloseIdleConnections()
	hc := &http.Client{Transport: tr}

	var frag whip.SDPFragment
	frag.Medias = append(frag.Medias, &sdp.MediaDescription{
		MediaName: sdp.MediaName{
			Media:   "video",
			Port:    sdp.RangedPort{Value: 9},
			Protos:  []string{"UDP", "TLS", "RTP", "SAVPF"},
			Formats: []string{"96"},
		},
		Attributes: []sdp.Attribute{
			{
				Key:   "mid",
				Value: "0",
			},
			{
				Key:   "ice-ufrag",
				Value: "dummy",
			},
			{
				Key:   "ice-pwd",
				Value: "dummydummydummydummydummydummy12",
			},
			{
				Key:   "candidate",
				Value: "candidate:1 1 UDP 2130706431 192.168.0.1 12345 typ host",
			},
		},
	})

	enc, err := frag.Marshal()
	require.NoError(t, err)

	req, err := http.NewRequest(http.MethodPatch,
		"http://localhost:8886/nonexisting/whep/"+uuid.UUID{}.String(), bytes.NewReader(enc))
	require.NoError(t, err)

	req.Header.Set("Content-Type", "application/trickle-ice-sdpfrag")

	res, err := hc.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()

	require.Equal(t, http.StatusNotFound, res.StatusCode)
}

func TestServerICERestart(t *testing.T) {
	var strm *stream.Stream
	defer func() {
		strm.Close()
	}()

	var reader *stream.Reader
	defer func() {
		strm.RemoveReader(reader)
	}()

	dataReceived := make(chan struct{}, 10)

	pathManager := &test.PathManager{
		FindPathConfImpl: func(_ defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
			return &defs.PathFindPathConfRes{Conf: &conf.Path{}, AuthRes: &auth.Result{}}, nil
		},
		AddPublisherImpl: func(req defs.PathAddPublisherReq) (*defs.PathAddPublisherRes, error) {
			strm = &stream.Stream{
				OrigDesc:          req.Desc,
				WriteQueueSize:    512,
				UDPMaxPayloadSize: 1462,
				Parent:            test.NilLogger,
			}
			err := strm.Initialize()
			require.NoError(t, err)

			subStream := &stream.SubStream{
				Stream:        strm,
				UseRTPPackets: true,
			}
			err = subStream.Initialize()
			require.NoError(t, err)

			reader = &stream.Reader{Parent: test.NilLogger}
			n := 0

			reader.OnData(
				strm.OrigDesc.Medias[0],
				strm.OrigDesc.Medias[0].Formats[0],
				func(u *unit.Unit) error {
					switch n {
					case 0:
						require.Equal(t, unit.PayloadH264{
							{1},
						}, u.Payload)

					case 1:
						require.Equal(t, unit.PayloadH264{
							{2},
						}, u.Payload)
					}
					n++
					dataReceived <- struct{}{}
					return nil
				})

			strm.AddReader(reader)

			return &defs.PathAddPublisherRes{Path: &dummyPath{}, SubStream: subStream}, nil
		},
	}

	s := &Server{
		Address:               "127.0.0.1:8886",
		AllowOrigins:          []string{"*"},
		TrustedProxies:        conf.IPNetworks{},
		ReadTimeout:           conf.Duration(10 * time.Second),
		WriteTimeout:          conf.Duration(10 * time.Second),
		LocalUDPAddress:       "127.0.0.1:8887",
		LocalTCPAddress:       "127.0.0.1:8887",
		IPsFromInterfaces:     true,
		IPsFromInterfacesList: []string{},
		AdditionalHosts:       []string{},
		ICEServers:            []conf.WebRTCICEServer{},
		HandshakeTimeout:      conf.Duration(10 * time.Second),
		TrackGatherTimeout:    conf.Duration(2 * time.Second),
		STUNGatherTimeout:     conf.Duration(5 * time.Second),
		PathManager:           pathManager,
		Parent:                test.NilLogger,
	}
	err := s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	tr := &http.Transport{}
	defer tr.CloseIdleConnections()
	hc := &http.Client{Transport: tr}

	su, err := url.Parse("http://localhost:8886/teststream/whip")
	require.NoError(t, err)

	track := &webrtc.OutboundTrack{
		Caps: pwebrtc.RTPCodecCapability{
			MimeType:    pwebrtc.MimeTypeH264,
			ClockRate:   90000,
			SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f",
		},
	}

	wc := &whip.Client{
		HTTPClient:     hc,
		URL:            su,
		Publish:        true,
		OutboundTracks: []*webrtc.OutboundTrack{track},
		Log:            test.NilLogger,
	}

	err = wc.Initialize(context.Background())
	require.NoError(t, err)
	defer checkClose(t, wc.Close)

	err = track.WriteRTP(&rtp.Packet{
		Version:        2,
		Marker:         true,
		PayloadType:    96,
		SequenceNumber: 1,
		Timestamp:      1,
		SSRC:           1,
		Payload:        []byte{1},
	})
	require.NoError(t, err)

	<-dataReceived

	pc := wc.PeerConnection()

	offer, err := pc.CreatePartialOffer(true)
	require.NoError(t, err)

	f := &whip.SDPFragment{}

	var desc sdp.SessionDescription
	err = desc.Unmarshal([]byte(offer.SDP))
	require.NoError(t, err)

	media := desc.MediaDescriptions[0]
	ufrag, _ := media.Attribute("ice-ufrag")
	pwd, _ := media.Attribute("ice-pwd")

	f.Medias = append(f.Medias, &sdp.MediaDescription{
		MediaName: media.MediaName,
		Attributes: []sdp.Attribute{
			{Key: "mid", Value: "0"},
			{Key: "ice-ufrag", Value: ufrag},
			{Key: "ice-pwd", Value: pwd},
		},
	})

	enc, err := f.Marshal()
	require.NoError(t, err)

	req, err := http.NewRequest(http.MethodPatch, wc.URL.String(), bytes.NewReader(enc))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/trickle-ice-sdpfrag")

	res, err := hc.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.Equal(t, "application/trickle-ice-sdpfrag", res.Header.Get("Content-Type"))

	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)

	var resFrag whip.SDPFragment
	err = resFrag.Unmarshal(body)
	require.NoError(t, err)

	resUfrag, _ := resFrag.Medias[0].Attribute("ice-ufrag")
	resPwd, _ := resFrag.Medias[0].Attribute("ice-pwd")

	patchedSDP := replaceICECredentials([]byte(pc.RemoteDescription().SDP), resUfrag, resPwd)
	err = pc.SetAnswer(whipAnswer(patchedSDP))
	require.NoError(t, err)

	err = pc.WaitUntilConnected(2 * time.Second)
	require.NoError(t, err)

	err = track.WriteRTP(&rtp.Packet{
		Version:        2,
		Marker:         true,
		PayloadType:    96,
		SequenceNumber: 2,
		Timestamp:      uint32(2),
		SSRC:           1,
		Payload:        []byte{2},
	})
	require.NoError(t, err)

	<-dataReceived
}

func TestServerDeleteNotFound(t *testing.T) {
	s := initializeTestServer(t)
	defer s.Close()

	tr := &http.Transport{}
	defer tr.CloseIdleConnections()
	hc := &http.Client{Transport: tr}

	req, err := http.NewRequest(http.MethodDelete,
		"http://localhost:8886/nonexisting/whep/"+uuid.UUID{}.String(), nil)
	require.NoError(t, err)

	res, err := hc.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()

	require.Equal(t, http.StatusNotFound, res.StatusCode)
}

func TestICEServerNoClientOnly(t *testing.T) {
	s := &Server{
		ICEServers: []conf.WebRTCICEServer{
			{
				URL:      "turn:turn.example.com:1234",
				Username: "user",
				Password: "passwrd",
			},
		},
	}
	clientICEServers, err := s.generateICEServers(true)
	require.NoError(t, err)
	require.Equal(t, len(s.ICEServers), len(clientICEServers))
	serverICEServers, err := s.generateICEServers(false)
	require.NoError(t, err)
	require.Equal(t, len(s.ICEServers), len(serverICEServers))
}

func TestICEServerClientOnly(t *testing.T) {
	s := &Server{
		ICEServers: []conf.WebRTCICEServer{
			{
				URL:        "turn:turn.example.com:1234",
				Username:   "user",
				Password:   "passwrd",
				ClientOnly: true,
			},
		},
	}
	clientICEServers, err := s.generateICEServers(true)
	require.NoError(t, err)
	require.Equal(t, len(s.ICEServers), len(clientICEServers))
	serverICEServers, err := s.generateICEServers(false)
	require.NoError(t, err)
	require.Empty(t, serverICEServers)
}

func TestAuthError(t *testing.T) {
	for _, ca := range []string{
		"publish page",
		"whip options",
		"whip post",
	} {
		t.Run(ca, func(t *testing.T) {
			s := &Server{
				Address:      "127.0.0.1:8886",
				ReadTimeout:  conf.Duration(10 * time.Second),
				WriteTimeout: conf.Duration(10 * time.Second),
				PathManager: &test.PathManager{
					FindPathConfImpl: func(req defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
						if req.AccessRequest.Credentials.User == "" && req.AccessRequest.Credentials.Pass == "" {
							return nil, &auth.Error{AskCredentials: true, Wrapped: fmt.Errorf("auth error")}
						}

						return nil, &auth.Error{Wrapped: fmt.Errorf("auth error")}
					},
				},
				Parent: test.NilLogger,
			}
			err := s.Initialize()
			require.NoError(t, err)
			defer s.Close()

			var req *http.Request

			switch ca {
			case "publish page":
				req, err = http.NewRequest(http.MethodGet, "http://127.0.0.1:8886/stream/publish", nil)

			case "whip options":
				req, err = http.NewRequest(http.MethodOptions, "http://127.0.0.1:8886/teststream/whip", nil)

			case "whip post":
				var pc *pwebrtc.PeerConnection
				pc, err = pwebrtc.NewPeerConnection(pwebrtc.Configuration{})
				require.NoError(t, err)
				defer pc.GracefulClose() //nolint:errcheck

				_, err = pc.AddTransceiverFromKind(pwebrtc.RTPCodecTypeVideo)
				require.NoError(t, err)

				var offer pwebrtc.SessionDescription
				offer, err = pc.CreateOffer(nil)
				require.NoError(t, err)

				req, err = http.NewRequest(http.MethodPost, "http://127.0.0.1:8886/teststream/whip",
					bytes.NewReader([]byte(offer.SDP)))
				req.Header.Set("Content-Type", "application/sdp")
			}

			require.NoError(t, err)

			res, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			defer res.Body.Close()

			require.Equal(t, http.StatusUnauthorized, res.StatusCode)
			require.Equal(t, `Basic realm="mediamtx"`, res.Header.Get("WWW-Authenticate"))

			switch ca {
			case "publish page":
				req, err = http.NewRequest(http.MethodGet, "http://myuser:mypass@127.0.0.1:8886/stream/publish", nil)

			case "whip options":
				req, err = http.NewRequest(http.MethodOptions, "http://myuser:mypass@127.0.0.1:8886/teststream/whip", nil)

			case "whip post":
				var pc *pwebrtc.PeerConnection
				pc, err = pwebrtc.NewPeerConnection(pwebrtc.Configuration{})
				require.NoError(t, err)
				defer pc.GracefulClose() //nolint:errcheck

				_, err = pc.AddTransceiverFromKind(pwebrtc.RTPCodecTypeVideo)
				require.NoError(t, err)

				var offer pwebrtc.SessionDescription
				offer, err = pc.CreateOffer(nil)
				require.NoError(t, err)

				req, err = http.NewRequest(http.MethodPost, "http://myuser:mypass@127.0.0.1:8886/teststream/whip",
					bytes.NewReader([]byte(offer.SDP)))
				req.Header.Set("Content-Type", "application/sdp")
			}

			require.NoError(t, err)

			res, err = http.DefaultClient.Do(req)
			require.NoError(t, err)
			defer res.Body.Close()

			require.Equal(t, http.StatusUnauthorized, res.StatusCode)
		})
	}
}
