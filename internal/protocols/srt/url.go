// Package srt provides SRT utilities.
package srt

import (
	"errors"
	"net/url"
	"strings"
)

const prefix = "srt://"

var (
	errNotSRT          = errors.New("not a SRT URL")
	errInvalidHostname = errors.New("invalid SRT URL hostname")
	errUnexpected      = errors.New("SRT URL must not contain anything between host and '?'")
	errUserInfo        = errors.New("SRT URL must not contain a username or password")
	errInvalidQuery    = errors.New("invalid SRT URL query")
)

// URL is a parsed SRT URL.
// Unlike generic URLs, SRT URLs have no fragment: everything after the first '?'
// is the query, and '#' is an ordinary character (it is used by the standard stream ID syntax).
type URL struct {
	Host  string
	Query url.Values
}

// Parse parses a SRT URL. Errors never contain the input, since it can contain credentials.
func (u *URL) Parse(s string) error {
	if !strings.HasPrefix(s, prefix) {
		return errNotSRT
	}

	authority, rawQuery, _ := strings.Cut(s[len(prefix):], "?")

	parsed, err := url.Parse(prefix + authority)
	if err != nil {
		return errInvalidHostname
	}

	if parsed.Hostname() == "" {
		return errInvalidHostname
	}

	if strings.ContainsAny(authority, "/#") {
		return errUnexpected
	}

	if parsed.User != nil {
		return errUserInfo
	}

	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return errInvalidQuery
	}

	u.Host = parsed.Host
	u.Query = query
	return nil
}

// String returns the URL as a string.
func (u *URL) String() string {
	s := prefix + u.Host
	if len(u.Query) != 0 {
		s += "?" + u.Query.Encode()
	}
	return s
}
