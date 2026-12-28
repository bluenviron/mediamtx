package dashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/bluenviron/mediamtx/internal/conf"
)

const hidden = conf.RedactedCredential

func sensitive(key, value string) bool {
	k := strings.ToLower(key)
	return value != "" && (strings.HasSuffix(k, "pass") || strings.HasSuffix(k, "password") ||
		strings.HasSuffix(k, "passphrase") || strings.HasSuffix(k, "secret") || strings.HasSuffix(k, "token") ||
		k == "username" || k == "webrtciceservers" || (strings.HasPrefix(k, "runon") && !strings.HasSuffix(k, "restart")) ||
		strings.Contains(value, "://") &&
			(strings.ContainsAny(value, "@?#") || strings.HasPrefix(strings.ToLower(value), "rtmp")) ||
		strings.HasPrefix(value, "turn:") || strings.HasPrefix(value, "turns:"))
}

// Walk mapping keys and sequence indices separately so that dotted path names cannot alias other fields.
func visitYAML(n *yaml.Node, key, path string, fn func(*yaml.Node, string, string) error) error {
	if n.Anchor != "" || n.Kind == yaml.AliasNode || n.Style&yaml.TaggedStyle != 0 {
		return errors.New("unsupported YAML reference or tag")
	}
	switch n.Kind {
	case yaml.MappingNode:
		seen := map[string]bool{}
		for i := 0; i < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind != yaml.ScalarNode || k.Anchor != "" || k.Value == "<<" || seen[k.Value] {
				return errors.New("invalid YAML key")
			}
			seen[k.Value] = true
			if err := visitYAML(n.Content[i+1], k.Value, path+"."+strconv.Quote(k.Value), fn); err != nil {
				return err
			}
		}
	case yaml.SequenceNode:
		for i, v := range n.Content {
			if err := visitYAML(v, key, fmt.Sprintf("%s[%d]", path, i), fn); err != nil {
				return err
			}
		}
	case yaml.ScalarNode:
		return fn(n, key, path)
	}
	return nil
}

// scalarSpan locates one original token, including quotes. Refuse ambiguous or
// multiline credentials instead of risking a partial redaction.
func scalarSpan(line string, n *yaml.Node) (int, int, error) {
	invalid := errors.New("unsupported credential format")
	if n.Column < 1 || n.Column > utf8.RuneCountInString(line) || strings.HasPrefix(line, "\uFEFF") {
		return 0, 0, invalid
	}
	start := len(string([]rune(line)[:n.Column-1]))
	s := line[start:]
	switch n.Style {
	case 0:
		if !strings.HasPrefix(s, n.Value) || strings.ContainsAny(n.Value, "\r\n") {
			return 0, 0, invalid
		}
		return start, start + len(n.Value), nil
	case yaml.SingleQuotedStyle, yaml.DoubleQuotedStyle:
		for i := 1; i < len(s); i++ {
			if s[0] == '"' && s[i] == '\\' {
				i++
				continue
			}
			if s[i] == s[0] {
				if s[0] == '\'' && i+1 < len(s) && s[i+1] == '\'' {
					i++
					continue
				}
				return start, start + i + 1, nil
			}
		}
	}
	return 0, 0, invalid
}

// transformYAML replaces only credential tokens, retaining all other source bytes.
// A nil originals map masks the source. Otherwise restore markers at their original locations only.
func transformYAML(raw string, originals map[string]string) (string, map[string]string, error) {
	d := yaml.NewDecoder(strings.NewReader(raw))
	var doc yaml.Node
	if err := d.Decode(&doc); err != nil || len(doc.Content) != 1 ||
		doc.Content[0].Kind != yaml.MappingNode || d.Decode(&yaml.Node{}) != io.EOF {
		return "", nil, errors.New("expected a single YAML mapping")
	}
	lines := strings.Split(raw, "\n")
	type edit struct {
		line, start, end int
		value            string
	}
	var edits []edit
	secrets := make(map[string]string)
	err := visitYAML(doc.Content[0], "", "", func(n *yaml.Node, key, path string) error {
		if originals == nil {
			if !sensitive(key, n.Value) || n.Tag == "!!null" {
				return nil
			}
		} else if n.Value != hidden {
			return nil
		}
		if n.Line < 1 || n.Line > len(lines) {
			return errors.New("invalid YAML location")
		}
		l := n.Line - 1
		start, end, err := scalarSpan(lines[l], n)
		if err != nil {
			return err
		}
		value := hidden
		if originals == nil {
			secrets[path] = lines[l][start:end]
		} else {
			var ok bool
			value, ok = originals[path]
			if !ok {
				return errors.New("unmatched credential marker")
			}
		}
		edits = append(edits, edit{l, start, end, value})
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	for i := len(edits) - 1; i >= 0; i-- {
		e := edits[i]
		line := lines[e.line]
		lines[e.line] = line[:e.start] + e.value + line[e.end:]
	}
	return strings.Join(lines, "\n"), secrets, nil
}

func runtimeYAML(c *conf.Conf) string {
	data, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	var root yaml.Node
	if err = yaml.Unmarshal(data, &root); err != nil || len(root.Content) == 0 {
		return ""
	}
	var clean func(*yaml.Node)
	clean = func(n *yaml.Node) {
		n.Style = 0
		for _, child := range n.Content {
			clean(child)
		}
	}
	clean(&root)
	err = visitYAML(root.Content[0], "", "", func(n *yaml.Node, key, _ string) error {
		if n.Tag != "!!null" && sensitive(key, n.Value) {
			n.SetString(hidden)
		}
		return nil
	})
	if err != nil {
		return ""
	}
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if encoder.Encode(&root) != nil {
		return ""
	}
	return out.String()
}
