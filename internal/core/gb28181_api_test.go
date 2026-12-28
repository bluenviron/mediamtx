package core

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
)

const gbTestConf = `rtsp: false
rtmp: false
hls: false
webrtc: false
srt: false
moq: false
`

func TestGB28181SessionAPI(t *testing.T) {
	p, ok := newInstance(t, gbTestConf+"api: true\napiAddress: 127.0.0.1:19973\npaths:\n  fixed:\n  all_others:\n")
	require.True(t, ok)
	defer p.Close()
	client := &http.Client{Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	const base = "http://127.0.0.1:19973/v3/gb28181/"
	checkStatus := func(path, body string, code int) {
		t.Helper()
		method := http.MethodPost
		if body == "" {
			method = http.MethodGet
		}
		req, err := http.NewRequest(method, base+path, strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		require.NoError(t, err)
		defer res.Body.Close()
		require.Equal(t, code, res.StatusCode)
	}
	for _, body := range []string{
		`{}`, `{"stream":"all_others"}`, `{"stream":"~.*"}`, `{"stream":"../a"}`,
		`{"stream":"cam","ssrc":"4294967296"}`, `{"stream":"cam","port":65536}`,
		`{"stream":"cam","transport":"tcp-active","multiplex":true,"remoteAddr":"127.0.0.1:30000"}`,
		`{"stream":"cam","ip":"invalid"}`, `{"stream":"cam","typo":true}`,
	} {
		checkStatus("open", body, http.StatusBadRequest)
	}
	checkStatus("open", `{"stream":"fixed"}`, http.StatusConflict)
	checkStatus("close", `{"stream":"fixed"}`, http.StatusNotFound)
	checkStatus("get/gb/cam", "", http.StatusNotFound)
	var first, second struct {
		Code int
		Data defs.APIGB28181Session
	}
	req := defs.APIGB28181Open{Stream: "gb/cam", IP: "127.0.0.1", Multiplex: true, SSRC: "0100000001"}
	httpRequest(t, client, http.MethodPost, base+"open", req, &first)
	require.Zero(t, first.Code)
	require.NotEmpty(t, first.Data.ID)
	require.Equal(t, req.SSRC, first.Data.SSRC)
	require.Positive(t, first.Data.Port)
	require.True(t, first.Data.Listening)
	require.False(t, first.Data.Online)
	require.NotContains(t, p.apiConfigSnapshot().Paths, req.Stream)
	httpRequest(t, client, http.MethodPost, base+"open", req, &second)
	require.Equal(t, first.Data.ID, second.Data.ID)
	checkStatus("open", `{"stream":"gb/cam","ssrc":"2"}`, http.StatusConflict)
	checkStatus("open", `{"stream":"gb/other","ip":"127.0.0.1","ssrc":"100000001","multiplex":true}`, http.StatusConflict)
	checkStatus("get/gb/other", "", http.StatusNotFound)
	var list struct{ Data []defs.APIGB28181Session }
	httpRequest(t, client, http.MethodGet, base+"list", nil, &list)
	require.Equal(t, []defs.APIGB28181Session{first.Data}, list.Data)
	req.Stream = "gb/other"
	req.SSRC = ""
	httpRequest(t, client, http.MethodPost, base+"open", req, &second)
	require.Equal(t, first.Data.Port, second.Data.Port)
	require.Regexp(t, `^0[0-9]{9}$`, second.Data.SSRC)
	require.NotEqual(t, first.Data.SSRC, second.Data.SSRC)
	checkStatus("close", `{"stream":"gb/cam","id":"stale"}`, http.StatusConflict)
	checkStatus("close", `{"stream":"gb/cam"}`, http.StatusOK)
	checkStatus("get/gb/cam", "", http.StatusNotFound)
	var other struct{ Data defs.APIGB28181Session }
	httpRequest(t, client, http.MethodGet, base+"get/gb/other", nil, &other)
	require.Equal(t, second.Data.ID, other.Data.ID)
	closeReq := defs.APIGB28181Close{Stream: req.Stream, ID: second.Data.ID}
	httpRequest(t, client, http.MethodPost, base+"close", closeReq, nil)
	socket, err := net.ListenPacket("udp", second.Data.LocalAddr)
	require.NoError(t, err)
	socket.Close()
}

func TestGB28181PortRange(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer occupied.Close()
	port := occupied.Addr().(*net.TCPAddr).Port
	p, ok := newInstance(t, gbTestConf+fmt.Sprintf("gb28181PortRange: '%d-%d'\npaths: {}\n", port, port))
	require.True(t, ok)
	defer p.Close()
	pm := p.pathManager
	req := defs.APIGB28181Open{Stream: "cam", IP: "127.0.0.1", Transport: "tcp"}
	_, err = pm.GB28181Open(t.Context(), req)
	require.ErrorIs(t, err, defs.ErrGB28181Conflict)
	_, err = pm.APIPathsGet(req.Stream)
	require.ErrorIs(t, err, conf.ErrPathNotFound)
	require.NoError(t, occupied.Close())
	item, err := pm.GB28181Open(t.Context(), req)
	require.NoError(t, err)
	require.Equal(t, port, int(item.Port))
	require.Equal(t, "tcp-passive", item.Transport)
	require.NoError(t, pm.GB28181Close(t.Context(), defs.APIGB28181Close{Stream: req.Stream}))
	req.Port = item.Port
	next, err := pm.GB28181Open(t.Context(), req)
	require.NoError(t, err)
	require.NotEqual(t, item.ID, next.ID)
	err = pm.GB28181Close(t.Context(), defs.APIGB28181Close{Stream: req.Stream, ID: item.ID})
	require.ErrorIs(t, err, defs.ErrGB28181Conflict)
}

func TestGB28181ActiveAPI(t *testing.T) {
	device, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer device.Close()
	p, ok := newInstance(t, gbTestConf+"paths: {}\n")
	require.True(t, ok)
	defer p.Close()
	pm := p.pathManager
	req := defs.APIGB28181Open{Stream: "gb/active", Transport: "tcp-active", RemoteAddr: device.Addr().String()}
	item, err := pm.GB28181Open(t.Context(), req)
	require.NoError(t, err)
	require.False(t, item.Listening)
	require.Equal(t, req.RemoteAddr, item.RemoteAddr)
	conn, err := device.Accept()
	require.NoError(t, err)
	require.Equal(t, conn.RemoteAddr().String(), item.LocalAddr)
	conn.Close()
	require.Eventually(t, func() bool {
		_, e := pm.APIPathsGet(req.Stream)
		return e != nil
	}, 2*time.Second, 25*time.Millisecond)
}

func TestGB28181ConcurrentOpen(t *testing.T) {
	p, ok := newInstance(t, gbTestConf+"paths: {}\n")
	require.True(t, ok)
	defer p.Close()
	pm := p.pathManager
	req := defs.APIGB28181Open{Stream: "test", IP: "127.0.0.1"}
	var wg sync.WaitGroup
	var ids [12]string
	for i := range ids {
		wg.Go(func() {
			item, err := pm.GB28181Open(t.Context(), req)
			if err != nil {
				t.Error(err)
				return
			}
			ids[i] = item.ID
		})
	}
	wg.Wait()
	require.NotEmpty(t, ids[0])
	for _, id := range ids {
		require.Equal(t, ids[0], id)
	}
	var pc conf.OptionalPath
	require.NoError(t, json.Unmarshal([]byte(`{}`), &pc))
	require.NoError(t, p.APIConfigPathsAdd(t.Context(), "unrelated", pc))
	list, err := pm.GB28181List(t.Context(), req.Stream)
	require.NoError(t, err)
	require.Equal(t, ids[0], list[0].ID)
	require.NoError(t, p.APIConfigPathsAdd(t.Context(), req.Stream, pc))
	require.ErrorIs(t, pm.GB28181Close(t.Context(), defs.APIGB28181Close{Stream: req.Stream}), conf.ErrPathNotFound)
	_, err = pm.APIPathsGet(req.Stream)
	require.NoError(t, err)
}

func TestGB28181IdleTimeout(t *testing.T) {
	p, ok := newInstance(t, gbTestConf+"paths: {}\n")
	require.True(t, ok)
	defer p.Close()
	pm := p.pathManager
	req := defs.APIGB28181Open{Stream: "test", IP: "127.0.0.1", Timeout: 1}
	item, err := pm.GB28181Open(t.Context(), req)
	require.NoError(t, err)
	conn, err := net.Dial("udp", item.LocalAddr)
	require.NoError(t, err)
	defer conn.Close()
	ssrc, err := strconv.ParseUint(item.SSRC, 10, 32)
	require.NoError(t, err)
	for seq := range 6 {
		header := rtp.Header{
			Version: 2, PayloadType: 96, SSRC: uint32(ssrc),
			Marker: true, SequenceNumber: uint16(seq), Timestamp: uint32(seq) * 3600,
		}
		buf, marshalErr := (&rtp.Packet{Header: header, Payload: gbPack()}).Marshal()
		require.NoError(t, marshalErr)
		_, err = conn.Write(buf)
		require.NoError(t, err)
		time.Sleep(220 * time.Millisecond)
	}
	list, err := pm.GB28181List(t.Context(), req.Stream)
	require.NoError(t, err)
	require.True(t, list[0].Online)
	require.Eventually(t, func() bool {
		_, e := pm.APIPathsGet(req.Stream)
		return e != nil
	}, 2*time.Second, 25*time.Millisecond)
}

func TestGB28181ControlAPIPrefix(t *testing.T) {
	p, ok := newInstance(t, gbTestConf+`api: true
apiAddress: 127.0.0.1:19973
authInternalUsers:
  - user: operator
    pass: secret
    permissions: [{action: api}]
paths: {}
`)
	require.True(t, ok)
	defer p.Close()
	client := &http.Client{Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	check := func(path string, authenticated bool, expected int) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:19973"+path, nil)
		require.NoError(t, err)
		if authenticated {
			req.SetBasicAuth("operator", "secret")
		}
		res, err := client.Do(req)
		require.NoError(t, err)
		defer res.Body.Close()
		require.Equal(t, expected, res.StatusCode, path)
	}
	for _, route := range []string{"/info", "/stats", "/gb28181/list"} {
		check(defs.ControlAPIPrefix+route, false, http.StatusUnauthorized)
		check(defs.ControlAPIPrefix+route, true, http.StatusOK)
		check("/api/v1"+route, true, http.StatusNotFound)
	}
}
