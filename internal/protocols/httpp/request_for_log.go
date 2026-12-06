package httpp

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

const (
	maxRequestBodySizeToLog = 10 * 1024
	redactedCredential      = "<redacted>"
)

var headersToRedact = map[string]struct{}{
	"Authorization":       {},
	"Cookie":              {},
	"Proxy-Authorization": {},
	"Set-Cookie":          {},
	"X-Api-Key":           {},
	"X-Auth-Token":        {},
}

func linkClosingQuote(s string, start int) (int, bool) {
	for i := start; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return i, true
		}
	}
	return 0, false
}

func linkFieldEnd(s string) (int, bool) {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<':
			end := strings.IndexByte(s[i+1:], '>')
			if end < 0 {
				return 0, false
			}
			i += end + 1
		case '"':
			end, ok := linkClosingQuote(s, i+1)
			if !ok {
				return 0, false
			}
			i = end
		case ';', ',':
			return i, true
		}
	}
	return len(s), true
}

func linkParameterForLog(param string) (string, bool) {
	name, value, ok := strings.Cut(param, "=")
	name = strings.Trim(name, " \t")
	if !ok || (!strings.EqualFold(name, "username") && !strings.EqualFold(name, "credential")) {
		return param, true
	}

	value = strings.TrimLeft(value, " \t")
	start := len(param) - len(value)
	if strings.HasPrefix(value, `"`) {
		var end int
		end, ok = linkClosingQuote(value, 1)
		if !ok || strings.Trim(value[end+1:], " \t") != "" {
			return "", false
		}
		return param[:start+1] + redactedCredential + value[end:], true
	}

	end := len(strings.TrimRight(value, " \t"))
	return param[:start] + redactedCredential + value[end:], true
}

func linkForLog(value string) string {
	var out strings.Builder
	isParameter := false
	for value != "" {
		end, ok := linkFieldEnd(value)
		if !ok {
			return redactedCredential
		}
		field := value[:end]
		if isParameter {
			field, ok = linkParameterForLog(field)
			if !ok {
				return redactedCredential
			}
		}
		out.WriteString(field)
		if end == len(value) {
			break
		}
		out.WriteByte(value[end])
		isParameter = value[end] == ';'
		value = value[end+1:]
	}
	return out.String()
}

func valueOrDefault(value, def string) string {
	if value != "" {
		return value
	}
	return def
}

func headerForLog(h http.Header) string {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}

	slices.Sort(keys)

	var b bytes.Buffer

	for _, k := range keys {
		for _, v := range h[k] {
			if _, ok := headersToRedact[k]; ok {
				v = redactedCredential
			} else if strings.EqualFold(k, "Link") {
				v = linkForLog(v)
			}
			fmt.Fprintf(&b, "%s: %s\r\n", k, v)
		}
	}

	return b.String()
}

// RequestForLog returns a string representation of a request fit for logging.
// Sensitive headers are redacted.
// Body is logged only for selected content types.
// Body is truncated to prevent memory exhaustion.
func RequestForLog(req *http.Request) string {
	var capped []byte

	var logBody bool
	if req.Body != nil && req.Body != http.NoBody {
		_, logBody = bodyContentToLog[ParseContentType(req.Header.Get("Content-Type"))]
	}

	if logBody {
		peek, err := io.ReadAll(io.LimitReader(req.Body, maxRequestBodySizeToLog+1))
		if err != nil {
			return ""
		}

		capped = peek
		if int64(len(capped)) > maxRequestBodySizeToLog {
			capped = append([]byte(nil), capped[:maxRequestBodySizeToLog]...)
			capped = append(capped, []byte("\n\n(truncated body)\n")...)
		}

		req.Body = &replayBody{
			Reader: io.MultiReader(bytes.NewReader(peek), req.Body),
			Closer: req.Body,
		}
	} else if req.ContentLength > 0 {
		capped = fmt.Appendf(nil, "(body of %d bytes)", req.ContentLength)
	}

	var b bytes.Buffer

	reqURI := req.RequestURI
	if reqURI == "" {
		reqURI = req.URL.RequestURI()
	}

	fmt.Fprintf(&b, "%s %s HTTP/%d.%d\r\n", valueOrDefault(req.Method, "GET"),
		reqURI, req.ProtoMajor, req.ProtoMinor)

	absRequestURI := strings.HasPrefix(req.RequestURI, "http://") || strings.HasPrefix(req.RequestURI, "https://")
	if !absRequestURI {
		host := req.Host
		if host == "" && req.URL != nil {
			host = req.URL.Host
		}
		if host != "" {
			fmt.Fprintf(&b, "Host: %s\r\n", host)
		}
	}

	b.WriteString(headerForLog(req.Header))

	io.WriteString(&b, "\r\n") //nolint:errcheck

	b.Write(capped)

	return b.String()
}

type replayBody struct {
	io.Reader
	io.Closer
}
