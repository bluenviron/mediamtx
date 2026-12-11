package httpp

import (
	"errors"
	"net/http"
)

// CheckRedirect is a http.Client.CheckRedirect function that
// forbids redirects to URLs that do not pass ParseURL.
func CheckRedirect(req *http.Request, via []*http.Request) error {
	_, err := ParseURL(req.URL.String())
	if err != nil {
		return err
	}

	// same limit of the default http.Client behavior.
	// https://cs.opensource.google/go/go/+/refs/tags/go1.27.4:src/net/http/client.go;l=845
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}

	return nil
}
