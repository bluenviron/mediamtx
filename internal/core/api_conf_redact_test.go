package core_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/core"
	"github.com/bluenviron/mediamtx/internal/test"
)

func newConfigAPI(t *testing.T, config string) (*core.Core, *http.Client) {
	t.Helper()

	path := test.CreateTempFile(t, []byte(`api: yes
rtsp: no
rtmp: no
hls: no
webrtc: no
srt: no
moq: no
`+config))
	p, ok := core.New([]string{path})
	require.True(t, ok)
	t.Cleanup(p.Close)

	tr := &http.Transport{}
	t.Cleanup(tr.CloseIdleConnections)
	return p, &http.Client{Transport: tr, Timeout: 2 * time.Second}
}

func configAPIRequest(
	t *testing.T,
	hc *http.Client,
	method string,
	path string,
	body any,
	status int,
) map[string]any {
	t.Helper()

	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		require.NoError(t, err)
	}

	req, err := http.NewRequest(method, "http://localhost:9997/v3/config/"+path, bytes.NewReader(payload))
	require.NoError(t, err)
	res, err := hc.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()

	var out map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&out))
	require.Equal(t, status, res.StatusCode, "%v", out)
	return out
}

func waitConfigAPIReload(t *testing.T, p *core.Core, hc *http.Client, applied func(*conf.Conf) bool) {
	t.Helper()

	require.Eventually(t, func() bool {
		if !applied(p.APIConfigUnredactedSnapshot()) {
			return false
		}
		res, err := hc.Get("http://localhost:9997/v3/config/global/get")
		if err != nil {
			return false
		}
		res.Body.Close()
		return res.StatusCode == http.StatusOK
	}, 3*time.Second, 10*time.Millisecond)
}

func TestAPIConfigInternalUsersSnapshotIsDetached(t *testing.T) {
	p, _ := newConfigAPI(t, `authInternalUsers:
  - user: viewer
    ips: [192.0.2.0/24, 2001:db8::/32]
    permissions:
      - action: read
        path: cam
`)

	items, err := p.APIConfigInternalUsersSnapshot()
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Len(t, items[0].IPs, 2)
	require.Len(t, items[0].Permissions, 1)
	items[0].IPs[0].IP[0] = 198
	items[0].IPs[0].Mask[2] = 0
	items[0].IPs[1] = conf.IPNetwork{}
	items[0].Permissions[0].Path = "other"

	user := p.APIConfigUnredactedSnapshot().AuthInternalUsers[0]
	require.Equal(t, "192.0.2.0/24", user.IPs[0].String())
	require.Equal(t, "2001:db8::/32", user.IPs[1].String())
	require.Equal(t, "cam", user.Permissions[0].Path)
}

