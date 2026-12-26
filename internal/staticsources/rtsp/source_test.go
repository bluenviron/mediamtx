package rtsp_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/auth"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts"
	tscodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts/codecs"
	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/staticsources/rtsp"
	"github.com/bluenviron/mediamtx/internal/test"
	"github.com/bluenviron/mediamtx/internal/unit"
)

type testServer struct {
	onDescribe func(*gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error)
	onSetup    func(*gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error)
	onPlay     func(*gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error)
}

func (sh *testServer) OnDescribe(ctx *gortsplib.ServerHandlerOnDescribeCtx,
) (*base.Response, *gortsplib.ServerStream, error) {
	return sh.onDescribe(ctx)
}

func (sh *testServer) OnSetup(ctx *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
	return sh.onSetup(ctx)
}

func (sh *testServer) OnPlay(ctx *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
	return sh.onPlay(ctx)
}

func TestSource(t *testing.T) {
	for _, ca := range []string{
		"udp",
		"tcp",
		"rtsps",
		"rtsp+http",
		"rtsps+http",
		"rtsp+ws",
		"rtsps+ws",
	} {
		t.Run(ca, func(t *testing.T) {
			var strm *gortsplib.ServerStream

			nonce, err := auth.GenerateNonce()
			require.NoError(t, err)

			media0 := test.UniqueMediaH264()

			s := gortsplib.Server{
				Handler: &testServer{
					onDescribe: func(ctx *gortsplib.ServerHandlerOnDescribeCtx,
					) (*base.Response, *gortsplib.ServerStream, error) {
						switch ca {
						case "rtsp+http", "rtsps+http":
							require.Equal(t, gortsplib.TunnelHTTP, ctx.Conn.Transport().Tunnel)
						case "rtsp+ws", "rtsps+ws":
							require.Equal(t, gortsplib.TunnelWebSocket, ctx.Conn.Transport().Tunnel)
						}

						switch ca {
						case "rtsps", "rtsps+http", "rtsps+ws":
							require.Equal(t, "rtsps", ctx.Request.URL.Scheme)
						default:
							require.Equal(t, "rtsp", ctx.Request.URL.Scheme)
						}

						err2 := auth.Verify(ctx.Request, "testuser", "testpass", nil, "IPCAM", nonce)
						if err2 != nil {
							return &base.Response{ //nolint:nilerr
								StatusCode: base.StatusUnauthorized,
								Header: base.Header{
									"WWW-Authenticate": auth.GenerateWWWAuthenticate(nil, "IPCAM", nonce),
								},
							}, nil, nil
						}

						return &base.Response{
							StatusCode: base.StatusOK,
						}, strm, nil
					},
					onSetup: func(_ *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
						return &base.Response{
							StatusCode: base.StatusOK,
						}, strm, nil
					},
					onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
						go func() {
							time.Sleep(100 * time.Millisecond)
							err2 := strm.WritePacketRTP(media0, &rtp.Packet{
								Version:        0x02,
								PayloadType:    96,
								SequenceNumber: 57899,
								Timestamp:      345234345,
								SSRC:           978651231,
								Marker:         true,
								Payload:        []byte{5, 1, 2, 3, 4},
							})
							require.NoError(t, err2)
						}()

						return &base.Response{
							StatusCode: base.StatusOK,
						}, nil
					},
				},
				RTSPAddress: "127.0.0.1:8555",
			}

			switch ca {
			case "udp":
				s.UDPRTPAddress = "127.0.0.1:8002"
				s.UDPRTCPAddress = "127.0.0.1:8003"

			case "rtsps", "rtsps+http", "rtsps+ws":
				serverCertFpath := test.CreateTempFile(t, test.TLSCertPub)
				serverKeyFpath := test.CreateTempFile(t, test.TLSCertKey)

				var cert tls.Certificate
				cert, err = tls.LoadX509KeyPair(serverCertFpath, serverKeyFpath)
				require.NoError(t, err)

				s.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}}
			}

			err = s.Start()
			require.NoError(t, err)
			defer s.Close()

			strm = &gortsplib.ServerStream{
				Server: &s,
				Desc:   &description.Session{Medias: []*description.Media{media0}},
			}
			err = strm.Initialize()
			require.NoError(t, err)
			defer strm.Close()

			var ur string
			cnf := &conf.Path{
				RTSPUDPSourcePortRange: []uint64{32768, 60999},
			}

			switch ca {
			case "udp", "tcp":
				ur = "rtsp://testuser:testpass@localhost:8555/teststream"
				var sp conf.RTSPTransport
				sp.UnmarshalJSON([]byte(`"` + ca + `"`)) //nolint:errcheck
				cnf.RTSPTransport = sp

				if ca == "udp" {
					cnf.RTSPUDPReadBufferSize = new(uint64(100000))
				}

			case "rtsps", "rtsps+http", "rtsps+ws":
				ur = ca + "://testuser:testpass@localhost:8555/teststream"
				cnf.SourceFingerprint = "33949E05FFFB5FF3E8AA16F8213A6251B4D9363804BA53233C4DA9A46D6F2739"

			case "rtsp+http", "rtsp+ws":
				ur = ca + "://testuser:testpass@localhost:8555/teststream"
			}

			p := &test.StaticSourceParent{}
			p.Initialize()
			defer p.Close()

			so := &rtsp.Source{
				ReadTimeout:    conf.Duration(10 * time.Second),
				WriteTimeout:   conf.Duration(10 * time.Second),
				WriteQueueSize: 2048,
				Parent:         p,
			}

			done := make(chan struct{})
			defer func() { <-done }()

			ctx, ctxCancel := context.WithCancel(context.Background())
			defer ctxCancel()

			reloadConf := make(chan *conf.Path)

			go func() {
				so.Run(defs.StaticSourceRunParams{ //nolint:errcheck
					Context:        ctx,
					ResolvedSource: ur,
					Conf:           cnf,
					ReloadConf:     reloadConf,
				})
				close(done)
			}()

			<-p.Unit

			require.Eventually(t, func() bool {
				info := so.Info()
				typeSpecific, ok := info.TypeSpecific.(*defs.APIStaticSourceTypeSpecificRTSP)
				return ok && typeSpecific.RemoteAddr != "" && typeSpecific.InboundRTPPackets > 0
			}, 5*time.Second, 10*time.Millisecond)

			// the source must be listening on ReloadConf
			reloadConf <- nil
		})
	}
}

