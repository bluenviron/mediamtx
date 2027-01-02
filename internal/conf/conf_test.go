package conf_test

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/nacl/secretbox"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/conf/jsonwrapper"
	"github.com/bluenviron/mediamtx/internal/logger"
)

func mustParseCIDR(v string) conf.IPNetwork {
	_, ne, err := net.ParseCIDR(v)
	if err != nil {
		panic(err)
	}
	if ipv4 := ne.IP.To4(); ipv4 != nil {
		return conf.IPNetwork{IP: ipv4, Mask: ne.Mask[len(ne.Mask)-4:]}
	}
	return conf.IPNetwork(*ne)
}

func defaultAuthInternalUsers() []conf.AuthInternalUser {
	return []conf.AuthInternalUser{
		{
			User: "any",
			IPs:  conf.IPNetworks{},
			Permissions: []conf.AuthInternalUserPermission{
				{Action: conf.AuthActionPublish},
				{Action: conf.AuthActionRead},
				{Action: conf.AuthActionPlayback},
			},
		},
		{
			User: "any",
			IPs:  conf.IPNetworks{mustParseCIDR("127.0.0.1/32"), mustParseCIDR("::1/128")},
			Permissions: []conf.AuthInternalUserPermission{
				{Action: conf.AuthActionAPI},
				{Action: conf.AuthActionMetrics},
				{Action: conf.AuthActionPprof},
			},
		},
	}
}

func createTempFile(t *testing.T, byts []byte) string {
	t.Helper()

	tmpf, err := os.CreateTemp(t.TempDir(), "rtsp-")
	require.NoError(t, err)
	defer tmpf.Close()

	_, err = tmpf.Write(byts)
	require.NoError(t, err)

	return tmpf.Name()
}

func TestConfFromFile(t *testing.T) {
	t.Run("explicit path config", func(t *testing.T) {
		tmpf := createTempFile(t, []byte("logLevel: debug\n"+
			"logStructured: true\n"+
			"logStructuredSeparateTags: true\n"+
			"paths:\n"+
			"  cam1:\n"+
			"    runOnDemandStartTimeout: 5s\n"))

		cfg, confPath, err := conf.Load(tmpf, nil, nil)
		require.NoError(t, err)
		require.Equal(t, tmpf, confPath)

		require.Equal(t, conf.LogLevel(logger.Debug), cfg.LogLevel)
		require.True(t, cfg.LogStructured)
		require.True(t, cfg.LogStructuredSeparateTags)

		pa, ok := cfg.Paths["cam1"]
		require.Equal(t, true, ok)
		require.Equal(t, &conf.Path{
			Name:                       "cam1",
			Source:                     "publisher",
			SourceOnDemandStartTimeout: 10 * conf.Duration(time.Second),
			SourceOnDemandCloseAfter:   10 * conf.Duration(time.Second),
			OverridePublisher:          true,
			Forward:                    conf.Forward{},
			AlwaysAvailableTracks:      []conf.AlwaysAvailableTrack{},
			AlwaysAvailableRecorded:    true,
			RecordPath:                 "./recordings/%path/%Y-%m-%d_%H-%M-%S-%f_%z",
			RecordFormat:               conf.RecordFormatFMP4,
			RecordPartDuration:         conf.Duration(1 * time.Second),
			RecordMaxPartSize:          50 * 1024 * 1024,
			RecordSegmentDuration:      3600000000000,
			RecordDeleteAfter:          86400000000000,
			RTSPUDPSourcePortRange:     []uint64{32768, 60999},
			MoQTransport:               conf.MoQTransportQUIC,
			WHEPSTUNGatherTimeout:      5 * conf.Duration(time.Second),
			WHEPHandshakeTimeout:       10 * conf.Duration(time.Second),
			WHEPTrackGatherTimeout:     2 * conf.Duration(time.Second),
			RPICameraWidth:             1920,
			RPICameraHeight:            1080,
			RPICameraContrast:          1,
			RPICameraSaturation:        1,
			RPICameraSharpness:         1,
			RPICameraExposure:          "normal",
			RPICameraAWB:               "auto",
			RPICameraAWBGains:          []float64{0, 0},
			RPICameraDenoise:           "off",
			RPICameraMetering:          "centre",
			RPICameraFPS:               30,
			RPICameraAfMode:            "continuous",
			RPICameraAfRange:           "normal",
			RPICameraAfSpeed:           "normal",
			RPICameraTextOverlay:       "%Y-%m-%d %H:%M:%S - MediaMTX",
			RPICameraCodec:             "auto",
			RPICameraIDRPeriod:         60,
			RPICameraBitrate:           5000000,
			RPICameraH264Profile:       "auto",
			RPICameraH264Level:         "4.1",
			RPICameraMJPEGQuality:      60,
			RunOnDemandStartTimeout:    5 * conf.Duration(time.Second),
			RunOnDemandCloseAfter:      10 * conf.Duration(time.Second),
		}, pa)
	})

	t.Run("empty file", func(t *testing.T) {
		tmpf := createTempFile(t, []byte(``))

		cfg, _, err := conf.Load(tmpf, nil, nil)
		require.NoError(t, err)
		require.False(t, cfg.LogStructuredSeparateTags)
	})

	t.Run("paths key without entries", func(t *testing.T) {
		tmpf := createTempFile(t, []byte(`paths:`))

		_, _, err := conf.Load(tmpf, nil, nil)
		require.NoError(t, err)
	})

	t.Run("single empty path entry", func(t *testing.T) {
		tmpf := createTempFile(t, []byte(
			"paths:\n"+
				"  mypath:\n"))

		_, _, err := conf.Load(tmpf, nil, nil)
		require.NoError(t, err)
	})

	for _, ca := range []struct {
		name   string
		source string
	}{
		{
			name:   "rtmp with placeholders",
			source: "rtmp://$G1:$G2/live?token=$G3",
		},
		{
			name:   "hlss with placeholders",
			source: "hlss://$G1/$G2/index.m3u8",
		},
		{
			name:   "srt with placeholders",
			source: "srt://$G1:$G2?streamid=$G3",
		},
		{
			name:   "whep with placeholders",
			source: "whep://$G1:$G2/$G3",
		},
		{
			name:   "wheps with placeholders",
			source: "wheps://$G1:$G2/$G3",
		},
		{
			name:   "moqt with placeholders",
			source: "moqt://$G1:$G2/$G3",
		},
		{
			name:   "udp with placeholders",
			source: "udp://$G1:$G2",
		},
		{
			name:   "udp mpegts with placeholders",
			source: "udp+mpegts://$G1:$G2",
		},
		{
			name:   "udp rtp with placeholders",
			source: "udp+rtp://$G1:$G2",
		},
		{
			name:   "rtsp with username and password",
			source: "rtsp://user:pass@localhost/stream",
		},
		{
			name:   "rtsp with username and empty password",
			source: "rtsp://user:@localhost/stream",
		},
		{
			name:   "rtsps with username and empty password",
			source: "rtsps://user:@localhost/stream",
		},
		{
			name:   "rtsp with empty username and empty password",
			source: "rtsp://@localhost/stream",
		},
		{
			name:   "rtmp with username and empty password",
			source: "rtmp://user:@localhost/stream",
		},
		{
			name:   "http with username and empty password",
			source: "http://user:@localhost/stream.m3u8",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			cfg := "paths:\n" +
				"  test:\n" +
				"    rtpSDP: abc\n" +
				"    source: " + ca.source + "\n"

			tmpf := createTempFile(t, []byte(cfg))
			_, _, err := conf.Load(tmpf, nil, nil)
			require.NoError(t, err)
		})
	}
}

func TestAdminAllowOriginsDeprecation(t *testing.T) {
	for _, name := range []string{"apiAllowOrigins", "metricsAllowOrigins", "pprofAllowOrigins"} {
		t.Run(name, func(t *testing.T) {
			envKey := "MTX_" + strings.ToUpper(name)
			for _, prefix := range []string{"RTSP_", "MTX_"} {
				for _, key := range []string{name, strings.TrimSuffix(name, "s")} {
					envName := prefix + strings.ToUpper(key)
					t.Setenv(envName, "")
					require.NoError(t, os.Unsetenv(envName))
				}
			}

			for _, ca := range []struct {
				name    string
				value   string
				fromEnv bool
				warn    bool
			}{
				{name: "unset"},
				{name: "empty", value: "[]"},
				{name: "empty-env", value: "[]", fromEnv: true},
				{name: "non-empty", value: `["https://example.com"]`, warn: true},
			} {
				t.Run(ca.name, func(t *testing.T) {
					var config string
					if ca.fromEnv {
						t.Setenv(envKey, "")
					} else if ca.value != "" {
						config = name + ": " + ca.value + "\n"
					}

					l := &warningRecorder{}
					cfg, _, err := conf.Load(createTempFile(t, []byte(config)), nil, l)
					require.NoError(t, err)

					if ca.warn {
						require.Len(t, l.messages, 1)
						require.Contains(t, l.messages[0], "parameter '"+name+"' is deprecated")
					} else {
						require.Empty(t, l.messages)
					}

					snapshot, err := json.Marshal(cfg.Global())
					require.NoError(t, err)
					if ca.value == "" {
						require.NotContains(t, string(snapshot), `"`+name+`":`)
					} else {
						require.Contains(t, string(snapshot), `"`+name+`":`+ca.value)
					}

					const changed = `["https://changed.example.com"]`
					var patch conf.OptionalGlobal
					err = json.Unmarshal([]byte(`{"`+name+`":`+changed+`}`), &patch)
					require.NoError(t, err)
					require.NoError(t, cfg.PatchGlobal(&patch))

					err = json.Unmarshal(snapshot, &patch)
					require.NoError(t, err)
					require.NoError(t, cfg.PatchGlobal(&patch))

					expected := ca.value
					if expected == "" {
						expected = changed
					}
					serialized, err := json.Marshal(cfg.Global())
					require.NoError(t, err)
					require.Contains(t, string(serialized), `"`+name+`":`+expected)
				})
			}
		})
	}
}

func TestConfFromFileAndEnv(t *testing.T) {
	// global parameter
	t.Setenv("RTSP_PROTOCOLS", "tcp")

	// path parameter
	t.Setenv("MTX_PATHS_CAM1_SOURCE", "rtsp://testing")

	// deprecated global parameter
	t.Setenv("MTX_RTMPDISABLE", "yes")

	// deprecated path parameter
	t.Setenv("MTX_PATHS_CAM2_DISABLEPUBLISHEROVERRIDE", "yes")

	tmpf := createTempFile(t, []byte("{}"))

	cfg, confPath, err := conf.Load(tmpf, nil, nil)
	require.NoError(t, err)
	require.Equal(t, tmpf, confPath)

	require.Equal(t, conf.RTSPTransports{gortsplib.ProtocolTCP: {}}, cfg.RTSPTransports)
	require.Equal(t, false, cfg.RTMP)

	pa, ok := cfg.Paths["cam1"]
	require.Equal(t, true, ok)
	require.Equal(t, "rtsp://testing", pa.Source)

	pa, ok = cfg.Paths["cam2"]
	require.Equal(t, true, ok)
	require.Equal(t, false, pa.OverridePublisher)
}

