package srt

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts"
	tscodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts/codecs"
	srt "github.com/datarhei/gosrt"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/externalcmd"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/test"
	"github.com/bluenviron/mediamtx/internal/unit"
)

type logRecorder struct {
	test.ServerParent
	mutex sync.Mutex
	logs  bytes.Buffer
}

func (l *logRecorder) Log(_ logger.Level, format string, args ...any) {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	fmt.Fprintf(&l.logs, format+"\n", args...)
}

func (l *logRecorder) String() string {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	return l.logs.String()
}

func TestServerListenError(t *testing.T) {
	for _, mode := range []string{"error", "close", "close during callback"} {
		t.Run(mode, func(t *testing.T) {
			received := make(chan error, 1)
			s := &Server{
				Address:           "127.0.0.1:0",
				ReadTimeout:       conf.Duration(time.Second),
				WriteTimeout:      conf.Duration(time.Second),
				UDPMaxPayloadSize: 1462,
				Parent: &test.ServerParent{
					OnFatalErrorImpl: func(ctx context.Context, err error) {
						received <- err
						if mode == "close during callback" {
							<-ctx.Done()
						}
					},
				},
			}
			require.NoError(t, s.Initialize())
			t.Cleanup(s.Close)

			if mode != "close" {
				s.ln.Close()
				select {
				case err := <-received:
					require.Error(t, err)
				case <-time.After(3 * time.Second):
					t.Fatal("listener error not reported")
				}
			}

			closed := make(chan struct{})
			go func() {
				s.Close()
				close(closed)
			}()
			select {
			case <-closed:
			case <-time.After(3 * time.Second):
				t.Fatal("server close blocked")
			}
			select {
			case err := <-received:
				t.Fatalf("unexpected listener error during close: %v", err)
			default:
			}
		})
	}
}

type dummyPath struct{}

type testSRTLALinker struct {
	closeGroupByAddr func(string)
}

func (l *testSRTLALinker) SetGroupPath(string, string) {}

func (l *testSRTLALinker) CloseGroupByAddr(addr string) {
	if l.closeGroupByAddr != nil {
		l.closeGroupByAddr(addr)
	}
}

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

func TestServerReadExpiration(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{test.MediaH264}}
	strm := &stream.Stream{
		OrigDesc:          desc,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		Parent:            test.NilLogger,
	}
	require.NoError(t, strm.Initialize())

	pathManager := &test.PathManager{
		AddReaderImpl: func(_ defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
			expiresAt := time.Now().Add(time.Second)
			return &defs.PathAddReaderRes{
				Path:    &dummyPath{},
				Stream:  strm,
				AuthRes: &auth.Result{ExpiresAt: &expiresAt},
			}, nil
		},
	}
	s := &Server{
		Address:           "127.0.0.1:8890",
		ReadTimeout:       conf.Duration(10 * time.Second),
		WriteTimeout:      conf.Duration(10 * time.Second),
		UDPMaxPayloadSize: 1462,
		PathManager:       pathManager,
		Parent:            test.NilLogger,
	}
	require.NoError(t, s.Initialize())
	defer s.Close()

	srtConf := srt.DefaultConfig()
	address, err := srtConf.UnmarshalURL("srt://127.0.0.1:8890?streamid=read:teststream")
	require.NoError(t, err)
	require.NoError(t, srtConf.Validate())
	reader, err := srt.Dial("srt", address, srtConf)
	require.NoError(t, err)
	defer reader.Close()

	require.Eventually(t, func() bool {
		list, listErr := s.APIConnsList()
		return listErr == nil && len(list.Items) == 1 && list.Items[0].State == defs.APISRTConnStateRead
	}, time.Second, 10*time.Millisecond)
	list, err := s.APIConnsList()
	require.NoError(t, err)
	require.NotNil(t, list.Items[0].ExpiresAt)
	require.Eventually(t, func() bool {
		currentList, listErr := s.APIConnsList()
		return listErr == nil && len(currentList.Items) == 0
	}, 3*time.Second, 20*time.Millisecond)
}

