package httpp

import (
	"context"
	"net/http"
)

// WithPathPrefix records the path prefix an in-process mount removed from the request.
func WithPathPrefix(r *http.Request, prefix string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), pathPrefixKey{}, prefix))
}

// PathPrefix returns the path prefix an in-process mount removed from the request.
func PathPrefix(r *http.Request) string {
	prefix, _ := r.Context().Value(pathPrefixKey{}).(string)
	return prefix
}

type pathPrefixKey struct{}