func TestConfFromEnv(t *testing.T) {
	t.Run("path source", func(t *testing.T) {
		t.Setenv("MTX_PATHS_CAM1_SOURCE", "rtsp://testing")

		cfg, confPath, err := conf.Load("", nil, nil)
		require.NoError(t, err)
		require.Equal(t, "", confPath)

		pa, ok := cfg.Paths["cam1"]
		require.Equal(t, true, ok)
		require.Equal(t, "rtsp://testing", pa.Source)
	})

	t.Run("override null path", func(t *testing.T) {
		t.Setenv("MTX_PATHS_CAM_SOURCE", "rtsp://testing")
		file := createTempFile(t, []byte("paths:\n  cam: null\n"))

		cfg, _, err := conf.Load(file, nil, nil)
		require.NoError(t, err)
		require.Equal(t, "rtsp://testing", cfg.Paths["cam"].Source)
	})

	t.Run("ignore non-exact keys for scalar decoders", func(t *testing.T) {
		t.Setenv("MTX_PROTOCOLS_EXTRA", "tcp")
		t.Setenv("MTX_PATHS_CAM_SOURCEONDEMANDSTARTTIMEOUT_EXTRA", "1s")
		t.Setenv("MTX_PATHS_CAM_RUNONDEMANDSTARTTIMEOUT", "2s")
		file := createTempFile(t, []byte("pathDefaults:\n  sourceOnDemandStartTimeout: 3s\n"))

		cfg, _, err := conf.Load(file, nil, nil)
		require.NoError(t, err)
		require.Nil(t, cfg.Protocols)
		require.Equal(t, conf.Duration(3*time.Second), cfg.Paths["cam"].SourceOnDemandStartTimeout)
		require.Equal(t, conf.Duration(2*time.Second), cfg.Paths["cam"].RunOnDemandStartTimeout)
	})

	t.Run("empty auth internal user ips", func(t *testing.T) {
		t.Setenv("MTX_AUTHINTERNALUSERS_0_IPS", "")

		cfg, confPath, err := conf.Load("", nil, nil)
		require.NoError(t, err)
		require.Equal(t, "", confPath)

		require.Len(t, cfg.AuthInternalUsers, len(defaultAuthInternalUsers()))
		require.Empty(t, cfg.AuthInternalUsers[0].IPs)
		require.Equal(t, defaultAuthInternalUsers()[0].Permissions, cfg.AuthInternalUsers[0].Permissions)
	})

	t.Run("empty log destinations", func(t *testing.T) {
		t.Setenv("MTX_LOGDESTINATIONS", "")

		cfg, confPath, err := conf.Load("", nil, nil)
		require.NoError(t, err)
		require.Equal(t, "", confPath)

		require.Empty(t, cfg.LogDestinations)
	})

	t.Run("empty rtsp transports", func(t *testing.T) {
		t.Setenv("MTX_RTSPTRANSPORTS", "")

		cfg, confPath, err := conf.Load("", nil, nil)
		require.NoError(t, err)
		require.Equal(t, "", confPath)

		require.Empty(t, cfg.RTSPTransports)
	})

	t.Run("empty rtsp auth methods", func(t *testing.T) {
		t.Setenv("MTX_RTSP", "no")
		t.Setenv("MTX_RTSPAUTHMETHODS", "")

		cfg, confPath, err := conf.Load("", nil, nil)
		require.NoError(t, err)
		require.Equal(t, "", confPath)

		require.False(t, cfg.RTSP)
		require.Empty(t, cfg.RTSPAuthMethods)
	})
}

func TestConfUDPMaxPayloadSizeFromEnv(t *testing.T) {
	for _, ca := range []struct {
		value uint64
		err   string
	}{
		{0, "'udpMaxPayloadSize' must be at least 256"},
		{255, "'udpMaxPayloadSize' must be at least 256"},
		{256, ""},
		{1472, ""},
		{1473, "'udpMaxPayloadSize' must be at most 1472"},
	} {
		value := fmt.Sprint(ca.value)
		t.Run(value, func(t *testing.T) {
			t.Setenv("MTX_UDPMAXPAYLOADSIZE", value)
			cfg, _, err := conf.Load("", nil, nil)
			if ca.err != "" {
				require.EqualError(t, err, ca.err)
			} else {
				require.NoError(t, err)
				require.Equal(t, ca.value, cfg.UDPMaxPayloadSize)
			}
		})
	}
}

func TestConfAlwaysAvailableTracksFromEnv(t *testing.T) {
	for _, codec := range []string{"MPEG4Audio", "G711", "LPCM"} {
		t.Run(codec, func(t *testing.T) {
			t.Setenv("MTX_PATHS_MYPATH_ALWAYSAVAILABLE", "yes")
			t.Setenv("MTX_PATHS_MYPATH_ALWAYSAVAILABLETRACKS_0_CODEC", codec)
			t.Setenv("MTX_PATHS_MYPATH_ALWAYSAVAILABLETRACKS_0_CHANNELCOUNT", "2")

			_, _, err := conf.Load("", nil, nil)
			require.EqualError(t, err, "sampleRate is mandatory for codec '"+codec+"'")
		})
	}
}

func TestConfAlwaysAvailableTracksFromFileAndEnv(t *testing.T) {
	t.Setenv("MTX_PATHS_MYPATH_ALWAYSAVAILABLETRACKS_0_SAMPLERATE", "8000")

	tmpf := createTempFile(t, []byte("paths:\n"+
		"  mypath:\n"+
		"    alwaysAvailable: yes\n"+
		"    alwaysAvailableTracks:\n"+
		"    - codec: LPCM\n"+
		"      channelCount: 2\n"))

	cfg, _, err := conf.Load(tmpf, nil, nil)
	require.NoError(t, err)
	require.Equal(t, uint64(8000), cfg.Paths["mypath"].AlwaysAvailableTracks[0].SampleRate)
}

func TestConfEncryption(t *testing.T) {
	key := "testing123testin"
	plaintext := "paths:\n" +
		"  path1:\n" +
		"  path2:\n"

	encryptedConf := func() string {
		var secretKey [32]byte
		copy(secretKey[:], key)

		var nonce [24]byte
		_, err := io.ReadFull(rand.Reader, nonce[:])
		require.NoError(t, err)

		encrypted := secretbox.Seal(nonce[:], []byte(plaintext), &nonce, &secretKey)
		return base64.StdEncoding.EncodeToString(encrypted)
	}()

	t.Setenv("RTSP_CONFKEY", key)

	tmpf := createTempFile(t, []byte(encryptedConf))

	cfg, confPath, err := conf.Load(tmpf, nil, nil)
	require.NoError(t, err)
	require.Equal(t, tmpf, confPath)

	_, ok := cfg.Paths["path1"]
	require.Equal(t, true, ok)

	_, ok = cfg.Paths["path2"]
	require.Equal(t, true, ok)
}

func TestConfDeprecatedAuth(t *testing.T) {
	tmpf := createTempFile(t, []byte(
		"pathDefaults:\n"+
			"  readPass: mypass\n"+
			"paths:\n"+
			"  cam:\n"+
			"    readUser: myuser\n"))

	cfg, _, err := conf.Load(tmpf, nil, nil)
	require.NoError(t, err)

	require.Equal(t, conf.AuthMethodInternal, cfg.AuthMethod)
	require.True(t, cfg.HasDeprecatedCredentials)
	require.Equal(t, defaultAuthInternalUsers(), cfg.AuthInternalUsers)

	require.Equal(t, new(conf.HashableCredential("myuser")), cfg.Paths["cam"].ReadUser)
	require.Equal(t, new(conf.HashableCredential("mypass")), cfg.Paths["cam"].ReadPass)
	require.Nil(t, cfg.Paths["cam"].ReadIPs)
}

func TestConfDeprecatedAuthWithEnvUser(t *testing.T) {
	t.Setenv("MTX_AUTHINTERNALUSERS_0_USER", "myuser")

	tmpf := createTempFile(t, []byte(
		"paths:\n"+
			"  cam:\n"+
			"    readUser: myuser\n"+
			"    readPass: mypass\n"))

	_, _, err := conf.Load(tmpf, nil, nil)
	require.EqualError(t, err, "authInternalUsers and legacy credentials "+
		"(publishUser, publishPass, publishIPs, readUser, readPass, readIPs) cannot be used together")
}

func TestConfDeprecatedAuthWithExplicitDefaults(t *testing.T) {
	legacy := "paths:\n" +
		"  cam:\n" +
		"    readUser: myuser\n" +
		"    readPass: mypass\n"

	cfg, _, err := conf.Load(createTempFile(t, []byte(
		"authInternalUsers:\n"+
			"  - user: any\n"+
			"    ips: []\n"+
			"    permissions:\n"+
			"      - action: publish\n"+
			"      - action: read\n"+
			"      - action: playback\n"+
			"  - user: any\n"+
			"    ips: [\"127.0.0.1\", \"::1\"]\n"+
			"    permissions:\n"+
			"      - action: api\n"+
			"      - action: metrics\n"+
			"      - action: pprof\n"+
			legacy)), nil, nil)
	require.NoError(t, err)

	require.True(t, cfg.HasDeprecatedCredentials)
	require.Equal(t, defaultAuthInternalUsers(), cfg.AuthInternalUsers)
}

func TestConfDeprecatedAuthWithExternalMethod(t *testing.T) {
	for _, ca := range []struct {
		name   string
		config string
		method conf.AuthMethod
	}{
		{
			"http",
			"authMethod: http\n" +
				"authHTTPAddress: http://localhost:9000\n" +
				"paths:\n  cam:\n    readUser: any\n    readPass: mypass\n",
			conf.AuthMethodHTTP,
		},
		{
			"jwt",
			"authMethod: jwt\n" +
				"authJWTJWKS: http://localhost:9000\n" +
				"pathDefaults:\n  readIPs: [127.0.0.1]\n  publishIPs: []\n",
			conf.AuthMethodJWT,
		},
		{
			"externalAuthenticationURL",
			"authMethod: internal\n" +
				"externalAuthenticationURL: http://localhost:9000\n" +
				"paths:\n  cam:\n    readUser: myuser\n    readPass: mypass\n",
			conf.AuthMethodHTTP,
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			tmpf := createTempFile(t, []byte(ca.config))
			cfg, _, err := conf.Load(tmpf, nil, nil)
			require.NoError(t, err)
			require.Equal(t, ca.method, cfg.AuthMethod)
			require.True(t, cfg.HasDeprecatedCredentials)
		})
	}
}