func TestServerPublishExpiration(t *testing.T) {
	pathManager := &test.PathManager{
		FindPathConfImpl: func(_ defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
			expiresAt := time.Now().Add(time.Second)
			return &defs.PathFindPathConfRes{
				Conf:    &conf.Path{},
				AuthRes: &auth.Result{ExpiresAt: &expiresAt},
			}, nil
		},
	}
	s := &Server{
		Address:           "127.0.0.1:8890",
		ReadTimeout:       conf.Duration(10 * time.Second),
		WriteTimeout:      conf.Duration(10 * time.Second),
		UDPMaxPayloadSize: 1462,
		PathManager:       pathManager,
		Parent:            test.NilLogger,
	}
	require.NoError(t, s.Initialize())
	defer s.Close()

	srtConf := srt.DefaultConfig()
	address, err := srtConf.UnmarshalURL("srt://127.0.0.1:8890?streamid=publish:teststream")
	require.NoError(t, err)
	require.NoError(t, srtConf.Validate())
	publisher, err := srt.Dial("srt", address, srtConf)
	require.NoError(t, err)
	defer publisher.Close()

	require.Eventually(t, func() bool {
		list, listErr := s.APIConnsList()
		return listErr == nil && len(list.Items) == 1
	}, time.Second, 10*time.Millisecond)
	require.Eventually(t, func() bool {
		list, listErr := s.APIConnsList()
		return listErr == nil && len(list.Items) == 0
	}, 3*time.Second, 20*time.Millisecond)
}

func TestServerSRTLALinker(t *testing.T) {
	s := &Server{}
	replaced := make(chan struct{})
	linker := &testSRTLALinker{
		closeGroupByAddr: func(string) {
			s.SetSRTLALinker(nil)
			close(replaced)
		},
	}

	s.SetSRTLALinker(linker)
	retrieved := s.getSRTLALinker()
	retrieved.CloseGroupByAddr("127.0.0.1:1234")

	<-replaced
	require.Nil(t, s.getSRTLALinker())

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 1000 {
			s.SetSRTLALinker(&testSRTLALinker{})
			s.SetSRTLALinker(nil)
		}
	}()
	go func() {
		defer wg.Done()
		for range 1000 {
			if current := s.getSRTLALinker(); current != nil {
				current.CloseGroupByAddr("127.0.0.1:1234")
			}
		}
	}()
	wg.Wait()
}

func TestAuthError(t *testing.T) {
	for _, ca := range []struct {
		name string
		url  string
		pm   *test.PathManager
	}{
		{
			name: "publish",
			url:  "srt://127.0.0.1:8890?streamid=publish:teststream",
			pm: &test.PathManager{
				FindPathConfImpl: func(_ defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
					return nil, &auth.Error{Wrapped: fmt.Errorf("auth error")}
				},
			},
		},
		{
			name: "read",
			url:  "srt://127.0.0.1:8890?streamid=read:teststream",
			pm: &test.PathManager{
				AddReaderImpl: func(_ defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
					return nil, &auth.Error{Wrapped: fmt.Errorf("auth error")}
				},
			},
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			s := &Server{
				Address:             "127.0.0.1:8890",
				RTSPAddress:         "",
				ReadTimeout:         conf.Duration(10 * time.Second),
				WriteTimeout:        conf.Duration(10 * time.Second),
				UDPMaxPayloadSize:   1472,
				RunOnConnect:        "",
				RunOnConnectRestart: false,
				RunOnDisconnect:     "",
				ExternalCmdPool:     nil,
				PathManager:         ca.pm,
				Parent:              test.NilLogger,
			}
			err := s.Initialize()
			require.NoError(t, err)
			defer s.Close()

			for _, rawURL := range []string{ca.url, ca.url + ":myuser:mypass:param=value"} {
				srtConf := srt.DefaultConfig()
				var address string
				address, err = srtConf.UnmarshalURL(rawURL)
				require.NoError(t, err)

				err = srtConf.Validate()
				require.NoError(t, err)

				_, err = srt.Dial("srt", address, srtConf)
				require.Error(t, err)
			}
		})
	}
}