func TestAPIConfigGlobalPatchRedactedPasswords(t *testing.T) {
	p, hc := newConfigAPI(t, "authInternalUsers:\n"+
		"  - user: alice\n"+
		"    pass: alicepass\n"+
		"    permissions:\n"+
		"      - action: api\n"+
		"  - user: bob\n"+
		"    pass: bobpass\n"+
		"    permissions:\n"+
		"      - action: api\n"+
		"  - user: any\n"+
		"    permissions:\n"+
		"      - action: api\n")

	out := configAPIRequest(t, hc, http.MethodGet, "global/get", nil, http.StatusOK)
	users := out["authInternalUsers"].([]any)
	require.Equal(t, "<redacted>", users[0].(map[string]any)["pass"])
	require.Equal(t, "<redacted>", users[1].(map[string]any)["pass"])

	users[0], users[1] = users[1], users[0]
	users[0].(map[string]any)["pass"] = "newbobpass"
	out["readTimeout"] = "7s"
	configAPIRequest(t, hc, http.MethodPatch, "global/patch", out, http.StatusOK)
	waitConfigAPIReload(t, p, hc, func(c *conf.Conf) bool { return c.ReadTimeout == conf.Duration(7*time.Second) })

	require.Equal(t, conf.HashableCredential("newbobpass"), p.APIConfigUnredactedSnapshot().AuthInternalUsers[0].Pass)
	require.Equal(t, conf.HashableCredential("alicepass"), p.APIConfigUnredactedSnapshot().AuthInternalUsers[1].Pass)
	require.Equal(t, conf.Duration(7*time.Second), p.APIConfigUnredactedSnapshot().ReadTimeout)

	users[1].(map[string]any)["user"] = "charlie"
	res := configAPIRequest(t, hc, http.MethodPatch, "global/patch", out, http.StatusBadRequest)
	require.Equal(t, "cannot keep redacted password for user \"charlie\": user not found", res["error"])
	require.Equal(t, conf.HashableCredential("alicepass"), p.APIConfigUnredactedSnapshot().AuthInternalUsers[1].Pass)

	configAPIRequest(t, hc, http.MethodPatch, "global/patch", map[string]any{"readTimeout": "8s"}, http.StatusOK)
	waitConfigAPIReload(t, p, hc, func(c *conf.Conf) bool { return c.ReadTimeout == conf.Duration(8*time.Second) })
	require.Equal(t, conf.HashableCredential("alicepass"), p.APIConfigUnredactedSnapshot().AuthInternalUsers[1].Pass)

	users[1].(map[string]any)["user"] = "charlie"
	users[1].(map[string]any)["pass"] = "charliepass"
	configAPIRequest(t, hc, http.MethodPatch, "global/patch", out, http.StatusOK)
	waitConfigAPIReload(t, p, hc, func(c *conf.Conf) bool { return c.AuthInternalUsers[1].User == "charlie" })
	require.Equal(t, conf.HashableCredential("charliepass"), p.APIConfigUnredactedSnapshot().AuthInternalUsers[1].Pass)
}

func TestAPIConfigGlobalPatchRedactedDuplicateUsers(t *testing.T) {
	p, hc := newConfigAPI(t, `authInternalUsers:
  - user: viewer
    pass: firstpass
  - user: viewer
    pass: secondpass
  - user: any
    permissions:
      - action: api
`)
	global := configAPIRequest(t, hc, http.MethodGet, "global/get", nil, http.StatusOK)
	users := global["authInternalUsers"].([]any)
	require.Equal(t, "<redacted>", users[0].(map[string]any)["pass"])
	require.Equal(t, "<redacted>", users[1].(map[string]any)["pass"])
	users[0].(map[string]any)["pass"] = "newpass"

	configAPIRequest(t, hc, http.MethodPatch, "global/patch", map[string]any{"authInternalUsers": users}, http.StatusOK)
	waitConfigAPIReload(t, p, hc, func(c *conf.Conf) bool { return c.AuthInternalUsers[0].Pass == "newpass" })
	require.Equal(t, conf.HashableCredential("secondpass"), p.APIConfigUnredactedSnapshot().AuthInternalUsers[1].Pass)
}

func TestAPIConfigRedactedLegacyAuthURLRoundTrip(t *testing.T) {
	p, hc := newConfigAPI(t, `externalAuthenticationURL: http://authuser:authpass@127.0.0.1:9120/auth
authHTTPExclude:
  - action: api
`)
	global := configAPIRequest(t, hc, http.MethodGet, "global/get", nil, http.StatusOK)
	require.Equal(t, "http://<redacted>:<redacted>@127.0.0.1:9120/auth", global["externalAuthenticationURL"])

	configAPIRequest(t, hc, http.MethodPatch, "global/patch", map[string]any{
		"externalAuthenticationURL": "http://<redacted>:<redacted>@127.0.0.1:9120/new-auth",
	}, http.StatusOK)
	expected := "http://authuser:authpass@127.0.0.1:9120/new-auth"
	waitConfigAPIReload(t, p, hc, func(c *conf.Conf) bool { return c.AuthHTTPAddress == expected })
	require.Equal(t, expected, *p.APIConfigUnredactedSnapshot().ExternalAuthenticationURL)
}