func TestConfSwitchToExternalAuthWithDeprecatedCredentials(t *testing.T) {
	cfg, _, err := conf.Load(createTempFile(t, []byte("pathDefaults:\n  readIPs: [127.0.0.1]\n")), nil, nil)
	require.NoError(t, err)
	require.Equal(t, conf.AuthMethodInternal, cfg.AuthMethod)
	readIPs := cfg.PathDefaults.ReadIPs
	require.NotNil(t, readIPs)

	var patch conf.OptionalGlobal
	require.NoError(t, json.Unmarshal([]byte(`{"authMethod":"http","authHTTPAddress":"http://localhost:9000"}`), &patch))
	require.NoError(t, cfg.PatchGlobal(&patch))
	require.Equal(t, conf.AuthMethodHTTP, cfg.AuthMethod)
	require.Equal(t, readIPs, cfg.PathDefaults.ReadIPs)
}

func TestConfRedactedInternalPassword(t *testing.T) {
	for _, ca := range []struct {
		method conf.AuthMethod
		config string
	}{
		{conf.AuthMethodInternal, ""},
		{conf.AuthMethodHTTP, "authHTTPAddress: http://localhost:9000\n"},
		{conf.AuthMethodJWT, "authJWTJWKS: http://localhost:9000\n"},
	} {
		t.Run(string(ca.method), func(t *testing.T) {
			tmpf := createTempFile(t, []byte("authMethod: "+string(ca.method)+"\n"+ca.config+
				"authInternalUsers:\n  - user: test\n    pass: <redacted>\n"))
			_, _, err := conf.Load(tmpf, nil, nil)
			require.ErrorContains(t, err, `'pass' cannot be "<redacted>"`)
		})
	}
}

func TestConfDeprecatedWebRTCICEServersIPv6(t *testing.T) {
	tmpf := createTempFile(t, []byte(
		"webrtcICEServers:\n"+
			"- \"turn:myuser:mypass:[2001:db8::1]:3478?transport=tcp\"\n"))

	cfg, _, err := conf.Load(tmpf, nil, nil)
	require.NoError(t, err)

	require.Equal(t, []conf.WebRTCICEServer{{
		URL:      "turn:[2001:db8::1]:3478?transport=tcp",
		Username: "myuser",
		Password: "mypass",
	}}, cfg.WebRTCICEServers2Computed)
	require.Empty(t, cfg.WebRTCICEServers2)
}