func TestServerDoesNotLogStreamID(t *testing.T) {
	for _, ca := range []struct {
		name     string
		streamID string
		closeLog string
	}{
		{
			name:     "valid",
			streamID: "publish:teststream:testuser:stream-id-secret:query=stream-id-query",
			closeLog: "closed: path rejected",
		},
		{
			name:     "invalid custom syntax",
			streamID: "invalid:teststream:testuser:stream-id-secret",
			closeLog: "closed: invalid stream ID:",
		},
		{
			name:     "invalid standard mode",
			streamID: "#!::r=teststream,u=testuser,s=stream-id-secret,m=stream-id-mode",
			closeLog: "closed: invalid stream ID: unsupported mode",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			logs := &logRecorder{}
			s := &Server{
				Address:           "127.0.0.1:0",
				ReadTimeout:       conf.Duration(time.Second),
				WriteTimeout:      conf.Duration(time.Second),
				UDPMaxPayloadSize: 1462,
				PathManager: &test.PathManager{
					FindPathConfImpl: func(_ defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
						return nil, errors.New("path rejected")
					},
				},
				Parent: logs,
			}
			require.NoError(t, s.Initialize())

			clientConf := srt.DefaultConfig()
			clientConf.StreamId = ca.streamID
			clientConf.ConnectionTimeout = time.Second
			_, err := srt.Dial("srt", s.ln.Addr().String(), clientConf)
			require.Error(t, err)

			require.Eventually(t, func() bool {
				return strings.Contains(logs.String(), ca.closeLog)
			}, time.Second, 10*time.Millisecond, "expected close log %q; got:\n%s", ca.closeLog, logs)

			s.Close()

			output := logs.String()
			require.NotContains(t, output, ca.streamID)
			require.NotContains(t, output, "stream-id-secret")
			require.NotContains(t, output, "stream-id-query")
			require.NotContains(t, output, "stream-id-mode")
		})
	}
}

