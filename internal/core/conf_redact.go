package core

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/bluenviron/mediamtx/internal/conf"
)

func replaceSRTSecretParams(s string, replace func(name string, value string) string) string {
	var out strings.Builder
	last := 0
	for _, param := range conf.SRTSecretParams(s) {
		value := s[param.ValueStart:param.ValueEnd]
		if replaced := replace(param.Name, value); replaced != value {
			out.WriteString(s[last:param.ValueStart])
			out.WriteString(replaced)
			last = param.ValueEnd
		}
	}
	if last == 0 {
		return s
	}
	out.WriteString(s[last:])
	return out.String()
}

func findSRTSecretParam(s string, name string) (string, bool) {
	for _, param := range conf.SRTSecretParams(s) {
		if param.Name == name {
			return s[param.ValueStart:param.ValueEnd], true
		}
	}
	return "", false
}

func redactSecretString(s string) string {
	if s == "" {
		return s
	}
	return conf.RedactedCredential
}

func redactSecretCredential(c conf.HashableCredential) conf.HashableCredential {
	return conf.HashableCredential(redactSecretString(string(c)))
}

func redactLegacyICEServer(server string) string {
	parts := strings.SplitN(server, ":", 4)
	if len(parts) != 4 {
		return server
	}
	parts[1] = redactSecretString(parts[1])
	parts[2] = redactSecretString(parts[2])
	return strings.Join(parts, ":")
}

func redactURL(s string) string {
	if strings.HasPrefix(s, "srt://") {
		return replaceSRTSecretParams(s, func(_ string, value string) string {
			return redactSecretString(value)
		})
	}

	if strings.HasPrefix(s, "rtmp://") || strings.HasPrefix(s, "rtmps://") {
		if base, streamKey, _ := strings.Cut(s, "#"); streamKey != "" {
			s = base + "#" + conf.RedactedCredential
		}
	}

	u := conf.SplitURLUserinfo(s)
	if !u.HasValue {
		return s
	}
	return u.Join(redactSecretString(u.User), redactSecretString(u.Pass))
}

func redactForwardDest(dest conf.ForwardDest) conf.ForwardDest {
	dest.Dest = redactURL(dest.Dest)
	dest.WHIPBearerToken = redactSecretString(dest.WHIPBearerToken)
	return dest
}

func redactPath(p *conf.Path) {
	p.Source = redactURL(p.Source)

	p.SRTReadPassphrase = redactSecretString(p.SRTReadPassphrase)
	p.SRTPublishPassphrase = redactSecretString(p.SRTPublishPassphrase)
	p.WHEPBearerToken = redactSecretString(p.WHEPBearerToken)

	for i := range p.Forward {
		p.Forward[i] = redactForwardDest(p.Forward[i])
	}

	if p.PublishPass != nil {
		*p.PublishPass = redactSecretCredential(*p.PublishPass)
	}
	if p.ReadPass != nil {
		*p.ReadPass = redactSecretCredential(*p.ReadPass)
	}
}

func redactConfig(c *conf.Conf) *conf.Conf {
	c = c.Clone()

	for i := range c.AuthInternalUsers {
		c.AuthInternalUsers[i].Pass = redactSecretCredential(c.AuthInternalUsers[i].Pass)
	}

	c.HLSCDNSecret = redactSecretString(c.HLSCDNSecret)

	if c.WebRTCICEServers != nil {
		for i, server := range *c.WebRTCICEServers {
			(*c.WebRTCICEServers)[i] = redactLegacyICEServer(server)
		}
	}
	c.AuthHTTPAddress = redactURL(c.AuthHTTPAddress)
	c.AuthJWTJWKS = redactURL(c.AuthJWTJWKS)

	if c.ExternalAuthenticationURL != nil {
		redacted := redactURL(*c.ExternalAuthenticationURL)
		c.ExternalAuthenticationURL = &redacted
	}

	for i := range c.WebRTCICEServers2 {
		c.WebRTCICEServers2[i].Username = redactSecretString(c.WebRTCICEServers2[i].Username)
		c.WebRTCICEServers2[i].Password = redactSecretString(c.WebRTCICEServers2[i].Password)
	}

	redactPath(&c.PathDefaults)

	for _, pathConf := range c.Paths {
		redactPath(pathConf)
	}

	return c
}

func restoreSecret[T ~string](s T, old T) T {
	if s == conf.RedactedCredential {
		return old
	}
	return s
}

func restoreLegacyICEServer(server string, old string) string {
	parts := strings.SplitN(server, ":", 4)
	oldParts := strings.SplitN(old, ":", 4)
	if len(parts) != 4 || len(oldParts) != 4 {
		return server
	}
	parts[1] = restoreSecret(parts[1], oldParts[1])
	parts[2] = restoreSecret(parts[2], oldParts[2])
	return strings.Join(parts, ":")
}