func TestNoPassword(t *testing.T) {
	var strm *gortsplib.ServerStream

	nonce, err := auth.GenerateNonce()
	require.NoError(t, err)

	media0 := test.UniqueMediaH264()

	s := gortsplib.Server{
		Handler: &testServer{
			onDescribe: func(ctx *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
				err2 := auth.Verify(ctx.Request, "testuser", "", nil, "IPCAM", nonce)
				if err2 != nil {
					return &base.Response{ //nolint:nilerr
						StatusCode: base.StatusUnauthorized,
						Header: base.Header{
							"WWW-Authenticate": auth.GenerateWWWAuthenticate(nil, "IPCAM", nonce),
						},
					}, nil, nil
				}

				return &base.Response{
					StatusCode: base.StatusOK,
				}, strm, nil
			},
			onSetup: func(_ *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
				go func() {
					time.Sleep(100 * time.Millisecond)
					err2 := strm.WritePacketRTP(media0, &rtp.Packet{
						Version:        0x02,
						PayloadType:    96,
						SequenceNumber: 57899,
						Timestamp:      345234345,
						SSRC:           978651231,
						Marker:         true,
						Payload:        []byte{5, 1, 2, 3, 4},
					})
					require.NoError(t, err2)
				}()

				return &base.Response{
					StatusCode: base.StatusOK,
				}, strm, nil
			},
			onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, nil
			},
		},
		RTSPAddress: "127.0.0.1:8555",
	}

	err = s.Start()
	require.NoError(t, err)
	defer s.Close()

	strm = &gortsplib.ServerStream{
		Server: &s,
		Desc:   &description.Session{Medias: []*description.Media{media0}},
	}
	err = strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	var sp conf.RTSPTransport
	sp.UnmarshalJSON([]byte(`"tcp"`)) //nolint:errcheck

	p := &test.StaticSourceParent{}
	p.Initialize()
	defer p.Close()

	so := &rtsp.Source{
		ReadTimeout:    conf.Duration(10 * time.Second),
		WriteTimeout:   conf.Duration(10 * time.Second),
		WriteQueueSize: 2048,
		Parent:         p,
	}

	done := make(chan struct{})
	defer func() { <-done }()

	ctx, ctxCancel := context.WithCancel(context.Background())
	defer ctxCancel()

	go func() {
		so.Run(defs.StaticSourceRunParams{ //nolint:errcheck
			Context:        ctx,
			ResolvedSource: "rtsp://testuser:@127.0.0.1:8555/teststream",
			Conf: &conf.Path{
				RTSPTransport:          sp,
				RTSPUDPSourcePortRange: []uint64{32768, 60999},
			},
		})
		close(done)
	}()

	<-p.Unit
}