func TestConfErrors(t *testing.T) {
	for _, ca := range []struct {
		name string
		cfg  string
		err  string
	}{
		{
			"duplicate parameter",
			"paths:\n" +
				"paths:\n",
			"[2:1] mapping key \"paths\" already defined at [1:1]\n   1 |  null\n>  2 | paths:\n       ^\n",
		},
		{
			"non existent parameter",
			`invalid: param`,
			"json: unknown field \"invalid\"",
		},
		{
			"invalid readTimeout",
			"readTimeout: 0s\n",
			"'readTimeout' must be greater than zero",
		},
		{
			"invalid writeTimeout",
			"writeTimeout: 0s\n",
			"'writeTimeout' must be greater than zero",
		},
		{
			"invalid writeQueueSize 1",
			"writeQueueSize: 0\n",
			"'writeQueueSize' must be greater than zero",
		},
		{
			"invalid writeQueueSize 2",
			"writeQueueSize: 1001\n",
			"'writeQueueSize' must be a power of two",
		},
		{
			"oversized writeQueueSize",
			"writeQueueSize: 2097152\n",
			"'writeQueueSize' must be at most 1048576",
		},
		{
			"oversized readBufferCount",
			"readBufferCount: 2097152\n",
			"'writeQueueSize' must be at most 1048576",
		},
		{
			"invalid udpMaxPayloadSize",
			"udpMaxPayloadSize: 5000\n",
			"'udpMaxPayloadSize' must be at most 1472",
		},
		{
			"invalid srtMinLatency",
			"srtMinLatency: 70s\n",
			"'srtMinLatency' must be between 0 and 65535ms",
		},
		{
			"invalid srtLossMaxTTL",
			"srtLossMaxTTL: 4294967296\n",
			"'srtLossMaxTTL' must be between 0 and 4294967295",
		},
		{
			"invalid ICE server",
			"webrtcICEServers: [testing]\n",
			"invalid ICE server: 'testing'",
		},
		{
			"legacy and modern ICE servers",
			"webrtcICEServers:\n" +
				"- stun:old.example.com:3478\n" +
				"webrtcICEServers2:\n" +
				"- url: stun:new.example.com:3478\n",
			"'webrtcICEServers' cannot be used together with 'webrtcICEServers2'",
		},
		{
			"non existent parameter in path",
			"paths:\n" +
				"  mypath:\n" +
				"    invalid: parameter\n",
			"json: unknown field \"invalid\"",
		},
		{
			"non existent parameter in auth",
			"authInternalUsers:\n" +
				"- users: test\n",
			"json: unknown field \"authInternalUsers[0].users\"",
		},
		{
			"invalid path name",
			"paths:\n" +
				"  '':\n" +
				"    source: publisher\n",
			"invalid path name '': cannot be empty",
		},
		{
			"RTSP source inherits a one-port range",
			"pathDefaults:\n  rtspUDPSourcePortRange: [32768]\n" +
				"paths:\n  cam:\n    source: rtsp://localhost/stream\n",
			"pathDefaults: 'rtspUDPSourcePortRange' must contain exactly two ports",
		},
		{
			"publisher with a three-port RTSP range",
			"paths:\n  cam:\n    source: publisher\n    rtspUDPSourcePortRange: [32768, 32769, 32770]\n",
			"'rtspUDPSourcePortRange' must contain exactly two ports",
		},
		{
			"RTSP source with an empty port range",
			"paths:\n  cam:\n    source: rtsp://localhost/stream\n    rtspUDPSourcePortRange: []\n",
			"'rtspUDPSourcePortRange' must contain exactly two ports",
		},
		{
			"RTSP source with a three-port range",
			"paths:\n  cam:\n    source: rtsp://localhost/stream\n    rtspUDPSourcePortRange: [32768, 32769, 32770]\n",
			"'rtspUDPSourcePortRange' must contain exactly two ports",
		},
		{
			"RTSP source with port zero",
			"paths:\n  cam:\n    source: rtsp://localhost/stream\n    rtspUDPSourcePortRange: [0, 32768]\n",
			"'rtspUDPSourcePortRange' ports must be between 1 and 65535",
		},
		{
			"RTSP source with a port above 65535",
			"paths:\n  cam:\n    source: rtsp://localhost/stream\n    rtspUDPSourcePortRange: [32768, 65536]\n",
			"'rtspUDPSourcePortRange' ports must be between 1 and 65535",
		},
		{
			"RTSP source with a reversed port range",
			"paths:\n  cam:\n    source: rtsp://localhost/stream\n    rtspUDPSourcePortRange: [60999, 32768]\n",
			"'rtspUDPSourcePortRange' start port must be less than end port",
		},
		{
			"RTSP source with equal port range endpoints",
			"paths:\n  cam:\n    source: rtsp://localhost/stream\n    rtspUDPSourcePortRange: [32768, 32768]\n",
			"'rtspUDPSourcePortRange' start port must be less than end port",
		},
		{
			"RTSP source with a valid port range",
			"paths:\n  cam:\n    source: rtsp://localhost/stream\n    rtspUDPSourcePortRange: [65534, 65535]\n",
			"",
		},
		{
			"publisher with invalid Raspberry Pi camera width",
			"paths:\n  cam:\n    source: publisher\n    rpiCameraWidth: 0\n",
			"invalid 'rpiCameraWidth' value",
		},
		{
			"double raspberry pi camera",
			"paths:\n" +
				"  cam1:\n" +
				"    source: rpiCamera\n" +
				"  cam2:\n" +
				"    source: rpiCamera\n",
			"'rpiCamera' with same camera ID 0 is used as source in two paths, 'cam1' and 'cam2'",
		},
		{
			"invalid rpi camera mjpeg width",
			"paths:\n" +
				"  cam:\n" +
				"    source: rpiCamera\n" +
				"    rpiCameraCodec: mjpeg\n" +
				"    rpiCameraWidth: 1921\n",
			"'rpiCameraWidth' must be a multiple of 8 and less than 2048 when using MJPEG",
		},
		{
			"invalid rpi camera mjpeg height",
			"paths:\n" +
				"  cam:\n" +
				"    source: rpiCamera\n" +
				"    rpiCameraCodec: mjpeg\n" +
				"    rpiCameraHeight: 2048\n",
			"'rpiCameraHeight' must be a multiple of 8 and less than 2048 when using MJPEG",
		},
		{
			"invalid srt publish passphrase",
			"paths:\n" +
				"  mypath:\n" +
				"    srtPublishPassphrase: a\n",
			`invalid 'srtPublishPassphrase': must be between 10 and 79 characters`,
		},
		{
			"invalid srt read passphrase",
			"paths:\n" +
				"  mypath:\n" +
				"    srtReadPassphrase: a\n",
			`invalid 'srtReadPassphrase': must be between 10 and 79 characters`,
		},
		{
			"srt publish passphrase with non-publisher source",
			"paths:\n  mypath:\n    source: rtsp://localhost/stream\n    srtPublishPassphrase: longenough\n",
			"'srtPublishPassphrase' can only be used when source is 'publisher'",
		},
		{
			"all_others aliases",
			"paths:\n" +
				"  all:\n" +
				"  all_others:\n",
			`all_others, all and '~^.*$' are aliases`,
		},
		{
			"all_others aliases",
			"paths:\n" +
				"  all_others:\n" +
				"  ~^.*$:\n",
			`all_others, all and '~^.*$' are aliases`,
		},
		{
			"jwt jwks empty",
			"authMethod: jwt\n" +
				"authJWTJWKS: \"\"\n" +
				"authJWTClaimKey: test",
			"'authJWTJWKS' is empty",
		},
		{
			"invalid jwt jwks url",
			"authMethod: jwt\n" +
				"authJWTJWKS: ftp://invalid\n" +
				"authJWTClaimKey: test",
			"'authJWTJWKS' must be a HTTP URL",
		},
		{
			"jwt claim key empty",
			"authMethod: jwt\n" +
				"authJWTJWKS: https://not-real.com\n" +
				"authJWTClaimKey: \"\"",
			"'authJWTClaimKey' is empty",
		},
		{
			"http auth address empty",
			"authMethod: http\n" +
				"authHTTPAddress: \"\"",
			"'authHTTPAddress' is empty",
		},
		{
			"invalid http auth address",
			"authMethod: http\n" +
				"authHTTPAddress: ftp://invalid",
			"'externalAuthenticationURL' must be a HTTP URL",
		},
		{
			"invalid rtsp auth methods",
			"rtspAuthMethods: []",
			"at least one 'rtspAuthMethods' must be provided",
		},
		{
			"rtsp digest with non-internal auth",
			"authMethod: http\n" +
				"authHTTPAddress: http://localhost:9000\n" +
				"rtspAuthMethods: [digest]\n",
			"when RTSP digest is enabled, the only supported auth method is 'internal'",
		},
		{
			"rtsp digest with hashed credentials",
			"rtspAuthMethods: [digest]\n" +
				"authInternalUsers:\n" +
				"- user: sha256:test\n" +
				"  pass: test\n" +
				"  permissions:\n" +
				"  - action: publish\n",
			"when RTSP digest is enabled, hashed credentials cannot be used",
		},
		{
			"deprecated rtsp digest with hashed credentials",
			"rtspAuthMethods: [basic]\n" +
				"authMethods: [digest]\n" +
				"authInternalUsers:\n" +
				"- user: sha256:test\n" +
				"  pass: test\n" +
				"  permissions:\n" +
				"  - action: publish\n",
			"when RTSP digest is enabled, hashed credentials cannot be used",
		},
		{
			"rtsp digest with hashed legacy credentials",
			"rtspAuthMethods: [digest]\n" +
				"pathDefaults:\n" +
				"  publishUser: publisher\n" +
				"  publishPass: sha256:test\n" +
				"paths:\n" +
				"  camera:\n",
			"when RTSP digest is enabled, hashed credentials cannot be used",
		},
		{
			"invalid fallback",
			"paths:\n" +
				"  my_path:\n" +
				"    fallback: invalid://invalid",
			`'fallback': not a valid RTSP URL`,
		},
		{
			"malformed fallback with userinfo",
			"paths:\n" +
				"  my_path:\n" +
				"    fallback: rtsp://user:pass%ZZ@localhost/other",
			`'fallback': not a valid RTSP URL`,
		},
		{
			"fallback with username",
			"paths:\n" +
				"  my_path:\n" +
				"    fallback: rtsp://user:pass@localhost/other",
			`'fallback': RTSP redirect URLs must not contain a username or password`,
		},
		{
			"invalid source redirect",
			"paths:\n" +
				"  my_path:\n" +
				"    source: redirect\n" +
				"    sourceRedirect: invalid://invalid",
			`'sourceRedirect': not a valid RTSP URL`,
		},
		{
			"source redirect with mixed-case scheme",
			"paths:\n" +
				"  my_path:\n" +
				"    source: redirect\n" +
				"    sourceRedirect: RtSpS://localhost/other",
			`'sourceRedirect': not a valid RTSP URL`,
		},
		{
			"invalid source redirect takes precedence over wrong source type",
			"paths:\n" +
				"  my_path:\n" +
				"    sourceRedirect: invalid://invalid",
			`'sourceRedirect': not a valid RTSP URL`,
		},
		{
			"source redirect with credentials",
			"paths:\n" +
				"  my_path:\n" +
				"    source: redirect\n" +
				"    sourceRedirect: rtsps://user:pass@localhost/other",
			`'sourceRedirect': RTSP redirect URLs must not contain a username or password`,
		},
		{
			"useless source redirect",
			"paths:\n" +
				"  my_path:\n" +
				"    sourceRedirect: /other",
			`'sourceRedirect' is useless when source is not 'redirect'`,
		},
		{
			"invalid user",
			"authInternalUsers:\n" +
				"- user:\n" +
				"  pass: test\n" +
				"  permissions:\n" +
				"  - action: publish\n",
			"empty usernames are not supported",
		},
		{
			"invalid pass",
			"authInternalUsers:\n" +
				"- user: any\n" +
				"  pass: test\n" +
				"  permissions:\n" +
				"  - action: publish\n",
			`using a password with 'any' user is not supported`,
		},
		{
			"invalid record path 1",
			"paths:\n" +
				"  my_path:\n" +
				"    recordPath: invalid\n",
			`'recordPath' must contain %path`,
		},
		{
			"invalid record path 2",
			"paths:\n" +
				"  my_path:\n" +
				"    recordPath: '%path/invalid'\n",
			`'recordPath' must contain either %s or %Y %m %d %H %M %S`,
		},
		{
			"invalid record path 3",
			"playback: true\n" +
				"paths:\n" +
				"  my_path:\n" +
				"    recordPath: '%path/%s'\n",
			`'recordPath' must contain %f`,
		},
		{
			"invalid record delete after",
			"paths:\n" +
				"  my_path:\n" +
				"    recordSegmentDuration: 30m\n" +
				"    recordDeleteAfter: 20m\n",
			`'recordDeleteAfter' cannot be lower than 'recordSegmentDuration'`,
		},
		{
			"missing rtpAddress with UDP and no encryption",
			"rtspEncryption: \"no\"\n" +
				"rtspTransports: [udp]\n" +
				"rtpAddress: ''\n",
			"'rtpAddress' must be set when UDP is enabled and RTSP encryption is 'no' or 'optional'",
		},
		{
			"missing rtcpAddress with UDP and no encryption",
			"rtspEncryption: \"no\"\n" +
				"rtspTransports: [udp]\n" +
				"rtpAddress: ':8000'\n" +
				"rtcpAddress: ''\n",
			"'rtcpAddress' must be set when UDP is enabled and RTSP encryption is 'no' or 'optional'",
		},
		{
			"missing rtpAddress with UDP and optional encryption",
			"rtspEncryption: optional\n" +
				"rtspTransports: [udp]\n" +
				"rtpAddress: ''\n",
			"'rtpAddress' must be set when UDP is enabled and RTSP encryption is 'no' or 'optional'",
		},
		{
			"missing rtcpAddress with UDP and optional encryption",
			"rtspEncryption: optional\n" +
				"rtspTransports: [udp]\n" +
				"rtpAddress: ':8000'\n" +
				"rtcpAddress: ''\n",
			"'rtcpAddress' must be set when UDP is enabled and RTSP encryption is 'no' or 'optional'",
		},
		{
			"missing multicastIPRange with UDP multicast and no encryption",
			"rtspEncryption: \"no\"\n" +
				"rtspTransports: [multicast]\n" +
				"multicastIPRange: ''\n",
			"'multicastIPRange' must be set when UDP multicast is enabled and RTSP encryption is 'no' or 'optional'",
		},
		{
			"missing multicastRTPPort with UDP multicast and no encryption",
			"rtspEncryption: \"no\"\n" +
				"rtspTransports: [multicast]\n" +
				"multicastIPRange: '224.1.0.0/16'\n" +
				"multicastRTPPort: 0\n",
			"'multicastRTPPort' must be set when UDP multicast is enabled and RTSP encryption is 'no' or 'optional'",
		},
		{
			"missing multicastRTCPPort with UDP multicast and no encryption",
			"rtspEncryption: \"no\"\n" +
				"rtspTransports: [multicast]\n" +
				"multicastIPRange: '224.1.0.0/16'\n" +
				"multicastRTPPort: 8002\n" +
				"multicastRTCPPort: 0\n",
			"'multicastRTCPPort' must be set when UDP multicast is enabled and RTSP encryption is 'no' or 'optional'",
		},
		{
			"missing multicastIPRange with UDP multicast and optional encryption",
			"rtspEncryption: optional\n" +
				"rtspTransports: [multicast]\n" +
				"multicastIPRange: ''\n",
			"'multicastIPRange' must be set when UDP multicast is enabled and RTSP encryption is 'no' or 'optional'",
		},
		{
			"missing multicastRTPPort with UDP multicast and optional encryption",
			"rtspEncryption: optional\n" +
				"rtspTransports: [multicast]\n" +
				"multicastIPRange: '224.1.0.0/16'\n" +
				"multicastRTPPort: 0\n",
			"'multicastRTPPort' must be set when UDP multicast is enabled and RTSP encryption is 'no' or 'optional'",
		},
		{
			"missing multicastRTCPPort with UDP multicast and optional encryption",
			"rtspEncryption: optional\n" +
				"rtspTransports: [multicast]\n" +
				"multicastIPRange: '224.1.0.0/16'\n" +
				"multicastRTPPort: 8002\n" +
				"multicastRTCPPort: 0\n",
			"'multicastRTCPPort' must be set when UDP multicast is enabled and RTSP encryption is 'no' or 'optional'",
		},
		{
			"missing srtpAddress with UDP and optional encryption",
			"rtspEncryption: optional\n" +
				"rtspTransports: [udp]\n" +
				"rtpAddress: ':8000'\n" +
				"rtcpAddress: ':8001'\n" +
				"srtpAddress: ''\n",
			"'srtpAddress' must be set when UDP is enabled and RTSP encryption is 'optional' or 'strict'",
		},
		{
			"missing srtcpAddress with UDP and optional encryption",
			"rtspEncryption: optional\n" +
				"rtspTransports: [udp]\n" +
				"rtpAddress: ':8000'\n" +
				"rtcpAddress: ':8001'\n" +
				"srtpAddress: ':8004'\n" +
				"srtcpAddress: ''\n",
			"'srtcpAddress' must be set when UDP is enabled and RTSP encryption is 'optional' or 'strict'",
		},
		{
			"missing srtpAddress with UDP and strict encryption",
			"rtspEncryption: strict\n" +
				"rtspTransports: [udp]\n" +
				"srtpAddress: ''\n",
			"'srtpAddress' must be set when UDP is enabled and RTSP encryption is 'optional' or 'strict'",
		},
		{
			"missing srtcpAddress with UDP and strict encryption",
			"rtspEncryption: strict\n" +
				"rtspTransports: [udp]\n" +
				"srtpAddress: ':8004'\n" +
				"srtcpAddress: ''\n",
			"'srtcpAddress' must be set when UDP is enabled and RTSP encryption is 'optional' or 'strict'",
		},
		{
			"missing multicastIPRange with UDP multicast and optional encryption second check",
			"rtspEncryption: optional\n" +
				"rtspTransports: [multicast]\n" +
				"rtpAddress: ':8000'\n" +
				"rtcpAddress: ':8001'\n" +
				"multicastIPRange: ''\n",
			"'multicastIPRange' must be set when UDP multicast is enabled and RTSP encryption is 'no' or 'optional'",
		},
		{
			"missing multicastSRTPPort with UDP multicast and optional encryption",
			"rtspEncryption: optional\n" +
				"rtspTransports: [multicast]\n" +
				"rtpAddress: ':8000'\n" +
				"rtcpAddress: ':8001'\n" +
				"multicastIPRange: '224.1.0.0/16'\n" +
				"multicastRTPPort: 8002\n" +
				"multicastRTCPPort: 8003\n" +
				"srtpAddress: ':8004'\n" +
				"srtcpAddress: ':8005'\n" +
				"multicastSRTPPort: 0\n",
			"'multicastSRTPPort' must be set when UDP multicast is enabled and RTSP encryption is 'optional' or 'strict'",
		},
		{
			"missing multicastSRTCPPort with UDP multicast and optional encryption",
			"rtspEncryption: optional\n" +
				"rtspTransports: [multicast]\n" +
				"rtpAddress: ':8000'\n" +
				"rtcpAddress: ':8001'\n" +
				"multicastIPRange: '224.1.0.0/16'\n" +
				"multicastRTPPort: 8002\n" +
				"multicastRTCPPort: 8003\n" +
				"srtpAddress: ':8004'\n" +
				"srtcpAddress: ':8005'\n" +
				"multicastSRTPPort: 8006\n" +
				"multicastSRTCPPort: 0\n",
			"'multicastSRTCPPort' must be set when UDP multicast is enabled and RTSP encryption is 'optional' or 'strict'",
		},
		{
			"missing multicastIPRange with UDP multicast and strict encryption",
			"rtspEncryption: strict\n" +
				"rtspTransports: [multicast]\n" +
				"multicastIPRange: ''\n",
			"'multicastIPRange' must be set when UDP multicast is enabled and RTSP encryption is 'optional' or 'strict'",
		},
		{
			"missing multicastSRTPPort with UDP multicast and strict encryption",
			"rtspEncryption: strict\n" +
				"rtspTransports: [multicast]\n" +
				"multicastIPRange: '224.1.0.0/16'\n" +
				"multicastSRTPPort: 0\n",
			"'multicastSRTPPort' must be set when UDP multicast is enabled and RTSP encryption is 'optional' or 'strict'",
		},
		{
			"missing multicastSRTCPPort with UDP multicast and strict encryption",
			"rtspEncryption: strict\n" +
				"rtspTransports: [multicast]\n" +
				"multicastIPRange: '224.1.0.0/16'\n" +
				"multicastSRTPPort: 8006\n" +
				"multicastSRTCPPort: 0\n",
			"'multicastSRTCPPort' must be set when UDP multicast is enabled and RTSP encryption is 'optional' or 'strict'",
		},
		{
			"missing rtspAddress with RTSP enabled and no encryption",
			"rtsp: yes\n" +
				"rtspEncryption: \"no\"\n" +
				"rtspAddress: ''\n",
			"'rtspAddress' must be set when RTSP is enabled and RTSP encryption is 'no' or 'optional'",
		},
		{
			"missing rtspsAddress with RTSP enabled and strict encryption",
			"rtsp: yes\n" +
				"rtspEncryption: strict\n" +
				"rtspsAddress: ''\n",
			"'rtspsAddress' must be set when RTSP is enabled and RTSP encryption is 'optional' or 'strict'",
		},
		{
			"missing rtmpAddress with RTMP enabled",
			"rtmp: yes\n" +
				"rtmpAddress: ''\n",
			"'rtmpAddress' must be set when RTMP is enabled",
		},
		{
			"missing hlsAddress with HLS enabled",
			"hls: yes\n" +
				"hlsAddress: ''\n",
			"'hlsAddress' must be set when HLS is enabled",
		},
		{
			"hlsSegmentCount below lowLatency variant minimum",
			"hls: yes\n" +
				"hlsVariant: lowLatency\n" +
				"hlsSegmentCount: 6\n",
			"'hlsSegmentCount' must be at least 7 when 'hlsVariant' is 'lowLatency'",
		},
		{
			"hlsSegmentCount at lowLatency variant minimum",
			"hls: yes\n" +
				"hlsVariant: lowLatency\n" +
				"hlsSegmentCount: 7\n",
			"",
		},
		{
			"hlsSegmentCount below fmp4 variant minimum",
			"hls: yes\n" +
				"hlsVariant: fmp4\n" +
				"hlsSegmentCount: 2\n",
			"'hlsSegmentCount' must be at least 3",
		},
		{
			"hlsSegmentCount at fmp4 variant minimum",
			"hls: yes\n" +
				"hlsVariant: fmp4\n" +
				"hlsSegmentCount: 3\n",
			"",
		},
		{
			"hlsSegmentCount zero with lowLatency variant",
			"hls: yes\n" +
				"hlsVariant: lowLatency\n" +
				"hlsSegmentCount: 0\n",
			"'hlsSegmentCount' must be at least 7 when 'hlsVariant' is 'lowLatency'",
		},
		{
			"hlsSegmentCount not validated when HLS is disabled",
			"hls: no\n" +
				"hlsVariant: lowLatency\n" +
				"hlsSegmentCount: 1\n",
			"",
		},
		{
			"missing webrtcAddress with WebRTC enabled",
			"webrtc: yes\n" +
				"webrtcAddress: ''\n",
			"'webrtcAddress' must be set when WebRTC is enabled",
		},
		{
			"webrtc missing local addresses and ice servers",
			"webrtc: yes\n" +
				"webrtcLocalUDPAddress: ''\n" +
				"webrtcLocalTCPAddress: ''\n" +
				"webrtcICEServers2: []\n",
			"at least one between 'webrtcLocalUDPAddress', 'webrtcLocalTCPAddress' or 'webrtcICEServers2' must be filled",
		},
		{
			"webrtc missing ips config",
			"webrtc: yes\n" +
				"webrtcLocalUDPAddress: ':8189'\n" +
				"webrtcIPsFromInterfaces: false\n" +
				"webrtcAdditionalHosts: []\n",
			"at least one between 'webrtcIPsFromInterfaces' or 'webrtcAdditionalHosts' must be filled",
		},
		{
			"missing apiAddress with API enabled",
			"api: yes\n" +
				"apiAddress: ''\n",
			"'apiAddress' must be set when API is enabled",
		},
		{
			"missing metricsAddress with metrics enabled",
			"metrics: yes\n" +
				"metricsAddress: ''\n",
			"'metricsAddress' must be set when metrics are enabled",
		},
		{
			"missing pprofAddress with pprof enabled",
			"pprof: yes\n" +
				"pprofAddress: ''\n",
			"'pprofAddress' must be set when pprof is enabled",
		},
		{
			"missing playbackAddress with playback enabled",
			"playback: yes\n" +
				"playbackAddress: ''\n",
			"'playbackAddress' must be set when playback is enabled",
		},
		{
			"alwaysAvailableTracks and alwaysAvailableFile together",
			"paths:\n" +
				"  mypath:\n" +
				"    alwaysAvailable: yes\n" +
				"    alwaysAvailableTracks:\n" +
				"    - codec: H264\n" +
				"    alwaysAvailableFile: /path/to/file.mp4\n",
			"'alwaysAvailableFile' and 'alwaysAvailableTracks' cannot be used together",
		},
		{
			"alwaysAvailableTracks g711 sampleRate too low",
			"paths:\n" +
				"  mypath:\n" +
				"    alwaysAvailable: yes\n" +
				"    alwaysAvailableTracks:\n" +
				"    - codec: G711\n" +
				"      sampleRate: 7999\n" +
				"      channelCount: 1\n",
			"sampleRate must be greater than or equal to 8000 for codec 'G711'",
		},
		{
			"alwaysAvailableTracks mpeg4audio sampleRate too low",
			"paths:\n" +
				"  mypath:\n" +
				"    alwaysAvailable: yes\n" +
				"    alwaysAvailableTracks:\n" +
				"    - codec: MPEG4Audio\n" +
				"      sampleRate: 22049\n" +
				"      channelCount: 1\n",
			"sampleRate must be greater than or equal to 22050 for codec 'MPEG4Audio'",
		},
		{
			"missing udp port",
			"paths:\n" +
				"  mypath:\n" +
				"    source: udp://$G1\n",
			"'source': missing port",
		},
		{
			"missing rtmp authority",
			"paths:\n" +
				"  mypath:\n" +
				"    source: rtmp://$G1:$G2@\n",
			"'source': hostname is empty",
		},
		{
			"rtsp source username without password",
			"paths:\n" +
				"  mypath:\n" +
				"    source: rtsp://user@localhost/stream\n",
			"'source': username was provided but password is missing; " +
				"if the password is intentionally empty, use 'user:@host'",
		},
		{
			"rtsp source password without username",
			"paths:\n" +
				"  mypath:\n" +
				"    source: rtsp://:pass@localhost/stream\n",
			"'source': password was provided but username is missing",
		},
		{
			"rtmp source username without password",
			"paths:\n" +
				"  mypath:\n" +
				"    source: rtmp://user@localhost/stream\n",
			"'source': username was provided but password is missing; " +
				"if the password is intentionally empty, use 'user:@host'",
		},
		{
			"whep source missing hostname",
			"paths:\n" +
				"  mypath:\n" +
				"    source: whep:///stream\n",
			"'source': missing hostname",
		},
		{
			"wheps source username without password",
			"paths:\n" +
				"  mypath:\n" +
				"    source: wheps://user@localhost/stream\n",
			"'source': username was provided but password is missing; " +
				"if the password is intentionally empty, use 'user:@host'",
		},
		{
			"whip forward destination missing hostname",
			"paths:\n" +
				"  mypath:\n" +
				"    forward:\n" +
				"    - dest: whip:///stream\n",
			"invalid 'forward': entry 0: 'dest': missing hostname",
		},
		{
			"whips forward destination password without username",
			"paths:\n" +
				"  mypath:\n" +
				"    forward:\n" +
				"    - dest: whips://:pass@localhost/stream\n",
			"invalid 'forward': entry 0: 'dest': password was provided but username is missing",
		},
		{
			"forward destination username without password",
			"paths:\n" +
				"  mypath:\n" +
				"    forward:\n" +
				"    - dest: rtsp://user@localhost/stream\n",
			"invalid 'forward': entry 0: 'dest': username was provided but password is missing; " +
				"if the password is intentionally empty, use 'user:@host'",
		},
		{
			"forward destination username with empty password",
			"paths:\n" +
				"  mypath:\n" +
				"    forward:\n" +
				"    - dest: rtsp://user:@localhost/stream\n",
			"",
		},
		{
			"valid moq forward destination",
			"paths:\n" +
				"  mypath:\n" +
				"    forward:\n" +
				"    - dest: moqt://localhost/stream\n" +
				"      destFingerprint: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\n" +
				"      moqTransport: webtransport\n",
			"",
		},
		{
			"valid whip forward destination",
			"paths:\n" +
				"  mypath:\n" +
				"    forward:\n" +
				"    - dest: whip://localhost/stream/whip\n" +
				"      destFingerprint: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\n" +
				"      whipBearerToken: mytoken\n",
			"",
		},
		{
			"valid tunneled rtsp forward destinations",
			"paths:\n" +
				"  mypath:\n" +
				"    forward:\n" +
				"    - dest: rtsp+http://localhost/$MTX_PATH\n" +
				"    - dest: rtsps+http://localhost/$MTX_PATH\n" +
				"    - dest: rtsp+ws://localhost/$MTX_PATH\n" +
				"    - dest: rtsps+ws://localhost/$MTX_PATH\n",
			"",
		},
		{
			"valid rtmp forward destination with path placeholder",
			"paths:\n" +
				"  mypath:\n" +
				"    forward:\n" +
				"    - dest: rtmp://localhost/live/$MTX_PATH\n",
			"",
		},
		{
			"forward destination with uppercase scheme",
			"paths:\n" +
				"  mypath:\n" +
				"    forward:\n" +
				"    - dest: RTMP://localhost/live\n",
			"invalid 'forward': entry 0: unsupported scheme in dest",
		},
		{
			"invalid forward destination",
			"paths:\n" +
				"  mypath:\n" +
				"    forward:\n" +
				"    - dest: http://localhost/stream\n",
			"invalid 'forward': entry 0: unsupported scheme in dest",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			tmpf := createTempFile(t, []byte(ca.cfg))

			_, _, err := conf.Load(tmpf, nil, nil)
			if ca.err == "" {
				require.NoError(t, err)
			} else {
				require.EqualError(t, err, ca.err)
			}
		})
	}
}

