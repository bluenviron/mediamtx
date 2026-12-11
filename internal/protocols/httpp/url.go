package httpp

import (
	"fmt"
	"net/url"
	"strings"
)

// ParseURL is a stricter url.Parse for security purposes.
func ParseURL(s string) (*url.URL, error) {
	if !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
		return nil, fmt.Errorf("unsupported scheme")
	}

	u, err := url.Parse(s)
	if err != nil {
		return nil, err
	}

	if u.Hostname() == "" {
		return nil, fmt.Errorf("missing hostname")
	}

	return u, nil
}