func TestAPIConfigRedactedSecretsRoundTrip(t *testing.T) {
	p, hc := newConfigAPI(t, "hlsCDNSecret: cdnsecret\n"+
		"authHTTPAddress: http://authuser:authpass@127.0.0.1:9120/auth\n"+
		"authJWTJWKS: https://jwkuser:jwkpass@127.0.0.1:9120/keys?x=a@b\n"+
		"authInternalUsers:\n"+
		"  - user: any\n"+
		"    permissions:\n"+
		"      - action: api\n"+
		"webrtcICEServers2:\n"+
		"  - url: turn:host:3478\n"+
		"    username: u\n"+
		"    password: turnpass\n"+
		"paths:\n"+
		"  cam:\n"+
		"    source: rtsp://camuser:campass@127.0.0.1:8554/stream\n"+
		"    sourceOnDemand: yes\n"+
		"    whepBearerToken: wheptoken\n"+
		"    forward:\n"+
		"      - dest: rtmp://pubuser:pubpass@host/app\n"+
		"        whipBearerToken: whiptoken\n"+
		"  srtcam:\n"+
		"    source: srt://127.0.0.1:9000?streamid=read:cam:user:pass&passphrase=secret1234&latency=200\n"+
		"    sourceOnDemand: yes\n"+
		"    forward:\n"+
		"      - dest: srt://host:9001?passphrase=other1234&streamid=publish:x\n")

	global := configAPIRequest(t, hc, http.MethodGet, "global/get", nil, http.StatusOK)
	require.Equal(t, "<redacted>", global["hlsCDNSecret"])
	require.Equal(t, "http://<redacted>:<redacted>@127.0.0.1:9120/auth", global["authHTTPAddress"])
	require.Equal(t, "https://<redacted>:<redacted>@127.0.0.1:9120/keys?x=a@b", global["authJWTJWKS"])
	require.Equal(t, "<redacted>", global["webrtcICEServers2"].([]any)[0].(map[string]any)["password"])
	require.Equal(t, "<redacted>", global["webrtcICEServers2"].([]any)[0].(map[string]any)["username"])

	path := configAPIRequest(t, hc, http.MethodGet, "paths/get/cam", nil, http.StatusOK)
	require.Equal(t, "rtsp://<redacted>:<redacted>@127.0.0.1:8554/stream", path["source"])
	require.Equal(t, "<redacted>", path["whepBearerToken"])
	require.Equal(t, "rtmp://<redacted>:<redacted>@host/app", path["forward"].([]any)[0].(map[string]any)["dest"])

	require.Equal(t, "cdnsecret", p.APIConfigUnredactedSnapshot().HLSCDNSecret)
	require.Equal(t, "wheptoken", p.APIConfigUnredactedSnapshot().Paths["cam"].WHEPBearerToken)

	global["readTimeout"] = "7s"
	configAPIRequest(t, hc, http.MethodPatch, "global/patch", global, http.StatusOK)
	waitConfigAPIReload(t, p, hc, func(c *conf.Conf) bool { return c.ReadTimeout == conf.Duration(7*time.Second) })
	require.Equal(t, "cdnsecret", p.APIConfigUnredactedSnapshot().HLSCDNSecret)
	require.Equal(t, "http://authuser:authpass@127.0.0.1:9120/auth", p.APIConfigUnredactedSnapshot().AuthHTTPAddress)
	require.Equal(t, "https://jwkuser:jwkpass@127.0.0.1:9120/keys?x=a@b", p.APIConfigUnredactedSnapshot().AuthJWTJWKS)
	require.Equal(t, "turnpass", p.APIConfigUnredactedSnapshot().WebRTCICEServers2[0].Password)
	require.Equal(t, "u", p.APIConfigUnredactedSnapshot().WebRTCICEServers2[0].Username)

	path["maxReaders"] = 1
	configAPIRequest(t, hc, http.MethodPatch, "paths/patch/cam", path, http.StatusOK)
	waitConfigAPIReload(t, p, hc, func(c *conf.Conf) bool { return c.Paths["cam"].MaxReaders == 1 })
	cam := p.APIConfigUnredactedSnapshot().Paths["cam"]
	require.Equal(t, "rtsp://camuser:campass@127.0.0.1:8554/stream", cam.Source)
	require.Equal(t, "wheptoken", cam.WHEPBearerToken)
	require.Equal(t, "rtmp://pubuser:pubpass@host/app", cam.Forward[0].Dest)
	require.Equal(t, "whiptoken", cam.Forward[0].WHIPBearerToken)

	path["maxReaders"] = 2
	configAPIRequest(t, hc, http.MethodPost, "paths/replace/cam", path, http.StatusOK)
	waitConfigAPIReload(t, p, hc, func(c *conf.Conf) bool { return c.Paths["cam"].MaxReaders == 2 })
	cam = p.APIConfigUnredactedSnapshot().Paths["cam"]
	require.Equal(t, "rtsp://camuser:campass@127.0.0.1:8554/stream", cam.Source)
	require.Equal(t, "wheptoken", cam.WHEPBearerToken)
	require.Equal(t, "rtmp://pubuser:pubpass@host/app", cam.Forward[0].Dest)
	require.Equal(t, "whiptoken", cam.Forward[0].WHIPBearerToken)

	srtPath := configAPIRequest(t, hc, http.MethodGet, "paths/get/srtcam", nil, http.StatusOK)
	require.Equal(t, "srt://127.0.0.1:9000?streamid=<redacted>&passphrase=<redacted>&latency=200", srtPath["source"])
	require.Equal(t, "srt://host:9001?passphrase=<redacted>&streamid=<redacted>",
		srtPath["forward"].([]any)[0].(map[string]any)["dest"])

	srtPath["maxReaders"] = 1
	configAPIRequest(t, hc, http.MethodPatch, "paths/patch/srtcam", srtPath, http.StatusOK)
	waitConfigAPIReload(t, p, hc, func(c *conf.Conf) bool { return c.Paths["srtcam"].MaxReaders == 1 })
	srtCam := p.APIConfigUnredactedSnapshot().Paths["srtcam"]
	require.Equal(t, "srt://127.0.0.1:9000?streamid=read:cam:user:pass&passphrase=secret1234&latency=200",
		srtCam.Source)
	require.Equal(t, "srt://host:9001?passphrase=other1234&streamid=publish:x", srtCam.Forward[0].Dest)

	srtPath["maxReaders"] = 2
	configAPIRequest(t, hc, http.MethodPost, "paths/replace/srtcam", srtPath, http.StatusOK)
	waitConfigAPIReload(t, p, hc, func(c *conf.Conf) bool { return c.Paths["srtcam"].MaxReaders == 2 })
	srtCam = p.APIConfigUnredactedSnapshot().Paths["srtcam"]
	require.Equal(t, "srt://127.0.0.1:9000?streamid=read:cam:user:pass&passphrase=secret1234&latency=200",
		srtCam.Source)
	require.Equal(t, "srt://host:9001?passphrase=other1234&streamid=publish:x", srtCam.Forward[0].Dest)
}

