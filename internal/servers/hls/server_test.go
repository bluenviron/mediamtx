package hls_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bluenviron/gohlslib/v2"
	"github.com/bluenviron/gohlslib/v2/pkg/codecs"
	"github.com/bluenviron/gohlslib/v2/pkg/playlist"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/externalcmd"
	"github.com/bluenviron/mediamtx/internal/servers/hls"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/test"
	"github.com/bluenviron/mediamtx/internal/unit"
)

func startHLSSession(t *testing.T, sessionLifetime time.Duration) (*hls.Server, *http.Client, *url.URL) {
	t.Helper()

	strm := &stream.Stream{
		OrigDesc:          &description.Session{Medias: []*description.Media{test.MediaH264}},
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		Parent:            test.NilLogger,
	}
	require.NoError(t, strm.Initialize())

	subStream := &stream.SubStream{Stream: strm}
	require.NoError(t, subStream.Initialize())

	path := &dummyPath{}
	address := filepath.Join(t.TempDir(), "hls.sock")
	s := &hls.Server{
		Address:         "unix://" + address,
		AlwaysRemux:     true,
		Variant:         conf.HLSVariant(gohlslib.MuxerVariantMPEGTS),
		SegmentCount:    7,
		SegmentDuration: conf.Duration(time.Second),
		SegmentMaxSize:  50 * 1024 * 1024,
		ReadTimeout:     conf.Duration(time.Second),
		WriteTimeout:    conf.Duration(time.Second),
		PathManager: &dummyPathManager{
			addReaderImpl: func(_ defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
				authRes := &auth.Result{}
				if sessionLifetime != 0 {
					expiresAt := time.Now().Add(sessionLifetime)
					authRes.ExpiresAt = &expiresAt
				}
				return &defs.PathAddReaderRes{Path: path, Stream: strm, AuthRes: authRes}, nil
			},
		},
		Parent: test.NilLogger,
	}
	require.NoError(t, s.Initialize())
	t.Cleanup(s.Close)

	s.PathAvailable(path)
	strm.WaitForReaders()
	for i := range 2 {
		subStream.WriteUnit(test.MediaH264, test.FormatH264, &unit.Unit{
			PTS:     int64(i) * 90000,
			Payload: unit.PayloadH264{{5, 1}},
		})
	}

	hc := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", address)
			},
		},
		Timeout: 2 * time.Second,
	}
	t.Cleanup(hc.CloseIdleConnections)

	res, err := hc.Get("http://localhost/teststream/index.m3u8?cookieCheck=1")
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, http.StatusOK, res.StatusCode)

	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	var pl playlist.Multivariant
	require.NoError(t, pl.Unmarshal(body))
	require.Len(t, pl.Variants, 1)
	mediaURL, err := res.Request.URL.Parse(pl.Variants[0].URI)
	require.NoError(t, err)
	require.NotEmpty(t, mediaURL.Query().Get("session"))

	return s, hc, mediaURL
}

type dummyPathManager struct {
	setHLSServerImpl func() []defs.Path
	findPathConfImpl func(req defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error)
	addReaderImpl    func(req defs.PathAddReaderReq) (*defs.PathAddReaderRes, error)
}

func (pm *dummyPathManager) SetHLSServer(*hls.Server) []defs.Path {
	if pm.setHLSServerImpl != nil {
		return pm.setHLSServerImpl()
	}
	return nil
}

func (pm *dummyPathManager) FindPathConf(req defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
	return pm.findPathConfImpl(req)
}

func (pm *dummyPathManager) AddReader(req defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
	return pm.addReaderImpl(req)
}

type dummyPath struct{}

func (pa *dummyPath) Name() string {
	return "teststream"
}

func (pa *dummyPath) SafeConf() *conf.Path {
	return &conf.Path{}
}

func (pa *dummyPath) ExternalCmdEnv() externalcmd.Environment {
	return nil
}

func (pa *dummyPath) RemovePublisher(_ defs.PathRemovePublisherReq) {
}

func (pa *dummyPath) RemoveReader(_ defs.PathRemoveReaderReq) {
}

type cdnRoundTripper struct {
	secret string
	base   http.RoundTripper
}

func (t *cdnRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+t.secret)
	return t.base.RoundTrip(req)
}