func TestPathDefaultsValidation(t *testing.T) {
	for _, ca := range []struct {
		name string
		cfg  string
		err  string
	}{
		{
			"invalid record path without paths",
			"pathDefaults:\n  recordPath: invalid\n",
			"pathDefaults: 'recordPath' must contain %path",
		},
		{
			"invalid record path overridden by every path",
			"pathDefaults:\n  recordPath: invalid\npaths:\n  cam:\n    recordPath: './%path/%s'\n",
			"pathDefaults: 'recordPath' must contain %path",
		},
		{
			"playback requires fractional seconds in the default record path",
			"playback: true\npathDefaults:\n  recordPath: './%path/%s'\n",
			"pathDefaults: 'recordPath' must contain %f",
		},
		{
			"playback requires fractional seconds even when every path overrides the default",
			"playback: true\npathDefaults:\n  recordPath: './%path/%s'\n" +
				"paths:\n  cam:\n    recordPath: './%path/%s-%f'\n",
			"pathDefaults: 'recordPath' must contain %f",
		},
		{
			"invalid deprecated record path takes precedence",
			"recordPath: invalid\npathDefaults:\n  recordPath: './%path/%s'\n",
			"pathDefaults: 'recordPath' must contain %path",
		},
		{
			"valid deprecated record path takes precedence",
			"recordPath: './%path/%s'\npathDefaults:\n  recordPath: invalid\n",
			"",
		},
		{
			"invalid source type",
			"pathDefaults:\n  source: unsupported://host\n",
			"pathDefaults: 'source': unsupported source type",
		},
		{
			"publisher is not a URL scheme",
			"pathDefaults:\n  source: publisher://host\n",
			"pathDefaults: 'source': unsupported source type",
		},
		{
			"Unix source requires scheme delimiter",
			"pathDefaults:\n  source: unix+mpegts\n",
			"pathDefaults: 'source': unsupported source type",
		},
		{
			"Unix source does not require a host",
			"pathDefaults:\n  source: unix+mpegts:///tmp/stream.sock\n",
			"",
		},
		{
			"invalid default RTSP UDP source port range without paths",
			"pathDefaults:\n  source: rtsp://localhost/stream\n  rtspUDPSourcePortRange: [32768]\n",
			"pathDefaults: 'rtspUDPSourcePortRange' must contain exactly two ports",
		},
		{
			"invalid default RTSP UDP source port range with publisher source",
			"pathDefaults:\n  rtspUDPSourcePortRange: [32768]\n",
			"pathDefaults: 'rtspUDPSourcePortRange' must contain exactly two ports",
		},
		{
			"missing UDP source port",
			"pathDefaults:\n  source: udp+rtp://localhost\n",
			"pathDefaults: 'source': missing port",
		},
		{
			"invalid default Raspberry Pi camera exposure",
			"pathDefaults:\n  source: rpiCamera\n  rpiCameraExposure: unsupported\n",
			"pathDefaults: invalid 'rpiCameraExposure' value",
		},
		{
			"invalid default Raspberry Pi camera exposure with publisher source",
			"pathDefaults:\n  rpiCameraExposure: unsupported\n",
			"pathDefaults: invalid 'rpiCameraExposure' value",
		},
		{
			"invalid default Raspberry Pi camera exposure overridden by every path",
			"pathDefaults:\n  rpiCameraExposure: unsupported\n" +
				"paths:\n  cam:\n    source: rpiCamera\n    rpiCameraExposure: normal\n",
			"pathDefaults: invalid 'rpiCameraExposure' value",
		},
		{
			"invalid default Raspberry Pi camera hardware H264 profile",
			"pathDefaults:\n  rpiCameraHardwareH264Profile: auto\n",
			"pathDefaults: invalid 'rpiCameraHardwareH264Profile' value",
		},
		{
			"invalid default Raspberry Pi camera hardware H264 level",
			"pathDefaults:\n  rpiCameraHardwareH264Level: '5.0'\n",
			"pathDefaults: invalid 'rpiCameraHardwareH264Level' value",
		},
		{
			"invalid default Raspberry Pi camera software H264 profile",
			"pathDefaults:\n  rpiCameraSoftwareH264Profile: auto\n",
			"pathDefaults: invalid 'rpiCameraSoftwareH264Profile' value",
		},
		{
			"invalid default Raspberry Pi camera software H264 level",
			"pathDefaults:\n  rpiCameraSoftwareH264Level: '5.0'\n",
			"pathDefaults: invalid 'rpiCameraSoftwareH264Level' value",
		},
		{
			"invalid default Raspberry Pi camera profile alias takes precedence",
			"pathDefaults:\n  rpiCameraProfile: auto\n  rpiCameraHardwareH264Profile: high\n",
			"pathDefaults: invalid 'rpiCameraHardwareH264Profile' value",
		},
		{
			"invalid default Raspberry Pi camera level alias takes precedence",
			"pathDefaults:\n  rpiCameraLevel: '5.0'\n  rpiCameraHardwareH264Level: '4.1'\n",
			"pathDefaults: invalid 'rpiCameraHardwareH264Level' value",
		},
		{
			"default Raspberry Pi camera secondary does not need a primary path yet",
			"pathDefaults:\n  source: rpiCamera\n  rpiCameraSecondary: true\n",
			"",
		},
		{
			"invalid forwarding destination",
			"pathDefaults:\n  forward:\n  - dest: rtmp://\n",
			"pathDefaults: invalid 'forward': entry 0: 'dest': hostname is empty",
		},
		{
			"forward destination with mixed-case scheme",
			"pathDefaults:\n  forward:\n  - dest: SrT://localhost:9000\n",
			"pathDefaults: invalid 'forward': entry 0: unsupported scheme in dest",
		},
		{
			"invalid always-available track",
			"pathDefaults:\n  alwaysAvailableTracks:\n  - codec: H264\n    sampleRate: 8000\n",
			"pathDefaults: sampleRate must not be specified for codec 'H264'",
		},
		{
			"segment too long",
			"pathDefaults:\n  recordSegmentDuration: 25h\n",
			"pathDefaults: maximum segment duration is 1 day",
		},
		{
			"malformed redirect",
			"pathDefaults:\n  sourceRedirect: 'rtsp://user:secret@host:badport'\n",
			"pathDefaults: 'sourceRedirect': not a valid RTSP URL",
		},
		{
			"fallback with credentials",
			"pathDefaults:\n  fallback: rtsp://user:pass@localhost/other\n",
			"pathDefaults: 'fallback': RTSP redirect URLs must not contain a username or password",
		},
		{
			"source redirect with credentials",
			"pathDefaults:\n  sourceRedirect: rtsp://user:pass@localhost/other\n",
			"pathDefaults: 'sourceRedirect': RTSP redirect URLs must not contain a username or password",
		},
		{
			"credential-free fallback and redirect",
			"pathDefaults:\n  fallback: rtsps://host/stream\n  sourceRedirect: /local\n" +
				"paths:\n  cam:\n    source: redirect\n",
			"",
		},
		{
			"path supplies redirect target",
			"pathDefaults:\n  source: redirect\npaths:\n  cam:\n    sourceRedirect: /local\n",
			"",
		},
		{
			"resolved path still requires redirect target",
			"pathDefaults:\n  source: redirect\npaths:\n  cam:\n",
			"source redirect must be filled",
		},
		{
			"path supplies pull source",
			"pathDefaults:\n  sourceOnDemand: true\npaths:\n  cam:\n    source: rtsp://user:@host/stream\n",
			"",
		},
		{
			"path supplies RTP SDP to a templated source",
			"pathDefaults:\n  source: udp+rtp://$G1:$G2\n  sourceOnDemand: true\n" +
				"paths:\n  '~^([^/]+)/([0-9]+)$':\n    rtpSDP: 'v=0'\n",
			"",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			_, _, err := conf.Load(createTempFile(t, []byte(ca.cfg)), nil, nil)
			if ca.err == "" {
				require.NoError(t, err)
			} else {
				require.EqualError(t, err, ca.err)
			}
		})
	}
}