func TestAPIConfigPathDefaultsRedactedSourceRoundTrip(t *testing.T) {
	const source = "rtsp://user:pass@localhost/stream"
	const redacted = "rtsp://<redacted>:<redacted>@localhost/stream"
	p, hc := newConfigAPI(t, "pathDefaults:\n  source: "+source+"\n")

	defaults := configAPIRequest(t, hc, http.MethodGet, "path-defaults/get", nil, http.StatusOK)
	require.Equal(t, redacted, defaults["source"])

	configAPIRequest(t, hc, http.MethodPatch, "path-defaults/patch", map[string]any{
		"source":     defaults["source"],
		"maxReaders": 1,
	}, http.StatusOK)
	waitConfigAPIReload(t, p, hc, func(c *conf.Conf) bool { return c.PathDefaults.MaxReaders == 1 })
	require.Equal(t, source, p.APIConfigUnredactedSnapshot().PathDefaults.Source)
}

func TestAPIConfigPathsRedactedInheritanceRoundTrip(t *testing.T) {
	for _, ca := range []struct {
		action string
		method string
	}{
		{"patch", http.MethodPatch},
		{"replace", http.MethodPost},
	} {
		t.Run(ca.action, func(t *testing.T) {
			const source = "rtsp://camera:default-secret@localhost/stream"
			const dest = "rtmp://publisher:forward-secret@localhost/live"
			const passphrase = "default-passphrase"
			const token = "default-token"
			p, hc := newConfigAPI(t, "pathDefaults:\n"+
				"  sourceOnDemand: yes\n"+
				"  source: "+source+"\n"+
				"  srtReadPassphrase: "+passphrase+"\n"+
				"  forward:\n"+
				"    - dest: "+dest+"\n"+
				"      whipBearerToken: "+token+"\n"+
				"paths:\n"+
				"  inherited:\n"+
				"  explicit:\n"+
				"    source: "+source+"\n"+
				"    srtReadPassphrase: "+passphrase+"\n"+
				"    forward:\n"+
				"      - dest: "+dest+"\n"+
				"        whipBearerToken: "+token+"\n")

			for _, name := range []string{"inherited", "explicit"} {
				path := configAPIRequest(t, hc, http.MethodGet, "paths/get/"+name, nil, http.StatusOK)
				path["maxReaders"] = 2
				configAPIRequest(t, hc, ca.method, "paths/"+ca.action+"/"+name, path, http.StatusOK)
				waitConfigAPIReload(t, p, hc, func(c *conf.Conf) bool { return c.Paths[name].MaxReaders == 2 })
			}

			const newSource = "rtsp://camera:rotated-secret@localhost/stream"
			const newDest = "rtmp://publisher:rotated-forward-secret@localhost/live"
			const newPassphrase = "rotated-passphrase"
			const newToken = "rotated-token"
			configAPIRequest(t, hc, http.MethodPatch, "path-defaults/patch", map[string]any{
				"source":            newSource,
				"srtReadPassphrase": newPassphrase,
				"forward":           conf.Forward{{Dest: newDest, WHIPBearerToken: newToken}},
			}, http.StatusOK)
			waitConfigAPIReload(t, p, hc, func(c *conf.Conf) bool { return c.PathDefaults.Source == newSource })

			paths := p.APIConfigUnredactedSnapshot().Paths
			require.Equal(t, newSource, paths["inherited"].Source)
			require.Equal(t, newPassphrase, paths["inherited"].SRTReadPassphrase)
			require.Equal(t, conf.Forward{{
				Dest: newDest, WHIPBearerToken: newToken, MoQTransport: conf.MoQTransportQUIC,
			}}, paths["inherited"].Forward)
			require.Equal(t, source, paths["explicit"].Source)
			require.Equal(t, passphrase, paths["explicit"].SRTReadPassphrase)
			require.Equal(t, conf.Forward{{
				Dest: dest, WHIPBearerToken: token, MoQTransport: conf.MoQTransportQUIC,
			}}, paths["explicit"].Forward)
		})
	}
}