func TestServerCloseWithoutListenError(t *testing.T) {
	received := make(chan error, 1)
	s := &hls.Server{
		Address:      "127.0.0.1:0",
		ReadTimeout:  conf.Duration(time.Second),
		WriteTimeout: conf.Duration(time.Second),
		PathManager:  &dummyPathManager{},
		Parent: &test.ServerParent{
			OnFatalErrorImpl: func(_ context.Context, err error) {
				received <- err
			},
		},
	}
	require.NoError(t, s.Initialize())
	s.Close()
	select {
	case err := <-received:
		t.Fatalf("normal shutdown reported a listener error: %v", err)
	default:
	}
}

func TestServerPreflightRequest(t *testing.T) {
	s := &hls.Server{
		Address:      "127.0.0.1:8888",
		AllowOrigins: []string{"*"},
		ReadTimeout:  conf.Duration(10 * time.Second),
		WriteTimeout: conf.Duration(10 * time.Second),
		PathManager:  &dummyPathManager{},
		Parent:       test.NilLogger,
	}
	err := s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	tr := &http.Transport{}
	defer tr.CloseIdleConnections()
	hc := &http.Client{Transport: tr}

	req, err := http.NewRequest(http.MethodOptions, "http://localhost:8888", nil)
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
	require.Equal(t, "OPTIONS, GET", res.Header.Get("Access-Control-Allow-Methods"))
	require.Equal(t, "Authorization, Range", res.Header.Get("Access-Control-Allow-Headers"))
	require.Equal(t, byts, []byte{})
}

func TestServerIndexNotConfigured(t *testing.T) {
	pm := &dummyPathManager{
		findPathConfImpl: func(req defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
			require.Equal(t, "nonconfigured", req.AccessRequest.Name)
			return nil, fmt.Errorf("path is not configured")
		},
	}

	s := &hls.Server{
		Address:      "127.0.0.1:8888",
		ReadTimeout:  conf.Duration(10 * time.Second),
		WriteTimeout: conf.Duration(10 * time.Second),
		PathManager:  pm,
		Parent:       test.NilLogger,
	}
	err := s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:8888/nonconfigured/", nil)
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
	s := &hls.Server{
		Address:      "127.0.0.1:8888",
		ReadTimeout:  conf.Duration(10 * time.Second),
		WriteTimeout: conf.Duration(10 * time.Second),
		PathManager:  &dummyPathManager{},
		Parent:       test.NilLogger,
	}
	err := s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	client := &http.Client{
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	res, err := client.Get("http://127.0.0.1:8888/stream")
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
			pm := &dummyPathManager{
				findPathConfImpl: func(req defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
					return &defs.PathFindPathConfRes{
						Conf:    &conf.Path{},
						AuthRes: &auth.Result{User: req.AccessRequest.Credentials.User},
					}, nil
				},
			}

			s := &hls.Server{
				Address:      "127.0.0.1:8888",
				ReadTimeout:  conf.Duration(10 * time.Second),
				WriteTimeout: conf.Duration(10 * time.Second),
				PathManager:  pm,
				Parent:       test.NilLogger,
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

			req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:8888"+ca.path, nil)
			require.NoError(t, err)

			res, err := hc.Do(req)
			require.NoError(t, err)
			defer res.Body.Close()

			require.Equal(t, http.StatusFound, res.StatusCode)
			require.Equal(t, ca.expected, res.Header.Get("Location"))
		})
	}
}

func TestServerNotFound(t *testing.T) {
	for _, ca := range []string{
		"always remux off",
		"always remux on",
	} {
		t.Run(ca, func(t *testing.T) {
			pm := &dummyPathManager{
				findPathConfImpl: func(req defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
					require.Equal(t, "nonexisting", req.AccessRequest.Name)
					return &defs.PathFindPathConfRes{
						Conf:    &conf.Path{},
						AuthRes: &auth.Result{User: req.AccessRequest.Credentials.User},
					}, nil
				},
				addReaderImpl: func(req defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
					require.Equal(t, "nonexisting", req.AccessRequest.Name)
					return nil, &defs.PathNoStreamAvailableError{}
				},
			}

			s := &hls.Server{
				Address:         "127.0.0.1:8888",
				Encryption:      false,
				ServerKey:       "",
				ServerCert:      "",
				AlwaysRemux:     ca == "always remux on",
				Variant:         conf.HLSVariant(gohlslib.MuxerVariantMPEGTS),
				SegmentCount:    7,
				SegmentDuration: conf.Duration(1 * time.Second),
				PartDuration:    conf.Duration(200 * time.Millisecond),
				SegmentMaxSize:  50 * 1024 * 1024,
				TrustedProxies:  conf.IPNetworks{},
				Directory:       "",
				ReadTimeout:     conf.Duration(10 * time.Second),
				WriteTimeout:    conf.Duration(10 * time.Second),
				PathManager:     pm,
				Parent:          test.NilLogger,
			}
			err := s.Initialize()
			require.NoError(t, err)
			defer s.Close()

			tr := &http.Transport{}
			defer tr.CloseIdleConnections()
			hc := &http.Client{Transport: tr}

			func() {
				var req *http.Request
				req, err = http.NewRequest(http.MethodGet, "http://myuser:mypass@127.0.0.1:8888/nonexisting/", nil)
				require.NoError(t, err)

				var res *http.Response
				res, err = hc.Do(req)
				require.NoError(t, err)
				defer res.Body.Close()
				require.Equal(t, http.StatusOK, res.StatusCode)
			}()

			func() {
				var req *http.Request
				req, err = http.NewRequest(http.MethodGet, "http://myuser:mypass@127.0.0.1:8888/nonexisting/index.m3u8", nil)
				require.NoError(t, err)

				var res *http.Response
				res, err = hc.Do(req)
				require.NoError(t, err)
				defer res.Body.Close()
				require.Equal(t, http.StatusNotFound, res.StatusCode)
			}()
		})
	}
}