func TestPathDefaultsRPICameraAliasPrecedence(t *testing.T) {
	tmpf := createTempFile(t, []byte("pathDefaults:\n"+
		"  rpiCameraProfile: high\n"+
		"  rpiCameraHardwareH264Profile: unsupported\n"+
		"  rpiCameraLevel: '4.2'\n"+
		"  rpiCameraHardwareH264Level: '5.0'\n"+
		"paths:\n"+
		"  cam:\n"+
		"    source: rpiCamera\n"))

	cfg, _, err := conf.Load(tmpf, nil, nil)
	require.NoError(t, err)
	require.Equal(t, "unsupported", *cfg.PathDefaults.RPICameraHardwareH264Profile)
	require.Equal(t, "5.0", *cfg.PathDefaults.RPICameraHardwareH264Level)
	require.Equal(t, "high", *cfg.Paths["cam"].RPICameraHardwareH264Profile)
	require.Equal(t, "4.2", *cfg.Paths["cam"].RPICameraHardwareH264Level)
}

func TestDeprecatedAvailabilityHooks(t *testing.T) {
	tmpf := createTempFile(t, []byte("paths:\n"+
		"  mypath:\n"+
		"    runOnReady: command1\n"+
		"    runOnReadyRestart: yes\n"+
		"    runOnNotReady: command2\n"))

	cfg, _, err := conf.Load(tmpf, nil, nil)
	require.NoError(t, err)

	pa := cfg.Paths["mypath"]
	require.Equal(t, "command1", pa.RunOnAvailable)
	require.Equal(t, true, pa.RunOnAvailableRestart)
	require.Equal(t, "command2", pa.RunOnUnavailable)
	require.Equal(t, "command1", *pa.RunOnReady)
	require.Equal(t, true, *pa.RunOnReadyRestart)
	require.Equal(t, "command2", *pa.RunOnNotReady)
}

