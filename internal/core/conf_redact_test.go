package core

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
)

func TestRedact(t *testing.T) {
	c := conf.Conf{
		AuthInternalUsers: []conf.AuthInternalUser{
			{
				User: "user1",
				Pass: conf.HashableCredential("pass1"),
			},
			{
				User: "user2",
				Pass: conf.HashableCredential("pass2"),
			},
		},
		PathDefaults: conf.Path{
			PublishPass: func() *conf.HashableCredential {
				v := conf.HashableCredential("publishpass")
				return &v
			}(),
			ReadPass: func() *conf.HashableCredential {
				v := conf.HashableCredential("readpass")
				return &v
			}(),
		},
		Paths: map[string]*conf.Path{
			"path1": {
				PublishPass: func() *conf.HashableCredential {
					v := conf.HashableCredential("path1publishpass")
					return &v
				}(),
				ReadPass: func() *conf.HashableCredential {
					v := conf.HashableCredential("path1readpass")
					return &v
				}(),
			},
			"path2": {
				PublishPass: func() *conf.HashableCredential {
					v := conf.HashableCredential("path2publishpass")
					return &v
				}(),
				ReadPass: func() *conf.HashableCredential {
					v := conf.HashableCredential("path2readpass")
					return &v
				}(),
			},
		},
	}

	c2 := redactConfig(&c)

	require.Equal(t, "<redacted>", string(c2.AuthInternalUsers[0].Pass))
	require.Equal(t, "<redacted>", string(c2.AuthInternalUsers[1].Pass))
	require.Equal(t, "<redacted>", string(*c2.PathDefaults.PublishPass))
	require.Equal(t, "<redacted>", string(*c2.PathDefaults.ReadPass))
	require.Equal(t, "<redacted>", string(*c2.Paths["path1"].PublishPass))
	require.Equal(t, "<redacted>", string(*c2.Paths["path1"].ReadPass))
	require.Equal(t, "<redacted>", string(*c2.Paths["path2"].PublishPass))
	require.Equal(t, "<redacted>", string(*c2.Paths["path2"].ReadPass))
}

func TestRedactSecrets(t *testing.T) {
	c := conf.Conf{
		HLSCDNSecret: "cdnsecret",
		WebRTCICEServers2: []conf.WebRTCICEServer{{
			URL:      "turn:host:3478",
			Username: "u",
			Password: "turnpass",
		}},
		PathDefaults: conf.Path{
			WHEPBearerToken: "defaulttoken",
		},
		Paths: map[string]*conf.Path{
			"cam": {
				SRTReadPassphrase:    "readpassphrase",
				SRTPublishPassphrase: "publishpassphrase",
				WHEPBearerToken:      "wheptoken",
				Forward: conf.Forward{{
					Dest:            "rtmp://host/app",
					WHIPBearerToken: "whiptoken",
				}},
			},
		},
	}

	c2 := redactConfig(&c)

	require.Equal(t, "<redacted>", c2.HLSCDNSecret)
	require.Equal(t, "<redacted>", c2.WebRTCICEServers2[0].Password)
	require.Equal(t, "<redacted>", c2.WebRTCICEServers2[0].Username)
	require.Equal(t, "<redacted>", c2.PathDefaults.WHEPBearerToken)

	cam := c2.Paths["cam"]
	require.Equal(t, "<redacted>", cam.SRTReadPassphrase)
	require.Equal(t, "<redacted>", cam.SRTPublishPassphrase)
	require.Equal(t, "<redacted>", cam.WHEPBearerToken)
	require.Equal(t, "<redacted>", cam.Forward[0].WHIPBearerToken)

	require.Equal(t, "cdnsecret", c.HLSCDNSecret)
	require.Equal(t, "wheptoken", c.Paths["cam"].WHEPBearerToken)
}

