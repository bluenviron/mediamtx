package rtsp_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	rtspauth "github.com/bluenviron/gortsplib/v5/pkg/auth"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts"
	tscodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts/codecs"
	"github.com/google/uuid"
	"github.com/pion/rtp"
	"github.com/pires/go-proxyproto"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/externalcmd"
	"github.com/bluenviron/mediamtx/internal/servers/rtsp"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/test"
	"github.com/bluenviron/mediamtx/internal/unit"
)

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

func TestServerPublishExpiration(t *testing.T) {
	expiresAt := time.Now().Add(time.Second)
	pathManager := &test.PathManager{
		FindPathConfImpl: func(_ defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
			return &defs.PathFindPathConfRes{
				Conf:    &conf.Path{},
				AuthRes: &auth.Result{User: "somebody", ExpiresAt: &expiresAt},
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

	s := &rtsp.Server{
		Address:        "127.0.0.1:8557",
		ReadTimeout:    conf.Duration(10 * time.Second),
		WriteTimeout:   conf.Duration(10 * time.Second),
		WriteQueueSize: 512,
		Transports:     conf.RTSPTransports{gortsplib.ProtocolTCP: {}},
		PathManager:    pathManager,
		Parent:         test.NilLogger,
	}
	require.NoError(t, s.Initialize())
	defer s.Close()

	source := &gortsplib.Client{}
	media := test.UniqueMediaH264()
	require.NoError(t, source.StartRecording("rtsp://127.0.0.1:8557/teststream", &description.Session{
		Medias: []*description.Media{media},
	}))
	defer source.Close()

	list, err := s.APISessionsList()
	require.NoError(t, err)
	require.Len(t, list.Items, 1)
	require.Equal(t, "somebody", list.Items[0].User)
	require.Equal(t, &expiresAt, list.Items[0].ExpiresAt)

	require.Eventually(t, func() bool {
		list, err = s.APISessionsList()
		return err == nil && len(list.Items) == 0
	}, 3*time.Second, 20*time.Millisecond)
}

func TestServerAPISessionsSetExpiry(t *testing.T) {
	expiresAt := time.Now().Add(time.Second)
	pathManager := &test.PathManager{
		FindPathConfImpl: func(_ defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
			return &defs.PathFindPathConfRes{
				Conf:    &conf.Path{},
				AuthRes: &auth.Result{User: "somebody", ExpiresAt: &expiresAt},
			}, nil
		},
		AddPublisherImpl: func(req defs.PathAddPublisherReq) (*defs.PathAddPublisherRes, error) {
			strm := &stream.Stream{
				OrigDesc:          req.Desc,
				WriteQueueSize:    512,
				RTPMaxPayloadSize: 1450,
				Parent:            test.NilLogger,
			}
			require.NoError(t, strm.Initialize())
			subStream := &stream.SubStream{Stream: strm, UseRTPPackets: true}
			require.NoError(t, subStream.Initialize())
			return &defs.PathAddPublisherRes{Path: &dummyPath{}, SubStream: subStream}, nil
		},
	}

	s := &rtsp.Server{
		Address:        "127.0.0.1:8557",
		ReadTimeout:    conf.Duration(10 * time.Second),
		WriteTimeout:   conf.Duration(10 * time.Second),
		WriteQueueSize: 512,
		Transports:     conf.RTSPTransports{gortsplib.ProtocolTCP: {}},
		PathManager:    pathManager,
		Parent:         test.NilLogger,
	}
	require.NoError(t, s.Initialize())
	defer s.Close()

	source := &gortsplib.Client{}
	media := test.UniqueMediaH264()
	require.NoError(t, source.StartRecording("rtsp://127.0.0.1:8557/teststream", &description.Session{
		Medias: []*description.Media{media},
	}))
	defer source.Close()

	list, err := s.APISessionsList()
	require.NoError(t, err)
	require.Len(t, list.Items, 1)
	id := list.Items[0].ID

	require.ErrorIs(t, s.APISessionsSetExpiry(uuid.New(), time.Now()), rtsp.ErrSessionNotFound)

	laterExpiresAt := time.Now().Add(time.Hour)
	require.NoError(t, s.APISessionsSetExpiry(id, laterExpiresAt))

	item, err := s.APISessionsGet(id)
	require.NoError(t, err)
	require.Equal(t, &laterExpiresAt, item.ExpiresAt)

	require.Never(t, func() bool {
		l, err2 := s.APISessionsList()
		return err2 != nil || len(l.Items) == 0
	}, 1500*time.Millisecond, 50*time.Millisecond)

	require.NoError(t, s.APISessionsSetExpiry(id, time.Now().Add(-time.Second)))

	require.Eventually(t, func() bool {
		l, err2 := s.APISessionsList()
		return err2 == nil && len(l.Items) == 0
	}, 3*time.Second, 20*time.Millisecond)
}

func TestServerPublish(t *testing.T) {
	for _, ca := range []string{"basic", "digest", "basic+digest"} {
		for _, encrypt := range []string{"plain", "tls"} {
			for _, proxy := range []string{"no_proxy", "proxy"} {
				t.Run(ca+"_"+encrypt+"_"+proxy, func(t *testing.T) {
					var serverCertFpath string
					var serverKeyFpath string

					if encrypt == "tls" {
						serverCertFpath = test.CreateTempFile(t, test.TLSCertPub)
						serverKeyFpath = test.CreateTempFile(t, test.TLSCertKey)
					}

					_, ipnet, err := net.ParseCIDR("127.0.0.1/32")
					require.NoError(t, err)
					trustedProxies := conf.IPNetworks{conf.IPNetwork(*ipnet)}

					var strm *stream.Stream
					var reader *stream.Reader
					defer func() {
						strm.RemoveReader(reader)
					}()
					dataReceived := make(chan struct{})

					n := 0

					pathManager := &test.PathManager{
						FindPathConfImpl: func(req defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
							require.Equal(t, "teststream", req.AccessRequest.Name)
							require.Equal(t, "param=value", req.AccessRequest.Query)

							if ca == "basic" {
								require.Nil(t, req.AccessRequest.CustomVerifyFunc)

								if req.AccessRequest.Credentials.User == "" && req.AccessRequest.Credentials.Pass == "" {
									return nil, &auth.Error{AskCredentials: true, Wrapped: fmt.Errorf("auth error")}
								}

								require.Equal(t, "myuser", req.AccessRequest.Credentials.User)
								require.Equal(t, "mypass", req.AccessRequest.Credentials.Pass)
							} else {
								ok := req.AccessRequest.CustomVerifyFunc("myuser", "mypass")
								if n == 0 {
									require.False(t, ok)
									n++
									return nil, &auth.Error{AskCredentials: true, Wrapped: fmt.Errorf("auth error")}
								}
								require.True(t, ok)
							}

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
							err2 := strm.Initialize()
							require.NoError(t, err2)

							subStream := &stream.SubStream{
								Stream:        strm,
								UseRTPPackets: true,
							}
							err2 = subStream.Initialize()
							require.NoError(t, err2)

							reader = &stream.Reader{Parent: test.NilLogger}

							reader.OnData(
								strm.OrigDesc.Medias[0],
								strm.OrigDesc.Medias[0].Formats[0],
								func(u *unit.Unit) error {
									require.Equal(t, unit.PayloadH264{
										test.FormatH264.SPS,
										test.FormatH264.PPS,
										{5, 2, 3, 4},
									}, u.Payload)
									close(dataReceived)
									return nil
								})

							strm.AddReader(reader)

							return &defs.PathAddPublisherRes{Path: &dummyPath{}, SubStream: subStream}, nil
						},
					}

					var authMethods []rtspauth.Method
					switch ca {
					case "basic":
						authMethods = []rtspauth.Method{rtspauth.MethodBasic}
					case "digest":
						authMethods = []rtspauth.Method{rtspauth.MethodDigestMD5}
					default:
						authMethods = []rtspauth.Method{rtspauth.MethodBasic, rtspauth.MethodDigestMD5}
					}

					s := &rtsp.Server{
						Address:        "127.0.0.1:8557",
						AuthMethods:    authMethods,
						ReadTimeout:    conf.Duration(10 * time.Second),
						WriteTimeout:   conf.Duration(10 * time.Second),
						WriteQueueSize: 512,
						Transports:     conf.RTSPTransports{gortsplib.ProtocolTCP: {}},
						Encryption:     encrypt == "tls",
						ServerCert:     serverCertFpath,
						ServerKey:      serverKeyFpath,
						TrustedProxies: trustedProxies,
						PathManager:    pathManager,
						Parent:         test.NilLogger,
					}
					err = s.Initialize()
					require.NoError(t, err)
					defer s.Close()

					var scheme string
					if encrypt == "tls" {
						scheme = "rtsps"
					} else {
						scheme = "rtsp"
					}

					var dialContext func(ctx context.Context, network, address string) (net.Conn, error)
					if proxy == "proxy" {
						dialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
							c, err2 := (&net.Dialer{}).DialContext(ctx, network, address)
							if err2 != nil {
								return nil, err2
							}
							header := &proxyproto.Header{
								Version:           1,
								Command:           proxyproto.PROXY,
								TransportProtocol: proxyproto.TCPv4,
								SourceAddr:        &net.TCPAddr{IP: net.ParseIP("192.168.1.100"), Port: 1234},
								DestinationAddr:   &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 8557},
							}
							_, err2 = header.WriteTo(c)
							if err2 != nil {
								return nil, err2
							}
							return c, nil
						}
					}

					source := gortsplib.Client{
						TLSConfig:   &tls.Config{InsecureSkipVerify: true},
						DialContext: dialContext,
					}

					media0 := test.UniqueMediaH264()

					err = source.StartRecording(
						scheme+"://myuser:mypass@127.0.0.1:8557/teststream?param=value",
						&description.Session{Medias: []*description.Media{media0}})
					require.NoError(t, err)
					defer source.Close()

					err = source.WritePacketRTP(media0, &rtp.Packet{
						Version:        2,
						Marker:         true,
						PayloadType:    96,
						SequenceNumber: 123,
						Timestamp:      45343,
						SSRC:           563423,
						Payload:        []byte{5, 2, 3, 4},
					})
					require.NoError(t, err)

					<-dataReceived

					list, err := s.APISessionsList()
					require.NoError(t, err)

					profile := "AVP"
					if encrypt == "tls" {
						profile = "SAVP"
					}

					require.Equal(t, &defs.APIRTSPSessionList{
						Items: []defs.APIRTSPSession{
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
								InboundRTCPPackets:        list.Items[0].InboundRTCPPackets,
								InboundRTCPPacketsInError: list.Items[0].InboundRTCPPacketsInError,
								OutboundBytes:             list.Items[0].OutboundBytes,
								BytesReceived:             list.Items[0].BytesReceived,
								BytesSent:                 list.Items[0].BytesSent,
								Conns:                     list.Items[0].Conns,
								RTPPacketsReceived:        list.Items[0].RTPPacketsReceived,
								RTCPPacketsReceived:       list.Items[0].RTCPPacketsReceived,
								RTCPPacketsInError:        list.Items[0].RTCPPacketsInError,
								TransportProtocol:         new("TCP"),
								TransportProfile:          new(profile),
								Transport:                 new("TCP"),
								Profile:                   new(profile),
							},
						},
					}, list)
				})
			}
		}
	}
}

