package whip

import (
	"fmt"
	"strings"

	"github.com/pion/webrtc/v4"
)

var linkHeaderCredentialReplacer = strings.NewReplacer(
	`\`, `\\`,
	`"`, `\"`,
)

func quoteCredential(v string) string {
	return linkHeaderCredentialReplacer.Replace(v)
}

func readQuotedCredential(v string) (string, string, bool) {
	if len(v) == 0 || v[0] != '"' {
		return "", "", false
	}

	var ret strings.Builder
	ret.Grow(len(v) - 1)

	escaped := false

	for i := 1; i < len(v); i++ {
		switch v[i] {
		case '\\':
			if escaped {
				ret.WriteByte('\\')
				escaped = false
			} else {
				escaped = true
			}

		case '"':
			if escaped {
				ret.WriteByte('"')
				escaped = false
			} else {
				return ret.String(), v[i+1:], true
			}

		default:
			if escaped {
				return "", "", false
			}
			ret.WriteByte(v[i])
		}
	}

	return "", "", false
}

// LinkHeader is a Link header.
type LinkHeader []webrtc.ICEServer

// Unmarshal decodes a link header.
// Errors never include header values, since they may contain credentials.
func (lh *LinkHeader) Unmarshal(hdr []string) error {
	*lh = make([]webrtc.ICEServer, len(hdr))

	for i, li := range hdr {
		var ok bool
		li, ok = strings.CutPrefix(li, "<")
		if !ok {
			return fmt.Errorf("invalid link header %d: missing '<'", i)
		}

		var url string
		url, li, ok = strings.Cut(li, `>; rel="ice-server"`)
		if !ok {
			return fmt.Errorf("invalid link header %d: invalid URL or rel", i)
		}

		s := webrtc.ICEServer{
			URLs: []string{url},
		}

		if li != "" {
			li, ok = strings.CutPrefix(li, `; username=`)
			if !ok {
				return fmt.Errorf("invalid link header %d: missing username", i)
			}

			s.Username, li, ok = readQuotedCredential(li)
			if !ok || s.Username == "" {
				return fmt.Errorf("invalid link header %d: invalid username", i)
			}

			li, ok = strings.CutPrefix(li, `; credential=`)
			if !ok {
				return fmt.Errorf("invalid link header %d: missing credential", i)
			}

			s.Credential, li, ok = readQuotedCredential(li)
			if !ok {
				return fmt.Errorf("invalid link header %d: invalid credential", i)
			}

			li, ok = strings.CutPrefix(li, `; credential-type="password"`)
			if !ok || li != "" {
				return fmt.Errorf("invalid link header %d: invalid credential-type", i)
			}

			s.CredentialType = webrtc.ICECredentialTypePassword
		}

		(*lh)[i] = s
	}

	return nil
}

// Marshal encodes a link header.
func (lh LinkHeader) Marshal() []string {
	ret := make([]string, len(lh))

	for i, server := range lh {
		var link strings.Builder

		link.WriteByte('<')
		link.WriteString(server.URLs[0])
		link.WriteString(`>; rel="ice-server"`)

		if server.Username != "" {
			link.WriteString(`; username="`)
			link.WriteString(quoteCredential(server.Username))
			link.WriteString(`"; credential="`)
			link.WriteString(quoteCredential(server.Credential.(string)))
			link.WriteString(`"; credential-type="password"`)
		}

		ret[i] = link.String()
	}

	return ret
}