func TestServerSessionSecretAfterMuxerClose(t *testing.T) {
	s, hc, mediaURL := startHLSSession(t, 0)

	sessions, err := s.APISessionsList()
	require.NoError(t, err)
	require.Len(t, sessions.Items, 1)

	initialRes, err := hc.Get(mediaURL.String())
	require.NoError(t, err)
	initialRes.Body.Close()
	require.Equal(t, http.StatusOK, initialRes.StatusCode)

	s.PathNotAvailable(&dummyPath{})
	require.Eventually(t, func() bool {
		res, getErr := hc.Get(mediaURL.String())
		if getErr != nil {
			return false
		}
		defer res.Body.Close()
		return res.StatusCode == http.StatusNotFound
	}, time.Second, 10*time.Millisecond)

	_, err = s.APISessionsGet(sessions.Items[0].ID)
	require.NoError(t, err)

	q := mediaURL.Query()
	q.Set("session", uuid.NewString())
	mediaURL.RawQuery = q.Encode()
	res, err := hc.Get(mediaURL.String())
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, http.StatusUnauthorized, res.StatusCode)
}

func TestServerSessionExpiration(t *testing.T) {
	s, hc, mediaURL := startHLSSession(t, time.Second)

	sessions, err := s.APISessionsList()
	require.NoError(t, err)
	require.Len(t, sessions.Items, 1)
	session := sessions.Items[0]
	require.NotNil(t, session.ExpiresAt)

	require.Eventually(t, func() bool {
		_, getErr := s.APISessionsGet(session.ID)
		return errors.Is(getErr, hls.ErrSessionNotFound)
	}, 3*time.Second, 10*time.Millisecond)

	res, err := hc.Get(mediaURL.String())
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, http.StatusUnauthorized, res.StatusCode)
}