func TestServerPublishMPEGTS(t *testing.T) {
	var strm *stream.Stream
	var reader *stream.Reader
	defer func() {
		if strm != nil && reader != nil {
			strm.RemoveReader(reader)
		}
	}()

	dataReceived := make(chan struct{})

	pathConf := &conf.Path{RTSPDemuxMpegts: true}

	pathManager := &test.PathManager{
		FindPathConfImpl: func(req defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
			require.Equal(t, "teststream", req.AccessRequest.Name)
			require.Equal(t, "param=value", req.AccessRequest.Query)
			return &defs.PathFindPathConfRes{Conf: pathConf, AuthRes: &auth.Result{}}, nil
		},
		AddPublisherImpl: func(req defs.PathAddPublisherReq) (*defs.PathAddPublisherRes, error) {
			require.Equal(t, "teststream", req.AccessRequest.Name)
			require.Equal(t, "param=value", req.AccessRequest.Query)
			require.True(t, req.AccessRequest.SkipAuth)
			require.False(t, req.UseRTPPackets)
			require.True(t, req.ReplaceNTP)
			require.Same(t, pathConf, req.ConfToMatch)
			require.Equal(t, &description.Session{Medias: []*description.Media{{
				Type: description.MediaTypeVideo,
				Formats: []format.Format{&format.H264{
					PayloadTyp:        96,
					PacketizationMode: 1,
				}},
			}}}, req.Desc)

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
				UseRTPPackets: false,
			}
			err = subStream.Initialize()
			require.NoError(t, err)

			reader = &stream.Reader{Parent: test.NilLogger}
			n := 0

			reader.OnData(
				strm.OrigDesc.Medias[0],
				strm.OrigDesc.Medias[0].Formats[0],
				func(u *unit.Unit) error {
					if n == 0 {
						require.Equal(t, unit.PayloadH264{
							test.FormatH264.SPS,
							test.FormatH264.PPS,
							{5, 1},
						}, u.Payload)
						close(dataReceived)
					}
					n++
					return nil
				})

			strm.AddReader(reader)

			return &defs.PathAddPublisherRes{Path: &dummyPath{}, SubStream: subStream}, nil
		},
	}

	s := &rtsp.Server{
		Address:        "127.0.0.1:8557",
		ReadTimeout:    conf.Duration(10 * time.Second),
		WriteTimeout:   conf.Duration(10 * time.Second),
		WriteQueueSize: 512,
		Transports:     conf.RTSPTransports{gortsplib.ProtocolTCP: {}},
		PathManager:    pathManager,
		Parent:         test.NilLogger,
	}
	err := s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	source := gortsplib.Client{}

	media0 := &description.Media{
		Type:    description.MediaTypeApplication,
		Formats: []format.Format{&format.MPEGTS{}},
	}

	err = source.StartRecording(
		"rtsp://127.0.0.1:8557/teststream?param=value",
		&description.Session{Medias: []*description.Media{media0}})
	require.NoError(t, err)
	defer source.Close()

	track := &mpegts.Track{Codec: &tscodecs.H264{}}

	var buf bytes.Buffer
	bw := bufio.NewWriter(&buf)
	w := &mpegts.Writer{W: bw, Tracks: []*mpegts.Track{track}}
	err = w.Initialize()
	require.NoError(t, err)

	// the MPEG-TS muxer needs two PES packets in order to write the first one
	err = w.WriteH264(track, 0, 0, [][]byte{
		test.FormatH264.SPS,
		test.FormatH264.PPS,
		{5, 1},
	})
	require.NoError(t, err)

	err = w.WriteH264(track, 0, 0, [][]byte{{5, 2}})
	require.NoError(t, err)

	err = bw.Flush()
	require.NoError(t, err)

	raw := buf.Bytes()
	require.NotEmpty(t, raw)
	require.Zero(t, len(raw)%188)

	tsPackets := make([][]byte, 0, len(raw)/188)
	for len(raw) > 0 {
		tsPackets = append(tsPackets, raw[:188:188])
		raw = raw[188:]
	}

	encoder, err := media0.Formats[0].(*format.MPEGTS).CreateEncoder()
	require.NoError(t, err)

	rtpPackets, err := encoder.Encode(tsPackets)
	require.NoError(t, err)

	for _, pkt := range rtpPackets {
		err = source.WritePacketRTP(media0, pkt)
		require.NoError(t, err)
	}

	<-dataReceived
}

