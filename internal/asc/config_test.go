package asc

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
)

func TestBuildForwardRTMPURL(t *testing.T) {
	t.Run("with dynamic token, clientConfigId and bandwidthtest", func(t *testing.T) {
		u, err := buildForwardRTMPURL(
			ascIngestEndpoint{
				Protocol:       "RTMPS",
				URLTemplate:    "rtmps://fra02.contribute.live-video.net:443/app/{stream_key}",
				Authentication: "v1_sig_ts_hex_live_123",
			},
			"live_123?bandwidthtest=true",
			"cfg-abc-123",
		)
		require.NoError(t, err)
		require.Equal(t,
			"rtmps://fra02.contribute.live-video.net:443/app"+
				"#v1_sig_ts_hex_live_123?bandwidthtest=true&clientConfigId=cfg-abc-123",
			u,
		)
	})

	t.Run("fallback to incoming auth when endpoint auth empty", func(t *testing.T) {
		u, err := buildForwardRTMPURL(
			ascIngestEndpoint{
				Protocol:    "RTMP",
				URLTemplate: "rtmp://edge.example.com/app/{stream_key}?foo=bar",
			},
			"live_plain_key",
			"cfg-999",
		)
		require.NoError(t, err)
		require.Equal(t,
			"rtmp://edge.example.com/app#live_plain_key?clientConfigId=cfg-999&foo=bar",
			u,
		)
	})

	t.Run("rejects unsupported scheme", func(t *testing.T) {
		_, err := buildForwardRTMPURL(
			ascIngestEndpoint{
				Protocol:    "HTTP",
				URLTemplate: "https://edge.example.com/app/{stream_key}",
			},
			"live_key",
			"cfg-1",
		)
		require.Error(t, err)
	})
}

func TestMergeAuthQuery(t *testing.T) {
	require.Equal(t, "live_b", mergeAuthQuery("live_b", "live_a"))
	require.Equal(t, "live_b?bandwidthtest=true", mergeAuthQuery("live_b", "live_a?bandwidthtest=true"))
	require.Equal(t, "live_b?bandwidthtest=true&foo=bar",
		mergeAuthQuery("live_b?foo=bar", "live_a?bandwidthtest=true"))
}

func TestASCLogHelpers(t *testing.T) {
	require.Equal(t,
		"https://ingest.twitch.tv/api/v3/GetClientConfiguration",
		sanitizeURLForLog("https://user:secret@ingest.twitch.tv/api/v3/GetClientConfiguration?token=abc#frag"),
	)
	require.True(t, hasBandwidthTest("live_123?bandwidthtest=true"))
	require.False(t, hasBandwidthTest("live_123"))

	resp := &ascResponse{
		Meta: ascMeta{ConfigID: "cfg-123"},
		EncoderConfigurations: []ascEncoderConfig{
			{
				Type:      "obs_nvenc_hevc_tex",
				Width:     2560,
				Height:    1440,
				Framerate: ascFramerate{Numerator: 60, Denominator: 1},
				Settings:  map[string]any{"bitrate": float64(12000)},
			},
			{
				Type:      "obs_nvenc_h264_tex",
				Width:     1920,
				Height:    1080,
				Framerate: ascFramerate{Numerator: 60, Denominator: 1},
				Settings:  map[string]any{"bitrate": float64(6000)},
			},
		},
		AudioConfigurations: ascAudioConfigurations{
			Live: []ascAudioConfig{
				{Codec: "aac", Channels: 2, Settings: map[string]any{"bitrate": float64(160)}},
			},
		},
	}

	require.Equal(t,
		"config_id=cfg-123, 2 video [h265, h264], 1 audio [aac], bandwidthtest",
		summarizeASCConfig(resp, true),
	)
	require.Equal(t,
		"video=[2560x1440@60 h265 12000kbps, 1920x1080@60 h264 6000kbps], audio=[aac 2ch 160kbps]",
		formatASCTrackDetails(resp),
	)
}

