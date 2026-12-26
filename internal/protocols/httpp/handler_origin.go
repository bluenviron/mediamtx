package httpp

import (
	"cmp"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

func isOriginAllowed(origin string, allowOrigins []string) bool {
	// '*' allows every origin, including a missing or opaque ("null") one.
	if slices.Contains(allowOrigins, "*") {
		return true
	}

	if len(allowOrigins) == 0 {
		return false
	}

	originURL, err := ParseURL(origin)
	if err != nil {
		return false
	}

	if originURL.Port() == "" {
		switch originURL.Scheme {
		case "http":
			originURL.Host = net.JoinHostPort(originURL.Host, "80")
		case "https":
			originURL.Host = net.JoinHostPort(originURL.Host, "443")
		}
	}

	for _, o := range allowOrigins {
		allowedURL, errAllowed := ParseURL(o)
		if errAllowed != nil {
			continue
		}

		if allowedURL.Port() == "" {
			switch allowedURL.Scheme {
			case "http":
				allowedURL.Host = net.JoinHostPort(allowedURL.Host, "80")
			case "https":
				allowedURL.Host = net.JoinHostPort(allowedURL.Host, "443")
			}
		}

		if allowedURL.Scheme == originURL.Scheme &&
			allowedURL.Host == originURL.Host {
			return true
		}

		if allowedURL.Scheme == originURL.Scheme &&
			strings.Contains(allowedURL.Host, "*") {
			pattern := regexp.QuoteMeta(allowedURL.Host)
			pattern = strings.ReplaceAll(pattern, `\*\.`, `(.*\.)?`)
			pattern = strings.ReplaceAll(pattern, `\*`, `.*`)
			matched, errMatched := regexp.MatchString("^"+pattern+"$", originURL.Host)
			if errMatched == nil && matched {
				return true
			}
		}
	}

	return false
}

func isPostOriginAllowed(r *http.Request, origin string) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin":
		return true
	case "same-site", "cross-site":
		return false
	}

	if origin == "" {
		return true
	}

	// detect and block CORS requests
	// by checking whether Origin == Host

	parsedOrigin, err := ParseURL(origin)
	if err != nil {
		return false
	}

	target := url.URL{Scheme: "http", Host: r.Host}
	defaultPort := "80"
	if r.TLS != nil {
		target.Scheme = "https"
		defaultPort = "443"
	}

	return parsedOrigin.Scheme == target.Scheme &&
		strings.EqualFold(parsedOrigin.Hostname(), target.Hostname()) &&
		cmp.Or(parsedOrigin.Port(), defaultPort) == cmp.Or(target.Port(), defaultPort)
}

// WithOrigins applies an HTTP feature's cross-origin policy to its handler.
func WithOrigins(h http.Handler, allowOrigins []string) http.Handler {
	return &handlerOrigin{h: h, allowOrigins: allowOrigins}
}

// Protect from unauthorized cross-origin requests:
// - add Access-Control-Allow-Origin header to both preflight requests and actual requests.
// - in case of browser requests that do not use preflight (like POST from a form), check the Origin.
type handlerOrigin struct {
	h            http.Handler
	allowOrigins []string
}

func (h *handlerOrigin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	allowedOrigin := isOriginAllowed(origin, h.allowOrigins)

	if r.Method == http.MethodPost && !allowedOrigin && !isPostOriginAllowed(r, origin) {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	if origin != "" && allowedOrigin {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
	}

	h.h.ServeHTTP(w, r)
}
