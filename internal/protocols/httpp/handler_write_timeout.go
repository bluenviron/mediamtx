package httpp

import (
	"net/http"
	"time"
)

// DisableWriteTimeout disables the write timeout of a response.
func DisableWriteTimeout(w http.ResponseWriter) {
	for {
		if tw, ok := w.(*writeTimeoutWriter); ok {
			tw.disabled = true
			tw.rc.SetWriteDeadline(time.Time{}) //nolint:errcheck
			return
		}

		u, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return
		}
		w = u.Unwrap()
	}
}

type writeTimeoutWriter struct {
	w        http.ResponseWriter
	rc       *http.ResponseController
	timeout  time.Duration
	disabled bool
}

func (w *writeTimeoutWriter) Header() http.Header {
	return w.w.Header()
}

func (w *writeTimeoutWriter) applyDeadline() {
	if !w.disabled {
		w.rc.SetWriteDeadline(time.Now().Add(w.timeout)) //nolint:errcheck
	}
}

func (w *writeTimeoutWriter) Write(p []byte) (int, error) {
	w.applyDeadline()
	return w.w.Write(p)
}

func (w *writeTimeoutWriter) WriteHeader(statusCode int) {
	w.applyDeadline()
	w.w.WriteHeader(statusCode)
}

// apply write deadline before every Write() call.
// this allows to write long responses, splitted in chunks,
// without causing timeouts.
type handlerWriteTimeout struct {
	h       http.Handler
	timeout time.Duration
}

func (h *handlerWriteTimeout) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ww := &writeTimeoutWriter{
		w:       w,
		rc:      http.NewResponseController(w),
		timeout: h.timeout,
	}

	h.h.ServeHTTP(ww, r)
}

// Flush propagates the flush to the wrapped writer. Without it, a handler that
// streams a long response (server-sent events) has its output held until it
// returns, which is exactly the case the type was written to support.
func (w *writeTimeoutWriter) Flush() {
	if f, ok := w.w.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *writeTimeoutWriter) Unwrap() http.ResponseWriter {
	return w.w
}