func TestAPIConfigPathsEditedInheritedRedactedFields(t *testing.T) {
	for _, ca := range []struct {
		action string
		method string
	}{
		{"patch", http.MethodPatch},
		{"replace", http.MethodPost},
	} {
		t.Run(ca.action, func(t *testing.T) {
			p, hc := newConfigAPI(t, `pathDefaults:
  sourceOnDemand: yes
  source: rtsp://camera:default-secret@localhost/stream
  forward:
    - dest: rtmp://publisher:forward-secret@localhost/live
      whipBearerToken: default-token
paths:
  cam:
`)
			endpoint := "paths/" + ca.action + "/cam"
			res := configAPIRequest(t, hc, ca.method, endpoint, map[string]any{
				"source": "rtsp://<redacted>:<redacted>@example.test/stream",
			}, http.StatusBadRequest)
			require.Contains(t, res["error"], "'source' cannot contain \"<redacted>\"")

			const newDest = "rtmp://publisher:new-secret@example.test/live"
			res = configAPIRequest(t, hc, ca.method, endpoint, map[string]any{
				"forward": conf.Forward{{Dest: newDest, WHIPBearerToken: "<redacted>"}},
			}, http.StatusBadRequest)
			require.Contains(t, res["error"], "'whipBearerToken' cannot be \"<redacted>\"")

			const newSource = "rtsp://camera:new-secret@example.test/stream"
			forward := conf.Forward{{Dest: newDest, WHIPBearerToken: "new-token", MoQTransport: conf.MoQTransportQUIC}}
			configAPIRequest(t, hc, ca.method, endpoint, map[string]any{
				"source":  newSource,
				"forward": forward,
			}, http.StatusOK)
			waitConfigAPIReload(t, p, hc, func(c *conf.Conf) bool { return c.Paths["cam"].Source == newSource })
			require.Equal(t, forward, p.APIConfigUnredactedSnapshot().Paths["cam"].Forward)
		})
	}
}

