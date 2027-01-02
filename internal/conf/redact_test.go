package conf_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
)

func TestRedactedWordIsReserved(t *testing.T) {
	for _, ca := range []struct {
		name string
		yml  string
		err  string
	}{
		{
			"pass",
			"authInternalUsers:\n  - user: test\n    pass: <redacted>\n",
			"'pass' cannot be \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"publishPass",
			"paths:\n  test:\n    publishUser: publisher\n    publishPass: <redacted>\n",
			"'pass' cannot be \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"readPass",
			"paths:\n  test:\n    readUser: reader\n    readPass: <redacted>\n",
			"'pass' cannot be \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"readPass with external auth",
			"authMethod: http\nauthHTTPAddress: http://localhost:9000\n" +
				"paths:\n  test:\n    readUser: reader\n    readPass: <redacted>\n",
			"'pass' cannot be \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"default readPass",
			"pathDefaults:\n  readPass: <redacted>\n",
			"pathDefaults: 'pass' cannot be \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"default WHEP token",
			"pathDefaults:\n  whepBearerToken: <redacted>\n",
			"pathDefaults: 'whepBearerToken' cannot be \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"default source overridden by every path",
			"pathDefaults:\n  source: rtsp://user:<redacted>@host/stream\npaths:\n  cam:\n    source: publisher\n",
			"pathDefaults: 'source' cannot contain \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"default fallbackSource",
			"pathDefaults:\n  fallbackSource: rtsp://user:<redacted>@host/stream\n",
			"pathDefaults: 'fallbackSource' cannot contain \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"hlsCDNSecret",
			"hlsCDNSecret: <redacted>\n",
			"'hlsCDNSecret' cannot be \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"webrtcICEServers2 password",
			"webrtcICEServers2:\n  - url: turn:host:3478\n    password: <redacted>\n",
			"'webrtcICEServers2 password' cannot be \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"srtReadPassphrase",
			"paths:\n  test:\n    srtReadPassphrase: <redacted>\n",
			"'srtReadPassphrase' cannot be \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"srtPublishPassphrase",
			"paths:\n  test:\n    srtPublishPassphrase: <redacted>\n",
			"'srtPublishPassphrase' cannot be \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"whepBearerToken",
			"paths:\n  test:\n    whepBearerToken: <redacted>\n",
			"'whepBearerToken' cannot be \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"whipBearerToken",
			"paths:\n  test:\n    forward:\n      - dest: rtmp://host/app\n        whipBearerToken: <redacted>\n",
			"invalid 'forward': entry 0: 'whipBearerToken' cannot be \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"webrtcICEServers2 username",
			"webrtcICEServers2:\n  - url: turn:host:3478\n    username: <redacted>\n",
			"'webrtcICEServers2 username' cannot be \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"legacy ice password",
			"webrtcICEServers:\n  - turn:user:<redacted>:host:3478\n",
			"'webrtcICEServers2 password' cannot be \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"source userinfo password",
			"paths:\n  test:\n    source: rtsp://user:<redacted>@host/stream\n",
			"'source' cannot contain \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"source userinfo user",
			"paths:\n  test:\n    source: rtsp://<redacted>:pass@host/stream\n",
			"'source' cannot contain \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"source srt passphrase",
			"paths:\n  test:\n    source: srt://host:9000?passphrase=<redacted>\n",
			"'source' cannot contain \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"source srt streamid",
			"paths:\n  test:\n    source: srt://host:9000?streamid=<redacted>\n",
			"'source' cannot contain \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"forward dest userinfo",
			"paths:\n  test:\n    forward:\n      - dest: rtmp://<redacted>:<redacted>@host/app\n",
			"invalid 'forward': entry 0: 'dest' cannot contain \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"forward dest RTMP stream key",
			"paths:\n  test:\n    forward:\n      - dest: rtmp://host/app#<redacted>\n",
			"invalid 'forward': entry 0: 'dest' cannot contain \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"source RTMPS stream key",
			"paths:\n  test:\n    source: rtmps://host/app#<redacted>\n",
			"'source' cannot contain \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"forward dest encoded RTMP stream key placeholder",
			"paths:\n  test:\n    forward:\n      - dest: rtmp://host/app#%3Credacted%3E\n",
			"invalid 'forward': entry 0: 'dest' cannot contain \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"source encoded RTMPS stream key placeholder",
			"paths:\n  test:\n    source: rtmps://host/app#%3credacted%3e\n",
			"'source' cannot contain \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"authHTTPAddress",
			"authMethod: http\nauthHTTPAddress: http://user:<redacted>@host/auth\n",
			"'authHTTPAddress' cannot contain \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
		{
			"authJWTJWKS",
			"authMethod: jwt\nauthJWTJWKS: http://<redacted>:<redacted>@host/keys\n",
			"'authJWTJWKS' cannot contain \"<redacted>\", " +
				"this word is reserved to avoid confusion with redacted values returned by the API",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			fpath := filepath.Join(t.TempDir(), "mediamtx.yml")
			err := os.WriteFile(fpath, []byte(ca.yml), 0o600)
			require.NoError(t, err)

			_, _, err = conf.Load(fpath, nil, nil)
			require.EqualError(t, err, ca.err)
		})
	}
}