func TestAlwaysAvailableFileErrorMagicBytes(t *testing.T) {
	tmpf := createTempFile(t, []byte("ABCDEFGHI"))

	tmpConf := createTempFile(t, []byte("paths:\n"+
		"  mypath:\n"+
		"    alwaysAvailable: yes\n"+
		"    alwaysAvailableFile: "+tmpf+"\n"))

	_, _, err := conf.Load(tmpConf, nil, nil)
	require.EqualError(t, err, "invalid 'alwaysAvailableFile': invalid magic bytes: [69 70 71 72]")
}

func TestUIDependencies(t *testing.T) {
	for _, ca := range []struct {
		name   string
		config string
		valid  bool
	}{
		{"UI disabled", "ui: false\n", true},
		{"all missing", "ui: true\n", false},
		{"API missing", "ui: true\npprof: true\nplayback: true\n", false},
		{"PPROF missing", "ui: true\napi: true\nplayback: true\n", false},
		{"playback missing", "ui: true\napi: true\npprof: true\n", false},
		{"all enabled", "ui: true\napi: true\npprof: true\nplayback: true\n", true},
	} {
		t.Run(ca.name, func(t *testing.T) {
			_, _, err := conf.Load(createTempFile(t, []byte(ca.config)), nil, nil)
			if ca.valid {
				require.NoError(t, err)
			} else {
				require.EqualError(t, err, "'ui' requires 'api', 'pprof' and 'playback' to be enabled")
			}
		})
	}
}