func TestServerRead(t *testing.T) {
	for _, ca := range []string{"basic", "digest", "basic+digest"} {
		t.Run(ca, func(t *testing.T) {
			desc := &description.Session{Medias: []*description.Media{test.MediaH264}}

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
				UseRTPPackets: false,
			}
			err = subStream.Initialize()
			require.NoError(t, err)

			n := 0

			pathManager := &test.PathManager{
				DescribeImpl: func(req defs.PathDescribeReq) (*defs.PathDescribeRes, error) {
					require.Equal(t, "teststream", req.AccessRequest.Name)
					require.Equal(t, "param=value", req.AccessRequest.Query)

					if ca == "basic" {
						require.Nil(t, req.AccessRequest.CustomVerifyFunc)

						if req.AccessRequest.Credentials.User == "" && req.AccessRequest.Credentials.Pass == "" {
							return nil, &auth.Error{AskCredentials: true, Wrapped: fmt.Errorf("auth error")}
						}

						require.Equal(t, "myuser", req.AccessRequest.Credentials.User)
						require.Equal(t, "mypass", req.AccessRequest.Credentials.Pass)
					} else {
						ok := req.AccessRequest.CustomVerifyFunc("myuser", "mypass")
						if n == 0 {
							require.False(t, ok)
							n++
							return nil, &auth.Error{AskCredentials: true, Wrapped: fmt.Errorf("auth error")}
						}
						require.True(t, ok)
					}

					return &defs.PathDescribeRes{
						Path:   &dummyPath{},
						Stream: strm,
					}, nil
				},
				AddReaderImpl: func(req defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
					require.Equal(t, "teststream", req.AccessRequest.Name)
					require.Equal(t, "param=value", req.AccessRequest.Query)

					if ca == "basic" {
						require.Nil(t, req.AccessRequest.CustomVerifyFunc)
						require.Equal(t, "myuser", req.AccessRequest.Credentials.User)
						require.Equal(t, "mypass", req.AccessRequest.Credentials.Pass)
					} else {
						ok := req.AccessRequest.CustomVerifyFunc("myuser", "mypass")
						require.True(t, ok)
					}

					return &defs.PathAddReaderRes{
						Path:    &dummyPath{},
						AuthRes: &auth.Result{User: req.AccessRequest.Credentials.User},
						Stream:  strm,
					}, nil
				},
			}

			var authMethods []rtspauth.Method
			switch ca {
			case "basic":
				authMethods = []rtspauth.Method{rtspauth.MethodBasic}
			case "digest":
				authMethods = []rtspauth.Method{rtspauth.MethodDigestMD5}
			default:
				authMethods = []rtspauth.Method{rtspauth.MethodBasic, rtspauth.MethodDigestMD5}
			}

			s := &rtsp.Server{
				Address:        "127.0.0.1:8557",
				AuthMethods:    authMethods,
				ReadTimeout:    conf.Duration(10 * time.Second),
				WriteTimeout:   conf.Duration(10 * time.Second),
				WriteQueueSize: 512,
				Transports:     conf.RTSPTransports{gortsplib.ProtocolTCP: {}},
				PathManager:    pathManager,
				Parent:         test.NilLogger,
			}
			err = s.Initialize()
			require.NoError(t, err)
			defer s.Close()

			u, err := base.ParseURL("rtsp://myuser:mypass@127.0.0.1:8557/teststream?param=value")
			require.NoError(t, err)

			reader := gortsplib.Client{
				Scheme: u.Scheme,
				Host:   u.Host,
			}

			err = reader.Start()
			require.NoError(t, err)
			defer reader.Close()

			desc2, _, err := reader.Describe(u)
			require.NoError(t, err)

			err = reader.SetupAll(desc2.BaseURL, desc2.Medias)
			require.NoError(t, err)

			recv := make(chan struct{})

			reader.OnPacketRTPAny(func(_ *description.Media, _ format.Format, p *rtp.Packet) {
				require.Equal(t, &rtp.Packet{
					Version:        2,
					Marker:         true,
					PayloadType:    96,
					SequenceNumber: p.SequenceNumber,
					Timestamp:      p.Timestamp,
					SSRC:           p.SSRC,
					Payload: []byte{
						0x18, 0x00, 0x19, 0x67, 0x42, 0xc0, 0x28, 0xd9,
						0x00, 0x78, 0x02, 0x27, 0xe5, 0x84, 0x00, 0x00,
						0x03, 0x00, 0x04, 0x00, 0x00, 0x03, 0x00, 0xf0,
						0x3c, 0x60, 0xc9, 0x20, 0x00, 0x04, 0x08, 0x06,
						0x07, 0x08, 0x00, 0x04, 0x05, 0x02, 0x03, 0x04,
					},
				}, p)
				close(recv)
			})

			_, err = reader.Play(nil)
			require.NoError(t, err)

			subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
				NTP: time.Time{},
				Payload: unit.PayloadH264{
					{5, 2, 3, 4}, // IDR
				},
			})

			<-recv

			list, err := s.APISessionsList()
			require.NoError(t, err)
			require.Equal(t, &defs.APIRTSPSessionList{
				Items: []defs.APIRTSPSession{
					{
						ID:                  list.Items[0].ID,
						Created:             list.Items[0].Created,
						RemoteAddr:          list.Items[0].RemoteAddr,
						State:               "read",
						Path:                "teststream",
						Query:               "param=value",
						User:                "myuser",
						UserAgent:           list.Items[0].UserAgent,
						InboundBytes:        list.Items[0].InboundBytes,
						InboundRTPPackets:   list.Items[0].InboundRTPPackets,
						OutboundBytes:       list.Items[0].OutboundBytes,
						OutboundRTPPackets:  list.Items[0].OutboundRTPPackets,
						OutboundRTCPPackets: list.Items[0].OutboundRTCPPackets,
						BytesReceived:       list.Items[0].BytesReceived,
						BytesSent:           list.Items[0].BytesSent,
						Conns:               list.Items[0].Conns,
						RTPPacketsReceived:  list.Items[0].RTPPacketsReceived,
						RTPPacketsSent:      list.Items[0].RTPPacketsSent,
						RTCPPacketsSent:     list.Items[0].RTCPPacketsSent,
						TransportProtocol:   new("TCP"),
						TransportProfile:    new("AVP"),
						Transport:           new("TCP"),
						Profile:             new("AVP"),
					},
				},
			}, list)
		})
	}
}

