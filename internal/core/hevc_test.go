package core

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/bluenviron/gortmplib"
	"github.com/bluenviron/gortmplib/pkg/amf0"
	"github.com/bluenviron/gortmplib/pkg/message"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/protocols/flv"
	"github.com/bluenviron/mediamtx/internal/test"
)

// Exercise CodecID 12 on the wire, including an enhanced-capable RTMP
// reader forced to legacy mode and a second path fed by RTMP forwarding.
func TestHEVCLegacy(t *testing.T) {
	p, ok := newInstance(t, `
rtsp: false
hls: false
webrtc: false
srt: false
moq: false
rtmpAddress: 127.0.0.1:11937
rtmpHEVCMode: legacy
httpFLV: true
httpFLVAddress: 127.0.0.1:18087
httpLive: true
httpLiveAddress: 127.0.0.1:18088
paths:
  live/cam:
    forward:
      - dest: rtmp://127.0.0.1:11937/live/relay
        rtmpHEVCMode: legacy
  live/relay:
`)
	require.True(t, ok)
	defer p.Close()
	u, err := url.Parse("rtmp://127.0.0.1:11937/live/cam")
	require.NoError(t, err)
	pub := &gortmplib.Client{URL: u, Publish: true}
	require.NoError(t, pub.Initialize(t.Context()))
	defer pub.Close()
	require.NoError(t, pub.NetConn().SetDeadline(time.Now().Add(10*time.Second)))
	f := test.FormatH265
	cfg, err := (flv.HEVCParams{f.VPS, f.SPS, f.PPS}).Config()
	require.NoError(t, err)
	require.NoError(t, pub.Write(&message.Video{
		ChunkStreamID: 6, MessageStreamID: 0x1000000, Codec: 12, FrameType: message.VideoFrameTypeKeyFrame,
		PacketType: message.VideoPacketTypeConfig, HEVCConfig: cfg,
	}))
	stop := make(chan struct{})
	done := make(chan struct{})
	defer func() { close(stop); <-done }()
	go func() {
		defer close(done)
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		var dts time.Duration
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				dts += time.Second
				if pub.Write(&message.Video{
					ChunkStreamID: 6, MessageStreamID: 0x1000000, DTS: dts, Codec: 12, FrameType: message.VideoFrameTypeKeyFrame,
					PacketType: message.VideoPacketTypeAU, AU: []byte{0, 0, 0, 4, 0x26, 1, 0xaf, 0x80},
				}) != nil {
					return
				}
			}
		}
	}()
	require.Eventually(t, func() bool {
		path, getErr := p.pathManager.APIPathsGet("live/relay")
		return getErr == nil && path.Available
	}, 5*time.Second, 20*time.Millisecond)

	reader := &gortmplib.Client{URL: u}
	require.NoError(t, reader.Initialize(t.Context()))
	defer reader.Close()
	require.NoError(t, reader.NetConn().SetReadDeadline(time.Now().Add(4*time.Second)))
	metadata, sequence, frame := false, false, false
	for i := 0; i < 32 && !frame; i++ {
		msg, readErr := reader.Read()
		require.NoError(t, readErr)
		switch m := msg.(type) {
		case *message.DataAMF0:
			for _, item := range m.Payload {
				if obj, valid := item.(amf0.Object); valid {
					if id, found := obj.GetFloat64("videocodecid"); found {
						require.Equal(t, float64(12), id)
						metadata = true
					}
				}
			}
		case *message.Video:
			require.Equal(t, uint8(12), m.Codec)
			if m.PacketType == message.VideoPacketTypeConfig {
				require.Equal(t, f.SPS, m.HEVCConfig.NaluArrays[1].Nalus[0].NALUnit)
				sequence = true
			} else if m.PacketType == message.VideoPacketTypeAU {
				require.True(t, sequence)
				require.Equal(t, message.VideoFrameTypeKeyFrame, m.FrameType)
				require.NotEmpty(t, m.AU)
				frame = true
			}
		}
	}
	require.True(t, metadata && frame)

	client := http.Client{Timeout: 4 * time.Second}
	for _, addr := range []string{"127.0.0.1:18087/live/cam.flv", "127.0.0.1:18088/flv/live/relay.flv"} {
		res, getErr := client.Get("http://" + addr)
		require.NoError(t, getErr)
		require.Equal(t, http.StatusOK, res.StatusCode)
		header := make([]byte, 13)
		_, err = io.ReadFull(res.Body, header)
		require.NoError(t, err)
		require.Equal(t, byte(1), header[4])
		for _, packet := range []byte{0, 1} {
			tag := make([]byte, 11)
			_, err = io.ReadFull(res.Body, tag)
			require.NoError(t, err)
			require.Equal(t, byte(9), tag[0])
			size := binary.BigEndian.Uint32(tag) & 0xffffff
			body := make([]byte, size+4)
			_, err = io.ReadFull(res.Body, body)
			require.NoError(t, err)
			require.Equal(t, []byte{0x1c, packet}, body[:2])
			require.Equal(t, size+11, binary.BigEndian.Uint32(body[size:]))
		}
		res.Body.Close()
	}

	// Changing the output mode must leave the publisher and existing players connected.
	var update conf.OptionalGlobal
	require.NoError(t, json.Unmarshal([]byte(`{"rtmpHEVCMode":"auto","httpFLVHEVCMode":"enhanced"}`), &update))
	require.NoError(t, p.APIConfigGlobalPatch(t.Context(), update))
	require.Eventually(t, func() bool {
		return p.apiConfigSnapshot().RTMPHEVCMode == "auto"
	}, time.Second, 10*time.Millisecond)
	enhanced := &gortmplib.Client{URL: u}
	require.NoError(t, enhanced.Initialize(t.Context()))
	defer enhanced.Close()
	require.NoError(t, enhanced.NetConn().SetReadDeadline(time.Now().Add(4*time.Second)))
	for {
		msg, readErr := enhanced.Read()
		require.NoError(t, readErr)
		if start, isStart := msg.(*message.VideoExSequenceStart); isStart {
			require.Equal(t, message.FourCCHEVC, start.FourCC)
			break
		}
		require.IsNotType(t, &message.Video{}, msg)
	}
	// The previous connection remains in legacy mode after reloading.
	for {
		msg, readErr := reader.Read()
		require.NoError(t, readErr)
		if v, isVideo := msg.(*message.Video); isVideo {
			require.Equal(t, uint8(12), v.Codec)
			break
		}
	}
	res, err := client.Get("http://127.0.0.1:18087/live/cam.flv")
	require.NoError(t, err)
	defer res.Body.Close()
	buf := make([]byte, 13+11+5)
	_, err = io.ReadFull(res.Body, buf)
	require.NoError(t, err)
	require.Equal(t, []byte{0x90, 'h', 'v', 'c', '1'}, buf[24:])
	require.Eventually(t, func() bool {
		paths, listErr := p.pathManager.APIPathsList()
		if listErr != nil {
			return false
		}
		modes := map[string]bool{}
		for _, c := range p.protocolServers().Snapshot(paths.Items).Connections {
			modes[c.State+"/"+c.Type+"/"+c.HEVCMode] = true
		}
		return modes["read/rtmpConn/legacy"] && modes["read/rtmpConn/enhanced"] &&
			modes["forward/rtmp/legacy"] && modes["read/httpFlvConn/enhanced"]
	}, 2*time.Second, 20*time.Millisecond)
}