func TestScale(t *testing.T) {
	var strm *gortsplib.ServerStream

	media0 := test.UniqueMediaH264()

	s := gortsplib.Server{
		Handler: &testServer{
			onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, strm, nil
			},
			onSetup: func(_ *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, strm, nil
			},
			onPlay: func(ctx *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
				require.Equal(t, base.HeaderValue{"-1.0"}, ctx.Request.Header["Scale"])

				go func() {
					time.Sleep(100 * time.Millisecond)
					err := strm.WritePacketRTP(media0, &rtp.Packet{
						Version:        0x02,
						PayloadType:    96,
						SequenceNumber: 57899,
						Timestamp:      345234345,
						SSRC:           978651231,
						Marker:         true,
						Payload:        []byte{5, 1, 2, 3, 4},
					})
					require.NoError(t, err)
				}()

				return &base.Response{
					StatusCode: base.StatusOK,
				}, nil
			},
		},
		RTSPAddress: "127.0.0.1:8555",
	}

	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	strm = &gortsplib.ServerStream{
		Server: &s,
		Desc:   &description.Session{Medias: []*description.Media{media0}},
	}
	err = strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	cnf := &conf.Path{
		RTSPUDPSourcePortRange: []uint64{32768, 60999},
		RTSPScale:              "-1.0",
	}

	p := &test.StaticSourceParent{}
	p.Initialize()
	defer p.Close()

	so := &rtsp.Source{
		ReadTimeout:    conf.Duration(10 * time.Second),
		WriteTimeout:   conf.Duration(10 * time.Second),
		WriteQueueSize: 2048,
		Parent:         p,
	}

	done := make(chan struct{})
	defer func() { <-done }()

	ctx, ctxCancel := context.WithCancel(context.Background())
	defer ctxCancel()

	go func() {
		so.Run(defs.StaticSourceRunParams{ //nolint:errcheck
			Context:        ctx,
			ResolvedSource: "rtsp://127.0.0.1:8555/teststream",
			Conf:           cnf,
		})
		close(done)
	}()

	<-p.Unit
}