func TestServerRedirect(t *testing.T) {
	for _, ca := range []string{"relative", "absolute"} {
		t.Run(ca, func(t *testing.T) {
			desc := &description.Session{Medias: []*description.Media{test.MediaH264}}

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
				UseRTPPackets: true,
			}
			err = subStream.Initialize()
			require.NoError(t, err)

			pathManager := &test.PathManager{
				DescribeImpl: func(req defs.PathDescribeReq) (*defs.PathDescribeRes, error) {
					if req.AccessRequest.Name == "path1" {
						if ca == "relative" {
							return &defs.PathDescribeRes{
								Redirect: "/path2",
							}, nil
						}
						return &defs.PathDescribeRes{
							Redirect: "rtsp://localhost:8557/path2",
						}, nil
					}

					if req.AccessRequest.Credentials.User == "" && req.AccessRequest.Credentials.Pass == "" {
						return nil, &auth.Error{AskCredentials: true, Wrapped: fmt.Errorf("auth error")}
					}

					require.Equal(t, "path2", req.AccessRequest.Name)
					require.Equal(t, "", req.AccessRequest.Query)
					require.Equal(t, "myuser", req.AccessRequest.Credentials.User)
					require.Equal(t, "mypass", req.AccessRequest.Credentials.Pass)

					return &defs.PathDescribeRes{
						Path:   &dummyPath{},
						Stream: strm,
					}, nil
				},
			}

			s := &rtsp.Server{
				Address:        "127.0.0.1:8557",
				AuthMethods:    []rtspauth.Method{rtspauth.MethodBasic},
				ReadTimeout:    conf.Duration(10 * time.Second),
				WriteTimeout:   conf.Duration(10 * time.Second),
				WriteQueueSize: 512,
				Transports:     conf.RTSPTransports{gortsplib.ProtocolTCP: {}},
				PathManager:    pathManager,
				Parent:         test.NilLogger,
			}
			err = s.Initialize()
			require.NoError(t, err)
			defer s.Close()

			u, err := base.ParseURL("rtsp://myuser:mypass@127.0.0.1:8557/path1?param=value")
			require.NoError(t, err)

			reader := gortsplib.Client{
				Scheme: u.Scheme,
				Host:   u.Host,
			}

			err = reader.Start()
			require.NoError(t, err)
			defer reader.Close()

			desc2, _, err := reader.Describe(u)
			require.NoError(t, err)

			require.Equal(t, desc.Medias[0].Formats, desc2.Medias[0].Formats)
		})
	}
}

