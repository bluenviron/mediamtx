package core

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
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

	u := conf.SplitURLUserinfo(s)
	if !u.HasValue {
		return s
	}
	return u.Join(redactSecretString(u.User), redactSecretString(u.Pass))
}

func redactForward(forward conf.Forward) conf.Forward {
	redacted := slices.Clone(forward)
	for i := range redacted {
		redacted[i].Dest = redactURL(redacted[i].Dest)
		redacted[i].WHIPBearerToken = redactSecretString(redacted[i].WHIPBearerToken)
	}
	return redacted
}

func redactPath(p *conf.Path) {
	p.Source = redactURL(p.Source)

	p.SRTReadPassphrase = redactSecretString(p.SRTReadPassphrase)
	p.SRTPublishPassphrase = redactSecretString(p.SRTPublishPassphrase)
	p.WHEPBearerToken = redactSecretString(p.WHEPBearerToken)

	p.Forward = redactForward(p.Forward)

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
	if strings.HasPrefix(s, "srt://") {
		return replaceSRTSecretParams(s, func(name string, value string) string {
			if value == conf.RedactedCredential {
				if oldValue, ok := findSRTSecretParam(old, name); ok {
					return oldValue
				}
			}
			return value
		})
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

func restoreForward(forward conf.Forward, old conf.Forward) {
	for i := range min(len(forward), len(old)) {
		forward[i].Dest = restoreURL(forward[i].Dest, old[i].Dest)
		forward[i].WHIPBearerToken = restoreSecret(forward[i].WHIPBearerToken, old[i].WHIPBearerToken)
	}
}

func normalizeForwardDest(dest conf.ForwardDest) conf.ForwardDest {
	dest.MoQTransport = cmp.Or(dest.MoQTransport, conf.MoQTransportQUIC)
	return dest
}

func restoreUnchangedForwardEntries(forward conf.Forward, old conf.Forward, redacted conf.Forward) {
	matches := make(map[conf.ForwardDest]*conf.ForwardDest)
	for i, dest := range redacted {
		if dest == old[i] {
			continue
		}
		key := normalizeForwardDest(dest)
		if _, exists := matches[key]; exists {
			matches[key] = nil
		} else {
			matches[key] = &old[i]
		}
	}

	for i, dest := range forward {
		key := normalizeForwardDest(dest)
		if match := matches[key]; match != nil {
			forward[i].Dest = match.Dest
			forward[i].WHIPBearerToken = match.WHIPBearerToken
			delete(matches, key)
		}
	}
}

func restoreRedactedForwardField(values reflect.Value, overrides reflect.Value, old conf.Forward) {
	field := values.FieldByName("Forward")
	if field.IsNil() {
		return
	}

	forward := *field.Interface().(*conf.Forward)
	if !overrides.IsValid() || !overrides.FieldByName("Forward").IsNil() {
		restoreForward(forward, old)
		return
	}

	redacted := redactForward(old)
	if slices.Equal(redacted, old) {
		return
	}
	if slices.EqualFunc(forward, redacted, func(a conf.ForwardDest, b conf.ForwardDest) bool {
		return normalizeForwardDest(a) == normalizeForwardDest(b)
	}) {
		field.SetZero()
		return
	}

	restoreUnchangedForwardEntries(forward, old, redacted)
}

func equalPathSecret[T ~string](a T, b T) bool {
	return a == b
}

func restoreRedactedPathField[T any](
	values reflect.Value,
	overrides reflect.Value,
	name string,
	old T,
	redact func(T) T,
	restore func(T, T) T,
	equal func(T, T) bool,
) {
	field := values.FieldByName(name)
	if field.IsNil() {
		return
	}

	value := field.Interface().(*T)
	if !overrides.IsValid() || !overrides.FieldByName(name).IsNil() {
		*value = restore(*value, old)
		return
	}

	redacted := redact(old)
	if equal(*value, redacted) && !equal(redacted, old) {
		field.SetZero()
	}
	// Leave placeholders in edited inherited fields for config validation to reject.
}

func restoreRedactedPathValues(values any, old *conf.Path, oldOverrides *conf.OptionalPath) {
	rv := reflect.ValueOf(values).Elem()
	var overrides reflect.Value
	if oldOverrides != nil {
		overrides = reflect.ValueOf(oldOverrides.Values).Elem()
	}

	restoreRedactedPathField(rv, overrides, "Source", old.Source, redactURL, restoreURL, equalPathSecret)
	restoreRedactedPathField(rv, overrides, "SRTReadPassphrase", old.SRTReadPassphrase,
		redactSecretString, restoreSecret, equalPathSecret)
	restoreRedactedPathField(rv, overrides, "SRTPublishPassphrase", old.SRTPublishPassphrase,
		redactSecretString, restoreSecret, equalPathSecret)
	restoreRedactedPathField(rv, overrides, "WHEPBearerToken", old.WHEPBearerToken,
		redactSecretString, restoreSecret, equalPathSecret)
	restoreRedactedForwardField(rv, overrides, old.Forward)

	if old.PublishPass != nil {
		restoreRedactedPathField(rv, overrides, "PublishPass", *old.PublishPass,
			redactSecretCredential, restoreSecret, equalPathSecret)
	}
	if old.ReadPass != nil {
		restoreRedactedPathField(rv, overrides, "ReadPass", *old.ReadPass,
			redactSecretCredential, restoreSecret, equalPathSecret)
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