func TestAPIConfigPathsEditInheritedForwardList(t *testing.T) {
	old := conf.Forward{
		{Dest: "rtmp://publisher:forward-secret@localhost/live", MoQTransport: conf.MoQTransportQUIC},
		{Dest: "srt://localhost:9001?passphrase=other1234&streamid=publish:x", MoQTransport: conf.MoQTransportQUIC},
		{Dest: "whips://localhost/live", WHIPBearerToken: "default-token", MoQTransport: conf.MoQTransportQUIC},
	}
	newDest := conf.ForwardDest{Dest: "rtsp://localhost/extra", MoQTransport: conf.MoQTransportQUIC}

	for _, action := range []struct {
		name   string
		method string
	}{
		{"patch", http.MethodPatch},
		{"replace", http.MethodPost},
	} {
		for _, edit := range []struct {
			name  string
			order []int
		}{
			{"append", []int{0, 1, 2, 3}},
			{"remove_and_reorder", []int{2, 0}},
		} {
			t.Run(action.name+"/"+edit.name, func(t *testing.T) {
				p, hc := newConfigAPI(t, "pathDefaults:\n"+
					"  forward:\n"+
					"    - dest: "+old[0].Dest+"\n"+
					"    - dest: "+old[1].Dest+"\n"+
					"    - dest: "+old[2].Dest+"\n"+
					"      whipBearerToken: "+old[2].WHIPBearerToken+"\n"+
					"paths:\n  cam:\n")
				defaults := p.APIConfigUnredactedSnapshot().PathDefaults.Forward

				path := configAPIRequest(t, hc, http.MethodGet, "paths/get/cam", nil, http.StatusOK)
				redacted := path["forward"].([]any)
				require.Equal(t, "rtmp://<redacted>:<redacted>@localhost/live", redacted[0].(map[string]any)["dest"])
				require.Equal(t, "srt://localhost:9001?passphrase=<redacted>&streamid=<redacted>",
					redacted[1].(map[string]any)["dest"])
				require.Equal(t, "<redacted>", redacted[2].(map[string]any)["whipBearerToken"])

				choices := slices.Concat(redacted, []any{newDest})
				unredacted := slices.Concat(old, conf.Forward{newDest})
				forward := make([]any, len(edit.order))
				want := make(conf.Forward, len(edit.order))
				for i, index := range edit.order {
					forward[i] = choices[index]
					want[i] = unredacted[index]
				}
				path["forward"] = forward
				path["maxReaders"] = 1
				configAPIRequest(t, hc, action.method, "paths/"+action.name+"/cam", path, http.StatusOK)
				waitConfigAPIReload(t, p, hc, func(c *conf.Conf) bool { return c.Paths["cam"].MaxReaders == 1 })
				snapshot := p.APIConfigUnredactedSnapshot()
				require.Equal(t, want, snapshot.Paths["cam"].Forward)
				require.Equal(t, defaults, snapshot.PathDefaults.Forward)
			})
		}
	}
}

