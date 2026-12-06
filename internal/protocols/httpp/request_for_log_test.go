package httpp_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/httpp"
)

var casesRequestForLog = []struct {
	name     string
	header   http.Header
	body     string
	expected string
}{
	{
		name: "small_body",
		header: http.Header{
			"Authorization":       []string{"Bearer secret-token"},
			"Content-Type":        []string{"application/sdp"},
			"Cookie":              []string{"session=secret-cookie"},
			"Proxy-Authorization": []string{"Bearer proxy-secret"},
			"X-Api-Key":           []string{"secret-api-key"},
			"X-Auth-Token":        []string{"secret-auth-token"},
		},
		body: "request body",
		expected: "POST /test HTTP/1.1\r\n" +
			"Host: localhost\r\n" +
			"Authorization: <redacted>\r\n" +
			"Content-Type: application/sdp\r\n" +
			"Cookie: <redacted>\r\n" +
			"Proxy-Authorization: <redacted>\r\n" +
			"X-Api-Key: <redacted>\r\n" +
			"X-Auth-Token: <redacted>\r\n" +
			"\r\n" +
			"request body",
	},
	{
		name: "truncated_body",
		header: http.Header{
			"Authorization":       []string{"Bearer secret-token"},
			"Content-Type":        []string{"application/sdp"},
			"Cookie":              []string{"session=secret-cookie"},
			"Proxy-Authorization": []string{"Bearer proxy-secret"},
			"X-Api-Key":           []string{"secret-api-key"},
			"X-Auth-Token":        []string{"secret-auth-token"},
		},
		body: strings.Repeat("a", (10 * 1024 * 2)),
		expected: "POST /test HTTP/1.1\r\n" +
			"Host: localhost\r\n" +
			"Authorization: <redacted>\r\n" +
			"Content-Type: application/sdp\r\n" +
			"Cookie: <redacted>\r\n" +
			"Proxy-Authorization: <redacted>\r\n" +
			"X-Api-Key: <redacted>\r\n" +
			"X-Auth-Token: <redacted>\r\n" +
			"\r\n" +
			strings.Repeat("a", 10*1024) +
			"\n\n(truncated body)\n",
	},
	{
		name: "json_body",
		header: http.Header{
			"Content-Type": []string{"application/json"},
		},
		body: `{"pass":"DUMMYSECRET"}`,
		expected: "POST /test HTTP/1.1\r\n" +
			"Host: localhost\r\n" +
			"Content-Type: application/json\r\n" +
			"\r\n" +
			"(body of 22 bytes)",
	},
	{
		name: "link_repeated_headers_and_combined_links",
		header: http.Header{"Link": {
			`<stun:stun.example>; rel="ice-server"`,
			`<turn:relay.example>; rel="ice-server"; username="relay-user"; credential="relay-password"; ` +
				`credential-type="password", <turns:relay.example>; USERNAME = second-user ; Credential=second-password`,
		}},
		expected: "POST /test HTTP/1.1\r\n" +
			"Host: localhost\r\n" +
			"Link: <stun:stun.example>; rel=\"ice-server\"\r\n" +
			`Link: <turn:relay.example>; rel="ice-server"; username="<redacted>"; credential="<redacted>"; ` +
			`credential-type="password", <turns:relay.example>; USERNAME = <redacted> ; Credential=<redacted>` + "\r\n\r\n",
	},
	{
		name: "link_escaped_quotes_and_delimiters",
		header: http.Header{"link": {
			`<https://example.test/?p=1;username=public>; title="hello; credential=public";` +
				` username="name\"with,;delimiters"; credential="pass\\word"; rel="ice-server"`,
		}},
		expected: "POST /test HTTP/1.1\r\n" +
			"Host: localhost\r\n" +
			`link: <https://example.test/?p=1;username=public>; title="hello; credential=public";` +
			` username="<redacted>"; credential="<redacted>"; rel="ice-server"` + "\r\n\r\n",
	},
	{
		name: "link_unterminated_credential",
		header: http.Header{"Link": {
			`<turn:relay.example>; rel="ice-server"; credential="relay-password`,
		}},
		expected: "POST /test HTTP/1.1\r\n" +
			"Host: localhost\r\n" +
			"Link: <redacted>\r\n\r\n",
	},
	{
		name: "link_unterminated_quote_before_credentials",
		header: http.Header{"Link": {
			`<stun:stun.example>; title="oops, <turn:relay.example>; rel="ice-server"; ` +
				`username=relay-user; credential=relay-password`,
		}},
		expected: "POST /test HTTP/1.1\r\n" +
			"Host: localhost\r\n" +
			"Link: <redacted>\r\n\r\n",
	},
	{
		name: "link_unterminated_uri_before_credentials",
		header: http.Header{"Link": {
			`<stun:stun.example; rel="ice-server", turn:relay.example; username=relay-user; ` +
				`credential=relay-password`,
		}},
		expected: "POST /test HTTP/1.1\r\n" +
			"Host: localhost\r\n" +
			"Link: <redacted>\r\n\r\n",
	},
	{
		name: "link_unescaped_quote_in_credential",
		header: http.Header{"Link": {
			`<turn:relay.example>; rel="ice-server"; username="relay-user"; credential="first"second"`,
		}},
		expected: "POST /test HTTP/1.1\r\n" +
			"Host: localhost\r\n" +
			"Link: <redacted>\r\n\r\n",
	},
	{
		name: "link_text_after_credential_quote",
		header: http.Header{"Link": {
			`<turn:relay.example>; rel="ice-server"; credential="first"second; rel="x"`,
		}},
		expected: "POST /test HTTP/1.1\r\n" +
			"Host: localhost\r\n" +
			"Link: <redacted>\r\n\r\n",
	},
}

func TestRequestForLog(t *testing.T) {
	for _, ca := range casesRequestForLog {
		t.Run(ca.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, "http://localhost/test", strings.NewReader(ca.body))
			require.NoError(t, err)

			req.Header = ca.header.Clone()

			require.Equal(t, ca.expected, httpp.RequestForLog(req))
			require.Equal(t, ca.header, req.Header)

			body, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.Equal(t, ca.body, string(body))
		})
	}
}