func TestAuthError(t *testing.T) {
	pathManager := &test.PathManager{
		DescribeImpl: func(req defs.PathDescribeReq) (*defs.PathDescribeRes, error) {
			if req.AccessRequest.Credentials.User == "" && req.AccessRequest.Credentials.Pass == "" {
				return nil, &auth.Error{AskCredentials: true, Wrapped: fmt.Errorf("auth error")}
			}

			return nil, &auth.Error{Wrapped: fmt.Errorf("auth error")}
		},
	}

	s := &rtsp.Server{
		Address:        "127.0.0.1:8557",
		ReadTimeout:    conf.Duration(10 * time.Second),
		WriteTimeout:   conf.Duration(10 * time.Second),
		WriteQueueSize: 512,
		PathManager:    pathManager,
		Parent:         test.NilLogger,
	}
	err := s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	u, err := base.ParseURL("rtsp://myuser:mypass@127.0.0.1:8557/teststream?param=value")
	require.NoError(t, err)

	reader := gortsplib.Client{
		Scheme: u.Scheme,
		Host:   u.Host,
	}

	err = reader.Start()
	require.NoError(t, err)
	defer reader.Close()

	_, _, err = reader.Describe(u)
	require.EqualError(t, err, "bad status code: 401 (Unauthorized)")
}