func TestAPIConfigPathsAmbiguousInheritedForwardCredentials(t *testing.T) {
	_, hc := newConfigAPI(t, `pathDefaults:
  forward:
    - dest: whips://localhost/live
      whipBearerToken: first-token
    - dest: whips://localhost/live
      whipBearerToken: second-token
paths:
  cam:
`)

	path := configAPIRequest(t, hc, http.MethodGet, "paths/get/cam", nil, http.StatusOK)
	redacted := path["forward"].([]any)
	require.Equal(t, redacted[0], redacted[1])
	path["forward"] = append(redacted, map[string]any{"dest": "rtsp://localhost/extra"})
	res := configAPIRequest(t, hc, http.MethodPatch, "paths/patch/cam", path, http.StatusBadRequest)
	require.Contains(t, res["error"], "'whipBearerToken' cannot be \"<redacted>\"")
}

func TestAPIConfigPathDefaultsInvalidURLsDoNotExposeCredentials(t *testing.T) {
	const source = "rtsp://camera:source-secret@localhost/stream"
	const dest = "rtmp://publisher:forward-secret@localhost/live"
	logPath := filepath.Join(t.TempDir(), "mediamtx.log")
	p, hc := newConfigAPI(t, "logDestinations: [file]\nlogFile: "+logPath+"\n"+
		"pathDefaults:\n  source: "+source+"\n  forward:\n  - dest: "+dest+"\n")

	res := configAPIRequest(t, hc, http.MethodPatch, "path-defaults/patch", map[string]any{
		"source": "rtsp://<redacted>:<redacted>@localhost:invalid/stream",
	}, http.StatusBadRequest)
	require.Equal(t, "pathDefaults: 'source': not a valid URL", res["error"])

	res = configAPIRequest(t, hc, http.MethodPatch, "path-defaults/patch", map[string]any{
		"forward": []map[string]any{{
			"dest": "rtmp://<redacted>:<redacted>@localhost:invalid/live",
		}},
	}, http.StatusBadRequest)
	require.Equal(t, "pathDefaults: invalid 'forward': entry 0: 'dest': not a valid URL", res["error"])

	defaults := p.APIConfigUnredactedSnapshot().PathDefaults
	require.Equal(t, source, defaults.Source)
	require.Equal(t, dest, defaults.Forward[0].Dest)

	logs, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Contains(t, string(logs), "pathDefaults: 'source': not a valid URL")
	require.Contains(t, string(logs), "pathDefaults: invalid 'forward': entry 0: 'dest': not a valid URL")
	require.NotContains(t, string(logs), "source-secret")
	require.NotContains(t, string(logs), "forward-secret")
}

func TestAPIConfigRedactedLegacyICEServersRoundTrip(t *testing.T) {
	p, hc := newConfigAPI(t, "authInternalUsers:\n"+
		"  - user: any\n"+
		"    permissions:\n"+
		"      - action: api\n"+
		"webrtcICEServers:\n"+
		"  - turn:turnuser:turnpass:host:3478\n"+
		"  - stun:stun.example.com:3478\n")

	global := configAPIRequest(t, hc, http.MethodGet, "global/get", nil, http.StatusOK)
	require.Equal(t, []any{
		"turn:<redacted>:<redacted>:host:3478",
		"stun:stun.example.com:3478",
	}, global["webrtcICEServers"])

	global["readTimeout"] = "7s"
	configAPIRequest(t, hc, http.MethodPatch, "global/patch", global, http.StatusOK)
	waitConfigAPIReload(t, p, hc, func(c *conf.Conf) bool { return c.ReadTimeout == conf.Duration(7*time.Second) })
	require.Equal(t, []string{
		"turn:turnuser:turnpass:host:3478",
		"stun:stun.example.com:3478",
	}, *p.APIConfigUnredactedSnapshot().WebRTCICEServers)
}