func TestRange(t *testing.T) {
	for _, ca := range []string{"clock", "npt", "smpte"} {
		t.Run(ca, func(t *testing.T) {
			var strm *gortsplib.ServerStream

			media0 := test.UniqueMediaH264()

			s := gortsplib.Server{
				Handler: &testServer{
					onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
						return &base.Response{
							StatusCode: base.StatusOK,
						}, strm, nil
					},
					onSetup: func(_ *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
						return &base.Response{
							StatusCode: base.StatusOK,
						}, strm, nil
					},
					onPlay: func(ctx *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
						switch ca {
						case "clock":
							require.Equal(t, base.HeaderValue{"clock=20230812T120000Z-"}, ctx.Request.Header["Range"])

						case "npt":
							require.Equal(t, base.HeaderValue{"npt=0.35-"}, ctx.Request.Header["Range"])

						case "smpte":
							require.Equal(t, base.HeaderValue{"smpte=0:02:10-"}, ctx.Request.Header["Range"])
						}

						go func() {
							time.Sleep(100 * time.Millisecond)
							err := strm.WritePacketRTP(media0, &rtp.Packet{
								Version:        0x02,
								PayloadType:    96,
								SequenceNumber: 57899,
								Timestamp:      345234345,
								SSRC:           978651231,
								Marker:         true,
								Payload:        []byte{5, 1, 2, 3, 4},
							})
							require.NoError(t, err)
						}()

						return &base.Response{
							StatusCode: base.StatusOK,
						}, nil
					},
				},
				RTSPAddress: "127.0.0.1:8555",
			}

			err := s.Start()
			require.NoError(t, err)
			defer s.Close()

			strm = &gortsplib.ServerStream{
				Server: &s,
				Desc:   &description.Session{Medias: []*description.Media{media0}},
			}
			err = strm.Initialize()
			require.NoError(t, err)
			defer strm.Close()

			cnf := &conf.Path{
				RTSPUDPSourcePortRange: []uint64{32768, 60999},
			}

			switch ca {
			case "clock":
				cnf.RTSPRangeType = conf.RTSPRangeTypeClock
				cnf.RTSPRangeStart = "20230812T120000Z"

			case "npt":
				cnf.RTSPRangeType = conf.RTSPRangeTypeNPT
				cnf.RTSPRangeStart = "350ms"

			case "smpte":
				cnf.RTSPRangeType = conf.RTSPRangeTypeSMPTE
				cnf.RTSPRangeStart = "130s"
			}

			p := &test.StaticSourceParent{}
			p.Initialize()
			defer p.Close()

			so := &rtsp.Source{
				ReadTimeout:    conf.Duration(10 * time.Second),
				WriteTimeout:   conf.Duration(10 * time.Second),
				WriteQueueSize: 2048,
				Parent:         p,
			}

			done := make(chan struct{})
			defer func() { <-done }()

			ctx, ctxCancel := context.WithCancel(context.Background())
			defer ctxCancel()

			go func() {
				so.Run(defs.StaticSourceRunParams{ //nolint:errcheck
					Context:        ctx,
					ResolvedSource: "rtsp://127.0.0.1:8555/teststream",
					Conf:           cnf,
				})
				close(done)
			}()

			<-p.Unit
		})
	}
}

func TestSkipBackChannel(t *testing.T) {
	media0 := test.UniqueMediaH264()
	media1 := test.UniqueMediaMPEG4Audio()
	backChannelMedia := &description.Media{
		Type:          description.MediaTypeAudio,
		Formats:       []format.Format{&format.Opus{PayloadTyp: 96, ChannelCount: 2}},
		IsBackChannel: true,
	}

	var strm *gortsplib.ServerStream
	setupCount := 0

	s := gortsplib.Server{
		Handler: &testServer{
			onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, strm, nil
			},
			onSetup: func(_ *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
				setupCount++
				return &base.Response{
					StatusCode: base.StatusOK,
				}, strm, nil
			},
			onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
				go func() {
					time.Sleep(100 * time.Millisecond)
					err := strm.WritePacketRTP(media0, &rtp.Packet{
						Version:        0x02,
						PayloadType:    96,
						SequenceNumber: 57899,
						Timestamp:      345234345,
						SSRC:           978651231,
						Marker:         true,
						Payload:        []byte{5, 1, 2, 3, 4},
					})
					require.NoError(t, err)
				}()

				return &base.Response{
					StatusCode: base.StatusOK,
				}, nil
			},
		},
		RTSPAddress: "127.0.0.1:8555",
	}

	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	strm = &gortsplib.ServerStream{
		Server: &s,
		Desc:   &description.Session{Medias: []*description.Media{media0, media1, backChannelMedia}},
	}
	err = strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	var sp conf.RTSPTransport
	sp.UnmarshalJSON([]byte(`"tcp"`)) //nolint:errcheck

	p := &test.StaticSourceParent{}
	p.Initialize()
	defer p.Close()

	so := &rtsp.Source{
		ReadTimeout:    conf.Duration(10 * time.Second),
		WriteTimeout:   conf.Duration(10 * time.Second),
		WriteQueueSize: 2048,
		Parent:         p,
	}

	done := make(chan struct{})
	defer func() { <-done }()

	ctx, ctxCancel := context.WithCancel(context.Background())
	defer ctxCancel()

	go func() {
		so.Run(defs.StaticSourceRunParams{ //nolint:errcheck
			Context:        ctx,
			ResolvedSource: "rtsp://127.0.0.1:8555/teststream",
			Conf: &conf.Path{
				RTSPTransport:          conf.RTSPTransport{Protocol: new(gortsplib.ProtocolTCP)},
				RTSPUDPSourcePortRange: []uint64{32768, 60999},
			},
		})
		close(done)
	}()

	<-p.Unit

	require.Equal(t, 2, setupCount)
}

