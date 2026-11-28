package auth_test

import (
	"net"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
)

func TestAuthLegacyPath(t *testing.T) {
	paths := map[string]*conf.Path{
		"camera": {
			Name:        "camera",
			ReadUser:    new(conf.Credential("reader")),
			ReadPass:    new(conf.Credential("readpass")),
			PublishUser: new(conf.Credential("publisher")),
			PublishPass: new(conf.Credential("publishpass")),
		},
		"all_others": {
			Name:   "all_others",
			Regexp: regexp.MustCompile(`^.*$`),
		},
	}
	m := &auth.Manager{
		Method:                   conf.AuthMethodInternal,
		HasDeprecatedCredentials: true,
		PathConfs:                paths,
		InternalUsers: []conf.AuthInternalUser{{
			User: "any",
			Permissions: []conf.AuthInternalUserPermission{
				{Action: conf.AuthActionRead},
				{Action: conf.AuthActionPublish},
				{Action: conf.AuthActionPlayback},
			},
		}},
	}

	for _, ca := range []struct {
		action conf.AuthAction
		user   string
		pass   string
	}{
		{conf.AuthActionRead, "reader", "readpass"},
		{conf.AuthActionPlayback, "reader", "readpass"},
		{conf.AuthActionPublish, "publisher", "publishpass"},
	} {
		t.Run(string(ca.action), func(t *testing.T) {
			req := &auth.Request{
				Action:               ca.action,
				Path:                 "camera",
				Credentials:          &auth.Credentials{},
				IP:                   net.ParseIP("192.0.2.1"),
				EnableAskCredentials: true,
			}
			_, authErr := m.Authenticate(req)
			require.NotNil(t, authErr)
			require.True(t, authErr.AskCredentials)

			req.Credentials = &auth.Credentials{User: ca.user, Pass: "wrong"}
			_, authErr = m.Authenticate(req)
			require.NotNil(t, authErr)
			require.False(t, authErr.AskCredentials)

			req.Credentials.Pass = ca.pass
			res, authErr := m.Authenticate(req)
			require.Nil(t, authErr)
			require.Equal(t, ca.user, res.User)

			req.Path = "other"
			req.Credentials = &auth.Credentials{}
			_, authErr = m.Authenticate(req)
			require.Nil(t, authErr)
		})
	}
}

func TestAuthLegacyIPAndCustomVerifier(t *testing.T) {
	var ips conf.IPNetworks
	require.NoError(t, ips.UnmarshalEnv("", "2001:db8::/32"))
	pathConf := &conf.Path{
		Name:     `~^camera[0-9]+$`,
		Regexp:   regexp.MustCompile(`^camera[0-9]+$`),
		ReadUser: new(conf.Credential("reader")),
		ReadPass: new(conf.Credential("readpass")),
		ReadIPs:  &ips,
	}
	m := &auth.Manager{
		Method:                   conf.AuthMethodInternal,
		HasDeprecatedCredentials: true,
		PathConfs:                map[string]*conf.Path{pathConf.Name: pathConf},
	}
	req := &auth.Request{
		Action:      conf.AuthActionRead,
		Path:        "camera1",
		Credentials: &auth.Credentials{},
		IP:          net.ParseIP("192.0.2.1"),
		CustomVerifyFunc: func(user, pass string) bool {
			return user == "reader" && pass == "readpass"
		},
	}
	_, authErr := m.Authenticate(req)
	require.NotNil(t, authErr)

	req.IP = net.ParseIP("2001:db8::1")
	_, authErr = m.Authenticate(req)
	require.Nil(t, authErr)

	updated := *pathConf
	updated.ReadIPs = nil
	m.ReloadPathConfs(map[string]*conf.Path{updated.Name: &updated})
	_, authErr = m.Authenticate(req)
	require.NotNil(t, authErr)

	req.IP = net.ParseIP("192.0.2.1")
	_, authErr = m.Authenticate(req)
	require.Nil(t, authErr)

	m.ReloadPathConfs(nil)
	_, authErr = m.Authenticate(req)
	require.NotNil(t, authErr)
}

func TestAuthLegacyDoesNotOverrideExternalMethods(t *testing.T) {
	for _, method := range []conf.AuthMethod{conf.AuthMethodHTTP, conf.AuthMethodJWT} {
		t.Run(string(method), func(t *testing.T) {
			exclude := []conf.AuthInternalUserPermission{{Action: conf.AuthActionRead}}
			m := &auth.Manager{
				Method:                   method,
				HasDeprecatedCredentials: true,
				HTTPExclude:              exclude,
				JWTExclude:               exclude,
			}
			_, err := m.Authenticate(&auth.Request{
				Action:      conf.AuthActionRead,
				Credentials: &auth.Credentials{},
			})
			require.Nil(t, err)
		})
	}
}

func TestAuthLegacyManagement(t *testing.T) {
	m := &auth.Manager{Method: conf.AuthMethodInternal, HasDeprecatedCredentials: true}
	for _, action := range []conf.AuthAction{conf.AuthActionAPI, conf.AuthActionMetrics, conf.AuthActionPprof} {
		for _, ca := range []struct {
			ip      string
			allowed bool
		}{
			{"127.0.0.1", true},
			{"::1", true},
			{"127.0.0.2", false},
			{"192.0.2.1", false},
		} {
			_, authErr := m.Authenticate(&auth.Request{
				Action:      action,
				Credentials: &auth.Credentials{},
				IP:          net.ParseIP(ca.ip),
			})
			require.Equal(t, ca.allowed, authErr == nil, "%s from %s", action, ca.ip)
		}
	}
}