func TestServerPublish(t *testing.T) {
	externalCmdPool := &externalcmd.Pool{}
	externalCmdPool.Initialize()
	defer externalCmdPool.Close()

	var strm *stream.Stream
	var reader *stream.Reader
	defer func() {
		strm.RemoveReader(reader)
	}()
	dataReceived := make(chan struct{})
	dataReceived2 := make(chan struct{})
	n := 0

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
				UseRTPPackets: false,
			}
			err = subStream.Initialize()
			require.NoError(t, err)

			reader = &stream.Reader{Parent: test.NilLogger}

			reader.OnData(
				strm.OrigDesc.Medias[0],
				strm.OrigDesc.Medias[0].Formats[0],
				func(u *unit.Unit) error {
					switch n {
					case 0:
						require.Equal(t, unit.PayloadH264{
							test.FormatH264.SPS,
							test.FormatH264.PPS,
							{5, 1},
						}, u.Payload)
						close(dataReceived)

					case 1:
						require.Equal(t, unit.PayloadH264{
							test.FormatH264.SPS,
							test.FormatH264.PPS,
							{5, 2},
						}, u.Payload)
						close(dataReceived2)

					default:
						t.Errorf("should not happen")
					}
					n++
					return nil
				})

			strm.AddReader(reader)

			return &defs.PathAddPublisherRes{Path: &dummyPath{}, SubStream: subStream}, nil
		},
	}

	s := &Server{
		Address:             "127.0.0.1:8890",
		MinLatency:          conf.Duration(200 * time.Millisecond),
		LossMaxTTL:          10,
		RTSPAddress:         "",
		ReadTimeout:         conf.Duration(10 * time.Second),
		WriteTimeout:        conf.Duration(10 * time.Second),
		UDPMaxPayloadSize:   1472,
		RunOnConnect:        "",
		RunOnConnectRestart: false,
		RunOnDisconnect:     "string",
		ExternalCmdPool:     externalCmdPool,
		PathManager:         pathManager,
		Parent:              test.NilLogger,
	}
	err := s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	u := "srt://127.0.0.1:8890?streamid=publish:teststream:myuser:mypass:param=value"

	srtConf := srt.DefaultConfig()
	address, err := srtConf.UnmarshalURL(u)
	require.NoError(t, err)

	err = srtConf.Validate()
	require.NoError(t, err)

	publisher, err := srt.Dial("srt", address, srtConf)
	require.NoError(t, err)

	track := &mpegts.Track{
		Codec: &tscodecs.H264{},
	}

	bw := bufio.NewWriter(publisher)
	w := &mpegts.Writer{W: bw, Tracks: []*mpegts.Track{track}}
	err = w.Initialize()
	require.NoError(t, err)

	// the MPEG-TS muxer needs two PES packets in order to write the first one

	err = w.WriteH264(track, 0, 0, [][]byte{
		test.FormatH264.SPS,
		test.FormatH264.PPS,
		{5, 1}, // IDR
	})
	require.NoError(t, err)

	err = w.WriteH264(track, 0, 0, [][]byte{
		{5, 2}, // IDR
	})
	require.NoError(t, err)

	err = bw.Flush()
	require.NoError(t, err)

	<-dataReceived

	list, err := s.APIConnsList()
	require.NoError(t, err)
	require.Equal(t, uint64(200), list.Items[0].MsReceiveTsbPdDelay)
	require.Equal(t, &defs.APISRTConnList{ //nolint:dupl
		Items: []defs.APISRTConn{
			{
				ID:                            list.Items[0].ID,
				Created:                       list.Items[0].Created,
				RemoteAddr:                    list.Items[0].RemoteAddr,
				State:                         "publish",
				Path:                          "teststream",
				Query:                         "param=value",
				User:                          "myuser",
				PacketsSent:                   list.Items[0].PacketsSent,
				PacketsReceived:               list.Items[0].PacketsReceived,
				PacketsSentUnique:             list.Items[0].PacketsSentUnique,
				PacketsReceivedUnique:         list.Items[0].PacketsReceivedUnique,
				PacketsSendLoss:               list.Items[0].PacketsSendLoss,
				PacketsReceivedLoss:           list.Items[0].PacketsReceivedLoss,
				PacketsRetrans:                list.Items[0].PacketsRetrans,
				PacketsReceivedRetrans:        list.Items[0].PacketsReceivedRetrans,
				PacketsSentACK:                list.Items[0].PacketsSentACK,
				PacketsReceivedACK:            list.Items[0].PacketsReceivedACK,
				PacketsSentNAK:                list.Items[0].PacketsSentNAK,
				PacketsReceivedNAK:            list.Items[0].PacketsReceivedNAK,
				PacketsSentKM:                 list.Items[0].PacketsSentKM,
				PacketsReceivedKM:             list.Items[0].PacketsReceivedKM,
				UsSndDuration:                 list.Items[0].UsSndDuration,
				PacketsReceivedBelated:        list.Items[0].PacketsReceivedBelated,
				PacketsSendDrop:               list.Items[0].PacketsSendDrop,
				PacketsReceivedDrop:           list.Items[0].PacketsReceivedDrop,
				PacketsReceivedUndecrypt:      list.Items[0].PacketsReceivedUndecrypt,
				BytesReceived:                 list.Items[0].BytesReceived,
				BytesSent:                     list.Items[0].BytesSent,
				BytesSentUnique:               list.Items[0].BytesSentUnique,
				BytesReceivedUnique:           list.Items[0].BytesReceivedUnique,
				BytesReceivedLoss:             list.Items[0].BytesReceivedLoss,
				BytesRetrans:                  list.Items[0].BytesRetrans,
				BytesReceivedRetrans:          list.Items[0].BytesReceivedRetrans,
				BytesReceivedBelated:          list.Items[0].BytesReceivedBelated,
				BytesSendDrop:                 list.Items[0].BytesSendDrop,
				BytesReceivedDrop:             list.Items[0].BytesReceivedDrop,
				BytesReceivedUndecrypt:        list.Items[0].BytesReceivedUndecrypt,
				OutboundFramesDiscarded:       list.Items[0].OutboundFramesDiscarded,
				UsPacketsSendPeriod:           list.Items[0].UsPacketsSendPeriod,
				PacketsFlowWindow:             list.Items[0].PacketsFlowWindow,
				PacketsFlightSize:             list.Items[0].PacketsFlightSize,
				MsRTT:                         list.Items[0].MsRTT,
				MbpsSendRate:                  list.Items[0].MbpsSendRate,
				MbpsReceiveRate:               list.Items[0].MbpsReceiveRate,
				MbpsLinkCapacity:              list.Items[0].MbpsLinkCapacity,
				BytesAvailSendBuf:             list.Items[0].BytesAvailSendBuf,
				BytesAvailReceiveBuf:          list.Items[0].BytesAvailReceiveBuf,
				MbpsMaxBW:                     list.Items[0].MbpsMaxBW,
				ByteMSS:                       list.Items[0].ByteMSS,
				PacketsSendBuf:                list.Items[0].PacketsSendBuf,
				BytesSendBuf:                  list.Items[0].BytesSendBuf,
				MsSendBuf:                     list.Items[0].MsSendBuf,
				MsSendTsbPdDelay:              list.Items[0].MsSendTsbPdDelay,
				PacketsReceiveBuf:             list.Items[0].PacketsReceiveBuf,
				BytesReceiveBuf:               list.Items[0].BytesReceiveBuf,
				MsReceiveBuf:                  list.Items[0].MsReceiveBuf,
				MsReceiveTsbPdDelay:           list.Items[0].MsReceiveTsbPdDelay,
				PacketsReorderTolerance:       list.Items[0].PacketsReorderTolerance,
				PacketsReceivedAvgBelatedTime: list.Items[0].PacketsReceivedAvgBelatedTime,
				PacketsSendLossRate:           list.Items[0].PacketsSendLossRate,
				PacketsReceivedLossRate:       list.Items[0].PacketsReceivedLossRate,
			},
		},
	}, list)

	// the second PES is written after writer is closed
	publisher.Close()
	<-dataReceived2
}