func TestOnlyBackChannelsError(t *testing.T) {
	backChannelMedia1 := &description.Media{
		Type:          description.MediaTypeAudio,
		Formats:       []format.Format{&format.Opus{PayloadTyp: 96, ChannelCount: 2}},
		IsBackChannel: true,
	}
	backChannelMedia2 := &description.Media{
		Type:          description.MediaTypeAudio,
		Formats:       []format.Format{&format.G711{PayloadTyp: 8, SampleRate: 8000, ChannelCount: 1}},
		IsBackChannel: true,
	}

	var strm *gortsplib.ServerStream

	s := gortsplib.Server{
		Handler: &testServer{
			onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, strm, nil
			},
			onSetup: func(_ *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, strm, nil
			},
			onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, nil
			},
		},
		RTSPAddress: "127.0.0.1:8555",
	}

	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	strm = &gortsplib.ServerStream{
		Server: &s,
		Desc:   &description.Session{Medias: []*description.Media{backChannelMedia1, backChannelMedia2}},
	}
	err = strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	p := &test.StaticSourceParent{}
	p.Initialize()

	so := &rtsp.Source{
		ReadTimeout:    conf.Duration(10 * time.Second),
		WriteTimeout:   conf.Duration(10 * time.Second),
		WriteQueueSize: 2048,
		Parent:         p,
	}

	ctx, ctxCancel := context.WithCancel(context.Background())
	defer ctxCancel()

	err = so.Run(defs.StaticSourceRunParams{
		Context:        ctx,
		ResolvedSource: "rtsp://127.0.0.1:8555/teststream",
		Conf: &conf.Path{
			RTSPTransport:          conf.RTSPTransport{Protocol: new(gortsplib.ProtocolTCP)},
			RTSPUDPSourcePortRange: []uint64{32768, 60999},
		},
	})

	require.Error(t, err)
	require.Contains(t, err.Error(), "no media")
}

