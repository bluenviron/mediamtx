package conf_test

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/logger"
)

func TestPathClone(t *testing.T) {
	original := &conf.Path{
		Name:                "example",
		RTSPTransport:       conf.RTSPTransport{new(gortsplib.ProtocolUDP)},
		SourceAnyPortEnable: new(true),
		RecordPath:          "/var/recordings",
	}

	clone := original.Clone()
	require.Equal(t, original, clone)
}

func TestIsValidPathName(t *testing.T) {
	for _, ca := range []struct {
		name   string
		path   string
		errMsg string
	}{
		{
			name: "valid nested path",
			path: "group/cam1",
		},
		{
			name: "valid dots inside segment",
			path: "cam.v1/main",
		},
		{
			name:   "parent directory",
			path:   "../cam1",
			errMsg: "can't contain dot path segments",
		},
		{
			name:   "embedded parent directory",
			path:   "group/../cam1",
			errMsg: "can't contain dot path segments",
		},
		{
			name:   "current directory",
			path:   "./cam1",
			errMsg: "can't contain dot path segments",
		},
		{
			name:   "consecutive slashes",
			path:   "tenant//camera",
			errMsg: "can't contain consecutive slashes",
		},
		{
			name:   "many consecutive slashes",
			path:   "a///b",
			errMsg: "can't contain consecutive slashes",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			err := conf.IsValidPathName(ca.path)
			if ca.errMsg != "" {
				require.EqualError(t, err, ca.errMsg)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestRecordPathTimeZoneWarning(t *testing.T) {
	for _, ca := range []struct {
		name       string
		record     string
		recordPath string
		warn       bool
	}{
		{
			"without %z",
			"yes",
			"./recordings/%path/%Y-%m-%d_%H-%M-%S-%f",
			true,
		},
		{
			"with %sourceID and without %z",
			"yes",
			"./recordings/%path/%sourceID/%Y-%m-%d_%H-%M-%S-%f",
			true,
		},
		{
			"with %z",
			"yes",
			"./recordings/%path/%Y-%m-%d_%H-%M-%S-%f_%z",
			false,
		},
		{
			"unix epoch",
			"yes",
			"./recordings/%path/%s.%f",
			false,
		},
		{
			"recording disabled",
			"no",
			"./recordings/%path/%Y-%m-%d_%H-%M-%S-%f",
			false,
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			tmpf := createTempFile(t, []byte(
				"paths:\n"+
					"  test:\n"+
					"    record: "+ca.record+"\n"+
					"    recordPath: "+ca.recordPath+"\n"))

			l := &warningRecorder{}
			_, _, err := conf.Load(tmpf, nil, l)
			require.NoError(t, err)

			if ca.warn {
				require.Len(t, l.messages, 1)
				require.Contains(t, l.messages[0], "path 'test'")
				require.Contains(t, l.messages[0], "%z")
			} else {
				require.Empty(t, l.messages)
			}
		})
	}
}

type warningRecorder struct {
	messages []string
}

// Log implements logger.Writer.
func (w *warningRecorder) Log(level logger.Level, format string, args ...any) {
	if level == logger.Warn {
		w.messages = append(w.messages, fmt.Sprintf(format, args...))
	}
}

func TestPathDeprecatedAliasesApplyRegardlessOfSource(t *testing.T) {
	tmpf := createTempFile(t, []byte("pathDefaults:\n"+
		"  rtspTransport: udp\n"+
		"  rtspAnyPort: true\n"+
		"  sourceProtocol: tcp\n"+
		"  sourceAnyPortEnable: false\n"+
		"paths:\n"+
		"  stream:\n"+
		"    source: srt://localhost:9000\n"+
		"    disablePublisherOverride: true\n"+
		"    rpiCameraProfile: high\n"+
		"    rpiCameraLevel: '4.2'\n"+
		"    rpiCameraJPEGQuality: 75\n"))

	cfg, _, err := conf.Load(tmpf, nil, nil)
	require.NoError(t, err)
	pconf := cfg.Paths["stream"]
	require.Equal(t, conf.RTSPTransport{Protocol: new(gortsplib.ProtocolTCP)}, pconf.RTSPTransport)
	require.False(t, pconf.RTSPAnyPort)
	require.False(t, pconf.OverridePublisher)
	require.Equal(t, new("high"), pconf.RPICameraHardwareH264Profile)
	require.Equal(t, new("4.2"), pconf.RPICameraHardwareH264Level)
	require.Equal(t, uint64(75), pconf.RPICameraMJPEGQuality)
}

func TestPathDeprecationWarnings(t *testing.T) {
	for _, ca := range []struct {
		name     string
		cfg      string
		warnings []string
	}{
		{
			"defaults without paths",
			"pathDefaults:\n" +
				"  source: unix+rtp:///tmp/stream.sock\n" +
				"  sourceProtocol: tcp\n" +
				"  sourceAnyPortEnable: false\n",
			[]string{"source 'unix+rtp'", "parameter 'sourceProtocol'", "parameter 'sourceAnyPortEnable'"},
		},
		{
			"inherited settings warn only once",
			"pathDefaults:\n" +
				"  sourceProtocol: tcp\n" +
				"paths:\n" +
				"  camera:\n" +
				"    source: rtsp://localhost/stream\n" +
				"  publisher:\n",
			[]string{"parameter 'sourceProtocol'"},
		},
		{
			"inherited legacy HLS source warns only once",
			"pathDefaults:\n" +
				"  source: http://localhost/stream.m3u8\n" +
				"paths:\n" +
				"  stream1:\n" +
				"  stream2:\n",
			[]string{"source 'http'"},
		},
		{
			"legacy secure HLS source",
			"paths:\n" +
				"  stream:\n" +
				"    source: https://localhost/stream.m3u8\n",
			[]string{"source 'https'"},
		},
		{
			"current HLS sources",
			"paths:\n" +
				"  stream1:\n" +
				"    source: hls://localhost/stream.m3u8\n" +
				"  stream2:\n" +
				"    source: hlss://localhost/stream.m3u8\n",
			nil,
		},
		{
			"publisher with RTSP and camera settings",
			"paths:\n" +
				"  publisher:\n" +
				"    sourceProtocol: tcp\n" +
				"    sourceAnyPortEnable: false\n" +
				"    rpiCameraProfile: high\n",
			[]string{"parameter 'sourceProtocol'", "parameter 'sourceAnyPortEnable'", "parameter 'rpiCameraProfile'"},
		},
		{
			"non-publisher with publisher settings",
			"paths:\n" +
				"  camera:\n" +
				"    source: rtsp://localhost/stream\n" +
				"    disablePublisherOverride: false\n",
			[]string{"parameter 'disablePublisherOverride'"},
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			l := &warningRecorder{}
			_, _, err := conf.Load(createTempFile(t, []byte(ca.cfg)), nil, l)
			require.NoError(t, err)
			require.Len(t, l.messages, len(ca.warnings))
			for i, warning := range ca.warnings {
				require.Contains(t, l.messages[i], warning+" is deprecated")
			}
		})
	}
}

func TestConfFixedWidthPathOverrides(t *testing.T) {
	for _, ca := range []struct {
		env   string
		value string
		err   string
	}{
		{"RTSPUDPSOURCEPORTRANGE", "", "'rtspUDPSourcePortRange' must contain exactly two ports"},
		{"RTSPUDPSOURCEPORTRANGE", "32768,4294967296", "'rtspUDPSourcePortRange' ports must be between 1 and 65535"},
		{"RTSPUDPREADBUFFERSIZE", "2147483648", "'rtspUDPReadBufferSize' must be at most 2147483647"},
		{"MPEGTSUDPREADBUFFERSIZE", "2147483648", "'mpegtsUDPReadBufferSize' must be at most 2147483647"},
		{"RTPUDPREADBUFFERSIZE", "2147483648", "'rtpUDPReadBufferSize' must be at most 2147483647"},
	} {
		t.Run(ca.env+"/"+ca.value, func(t *testing.T) {
			t.Setenv("MTX_PATHS_CAM_"+ca.env, ca.value)
			_, _, err := conf.Load("", nil, nil)
			require.ErrorContains(t, err, ca.err)
		})
	}
}

func TestFixedWidthRPICameraIntegerBounds(t *testing.T) {
	for _, field := range []string{
		"rpiCameraCamID",
		"rpiCameraWidth",
		"rpiCameraHeight",
		"rpiCameraShutter",
		"rpiCameraFlickerPeriod",
		"rpiCameraIDRPeriod",
		"rpiCameraBitrate",
	} {
		t.Run(field, func(t *testing.T) {
			t.Setenv("MTX_PATHDEFAULTS_"+strings.ToUpper(field), "2147483648")
			_, _, err := conf.Load("", nil, nil)
			require.ErrorContains(t, err, "'"+field+"' must not exceed 2147483647")
		})
	}

	for _, field := range []string{"rpiCameraMJPEGQuality", "rpiCameraJPEGQuality"} {
		t.Run(field, func(t *testing.T) {
			t.Setenv("MTX_PATHDEFAULTS_"+strings.ToUpper(field), "101")
			_, _, err := conf.Load("", nil, nil)
			require.ErrorContains(t, err, "'"+field+"' must be between 0 and 100")
		})
	}

	t.Run("software bitrate overflow", func(t *testing.T) {
		t.Setenv("MTX_PATHDEFAULTS_RPICAMERACODEC", "softwareH264")
		t.Setenv("MTX_PATHDEFAULTS_RPICAMERABITRATE", "1789569636")
		_, _, err := conf.Load("", nil, nil)
		require.ErrorContains(t, err, "'rpiCameraBitrate' is too large for the software H264 encoder")
	})
}

func TestFixedWidthRPICameraSecondary(t *testing.T) {
	cfg, _, err := conf.Load(createTempFile(t, []byte(`paths:
  primary:
    source: rpiCamera
  secondary:
    source: rpiCamera
    rpiCameraSecondary: true
    rpiCameraCodec: mjpeg
    rpiCameraWidth: 2040
    rpiCameraHeight: 1080
    rpiCameraIDRPeriod: 2147483647
    rpiCameraBitrate: 2147483647
    rpiCameraMJPEGQuality: 60
    rpiCameraJPEGQuality: 100
`)), nil, nil)
	require.NoError(t, err)

	primary := cfg.Paths["primary"]
	require.Equal(t, uint64(2040), primary.RPICameraSecondaryWidth)
	require.Equal(t, uint64(1080), primary.RPICameraSecondaryHeight)
	require.Equal(t, uint64(math.MaxInt32), primary.RPICameraSecondaryIDRPeriod)
	require.Equal(t, uint64(math.MaxInt32), primary.RPICameraSecondaryBitrate)
	require.Equal(t, uint64(100), primary.RPICameraSecondaryMJPEGQuality)
	require.Equal(t, "primary", cfg.Paths["secondary"].RPICameraPrimaryName)
}