func TestServerAPISessionsKickConcurrent(t *testing.T) {
	pathManager := &test.PathManager{
		FindPathConfImpl: func(defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
			return &defs.PathFindPathConfRes{Conf: &conf.Path{}, AuthRes: &auth.Result{}}, nil
		},
	}

	s := &rtsp.Server{
		Address:        "127.0.0.1:8557",
		ReadTimeout:    conf.Duration(10 * time.Second),
		WriteTimeout:   conf.Duration(10 * time.Second),
		WriteQueueSize: 512,
		PathManager:    pathManager,
		Parent:         test.NilLogger,
	}
	err := s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	for range 20 {
		var u *base.URL
		u, err = base.ParseURL("rtsp://127.0.0.1:8557/teststream")
		require.NoError(t, err)
		source := &gortsplib.Client{Scheme: u.Scheme, Host: u.Host}
		err = source.Start()
		require.NoError(t, err)

		_, err = source.Announce(u, &description.Session{Medias: []*description.Media{test.MediaH264}})
		require.NoError(t, err)

		var list *defs.APIRTSPSessionList
		list, err = s.APISessionsList()
		require.NoError(t, err)
		require.Len(t, list.Items, 1)
		id := list.Items[0].ID

		var wg sync.WaitGroup
		start := make(chan struct{})
		kickResults := make(chan error, 2)
		for range 10 {
			wg.Go(func() {
				<-start
				_, _ = s.APISessionsList()
				_, _ = s.APISessionsGet(id)
			})
		}
		for range 2 {
			wg.Go(func() {
				<-start
				kickResults <- s.APISessionsKick(id)
			})
		}
		close(start)
		wg.Wait()
		close(kickResults)

		kicked, notFound := 0, 0
		for err := range kickResults {
			switch {
			case err == nil:
				kicked++
			case errors.Is(err, rtsp.ErrSessionNotFound):
				notFound++
			default:
				require.NoError(t, err)
			}
		}
		require.Equal(t, 1, kicked)
		require.Equal(t, 1, notFound)

		list, err = s.APISessionsList()
		require.NoError(t, err)
		require.Empty(t, list.Items)
		require.ErrorIs(t, s.APISessionsKick(id), rtsp.ErrSessionNotFound)
		source.Close()
	}
}