func TestServerRead(t *testing.T) {
	externalCmdPool := &externalcmd.Pool{}
	externalCmdPool.Initialize()
	defer externalCmdPool.Close()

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

	pathManager := &test.PathManager{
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
		Address:             "127.0.0.1:8890",
		RTSPAddress:         "",
		ReadTimeout:         conf.Duration(10 * time.Second),
		WriteTimeout:        conf.Duration(10 * time.Second),
		UDPMaxPayloadSize:   1472,
		RunOnConnect:        "",
		RunOnConnectRestart: false,
		RunOnDisconnect:     "string",
		ExternalCmdPool:     externalCmdPool,
		PathManager:         pathManager,
		Parent:              test.NilLogger,
	}
	err = s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	u := "srt://127.0.0.1:8890?streamid=read:teststream:myuser:mypass:param=value&latency=20"

	srtConf := srt.DefaultConfig()
	address, err := srtConf.UnmarshalURL(u)
	require.NoError(t, err)

	err = srtConf.Validate()
	require.NoError(t, err)

	reader, err := srt.Dial("srt", address, srtConf)
	require.NoError(t, err)
	defer reader.Close()

	strm.WaitForReaders()

	subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
		NTP: time.Time{},
		Payload: unit.PayloadH264{
			{5, 1}, // IDR
		},
	})

	r := &mpegts.Reader{R: reader}
	err = r.Initialize()
	require.NoError(t, err)

	require.Equal(t, []*mpegts.Track{{
		PID:   256,
		Codec: &tscodecs.H264{},
	}}, r.Tracks())

	received := false

	r.OnDataH264(r.Tracks()[0], func(pts int64, dts int64, au [][]byte) error {
		require.Equal(t, int64(0), pts)
		require.Equal(t, int64(0), dts)
		require.Equal(t, [][]byte{
			test.FormatH264.SPS,
			test.FormatH264.PPS,
			{0x05, 1},
		}, au)
		received = true
		return nil
	})

	subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
		NTP: time.Time{},
		Payload: unit.PayloadH264{
			{5, 2},
		},
	})

	for {
		err = r.Read()
		require.NoError(t, err)
		if received {
			break
		}
	}

	list, err := s.APIConnsList()
	require.NoError(t, err)
	require.Equal(t, uint64(20), list.Items[0].MsSendTsbPdDelay)
	require.Equal(t, &defs.APISRTConnList{ //nolint:dupl
		Items: []defs.APISRTConn{
			{
				ID:                            list.Items[0].ID,
				Created:                       list.Items[0].Created,
				RemoteAddr:                    list.Items[0].RemoteAddr,
				State:                         "read",
				Path:                          "teststream",
				Query:                         "param=value",
				User:                          "myuser",
				PacketsSent:                   list.Items[0].PacketsSent,
				PacketsReceived:               list.Items[0].PacketsReceived,
				PacketsSentUnique:             list.Items[0].PacketsSentUnique,
				PacketsReceivedUnique:         list.Items[0].PacketsReceivedUnique,
				PacketsSendLoss:               list.Items[0].PacketsSendLoss,
				PacketsReceivedLoss:           list.Items[0].PacketsReceivedLoss,
				PacketsRetrans:                list.Items[0].PacketsRetrans,
				PacketsReceivedRetrans:        list.Items[0].PacketsReceivedRetrans,
				PacketsSentACK:                list.Items[0].PacketsSentACK,
				PacketsReceivedACK:            list.Items[0].PacketsReceivedACK,
				PacketsSentNAK:                list.Items[0].PacketsSentNAK,
				PacketsReceivedNAK:            list.Items[0].PacketsReceivedNAK,
				PacketsSentKM:                 list.Items[0].PacketsSentKM,
				PacketsReceivedKM:             list.Items[0].PacketsReceivedKM,
				UsSndDuration:                 list.Items[0].UsSndDuration,
				PacketsReceivedBelated:        list.Items[0].PacketsReceivedBelated,
				PacketsSendDrop:               list.Items[0].PacketsSendDrop,
				PacketsReceivedDrop:           list.Items[0].PacketsReceivedDrop,
				PacketsReceivedUndecrypt:      list.Items[0].PacketsReceivedUndecrypt,
				BytesReceived:                 list.Items[0].BytesReceived,
				BytesSent:                     list.Items[0].BytesSent,
				BytesSentUnique:               list.Items[0].BytesSentUnique,
				BytesReceivedUnique:           list.Items[0].BytesReceivedUnique,
				BytesReceivedLoss:             list.Items[0].BytesReceivedLoss,
				BytesRetrans:                  list.Items[0].BytesRetrans,
				BytesReceivedRetrans:          list.Items[0].BytesReceivedRetrans,
				BytesReceivedBelated:          list.Items[0].BytesReceivedBelated,
				BytesSendDrop:                 list.Items[0].BytesSendDrop,
				BytesReceivedDrop:             list.Items[0].BytesReceivedDrop,
				BytesReceivedUndecrypt:        list.Items[0].BytesReceivedUndecrypt,
				UsPacketsSendPeriod:           list.Items[0].UsPacketsSendPeriod,
				PacketsFlowWindow:             list.Items[0].PacketsFlowWindow,
				PacketsFlightSize:             list.Items[0].PacketsFlightSize,
				MsRTT:                         list.Items[0].MsRTT,
				MbpsSendRate:                  list.Items[0].MbpsSendRate,
				MbpsReceiveRate:               list.Items[0].MbpsReceiveRate,
				MbpsLinkCapacity:              list.Items[0].MbpsLinkCapacity,
				BytesAvailSendBuf:             list.Items[0].BytesAvailSendBuf,
				BytesAvailReceiveBuf:          list.Items[0].BytesAvailReceiveBuf,
				MbpsMaxBW:                     list.Items[0].MbpsMaxBW,
				ByteMSS:                       list.Items[0].ByteMSS,
				PacketsSendBuf:                list.Items[0].PacketsSendBuf,
				BytesSendBuf:                  list.Items[0].BytesSendBuf,
				MsSendBuf:                     list.Items[0].MsSendBuf,
				MsSendTsbPdDelay:              list.Items[0].MsSendTsbPdDelay,
				PacketsReceiveBuf:             list.Items[0].PacketsReceiveBuf,
				BytesReceiveBuf:               list.Items[0].BytesReceiveBuf,
				MsReceiveBuf:                  list.Items[0].MsReceiveBuf,
				MsReceiveTsbPdDelay:           list.Items[0].MsReceiveTsbPdDelay,
				PacketsReorderTolerance:       list.Items[0].PacketsReorderTolerance,
				PacketsReceivedAvgBelatedTime: list.Items[0].PacketsReceivedAvgBelatedTime,
				PacketsSendLossRate:           list.Items[0].PacketsSendLossRate,
				PacketsReceivedLossRate:       list.Items[0].PacketsReceivedLossRate,
			},
		},
	}, list)
}