func TestSourceMPEGTSDemux(t *testing.T) {
	var strm *gortsplib.ServerStream

	media0 := &description.Media{
		Type:    description.MediaTypeApplication,
		Formats: []format.Format{&format.MPEGTS{}},
	}

	playCtx, playCancel := context.WithCancel(context.Background())
	defer playCancel()

	s := gortsplib.Server{
		Handler: &testServer{
			onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, strm, nil
			},
			onSetup: func(_ *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, strm, nil
			},
			onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
				go func() {
					time.Sleep(100 * time.Millisecond)

					track := &mpegts.Track{Codec: &tscodecs.H264{}}

					var buf bytes.Buffer
					bw := bufio.NewWriter(&buf)
					w := &mpegts.Writer{W: bw, Tracks: []*mpegts.Track{track}}
					err2 := w.Initialize()
					require.NoError(t, err2)

					encoder, err2 := media0.Formats[0].(*format.MPEGTS).CreateEncoder()
					require.NoError(t, err2)

					offset := 0
					n := 0

					sendNew := func() {
						err2 = bw.Flush()
						require.NoError(t, err2)

						raw := buf.Bytes()
						if len(raw) <= offset {
							return
						}

						chunk := raw[offset:]
						offset = len(raw)
						require.Zero(t, len(chunk)%188)

						tsPackets := make([][]byte, 0, len(chunk)/188)
						for len(chunk) > 0 {
							tsPackets = append(tsPackets, chunk[:188:188])
							chunk = chunk[188:]
						}

						rtpPackets, err3 := encoder.Encode(tsPackets)
						require.NoError(t, err3)

						for _, pkt := range rtpPackets {
							err3 = strm.WritePacketRTP(media0, pkt)
							if err3 != nil {
								return
							}
						}
					}

					writeAU := func(au [][]byte) {
						pts := int64(n) * 3600
						err2 = w.WriteH264(track, pts, pts, au)
						require.NoError(t, err2)
						n++
						sendNew()
					}

					// MPEG-TS muxer delays the first PES until a second AU is written.
					// Keep writing after that: pull demux probes PAT/PMT before OnData is hooked.
					writeAU([][]byte{
						test.FormatH264.SPS,
						test.FormatH264.PPS,
						{5, 1},
					})
					writeAU([][]byte{{5, 2}})

					ticker := time.NewTicker(40 * time.Millisecond)
					defer ticker.Stop()

					for {
						select {
						case <-playCtx.Done():
							return
						case <-ticker.C:
							writeAU([][]byte{{5, 2}})
						}
					}
				}()

				return &base.Response{
					StatusCode: base.StatusOK,
				}, nil
			},
		},
		RTSPAddress: "127.0.0.1:8556",
	}

	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	strm = &gortsplib.ServerStream{
		Server: &s,
		Desc:   &description.Session{Medias: []*description.Media{media0}},
	}
	err = strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	p := &test.StaticSourceParent{}
	p.Initialize()
	var parentClosed sync.Once
	closeParent := func() {
		parentClosed.Do(func() {
			p.Close()
		})
	}
	defer closeParent()

	so := &rtsp.Source{
		ReadTimeout:    conf.Duration(10 * time.Second),
		WriteTimeout:   conf.Duration(10 * time.Second),
		WriteQueueSize: 2048,
		Parent:         p,
	}

	done := make(chan struct{})
	defer func() { <-done }()

	ctx, ctxCancel := context.WithCancel(context.Background())
	defer ctxCancel()

	reloadConf := make(chan *conf.Path)

	go func() {
		so.Run(defs.StaticSourceRunParams{ //nolint:errcheck
			Context:        ctx,
			ResolvedSource: "rtsp://127.0.0.1:8556/teststream",
			Conf: &conf.Path{
				RTSPDemuxMpegts:        true,
				RTSPTransport:          conf.RTSPTransport{Protocol: new(gortsplib.ProtocolTCP)},
				RTSPUDPSourcePortRange: []uint64{32768, 60999},
			},
			ReloadConf: reloadConf,
		})
		close(done)
	}()

	select {
	case u := <-p.Unit:
		require.Equal(t, unit.PayloadH264{
			test.FormatH264.SPS,
			test.FormatH264.PPS,
			{5, 1},
		}, u.Payload)
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for demuxed H264")
	}

	playCancel()
	closeParent()
	reloadConf <- nil
}