func TestServerRead(t *testing.T) {
	for _, cdn := range []string{
		"no cdn",
		"cdn",
	} {
		for _, ca := range []string{
			"always remux off",
			"always remux on",
		} {
			t.Run(cdn+"/"+ca, func(t *testing.T) {
				desc := &description.Session{Medias: []*description.Media{
					test.MediaH264,
					test.MediaMPEG4Audio,
				}}

				strm := &stream.Stream{
					OrigDesc:          desc,
					WriteQueueSize:    512,
					UDPMaxPayloadSize: 1462,
					ReplaceNTP:        false,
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

				pm := &dummyPathManager{
					addReaderImpl: func(req defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
						require.Equal(t, "teststream", req.AccessRequest.Name)

						switch req.Author.APIReaderDescribe().Type {
						case defs.APIPathReaderTypeHidden:
							if cdn != "no cdn" || ca == "always remux on" {
								require.Equal(t, "", req.AccessRequest.Query)
							} else {
								require.Equal(t, "param=value", req.AccessRequest.Query)
							}

						case defs.APIPathReaderTypeHLSSession:
							if cdn != "no cdn" {
								require.True(t, req.AccessRequest.SkipAuth)
								require.Nil(t, req.AccessRequest.Credentials)
								require.Equal(t, "", req.AccessRequest.Query)
							} else {
								require.Equal(t, "param=value", req.AccessRequest.Query)
							}

						default:
							t.Errorf("should not happen")
						}

						return &defs.PathAddReaderRes{Path: &dummyPath{}, Stream: strm, AuthRes: &auth.Result{}}, nil
					},
				}

				s := &hls.Server{
					Address:         "127.0.0.1:8888",
					AlwaysRemux:     ca == "always remux on",
					Variant:         conf.HLSVariant(gohlslib.MuxerVariantMPEGTS),
					SegmentCount:    7,
					SegmentDuration: conf.Duration(1 * time.Second),
					PartDuration:    conf.Duration(200 * time.Millisecond),
					SegmentMaxSize:  50 * 1024 * 1024,
					TrustedProxies:  conf.IPNetworks{},
					CDNSecret:       "myCDNSecret",
					ReadTimeout:     conf.Duration(10 * time.Second),
					WriteTimeout:    conf.Duration(10 * time.Second),
					PathManager:     pm,
					Parent:          test.NilLogger,
				}
				err = s.Initialize()
				require.NoError(t, err)
				defer s.Close()

				recv1 := make(chan struct{})
				recv2 := make(chan struct{})

				newClient := func() *gohlslib.Client {
					c := &gohlslib.Client{StartDistance: 1}
					c.OnTracks = func(tracks []*gohlslib.Track) error {
						require.Equal(t, []*gohlslib.Track{
							{
								Codec:     &codecs.H264{},
								ClockRate: 90000,
							},
							{
								Codec: &codecs.MPEG4Audio{
									Config: mpeg4audio.AudioSpecificConfig{
										Type:          2,
										ChannelCount:  2, //nolint:staticcheck
										ChannelConfig: 2,
										SampleRate:    44100,
									},
								},
								ClockRate: 90000,
							},
						}, tracks)

						c.OnDataH26x(tracks[0], func(pts, dts int64, au [][]byte) {
							require.Equal(t, int64(0), pts)
							require.Equal(t, int64(0), dts)
							require.Equal(t, [][]byte{
								test.FormatH264.SPS,
								test.FormatH264.PPS,
								{5, 1},
							}, au)
							close(recv1)
						})

						c.OnDataMPEG4Audio(tracks[1], func(pts int64, aus [][]byte) {
							require.Equal(t, int64(0), pts)
							require.Equal(t, [][]byte{{1, 2}}, aus)
							close(recv2)
						})

						return nil
					}
					if cdn != "no cdn" {
						c.URI = "http://127.0.0.1:8888/teststream/index.m3u8"
						c.HTTPClient = &http.Client{
							Transport: &cdnRoundTripper{
								secret: "myCDNSecret",
								base:   &http.Transport{},
							},
						}
					} else {
						c.URI = "http://myuser:mypass@127.0.0.1:8888/teststream/index.m3u8?param=value"
					}
					return c
				}

				writeData := func() {
					for i := range 2 {
						subStream.WriteUnit(test.MediaH264, test.FormatH264, &unit.Unit{
							NTP: time.Time{},
							PTS: int64(i) * 90000,
							Payload: unit.PayloadH264{
								{5, 1}, // IDR
							},
						})
						subStream.WriteUnit(test.MediaMPEG4Audio, test.FormatMPEG4Audio, &unit.Unit{
							NTP:     time.Time{},
							PTS:     int64(i) * 44100,
							Payload: unit.PayloadMPEG4Audio{{1, 2}},
						})
					}
				}

				if ca == "always remux off" {
					c := newClient()
					err = c.Start()
					require.NoError(t, err)
					defer c.Close()

					strm.WaitForReaders()
					writeData()
				} else {
					s.PathAvailable(&dummyPath{})
					strm.WaitForReaders()
					writeData()

					c := newClient()
					err = c.Start()
					require.NoError(t, err)
					defer c.Close()
				}

				<-recv1
				<-recv2
			})
		}
	}
}

func TestServerDirectory(t *testing.T) {
	dir := t.TempDir()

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

	pm := &dummyPathManager{
		addReaderImpl: func(_ defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
			return &defs.PathAddReaderRes{Path: &dummyPath{}, Stream: strm, AuthRes: &auth.Result{}}, nil
		},
	}

	s := &hls.Server{
		Address:         "127.0.0.1:8888",
		Encryption:      false,
		ServerKey:       "",
		ServerCert:      "",
		AlwaysRemux:     true,
		Variant:         conf.HLSVariant(gohlslib.MuxerVariantMPEGTS),
		SegmentCount:    7,
		SegmentDuration: conf.Duration(1 * time.Second),
		PartDuration:    conf.Duration(200 * time.Millisecond),
		SegmentMaxSize:  50 * 1024 * 1024,
		TrustedProxies:  conf.IPNetworks{},
		Directory:       filepath.Join(dir, "mydir"),
		ReadTimeout:     conf.Duration(10 * time.Second),
		WriteTimeout:    conf.Duration(10 * time.Second),
		PathManager:     pm,
		Parent:          test.NilLogger,
	}
	err = s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	s.PathAvailable(&dummyPath{})

	time.Sleep(100 * time.Millisecond)

	_, err = os.Stat(filepath.Join(dir, "mydir", "teststream"))
	require.NoError(t, err)
}

func TestServerDynamicAlwaysRemux(t *testing.T) {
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

	done := make(chan struct{})

	pm := &dummyPathManager{
		setHLSServerImpl: func() []defs.Path {
			return []defs.Path{&dummyPath{}}
		},
		addReaderImpl: func(_ defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
			close(done)
			return &defs.PathAddReaderRes{Path: &dummyPath{}, Stream: strm, AuthRes: &auth.Result{}}, nil
		},
	}

	s := &hls.Server{
		Address:         "127.0.0.1:8888",
		Encryption:      false,
		ServerKey:       "",
		ServerCert:      "",
		AlwaysRemux:     true,
		Variant:         conf.HLSVariant(gohlslib.MuxerVariantMPEGTS),
		SegmentCount:    7,
		SegmentDuration: conf.Duration(1 * time.Second),
		PartDuration:    conf.Duration(200 * time.Millisecond),
		SegmentMaxSize:  50 * 1024 * 1024,
		ReadTimeout:     conf.Duration(10 * time.Second),
		WriteTimeout:    conf.Duration(10 * time.Second),
		PathManager:     pm,
		Parent:          test.NilLogger,
	}
	err = s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	<-done
}

func TestAuthError(t *testing.T) {
	s := &hls.Server{
		Address:         "127.0.0.1:8888",
		Encryption:      false,
		ServerKey:       "",
		ServerCert:      "",
		AlwaysRemux:     true,
		Variant:         conf.HLSVariant(gohlslib.MuxerVariantMPEGTS),
		SegmentCount:    7,
		SegmentDuration: conf.Duration(1 * time.Second),
		PartDuration:    conf.Duration(200 * time.Millisecond),
		SegmentMaxSize:  50 * 1024 * 1024,
		ReadTimeout:     conf.Duration(10 * time.Second),
		WriteTimeout:    conf.Duration(10 * time.Second),
		PathManager: &dummyPathManager{
			addReaderImpl: func(req defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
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

	req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:8888/stream/index.m3u8", nil)
	require.NoError(t, err)

	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()

	require.Equal(t, http.StatusUnauthorized, res.StatusCode)
	require.Equal(t, `Basic realm="mediamtx"`, res.Header.Get("WWW-Authenticate"))

	req, err = http.NewRequest(http.MethodGet, "http://myuser:mypass@127.0.0.1:8888/stream/index.m3u8", nil)
	require.NoError(t, err)

	res, err = http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()

	require.Equal(t, http.StatusUnauthorized, res.StatusCode)
}

func TestAuthQueryPreservedAcrossRedirect(t *testing.T) {
	s := &hls.Server{
		Address:         "127.0.0.1:8888",
		Encryption:      false,
		ServerKey:       "",
		ServerCert:      "",
		AlwaysRemux:     true,
		Variant:         conf.HLSVariant(gohlslib.MuxerVariantMPEGTS),
		SegmentCount:    7,
		SegmentDuration: conf.Duration(1 * time.Second),
		PartDuration:    conf.Duration(200 * time.Millisecond),
		SegmentMaxSize:  50 * 1024 * 1024,
		ReadTimeout:     conf.Duration(10 * time.Second),
		WriteTimeout:    conf.Duration(10 * time.Second),
		PathManager: &dummyPathManager{
			findPathConfImpl: func(_ defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
				return nil, &auth.Error{AskCredentials: true, Wrapped: fmt.Errorf("auth error")}
			},
		},
		Parent: test.NilLogger,
	}
	err := s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	client := &http.Client{
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	res, err := client.Get("http://127.0.0.1:8888/stream/index.m3u8?jwt=mytoken")
	require.NoError(t, err)
	defer res.Body.Close()

	require.Equal(t, http.StatusFound, res.StatusCode)
	require.Equal(t, "/stream/index.m3u8?cookieCheck=1&jwt=mytoken", res.Header.Get("Location"))
}

func TestServerNoSupportedCodecs(t *testing.T) {
	for _, ca := range []string{
		"always remux off",
		"always remux on",
	} {
		t.Run(ca, func(t *testing.T) {
			desc := &description.Session{Medias: []*description.Media{{
				Type:    description.MediaTypeVideo,
				Formats: []format.Format{&format.VP8{}},
			}}}

			strm := &stream.Stream{
				OrigDesc:          desc,
				WriteQueueSize:    512,
				UDPMaxPayloadSize: 1462,
				Parent:            test.NilLogger,
			}
			err := strm.Initialize()
			require.NoError(t, err)

			pm := &dummyPathManager{
				addReaderImpl: func(req defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
					require.Equal(t, "teststream", req.AccessRequest.Name)
					return &defs.PathAddReaderRes{Path: &dummyPath{}, Stream: strm, AuthRes: &auth.Result{}}, nil
				},
			}

			s := &hls.Server{
				Address:         "127.0.0.1:8888",
				AlwaysRemux:     (ca == "always remux on"),
				Variant:         conf.HLSVariant(gohlslib.MuxerVariantMPEGTS),
				SegmentCount:    7,
				SegmentDuration: conf.Duration(1 * time.Second),
				PartDuration:    conf.Duration(200 * time.Millisecond),
				SegmentMaxSize:  50 * 1024 * 1024,
				TrustedProxies:  conf.IPNetworks{},
				ReadTimeout:     conf.Duration(10 * time.Second),
				WriteTimeout:    conf.Duration(10 * time.Second),
				PathManager:     pm,
				Parent:          test.NilLogger,
			}
			err = s.Initialize()
			require.NoError(t, err)
			defer s.Close()

			client := &http.Client{
				CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
					return http.ErrUseLastResponse
				},
			}

			res, err := client.Get("http://127.0.0.1:8888/teststream/index.m3u8")
			require.NoError(t, err)
			defer res.Body.Close()

			require.Equal(t, http.StatusFound, res.StatusCode)
			require.Equal(t, "/teststream/index.m3u8?cookieCheck=1", res.Header.Get("Location"))

			res, err = client.Get("http://127.0.0.1:8888/teststream/index.m3u8?cookieCheck=1")
			require.NoError(t, err)
			defer res.Body.Close()

			require.Equal(t, http.StatusInternalServerError, res.StatusCode)
			require.Contains(t, res.Header.Get("Content-Type"), "application/json")

			byts, err := io.ReadAll(res.Body)
			require.NoError(t, err)

			var payload defs.APIError
			err = json.Unmarshal(byts, &payload)
			require.NoError(t, err)

			if ca == "always remux off" {
				require.Equal(t, defs.APIError{
					Status: defs.APIErrorStatusError,
					Error:  "muxer instance not available",
				}, payload)
			} else {
				require.Equal(t, defs.APIError{
					Status: defs.APIErrorStatusError,
					Error:  "muxer is waiting to be created",
				}, payload)
			}
		})
	}
}

func TestServerCancelRequestBeforeSessionReady(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	address := filepath.Join(t.TempDir(), "hls.sock")
	s := &hls.Server{
		Address:      "unix://" + address,
		CDNSecret:    "test-secret",
		ReadTimeout:  conf.Duration(time.Second),
		WriteTimeout: conf.Duration(time.Second),
		PathManager: &dummyPathManager{
			addReaderImpl: func(_ defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
				close(started)
				<-release
				return nil, &defs.PathNoStreamAvailableError{}
			},
		},
		Parent: test.NilLogger,
	}
	require.NoError(t, s.Initialize())
	defer s.Close()
	defer close(release)

	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: address, Net: "unix"})
	require.NoError(t, err)
	defer conn.Close() //nolint:errcheck

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://localhost/stream/index.m3u8", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+s.CDNSecret)
	require.NoError(t, req.Write(conn))

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("HLS session did not start")
	}

	// Cancel the server's request context while keeping the response readable.
	require.NoError(t, conn.CloseWrite())
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(time.Second)))
	res, err := http.ReadResponse(bufio.NewReader(conn), req)
	require.NoError(t, err)
	defer res.Body.Close()

	var payload defs.APIError
	require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))
	require.Equal(t, defs.APIError{
		Status: defs.APIErrorStatusError,
		Error:  "request terminated",
	}, payload)

	sessions, err := s.APISessionsList()
	require.NoError(t, err)
	require.Len(t, sessions.Items, 1)
}