func restoreURL(s string, old string) string {
	newScheme, _, _ := strings.Cut(s, "://")

	switch newScheme {
	case "srt":
		return replaceSRTSecretParams(s, func(name string, value string) string {
			if value == conf.RedactedCredential {
				if oldValue, ok := findSRTSecretParam(old, name); ok {
					return oldValue
				}
			}
			return value
		})

	case "rtmp", "rtmps":
		oldScheme, _, _ := strings.Cut(old, "://")
		base, streamKey, _ := strings.Cut(s, "#")
		_, oldKey, _ := strings.Cut(old, "#")
		if strings.TrimSuffix(newScheme, "s") == strings.TrimSuffix(oldScheme, "s") &&
			streamKey == conf.RedactedCredential && oldKey != "" {
			s = base + "#" + oldKey
		}
	}

	u := conf.SplitURLUserinfo(s)
	oldU := conf.SplitURLUserinfo(old)
	if !u.HasValue || !oldU.HasValue {
		return s
	}
	return u.Join(restoreSecret(u.User, oldU.User), restoreSecret(u.Pass, oldU.Pass))
}

func restoreURLField(values reflect.Value, name string, old string) {
	field := values.FieldByName(name)
	if !field.IsValid() || field.IsNil() {
		return
	}
	field.Elem().SetString(restoreURL(field.Elem().String(), old))
}

func restoreStringField(values reflect.Value, name string, old string) {
	field := values.FieldByName(name)
	if !field.IsValid() || field.IsNil() {
		return
	}
	field.Elem().SetString(restoreSecret(field.Elem().String(), old))
}

// restoreRedactedPathValues replaces redacted values, as returned by the API,
// with the corresponding values of the old path.
func restoreRedactedPathValues(values any, old *conf.Path) {
	rv := reflect.ValueOf(values).Elem()

	restoreURLField(rv, "Source", old.Source)
	restoreStringField(rv, "SRTReadPassphrase", old.SRTReadPassphrase)
	restoreStringField(rv, "SRTPublishPassphrase", old.SRTPublishPassphrase)
	restoreStringField(rv, "WHEPBearerToken", old.WHEPBearerToken)

	if old.PublishPass != nil {
		restoreStringField(rv, "PublishPass", string(*old.PublishPass))
	}
	if old.ReadPass != nil {
		restoreStringField(rv, "ReadPass", string(*old.ReadPass))
	}

	forward := rv.FieldByName("Forward")
	if forward.IsValid() && !forward.IsNil() {
		dests := *forward.Interface().(*conf.Forward)
		for i := range dests {
			if i >= len(old.Forward) {
				break
			}
			dests[i].Dest = restoreURL(dests[i].Dest, old.Forward[i].Dest)
			dests[i].WHIPBearerToken = restoreSecret(dests[i].WHIPBearerToken, old.Forward[i].WHIPBearerToken)
		}
	}
}

func restoreGlobalUserPasswords(values reflect.Value, oldUsers []conf.AuthInternalUser) error {
	usersField := values.FieldByName("AuthInternalUsers")
	if !usersField.IsNil() {
		users := usersField.Elem().Interface().([]conf.AuthInternalUser)
		passwords := make(map[conf.HashableCredential][]conf.HashableCredential)
		for _, user := range oldUsers {
			passwords[user.User] = append(passwords[user.User], user.Pass)
		}

		for i := range users {
			oldPasswords := passwords[users[i].User]
			if users[i].Pass == conf.RedactedCredential {
				if len(oldPasswords) == 0 {
					return fmt.Errorf("cannot keep redacted password for user %q: user not found", users[i].User)
				}
				users[i].Pass = oldPasswords[0]
			}
			if len(oldPasswords) != 0 {
				passwords[users[i].User] = oldPasswords[1:]
			}
		}
	}
	return nil
}

// restoreRedactedGlobalValues replaces redacted values, as returned by the API,
// with the corresponding values of the old configuration.
func restoreRedactedGlobalValues(values any, old *conf.Conf) error {
	rv := reflect.ValueOf(values).Elem()

	if err := restoreGlobalUserPasswords(rv, old.AuthInternalUsers); err != nil {
		return err
	}

	restoreStringField(rv, "HLSCDNSecret", old.HLSCDNSecret)
	restoreURLField(rv, "AuthHTTPAddress", old.AuthHTTPAddress)
	restoreURLField(rv, "AuthJWTJWKS", old.AuthJWTJWKS)
	restoreURLField(rv, "ExternalAuthenticationURL", old.AuthHTTPAddress)

	legacyICEServers := rv.FieldByName("WebRTCICEServers")
	if !legacyICEServers.IsNil() && old.WebRTCICEServers != nil {
		servers := *legacyICEServers.Interface().(*[]string)
		for i := range servers {
			if i >= len(*old.WebRTCICEServers) {
				break
			}
			servers[i] = restoreLegacyICEServer(servers[i], (*old.WebRTCICEServers)[i])
		}
	}

	iceServers := rv.FieldByName("WebRTCICEServers2")
	if !iceServers.IsNil() {
		servers := *iceServers.Interface().(*[]conf.WebRTCICEServer)
		for i := range servers {
			if i >= len(old.WebRTCICEServers2) {
				break
			}
			servers[i].Username = restoreSecret(servers[i].Username, old.WebRTCICEServers2[i].Username)
			servers[i].Password = restoreSecret(servers[i].Password, old.WebRTCICEServers2[i].Password)
		}
	}
	return nil
}
