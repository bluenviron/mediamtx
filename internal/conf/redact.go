package conf

import (
	"fmt"
	"net/url"
	"strings"
)

// RedactedCredential is the reserved placeholder for credentials in API responses.
const RedactedCredential = "<redacted>"

func checkNotRedacted(value string) error {
	if value == RedactedCredential {
		return fmt.Errorf("cannot be %q, "+
			"this word is reserved to avoid confusion with redacted values returned by the API",
			RedactedCredential)
	}
	return nil
}

func checkURLNotRedacted(value string) error {
	redacted := false

	if strings.HasPrefix(value, "srt://") {
		for _, param := range SRTSecretParams(value) {
			redacted = redacted || value[param.ValueStart:param.ValueEnd] == RedactedCredential
		}
	} else {
		u := SplitURLUserinfo(value)
		redacted = u.HasValue && (u.User == RedactedCredential || u.Pass == RedactedCredential)
	}

	if redacted {
		return fmt.Errorf("cannot contain %q, "+
			"this word is reserved to avoid confusion with redacted values returned by the API",
			RedactedCredential)
	}
	return nil
}

// URLUserinfo is the user information and surrounding parts of a URL.
type URLUserinfo struct {
	head     string
	User     string
	Pass     string
	tail     string
	hasPass  bool
	HasValue bool
}

// SplitURLUserinfo extracts raw user information without normalizing the URL.
func SplitURLUserinfo(s string) URLUserinfo {
	schemeEnd := strings.Index(s, "://")
	if schemeEnd < 0 {
		return URLUserinfo{}
	}
	authorityStart := schemeEnd + len("://")

	authorityLen := strings.IndexAny(s[authorityStart:], "/?#")
	if authorityLen < 0 {
		authorityLen = len(s) - authorityStart
	}
	authority := s[authorityStart : authorityStart+authorityLen]

	at := strings.LastIndex(authority, "@")
	if at < 0 {
		return URLUserinfo{}
	}

	userinfo := authority[:at]
	user, pass, hasPass := strings.Cut(userinfo, ":")

	return URLUserinfo{
		head:     s[:authorityStart],
		User:     user,
		Pass:     pass,
		tail:     s[authorityStart+at:],
		hasPass:  hasPass,
		HasValue: true,
	}
}

// Join reconstructs the URL with the given user and password.
func (u URLUserinfo) Join(user string, pass string) string {
	userinfo := user
	if u.hasPass {
		userinfo += ":" + pass
	}
	return u.head + userinfo + u.tail
}

// SRTSecretParam identifies a secret parameter and its value span in an SRT URL.
type SRTSecretParam struct {
	Name       string
	ValueStart int
	ValueEnd   int
}

// SRTSecretParams returns the decoded names and raw value spans of secret parameters in an SRT URL.
func SRTSecretParams(s string) []SRTSecretParam {
	s, _, _ = strings.Cut(s, "#")
	prefix, query, ok := strings.Cut(s, "?")
	if !ok {
		return nil
	}

	var params []SRTSecretParam
	offset := len(prefix) + 1
	for pair := range strings.SplitSeq(query, "&") {
		end := offset + len(pair)
		offset = end + 1

		var key, value string
		key, value, ok = strings.Cut(pair, "=")
		if !ok {
			continue
		}
		name, err := url.QueryUnescape(key)
		if err != nil || (name != "passphrase" && name != "streamid") {
			continue
		}
		params = append(params, SRTSecretParam{
			Name:       name,
			ValueStart: end - len(value),
			ValueEnd:   end,
		})
	}
	return params
}