func TestSourceMPEGTSDemuxDisconnect(t *testing.T) {
	for _, ca := range []string{"eof", "read_timeout"} {
		t.Run(ca, func(t *testing.T) {
			var strm *gortsplib.ServerStream

			media0 := &description.Media{
				Type:    description.MediaTypeApplication,
				Formats: []format.Format{&format.MPEGTS{}},
			}

			playCtx, playCancel := context.WithCancel(context.Background())
			defer playCancel()

			s := gortsplib.Server{
				Handler: &testServer{
					onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
						return &base.Response{
							StatusCode: base.StatusOK,
						}, strm, nil
					},
					onSetup: func(_ *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
						return &base.Response{
							StatusCode: base.StatusOK,
						}, strm, nil
					},
					onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
						go func() {
							time.Sleep(100 * time.Millisecond)

							track := &mpegts.Track{Codec: &tscodecs.H264{}}

							var buf bytes.Buffer
							bw := bufio.NewWriter(&buf)
							w := &mpegts.Writer{W: bw, Tracks: []*mpegts.Track{track}}
							err2 := w.Initialize()
							require.NoError(t, err2)

							encoder, err2 := media0.Formats[0].(*format.MPEGTS).CreateEncoder()
							require.NoError(t, err2)

							offset := 0
							n := 0

							sendNew := func() {
								err2 = bw.Flush()
								require.NoError(t, err2)

								raw := buf.Bytes()
								if len(raw) <= offset {
									return
								}

								chunk := raw[offset:]
								offset = len(raw)
								require.Zero(t, len(chunk)%188)

								tsPackets := make([][]byte, 0, len(chunk)/188)
								for len(chunk) > 0 {
									tsPackets = append(tsPackets, chunk[:188:188])
									chunk = chunk[188:]
								}

								rtpPackets, err3 := encoder.Encode(tsPackets)
								require.NoError(t, err3)

								for _, pkt := range rtpPackets {
									err3 = strm.WritePacketRTP(media0, pkt)
									if err3 != nil {
										return
									}
								}
							}

							writeAU := func(au [][]byte) {
								pts := int64(n) * 3600
								err2 = w.WriteH264(track, pts, pts, au)
								require.NoError(t, err2)
								n++
								sendNew()
							}

							writeAU([][]byte{
								test.FormatH264.SPS,
								test.FormatH264.PPS,
								{5, 1},
							})
							writeAU([][]byte{{5, 2}})

							if ca == "read_timeout" {
								// Keep connection open and silent so client ReadTimeout triggers.
								<-playCtx.Done()
								return
							}

							ticker := time.NewTicker(40 * time.Millisecond)
							defer ticker.Stop()

							for {
								select {
								case <-playCtx.Done():
									return
								case <-ticker.C:
									writeAU([][]byte{{5, 2}})
								}
							}
						}()

						return &base.Response{
							StatusCode: base.StatusOK,
						}, nil
					},
				},
				RTSPAddress: "127.0.0.1:8557",
			}

			err := s.Start()
			require.NoError(t, err)
			var serverClosed sync.Once
			closeServer := func() {
				serverClosed.Do(func() {
					playCancel()
					if strm != nil {
						strm.Close()
					}
					s.Close()
				})
			}
			defer closeServer()

			strm = &gortsplib.ServerStream{
				Server: &s,
				Desc:   &description.Session{Medias: []*description.Media{media0}},
			}
			err = strm.Initialize()
			require.NoError(t, err)

			p := &test.StaticSourceParent{}
			p.Initialize()
			var parentClosed sync.Once
			closeParent := func() {
				parentClosed.Do(func() {
					p.Close()
				})
			}
			defer closeParent()

			readTimeout := 10 * time.Second
			if ca == "read_timeout" {
				readTimeout = 300 * time.Millisecond
			}

			so := &rtsp.Source{
				ReadTimeout:    conf.Duration(readTimeout),
				WriteTimeout:   conf.Duration(10 * time.Second),
				WriteQueueSize: 2048,
				Parent:         p,
			}

			runErr := make(chan error, 1)
			ctx, ctxCancel := context.WithCancel(context.Background())
			defer ctxCancel()

			go func() {
				runErr <- so.Run(defs.StaticSourceRunParams{
					Context:        ctx,
					ResolvedSource: "rtsp://127.0.0.1:8557/teststream",
					Conf: &conf.Path{
						RTSPDemuxMpegts:        true,
						RTSPTransport:          conf.RTSPTransport{Protocol: new(gortsplib.ProtocolTCP)},
						RTSPUDPSourcePortRange: []uint64{32768, 60999},
					},
					ReloadConf: make(chan *conf.Path),
				})
			}()

			select {
			case <-p.Unit:
				closeParent()
			case err = <-runErr:
				t.Fatalf("source Run exited unexpectedly early: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("timeout waiting for demuxed H264 unit")
			}

			if ca == "eof" {
				closeServer()
			}

			select {
			case err = <-runErr:
				require.Error(t, err)
				if ca == "eof" {
					require.True(t, errors.Is(err, io.EOF) || err.Error() != "", "unexpected err: %v", err)
				}
			case <-time.After(2 * time.Second):
				ctxCancel()
				<-runErr //nolint:errcheck
				t.Fatalf("source Run did not return after %s", ca)
			}
		})
	}
}
