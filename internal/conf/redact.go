package conf

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// RedactedCredential is the reserved placeholder for credentials in API responses.
const RedactedCredential = "<redacted>"

var reSRTSecretParam = regexp.MustCompile(`[?&](?:passphrase|streamid)=([^&#]*)`)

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

		if strings.HasPrefix(value, "rtmp://") || strings.HasPrefix(value, "rtmps://") {
			_, fragment, _ := strings.Cut(value, "#")
			streamKey, err := url.PathUnescape(fragment)
			redacted = redacted || (err == nil && streamKey == RedactedCredential)
		}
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

// SRTSecretParam identifies the value span of a secret parameter in an SRT URL.
type SRTSecretParam struct {
	ValueStart int
	ValueEnd   int
}

// SRTSecretParams returns the value spans of secret parameters in an SRT URL.
func SRTSecretParams(s string) []SRTSecretParam {
	matches := reSRTSecretParam.FindAllStringSubmatchIndex(s, -1)
	params := make([]SRTSecretParam, len(matches))
	for i, match := range matches {
		params[i] = SRTSecretParam{
			ValueStart: match[2],
			ValueEnd:   match[3],
		}
	}
	return params
}
