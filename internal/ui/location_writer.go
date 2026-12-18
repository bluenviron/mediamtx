package ui

import (
	"net/http"
	"strings"
)

type locationWriter struct {
	http.ResponseWriter
	prefix string
	wrote  bool
}

func (w *locationWriter) WriteHeader(statusCode int) {
	if !w.wrote && statusCode >= 200 {
		w.wrote = true
		header := w.Header()
		location := header.Get("Location")
		if strings.HasPrefix(location, "/") && !strings.HasPrefix(location, "//") &&
			!strings.HasPrefix(location, `/\`) {
			header.Set("Location", w.prefix+location)
		}
	}
	w.ResponseWriter.WriteHeader(statusCode)
}

func (w *locationWriter) Write(p []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

func (w *locationWriter) Flush() {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	http.NewResponseController(w.ResponseWriter).Flush() //nolint:errcheck
}

func (w *locationWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