func TestUILiveProtocol(t *testing.T) {
	const uiEnabled = "ui: true\napi: true\npprof: true\nplayback: true\n"

	for _, ca := range []struct {
		name             string
		config           string
		disabledProtocol string
	}{
		{"default WebRTC disabled", uiEnabled + "webrtc: false\n", "webrtc"},
		{"HLS disabled", uiEnabled + "uiLiveProtocol: hls\nhls: false\n", "hls"},
		{"MoQ disabled", uiEnabled + "uiLiveProtocol: moq\nmoq: false\n", "moq"},
		{"WebRTC enabled", uiEnabled + "hls: false\nmoq: false\n", ""},
		{"HLS enabled", uiEnabled + "uiLiveProtocol: hls\nwebrtc: false\nmoq: false\n", ""},
		{"MoQ enabled", uiEnabled + "uiLiveProtocol: moq\nhls: false\nwebrtc: false\n", ""},
		{"HLS disabled by alias", uiEnabled + "uiLiveProtocol: hls\nhlsDisable: true\n", "hls"},
		{"WebRTC disabled by alias", uiEnabled + "webrtcDisable: true\n", "webrtc"},
		{"WebRTC enabled by alias", uiEnabled + "webrtc: false\nwebrtcDisable: false\n", ""},
		{"UI disabled", "ui: false\nwebrtc: false\n", ""},
	} {
		t.Run(ca.name, func(t *testing.T) {
			_, _, err := conf.Load(createTempFile(t, []byte(ca.config)), nil, nil)
			if ca.disabledProtocol != "" {
				require.EqualError(t, err, "'uiLiveProtocol' requires '"+ca.disabledProtocol+"' to be enabled")
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestUIGridDimensions(t *testing.T) {
	for _, ca := range []struct {
		name    string
		config  string
		wantErr string
	}{
		{
			"maximum dimensions",
			"uiAllStreamsRows: 6\nuiAllStreamsCols: 6\n" +
				"uiViews: [{name: Lobby, rows: 6, cols: 6, paths: [{name: cam, rows: 6, cols: 6}]}]",
			"",
		},
		{"all streams rows", "uiAllStreamsRows: 7", "uiAllStreamsRows must be between 1 and 6"},
		{"all streams columns", "uiAllStreamsCols: 7", "uiAllStreamsCols must be between 1 and 6"},
		{
			"zero dimensions use defaults",
			"uiViews: [{name: Lobby, rows: 0, cols: 0, paths: [{name: cam, rows: 0, cols: 2}]}]",
			"",
		},
		{
			"view rows",
			"uiViews: [{name: Lobby, rows: 7, paths: []}]",
			"uiViews: rows for view 'Lobby' must be between 1 and 6",
		},
		{
			"view columns",
			"uiViews: [{name: Lobby, cols: 7, paths: []}]",
			"uiViews: cols for view 'Lobby' must be between 1 and 6",
		},
		{
			"path rows",
			"uiViews: [{name: Lobby, rows: 6, paths: [{name: cam, rows: 7}]}]",
			"uiViews: rows for path 'cam' in view 'Lobby' must be between 1 and 6",
		},
		{
			"path columns",
			"uiViews: [{name: Lobby, cols: 6, paths: [{name: cam, cols: 7}]}]",
			"uiViews: cols for path 'cam' in view 'Lobby' must be between 1 and 6",
		},
		{
			"path exceeds view",
			"uiViews: [{name: Lobby, paths: [{name: cam, cols: 3}]}]",
			"uiViews: cols for path 'cam' in view 'Lobby' must be between 1 and 2",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			_, _, err := conf.Load(createTempFile(t, []byte(ca.config)), nil, nil)
			if ca.wantErr != "" {
				require.EqualError(t, err, ca.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestUIGridDimensionsRejectNegativeValues(t *testing.T) {
	for _, ca := range []struct {
		name   string
		config string
	}{
		{"view", `{"uiViews":[{"name":"Lobby","%s":-1,"paths":[]}]}`},
		{"path", `{"uiViews":[{"name":"Lobby","paths":[{"name":"cam","%s":-1}]}]}`},
	} {
		for _, key := range []string{"rows", "cols"} {
			t.Run(ca.name+"/"+key, func(t *testing.T) {
				data := fmt.Appendf(nil, ca.config, key)
				_, _, err := conf.Load(createTempFile(t, data), nil, nil)
				require.ErrorContains(t, err, "cannot unmarshal number -1 into Go value of type uint64")

				var patch conf.OptionalGlobal
				err = jsonwrapper.Unmarshal(data, &patch)
				require.ErrorContains(t, err, "cannot unmarshal number -1 into Go value of type uint64")
			})
		}
	}
}

func TestUIViewNames(t *testing.T) {
	const invalidName = "uiViews: invalid view name"

	for _, ca := range []struct {
		name     string
		viewName string
		wantErr  string
	}{
		{"valid", "North Lobby_2-West", ""},
		{"unicode", "Cafe\u0301 東京", ""},
		{"empty", "", "uiViews: view name is empty"},
		{"blank", "  ", "uiViews: view name is empty"},
		{"reserved", "all", "uiViews: view name 'all' is reserved"},
		{"dot", ".", invalidName},
		{"double dot", "..", invalidName},
		{"embedded dot", "Lobby.2", invalidName},
		{"fullwidth dot", "Lobby\uFF0E2", invalidName},
		{"slash", "North/Lobby", invalidName},
		{"backslash", `North\Lobby`, invalidName},
		{"percent", "North%20Lobby", invalidName},
		{"query", "Lobby?view", invalidName},
		{"fragment", "Lobby#2", invalidName},
		{"markup", "<Lobby>", invalidName},
		{"control", "North\nLobby", invalidName},
		{"bidi control", "North\u202eLobby", invalidName},
	} {
		t.Run(ca.name, func(t *testing.T) {
			data, err := json.Marshal(map[string][]conf.UIView{
				"uiViews": {{Name: ca.viewName, Paths: []conf.UIViewPath{}}},
			})
			require.NoError(t, err)

			cfg, _, err := conf.Load(createTempFile(t, data), nil, nil)
			if ca.wantErr != "" {
				require.ErrorContains(t, err, ca.wantErr)
				return
			}
			require.NoError(t, err)
			require.Len(t, cfg.UIViews, 1)
			require.Equal(t, ca.viewName, cfg.UIViews[0].Name)
		})
	}
}

func TestDefaultConfFile(t *testing.T) {
	func() {
		conf1, confPath1, err := conf.Load("../../mediamtx.yml", nil, nil)
		require.NoError(t, err)
		require.Equal(t, "../../mediamtx.yml", confPath1)
		conf1.Paths = make(map[string]*conf.Path)
		conf1.OptionalPaths = nil

		conf2, confPath2, err := conf.Load("", nil, nil)
		require.NoError(t, err)
		require.Equal(t, "", confPath2)

		require.Equal(t, conf1, conf2)
	}()

	func() {
		conf1, confPath1, err := conf.Load("../../mediamtx.yml", nil, nil)
		require.NoError(t, err)
		require.Equal(t, "../../mediamtx.yml", confPath1)

		tmpf := createTempFile(t, []byte("paths:\n  all_others:"))

		conf2, confPath2, err := conf.Load(tmpf, nil, nil)
		require.NoError(t, err)
		require.Equal(t, tmpf, confPath2)

		require.Equal(t, conf1.Paths, conf2.Paths)
	}()
}

func TestClone(t *testing.T) {
	conf1, _, err := conf.Load("", nil, nil)
	require.NoError(t, err)

	conf2 := conf1.Clone()
	require.Equal(t, conf1, conf2)
}

func TestConfDefaultsAreNotShared(t *testing.T) {
	conf1, _, err := conf.Load("", nil, nil)
	require.NoError(t, err)

	conf2, _, err := conf.Load("", nil, nil)
	require.NoError(t, err)

	conf1.AuthInternalUsers[0].User = "modified"
	conf1.AuthInternalUsers[0].Permissions[0].Path = "modified"

	require.Equal(t, conf.HashableCredential("any"), conf2.AuthInternalUsers[0].User)
	require.Equal(t, "", conf2.AuthInternalUsers[0].Permissions[0].Path)
	require.Equal(t, conf.HashableCredential("any"), defaultAuthInternalUsers()[0].User)
	require.Equal(t, "", defaultAuthInternalUsers()[0].Permissions[0].Path)
}

func TestConfAddDeprecatedWebRTCICEServersTwice(t *testing.T) {
	c1, _, err := conf.Load(createTempFile(t, []byte("paths:\n  test:\n")), nil, nil)
	require.NoError(t, err)

	var patch conf.OptionalGlobal
	require.NoError(t, json.Unmarshal([]byte(`{"webrtcICEServers":["stun:stun.example.com:3478"]}`), &patch))

	c2 := c1.Clone()
	require.NoError(t, c2.PatchGlobal(&patch))
	require.Equal(t, []conf.WebRTCICEServer{{URL: "stun:stun.example.com:3478"}}, c2.WebRTCICEServers2Computed)

	c3 := c2.Clone()
	require.NoError(t, c3.PatchGlobal(&patch))
	require.Equal(t, c2, c3)
}

func TestConfAddDeprecatedCredentialsTwice(t *testing.T) {
	c1, _, err := conf.Load(createTempFile(t, []byte("paths:\n  test:\n")), nil, nil)
	require.NoError(t, err)

	var patch conf.OptionalPath
	require.NoError(t, json.Unmarshal([]byte(`{"publishUser":"publisher","publishPass":"secret"}`), &patch))

	c2 := c1.Clone()
	require.NoError(t, c2.PatchPath("test", &patch))
	require.False(t, c1.HasDeprecatedCredentials)
	require.True(t, c2.HasDeprecatedCredentials)
	require.Equal(t, new(conf.HashableCredential("publisher")), c2.Paths["test"].PublishUser)
	require.Equal(t, new(conf.HashableCredential("secret")), c2.Paths["test"].PublishPass)

	c3 := c2.Clone()
	require.NoError(t, c3.PatchPath("test", &patch))
	require.Equal(t, c2, c3)
}

func TestConfFixedWidthMaxReaders(t *testing.T) {
	const value = "18446744073709551615"

	for _, input := range []string{"file", "env", "patch"} {
		t.Run(input, func(t *testing.T) {
			file := ""
			switch input {
			case "file":
				file = createTempFile(t, []byte("pathDefaults:\n  maxReaders: "+value+"\n"))
			case "env":
				t.Setenv("MTX_PATHDEFAULTS_MAXREADERS", value)
			}

			cfg, _, err := conf.Load(file, nil, nil)
			require.NoError(t, err)
			if input == "patch" {
				var patch conf.OptionalPath
				require.NoError(t, jsonwrapper.Unmarshal([]byte(`{"maxReaders":`+value+`}`), &patch))
				require.NoError(t, cfg.PatchPathDefaults(&patch))
			}

			require.Equal(t, uint64(math.MaxUint64), cfg.PathDefaults.MaxReaders)
			encoded, err := json.Marshal(cfg.PathDefaults)
			require.NoError(t, err)
			require.Contains(t, string(encoded), `"maxReaders":`+value)
		})
	}
}

func TestConfMaxReadersRejectsNegativeValues(t *testing.T) {
	t.Run("file", func(t *testing.T) {
		file := createTempFile(t, []byte("pathDefaults:\n  maxReaders: -1\n"))
		_, _, err := conf.Load(file, nil, nil)
		require.ErrorContains(t, err, "cannot unmarshal number -1 into Go value of type uint64")
	})

	t.Run("env", func(t *testing.T) {
		t.Setenv("MTX_PATHDEFAULTS_MAXREADERS", "-1")
		_, _, err := conf.Load("", nil, nil)
		require.ErrorContains(t, err, `MTX_PATHDEFAULTS_MAXREADERS: strconv.ParseUint: parsing "-1": invalid syntax`)
	})

	t.Run("patch", func(t *testing.T) {
		var patch conf.OptionalPath
		err := jsonwrapper.Unmarshal([]byte(`{"maxReaders":-1}`), &patch)
		require.ErrorContains(t, err, "cannot unmarshal number -1 into Go value of type uint64")
	})
}

func TestConfFixedWidthGlobalLimits(t *testing.T) {
	const base = "rtspEncryption: optional\n"

	for _, ca := range []struct {
		key   string
		value string
		err   string
	}{
		{"writeQueueSize", "4294967296", "'writeQueueSize' must be at most 1048576"},
		{"readBufferCount", "4294967296", "'writeQueueSize' must be at most 1048576"},
		{"udpMaxPayloadSize", "4294968748", "'udpMaxPayloadSize' must be at most 1472"},
		{"udpReadBufferSize", "2147483648", "'udpReadBufferSize' must be at most 2147483647"},
		{"udpWriteBufferSize", "2147483648", "'udpWriteBufferSize' must be at most 2147483647"},
		{"rtspUDPReadBufferSize", "2147483648", "'rtspUDPReadBufferSize' must be at most 2147483647"},
		{"hlsSegmentCount", "2147483648", "'hlsSegmentCount' must be at most 2147483647"},
		{"uiAllStreamsRows", "4294967298", "uiAllStreamsRows must be between 1 and 6"},
		{"uiAllStreamsCols", "4294967298", "uiAllStreamsCols must be between 1 and 6"},
		{"multicastRTPPort", "4294975298", "'multicastRTPPort' must be between 1 and 65535"},
		{"multicastRTCPPort", "4294975299", "'multicastRTCPPort' must be between 1 and 65535"},
		{"multicastSRTPPort", "4294975302", "'multicastSRTPPort' must be between 1 and 65535"},
		{"multicastSRTCPPort", "4294975303", "'multicastSRTCPPort' must be between 1 and 65535"},
		{"multicastRTPPort", "8001", "'multicastRTPPort' must be even"},
		{"multicastRTCPPort", "8005", "'multicastRTCPPort' must be one greater than 'multicastRTPPort'"},
		{"srtLossMaxTTL", "4294967296", "'srtLossMaxTTL' must be between 0 and 4294967295"},
	} {
		t.Run(ca.key+"/"+ca.value, func(t *testing.T) {
			file := createTempFile(t, fmt.Appendf(nil, base+"%s: %s\n", ca.key, ca.value))
			_, _, err := conf.Load(file, nil, nil)
			require.EqualError(t, err, ca.err)

			cfg, _, err := conf.Load(createTempFile(t, []byte(base)), nil, nil)
			require.NoError(t, err)
			var patch conf.OptionalGlobal
			require.NoError(t, jsonwrapper.Unmarshal(fmt.Appendf(nil, `{"%s":%s}`, ca.key, ca.value), &patch))
			require.EqualError(t, cfg.PatchGlobal(&patch), ca.err)
		})
	}
}

func TestConfUnsignedGlobalFieldsRejectNegativeValues(t *testing.T) {
	for _, key := range []string{
		"readBufferCount", "writeQueueSize", "udpMaxPayloadSize", "uiAllStreamsRows", "uiAllStreamsCols",
		"multicastRTPPort", "multicastRTCPPort", "multicastSRTPPort", "multicastSRTCPPort", "hlsSegmentCount",
	} {
		t.Run(key, func(t *testing.T) {
			t.Run("file", func(t *testing.T) {
				file := createTempFile(t, []byte(key+": -1\n"))
				_, _, err := conf.Load(file, nil, nil)
				require.ErrorContains(t, err, "cannot unmarshal number -1 into Go value of type uint64")
			})

			t.Run("env", func(t *testing.T) {
				envKey := "MTX_" + strings.ToUpper(key)
				t.Setenv(envKey, "-1")
				_, _, err := conf.Load("", nil, nil)
				require.ErrorContains(t, err, envKey+`: strconv.ParseUint: parsing "-1": invalid syntax`)
			})

			t.Run("patch", func(t *testing.T) {
				var patch conf.OptionalGlobal
				err := jsonwrapper.Unmarshal(fmt.Appendf(nil, `{"%s":-1}`, key), &patch)
				require.ErrorContains(t, err, "cannot unmarshal number -1 into Go value of type uint64")
			})
		})
	}
}

func TestConfFixedWidthEnvOverrides(t *testing.T) {
	t.Setenv("MTX_SRTLOSSMAXTTL", "4294967295")
	t.Setenv("RTSP_PATHS_CAM_RTSPUDPSOURCEPORTRANGE", "30000,40000")
	t.Setenv("MTX_PATHS_CAM_RTSPUDPSOURCEPORTRANGE", "65534,65535")

	cfg, _, err := conf.Load("", nil, nil)
	require.NoError(t, err)
	require.Equal(t, uint64(math.MaxUint32), cfg.SRTLossMaxTTL)
	require.Equal(t, []uint64{65534, 65535}, cfg.Paths["cam"].RTSPUDPSourcePortRange)
}

func TestConfASCValidation(t *testing.T) {
	for _, ca := range []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "valid asc server and forward dests",
			yaml: "rtmp: true\n" +
				"asc: true\n" +
				"ascAddress: :9995\n" +
				"paths:\n" +
				"  live:\n" +
				"    forward:\n" +
				"      - ascURL: https://ingest.twitch.tv/api/v3/GetClientConfiguration\n" +
				"      - ascURL: https://ingest.twitch.tv/api/v3/GetClientConfiguration\n" +
				"        ascKey: live_secret\n",
		},
		{
			name: "asc without rtmp",
			yaml: "rtmp: false\n" +
				"asc: true\n",
			wantErr: "'rtmp' must be enabled when asc is enabled",
		},
		{
			name: "asc with empty address",
			yaml: "rtmp: true\n" +
				"asc: true\n" +
				"ascAddress: \"\"\n",
			wantErr: "'ascAddress' must be set when asc is enabled",
		},
		{
			name: "dest and ascURL together",
			yaml: "paths:\n" +
				"  live:\n" +
				"    forward:\n" +
				"      - dest: rtmp://example.com/app#k\n" +
				"        ascURL: https://ingest.twitch.tv/api/v3/GetClientConfiguration\n",
			wantErr: "'dest' and 'ascURL' cannot be set together",
		},
		{
			name: "ascKey without ascURL",
			yaml: "paths:\n" +
				"  live:\n" +
				"    forward:\n" +
				"      - dest: rtmp://example.com/app#k\n" +
				"        ascKey: live_secret\n",
			wantErr: "'ascKey' requires 'ascURL'",
		},
		{
			name: "unsupported scheme in ascURL",
			yaml: "paths:\n" +
				"  live:\n" +
				"    forward:\n" +
				"      - ascURL: rtmp://example.com/app\n",
			wantErr: "unsupported scheme in ascURL",
		},
		{
			name: "redacted ascKey",
			yaml: "paths:\n" +
				"  live:\n" +
				"    forward:\n" +
				"      - ascURL: https://ingest.twitch.tv/api/v3/GetClientConfiguration\n" +
				"        ascKey: <redacted>\n",
			wantErr: "'ascKey'",
		},
		{
			name: "redacted ascURL",
			yaml: "paths:\n" +
				"  live:\n" +
				"    forward:\n" +
				"      - ascURL: https://user:<redacted>@example.com/asc\n",
			wantErr: "'ascURL'",
		},
		{
			name: "invalid ascURL syntax",
			yaml: "paths:\n" +
				"  live:\n" +
				"    forward:\n" +
				"      - ascURL: \"https://[bad\"\n",
			wantErr: "'ascURL':",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			tmpf := createTempFile(t, []byte(ca.yaml))
			_, _, err := conf.Load(tmpf, nil, nil)
			if ca.wantErr != "" {
				require.ErrorContains(t, err, ca.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}