// listenerUDPConn extracts the underlying *net.UDPConn from a srt.Listener
// by reaching through the unexported *listener → *packetConn → PacketConn chain.
func listenerUDPConn(ln srt.Listener) *net.UDPConn {
	v := reflect.ValueOf(ln).Elem()
	pcPtr := *(*unsafe.Pointer)(unsafe.Pointer(v.FieldByName("pc").UnsafeAddr()))

	// packetConn's first field is net.PacketConn (exported)
	pktConnField := reflect.NewAt(
		reflect.StructOf([]reflect.StructField{
			{Name: "PacketConn", Type: reflect.TypeOf((*net.PacketConn)(nil)).Elem()},
		}),
		pcPtr,
	).Elem().Field(0).Interface().(net.PacketConn)

	return pktConnField.(*net.UDPConn)
}

func TestUDPBufferSize(t *testing.T) {
	for _, mode := range []string{"read", "write", "both"} {
		t.Run(mode, func(t *testing.T) {
			externalCmdPool := &externalcmd.Pool{}
			externalCmdPool.Initialize()
			defer externalCmdPool.Close()

			bufSize := uint64(106496)

			s := &Server{
				Address:           "127.0.0.1:0",
				ReadTimeout:       conf.Duration(10 * time.Second),
				WriteTimeout:      conf.Duration(10 * time.Second),
				UDPMaxPayloadSize: 1462,
				ExternalCmdPool:   externalCmdPool,
				PathManager:       &test.PathManager{},
				Parent:            test.NilLogger,
			}
			if mode != "write" {
				s.UDPReadBufferSize = bufSize
			}
			if mode != "read" {
				s.UDPWriteBufferSize = bufSize
			}
			err := s.Initialize()
			require.NoError(t, err)
			defer s.Close()

			// Verify the kernel buffer sizes were increased.
			udpConn := listenerUDPConn(s.ln)
			raw, err := udpConn.SyscallConn()
			require.NoError(t, err)

			for _, option := range []int{syscall.SO_RCVBUF, syscall.SO_SNDBUF} {
				if (option == syscall.SO_RCVBUF && mode == "write") ||
					(option == syscall.SO_SNDBUF && mode == "read") {
					continue
				}
				var kernelBuf int
				var opErr error
				err = raw.Control(func(fd uintptr) {
					kernelBuf, opErr = syscall.GetsockoptInt(rawSocket(fd), syscall.SOL_SOCKET, option)
				})
				require.NoError(t, err)
				require.NoError(t, opErr)

				// Linux doubles the value passed to setsockopt.
				require.GreaterOrEqual(t, kernelBuf, int(bufSize))
			}
		})
	}
}
