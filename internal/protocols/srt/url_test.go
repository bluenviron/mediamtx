package srt_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/srt"
)

func TestParse(t *testing.T) {
	for _, ca := range []struct {
		name     string
		in       string
		host     string
		query    map[string][]string
		expected string
	}{
		{
			name:     "no query",
			in:       "srt://localhost:8890",
			host:     "localhost:8890",
			query:    map[string][]string{},
			expected: "srt://localhost:8890",
		},
		{
			name:     "custom stream id",
			in:       "srt://localhost:8890?streamid=publish:mypath:user:pass&pkt_size=1316",
			host:     "localhost:8890",
			query:    map[string][]string{"streamid": {"publish:mypath:user:pass"}, "pkt_size": {"1316"}},
			expected: "srt://localhost:8890?pkt_size=1316&streamid=publish%3Amypath%3Auser%3Apass",
		},
		{
			name:  "standard stream id with unescaped hash",
			in:    "srt://localhost:8890?streamid=#!::m=publish,r=mypath,u=myuser,s=mypass&pkt_size=1316",
			host:  "localhost:8890",
			query: map[string][]string{"streamid": {"#!::m=publish,r=mypath,u=myuser,s=mypass"}, "pkt_size": {"1316"}},
			expected: "srt://localhost:8890?pkt_size=1316&streamid=%23%21%3A" +
				"%3Am%3Dpublish%2Cr%3Dmypath%2Cu%3Dmyuser%2Cs%3Dmypass",
		},
		{
			name:     "standard stream id with escaped hash",
			in:       "srt://localhost:8890?streamid=%23!::m=publish,r=mypath",
			host:     "localhost:8890",
			query:    map[string][]string{"streamid": {"#!::m=publish,r=mypath"}},
			expected: "srt://localhost:8890?streamid=%23%21%3A%3Am%3Dpublish%2Cr%3Dmypath",
		},
		{
			name:     "ipv6",
			in:       "srt://[::1]:9000",
			host:     "[::1]:9000",
			query:    map[string][]string{},
			expected: "srt://[::1]:9000",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			var u srt.URL
			err := u.Parse(ca.in)
			require.NoError(t, err)
			require.Equal(t, ca.host, u.Host)
			require.Equal(t, ca.query, map[string][]string(u.Query))
			require.Equal(t, ca.expected, u.String())
		})
	}
}

func TestParseErrors(t *testing.T) {
	for _, in := range []string{
		"rtsp://localhost:8554",
		"srt://",
		"srt://?streamid=#!::u=alice,s=secret",
		"srt://local host?streamid=secret",
		"srt://user:secret@127.0.0.1:9000?latency=120",
		"srt://secret@127.0.0.1:9000",
		"srt://localhost:8890/path?streamid=secret",
		"srt://localhost:8890/?streamid=secret",
		"srt://localhost:8890/path",
		"srt://localhost:8890#frag?streamid=secret",
		"srt://localhost:8890#",
		"srt://localhost:8890?streamid=#!::u=alice,s=secret%zz",
	} {
		t.Run(in, func(t *testing.T) {
			var u srt.URL
			err := u.Parse(in)
			require.Error(t, err)
			require.NotContains(t, err.Error(), "secret")
		})
	}
}