func TestASCConfigEdgeCases(t *testing.T) {
	require.Equal(t,
		"https://example.com/eb/live/live",
		resolveURLPlaceholders("https://example.com/$MTX_PATH/$G1", "eb/live", []string{"eb/live", "live"}),
	)
	require.Equal(t, "<invalid URL>", sanitizeURLForLog("://bad"))

	// selectIngestEndpoint prefers RTMPS, falls back to RTMP, returns false on empty/other
	ep, ok := selectIngestEndpoint([]ascIngestEndpoint{
		{Protocol: "RTMP", URLTemplate: "rtmp://edge/app/{stream_key}"},
	})
	require.True(t, ok)
	require.Equal(t, "RTMP", ep.Protocol)

	_, ok = selectIngestEndpoint([]ascIngestEndpoint{
		{Protocol: "HTTP", URLTemplate: "https://edge/app/{stream_key}"},
	})
	require.False(t, ok)

	// normalizeVideoCodec and extractBitrate variants
	require.Equal(t, "av1", normalizeVideoCodec("obs_nvenc_av1_tex"))
	require.Equal(t, "vp9", normalizeVideoCodec("ffmpeg_vp9"))
	require.Equal(t, "custom_enc", normalizeVideoCodec("CUSTOM_ENC"))

	require.Equal(t, float64(0), extractBitrate(nil))
	require.Equal(t, float64(0), extractBitrate(map[string]any{}))
	require.Equal(t, float64(4500), extractBitrate(map[string]any{"bitrate": json.Number("4500")}))
	require.Equal(t, float64(0), extractBitrate(map[string]any{"bitrate": "invalid"}))

	require.True(t, sameFramerate(
		ascFramerate{Numerator: 60, Denominator: 0},
		ascFramerate{Numerator: 60, Denominator: 1},
	))

	// extractHostname and extractPort edge cases
	require.Equal(t, "127.0.0.1", extractHostname(""))
	require.Equal(t, "127.0.0.1", extractHostname(":9995"))
	require.Equal(t, "example.com", extractHostname("example.com"))
	require.Equal(t, "::1", extractHostname("[::1]"))
	require.Equal(t, "1935", extractPort("invalid", "1935"))

	// tracksCompatible edge cases: empty video, canvas, audio count/codec/bitrate, VOD audio
	emptyResp := &ascResponse{}
	require.ErrorContains(t, tracksCompatible(emptyResp, emptyResp), "no video encoder")

	base := &ascResponse{
		EncoderConfigurations: []ascEncoderConfig{
			{
				Type:        "obs_nvenc_h264_tex",
				Width:       1920,
				Height:      1080,
				CanvasIndex: 0,
				Framerate:   ascFramerate{Numerator: 30000, Denominator: 1001},
				Settings:    map[string]any{"bitrate": float64(6000)},
			},
		},
		AudioConfigurations: ascAudioConfigurations{
			Live: []ascAudioConfig{{Codec: "aac", Channels: 2, Settings: map[string]any{"bitrate": float64(160)}}},
			Vod:  []ascAudioConfig{{Codec: "aac", Channels: 2, Settings: map[string]any{"bitrate": float64(160)}}},
		},
	}

	diffCanvas := *base
	diffCanvas.EncoderConfigurations = []ascEncoderConfig{base.EncoderConfigurations[0]}
	diffCanvas.EncoderConfigurations[0].CanvasIndex = 1
	require.ErrorContains(t, tracksCompatible(base, &diffCanvas), "canvas mismatch")

	diffAudioCount := *base
	diffAudioCount.AudioConfigurations.Live = nil
	require.ErrorContains(t, tracksCompatible(base, &diffAudioCount), "audio track count mismatch")

	diffAudioCodec := *base
	diffAudioCodec.AudioConfigurations.Live = []ascAudioConfig{{Codec: "opus", Channels: 2}}
	require.ErrorContains(t, tracksCompatible(base, &diffAudioCodec), "codec mismatch")

	diffAudioBitrate := *base
	diffAudioBitrate.AudioConfigurations.Live = []ascAudioConfig{
		{Codec: "aac", Channels: 2, Settings: map[string]any{"bitrate": float64(96)}},
	}
	require.ErrorContains(t, tracksCompatible(base, &diffAudioBitrate), "bitrate exceeds")

	diffVod := *base
	diffVod.AudioConfigurations.Vod = nil
	require.ErrorContains(t, tracksCompatible(base, &diffVod), "vod audio track count mismatch")

	// Fractional FPS and VOD audio summary formatting
	require.Contains(t, summarizeASCConfig(base, false), "1 vod audio")
	require.Contains(t, formatASCTrackDetails(base), "1920x1080@30000/1001 h264 6000kbps")
}

