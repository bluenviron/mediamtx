package httpp

import (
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

	originURL, err := url.Parse(origin)
	if err != nil || originURL.Scheme == "" {
		return false
	}

	if originURL.Port() == "" && originURL.Scheme != "" {
		switch originURL.Scheme {
		case "http":
			originURL.Host = net.JoinHostPort(originURL.Host, "80")
		case "https":
			originURL.Host = net.JoinHostPort(originURL.Host, "443")
		}
	}

	for _, o := range allowOrigins {
		allowedURL, errAllowed := url.Parse(o)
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

	if origin != "" && isOriginAllowed(origin, h.allowOrigins) {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
	}

	if r.Method == http.MethodPost {
		secFetchSite := r.Header.Get("Sec-Fetch-Site")
		if secFetchSite == "same-site" || secFetchSite == "cross-site" {
			if !isOriginAllowed(origin, h.allowOrigins) {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		}
	}

	h.h.ServeHTTP(w, r)
}