func TestAPIConfigPathsRedactedLegacyPasswordsRoundTrip(t *testing.T) {
	p, hc := newConfigAPI(t, "pathDefaults:\n"+
		"  publishUser: publisher\n"+
		"  publishPass: defaultpubpass\n"+
		"  readUser: reader\n"+
		"  readPass: defaultreadpass\n"+
		"  whepBearerToken: defaulttoken\n"+
		"paths:\n"+
		"  cam:\n"+
		"    publishPass: campubpass\n"+
		"    readPass: camreadpass\n"+
		"  other:\n"+
		"  all_others:\n")

	defaults := configAPIRequest(t, hc, http.MethodGet, "path-defaults/get", nil, http.StatusOK)
	require.Equal(t, "<redacted>", defaults["publishPass"])
	require.Equal(t, "<redacted>", defaults["readPass"])
	require.Equal(t, defaults, configAPIRequest(t, hc, http.MethodGet, "pathdefaults/get", nil, http.StatusOK))
	defaults["maxReaders"] = 1
	configAPIRequest(t, hc, http.MethodPatch, "path-defaults/patch", defaults, http.StatusOK)
	waitConfigAPIReload(t, p, hc, func(c *conf.Conf) bool { return c.PathDefaults.MaxReaders == 1 })
	require.Equal(t, "defaultpubpass", string(*p.APIConfigUnredactedSnapshot().PathDefaults.PublishPass))
	require.Equal(t, "defaultreadpass", string(*p.APIConfigUnredactedSnapshot().PathDefaults.ReadPass))

	path := configAPIRequest(t, hc, http.MethodGet, "paths/get/cam", nil, http.StatusOK)
	require.Equal(t, "<redacted>", path["publishPass"])
	require.Equal(t, "<redacted>", path["readPass"])
	path["maxReaders"] = 2
	configAPIRequest(t, hc, http.MethodPatch, "paths/patch/cam", path, http.StatusOK)
	waitConfigAPIReload(t, p, hc, func(c *conf.Conf) bool { return c.Paths["cam"].MaxReaders == 2 })
	require.Equal(t, "campubpass", string(*p.APIConfigUnredactedSnapshot().Paths["cam"].PublishPass))
	require.Equal(t, "camreadpass", string(*p.APIConfigUnredactedSnapshot().Paths["cam"].ReadPass))

	path["maxReaders"] = 3
	configAPIRequest(t, hc, http.MethodPost, "paths/replace/cam", path, http.StatusOK)
	waitConfigAPIReload(t, p, hc, func(c *conf.Conf) bool { return c.Paths["cam"].MaxReaders == 3 })
	require.Equal(t, "campubpass", string(*p.APIConfigUnredactedSnapshot().Paths["cam"].PublishPass))
	require.Equal(t, "camreadpass", string(*p.APIConfigUnredactedSnapshot().Paths["cam"].ReadPass))

	list := configAPIRequest(t, hc, http.MethodGet, "paths/list?search=other", nil, http.StatusOK)
	items := list["items"].([]any)
	require.Len(t, items, 2)
	for _, item := range items {
		require.Equal(t, "<redacted>", item.(map[string]any)["readPass"])
	}
	inherited := configAPIRequest(t, hc, http.MethodGet, "paths/get/other", nil, http.StatusOK)
	require.Equal(t, "<redacted>", inherited["readPass"])
	inherited["maxReaders"] = 2
	configAPIRequest(t, hc, http.MethodPost, "paths/replace/other", inherited, http.StatusOK)
	waitConfigAPIReload(t, p, hc, func(c *conf.Conf) bool { return c.Paths["other"].MaxReaders == 2 })
	require.Equal(t, "defaultreadpass", string(*p.APIConfigUnredactedSnapshot().Paths["other"].ReadPass))

	body := map[string]any{"whepBearerToken": "<redacted>"}
	for _, action := range []string{"add", "replace"} {
		res := configAPIRequest(t, hc, http.MethodPost, "paths/"+action+"/missing", body, http.StatusBadRequest)
		require.Contains(t, res["error"], "'whepBearerToken' cannot be \"<redacted>\"")
		require.NotContains(t, p.APIConfigUnredactedSnapshot().Paths, "missing")
	}
}