type dummyPathWithReaderRemoved struct {
	dummyPath
	readerRemoved chan struct{}
}

func (p *dummyPathWithReaderRemoved) RemoveReader(_ defs.PathRemoveReaderReq) {
	close(p.readerRemoved)
}

func TestServerReadSetupRejected(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{test.MediaH264}}

	strm := &stream.Stream{
		OrigDesc:          desc,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	pa := &dummyPathWithReaderRemoved{readerRemoved: make(chan struct{})}

	pathManager := &test.PathManager{
		AddReaderImpl: func(_ defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
			return &defs.PathAddReaderRes{
				Path:    pa,
				AuthRes: &auth.Result{},
				Stream:  strm,
			}, nil
		},
	}

	s := &rtsp.Server{
		Address:        "127.0.0.1:8557",
		AuthMethods:    []rtspauth.Method{rtspauth.MethodBasic},
		ReadTimeout:    conf.Duration(10 * time.Second),
		WriteTimeout:   conf.Duration(10 * time.Second),
		WriteQueueSize: 512,
		Transports:     conf.RTSPTransports{gortsplib.ProtocolTCP: {}},
		PathManager:    pathManager,
		Parent:         test.NilLogger,
	}
	err = s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	nconn, err := net.Dial("tcp", "127.0.0.1:8557")
	require.NoError(t, err)
	defer nconn.Close()

	// the path is valid, so the reader is added,
	// but the track doesn't exist, so the request is rejected.
	_, err = nconn.Write([]byte("SETUP rtsp://127.0.0.1:8557/teststream/trackID=99 RTSP/1.0\r\n" +
		"CSeq: 1\r\n" +
		"Transport: RTP/AVP/TCP;unicast;interleaved=0-1\r\n" +
		"\r\n"))
	require.NoError(t, err)

	var res base.Response
	err = res.Unmarshal(bufio.NewReader(nconn))
	require.NoError(t, err)
	require.Equal(t, base.StatusBadRequest, res.StatusCode)

	nconn.Close()

	select {
	case <-pa.readerRemoved:
	case <-time.After(5 * time.Second):
		t.Fatal("reader was not removed from the path")
	}
}