func TestTracksCompatible(t *testing.T) {
	makeResp := func(video []ascEncoderConfig, liveAudio []ascAudioConfig) *ascResponse {
		return &ascResponse{
			EncoderConfigurations: video,
			AudioConfigurations: ascAudioConfigurations{
				Live: liveAudio,
			},
		}
	}

	baseVideo := []ascEncoderConfig{
		{
			Type:      "obs_nvenc_h264_tex",
			Width:     1920,
			Height:    1080,
			Framerate: ascFramerate{Numerator: 60, Denominator: 1},
			Settings:  map[string]any{"bitrate": float64(6000)},
		},
		{
			Type:      "obs_nvenc_h264_tex",
			Width:     1280,
			Height:    720,
			Framerate: ascFramerate{Numerator: 60, Denominator: 1},
			Settings:  map[string]any{"bitrate": float64(2500)},
		},
	}
	baseAudio := []ascAudioConfig{
		{Codec: "aac", Channels: 2, Settings: map[string]any{"bitrate": float64(160)}},
	}

	t.Run("identical ladders are compatible", func(t *testing.T) {
		require.NoError(t, tracksCompatible(makeResp(baseVideo, baseAudio), makeResp(baseVideo, baseAudio)))
	})

	t.Run("different encoder name for same codec is compatible", func(t *testing.T) {
		secVideo := append([]ascEncoderConfig(nil), baseVideo...)
		secVideo[0].Type = "obs_x264"
		require.NoError(t, tracksCompatible(makeResp(baseVideo, baseAudio), makeResp(secVideo, baseAudio)))
	})

	t.Run("codec mismatch HEVC vs H264 fails", func(t *testing.T) {
		hevcVideo := append([]ascEncoderConfig(nil), baseVideo...)
		hevcVideo[0].Type = "obs_nvenc_hevc_tex"
		err := tracksCompatible(makeResp(hevcVideo, baseAudio), makeResp(baseVideo, baseAudio))
		require.ErrorContains(t, err, "codec mismatch")
	})

	t.Run("resolution mismatch fails", func(t *testing.T) {
		resVideo := append([]ascEncoderConfig(nil), baseVideo...)
		resVideo[0].Width = 2560
		resVideo[0].Height = 1440
		err := tracksCompatible(makeResp(resVideo, baseAudio), makeResp(baseVideo, baseAudio))
		require.ErrorContains(t, err, "resolution mismatch")
	})

	t.Run("track count mismatch fails", func(t *testing.T) {
		err := tracksCompatible(makeResp(baseVideo, baseAudio), makeResp(baseVideo[:1], baseAudio))
		require.ErrorContains(t, err, "track count mismatch")
	})

	t.Run("framerate mismatch fails", func(t *testing.T) {
		fpsVideo := append([]ascEncoderConfig(nil), baseVideo...)
		fpsVideo[0].Framerate = ascFramerate{Numerator: 30, Denominator: 1}
		err := tracksCompatible(makeResp(baseVideo, baseAudio), makeResp(fpsVideo, baseAudio))
		require.ErrorContains(t, err, "framerate mismatch")
	})

	t.Run("primary bitrate exceeding secondary limit fails", func(t *testing.T) {
		lowBitrate := append([]ascEncoderConfig(nil), baseVideo...)
		lowBitrate[0].Settings = map[string]any{"bitrate": float64(4500)}
		err := tracksCompatible(makeResp(baseVideo, baseAudio), makeResp(lowBitrate, baseAudio))
		require.ErrorContains(t, err, "bitrate exceeds")
	})

	t.Run("audio mismatch fails", func(t *testing.T) {
		monoAudio := []ascAudioConfig{
			{Codec: "aac", Channels: 1, Settings: map[string]any{"bitrate": float64(160)}},
		}
		err := tracksCompatible(makeResp(baseVideo, baseAudio), makeResp(baseVideo, monoAudio))
		require.ErrorContains(t, err, "channels mismatch")
	})
}

func TestBuildClientIngestEndpoints(t *testing.T) {
	t.Run("plain RTMP single segment path with auth", func(t *testing.T) {
		eps := buildClientIngestEndpoints(
			"stream.example.com:9995",
			"live",
			":1935",
			":1936",
			conf.EncryptionNo,
			"alice",
			"s3cr3t",
		)
		require.Equal(t, []ascIngestEndpoint{
			{
				Protocol:       "RTMP",
				URLTemplate:    "rtmp://stream.example.com:1935/{stream_key}?pass=s3cr3t&user=alice",
				Authentication: "live",
			},
			{
				Protocol:       "RTMPS",
				URLTemplate:    "rtmp://stream.example.com:1935/{stream_key}?pass=s3cr3t&user=alice",
				Authentication: "live",
			},
		}, eps)
	})

	t.Run("optional encryption multi segment path over IPv6", func(t *testing.T) {
		eps := buildClientIngestEndpoints(
			"[::1]:9995",
			"eb/main",
			":19350",
			":19360",
			conf.EncryptionOptional,
			"",
			"",
		)
		require.Equal(t, []ascIngestEndpoint{
			{
				Protocol:       "RTMPS",
				URLTemplate:    "rtmps://[::1]:19360/eb/{stream_key}",
				Authentication: "main",
			},
			{
				Protocol:       "RTMP",
				URLTemplate:    "rtmp://[::1]:19350/eb/{stream_key}",
				Authentication: "main",
			},
		}, eps)
	})

	t.Run("strict encryption", func(t *testing.T) {
		eps := buildClientIngestEndpoints(
			"127.0.0.1:9995",
			"live",
			":1935",
			":1936",
			conf.EncryptionStrict,
			"",
			"",
		)
		require.Equal(t, "RTMPS", eps[0].Protocol)
		require.Equal(t, "rtmps://127.0.0.1:1936/{stream_key}", eps[0].URLTemplate)
		require.Equal(t, "rtmps://127.0.0.1:1936/{stream_key}", eps[1].URLTemplate)
	})
}