func TestRedactSRTURLs(t *testing.T) {
	c := conf.Conf{
		Paths: map[string]*conf.Path{
			"cam": {
				Source: "srt://host:9000?streamid=read:cam:user:pass&passphrase=secret1234&latency=200",
				Forward: conf.Forward{
					{Dest: "srt://host:9001?passphrase=other1234&streamid=publish:x"},
					{Dest: "rtmp://host/app?passphrase=untouched"},
				},
			},
			"plain": {
				Source: "srt://host:9000?latency=200",
			},
		},
	}

	c2 := redactConfig(&c)

	cam := c2.Paths["cam"]
	require.Equal(t, "srt://host:9000?streamid=<redacted>&passphrase=<redacted>&latency=200", cam.Source)
	require.Equal(t, "srt://host:9001?passphrase=<redacted>&streamid=<redacted>", cam.Forward[0].Dest)
	require.Equal(t, "rtmp://host/app?passphrase=untouched", cam.Forward[1].Dest)
	require.Equal(t, "srt://host:9000?latency=200", c2.Paths["plain"].Source)

	require.Equal(t, "srt://host:9000?streamid=read:cam:user:pass&passphrase=secret1234&latency=200",
		c.Paths["cam"].Source)
}

func TestRedactURLUserinfo(t *testing.T) {
	c := conf.Conf{
		AuthHTTPAddress: "http://authuser:authpass@auth.example.com/check",
		AuthJWTJWKS:     "https://jwkuser:jwkpass@jwks.example.com/keys?x=a@b",
		Paths: map[string]*conf.Path{
			"cam": {
				Source: "rtsp://user:pa$$word@192.168.1.10:554/stream/$MTX_PATH",
				Forward: conf.Forward{
					{Dest: "rtmp://pub:secret@host/app/$MTX_PATH"},
					{Dest: "srt://host:9001?passphrase=other1234"},
					{Dest: "rtmp://host/app"},
				},
			},
			"emptypass": {Source: "rtsp://user:@host/stream"},
			"nouser":    {Source: "rtsp://host/stream@x"},
			"onlyuser":  {Source: "rtsp://user@host/stream"},
		},
	}

	c2 := redactConfig(&c)

	require.Equal(t, "http://<redacted>:<redacted>@auth.example.com/check", c2.AuthHTTPAddress)
	require.Equal(t, "https://<redacted>:<redacted>@jwks.example.com/keys?x=a@b", c2.AuthJWTJWKS)

	cam := c2.Paths["cam"]
	require.Equal(t, "rtsp://<redacted>:<redacted>@192.168.1.10:554/stream/$MTX_PATH", cam.Source)
	require.Equal(t, "rtmp://<redacted>:<redacted>@host/app/$MTX_PATH", cam.Forward[0].Dest)
	require.Equal(t, "srt://host:9001?passphrase=<redacted>", cam.Forward[1].Dest)
	require.Equal(t, "rtmp://host/app", cam.Forward[2].Dest)
	require.Equal(t, "rtsp://<redacted>:@host/stream", c2.Paths["emptypass"].Source)
	require.Equal(t, "rtsp://host/stream@x", c2.Paths["nouser"].Source)
	require.Equal(t, "rtsp://<redacted>@host/stream", c2.Paths["onlyuser"].Source)

	require.Equal(t, "rtsp://user:pa$$word@192.168.1.10:554/stream/$MTX_PATH", c.Paths["cam"].Source)
}

func TestRedactLegacyICEServers(t *testing.T) {
	servers := []string{
		"turn:user:pass:host:3478",
		"stun:stun.example.com:3478",
		"turn:user::host:3478",
	}
	c := conf.Conf{WebRTCICEServers: &servers}

	c2 := redactConfig(&c)

	require.Equal(t, []string{
		"turn:<redacted>:<redacted>:host:3478",
		"stun:stun.example.com:3478",
		"turn:<redacted>::host:3478",
	}, *c2.WebRTCICEServers)

	require.Equal(t, "turn:user:pass:host:3478", servers[0])
}

func TestRedactASCForward(t *testing.T) {
	c := conf.Conf{
		Paths: map[string]*conf.Path{
			"live": {
				Forward: conf.Forward{
					{
						ASCURL: "https://user:secret@ingest.example.com/api/v3/GetClientConfiguration",
						ASCKey: "live_12345_secretkey",
					},
				},
			},
		},
	}

	c2 := redactConfig(&c)

	require.Equal(t,
		"https://<redacted>:<redacted>@ingest.example.com/api/v3/GetClientConfiguration",
		c2.Paths["live"].Forward[0].ASCURL,
	)
	require.Equal(t, "<redacted>", c2.Paths["live"].Forward[0].ASCKey)
	require.Equal(t, "live_12345_secretkey", c.Paths["live"].Forward[0].ASCKey)
}
