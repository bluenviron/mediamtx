package namespace_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/namespace"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

var cases = []struct {
	name string
	enc  []byte
	dec  namespace.Namespace
}{
	{
		name: "empty namespace",
		enc:  []byte{0x00},
		dec:  namespace.Namespace{},
	},
	{
		name: "single part namespace",
		enc: []byte{
			0x01,                   // namespace count = 1
			0x03, 0x66, 0x6f, 0x6f, // namespace[0] = "foo"
		},
		dec: namespace.Namespace{"foo"},
	},
	{
		name: "multiple parts namespace",
		enc: []byte{
			0x03,                   // namespace count = 3
			0x03, 0x66, 0x6f, 0x6f, // namespace[0] = "foo"
			0x03, 0x62, 0x61, 0x72, // namespace[1] = "bar"
			0x03, 0x62, 0x61, 0x7a, // namespace[2] = "baz"
		},
		dec: namespace.Namespace{"foo", "bar", "baz"},
	},
}

func TestUnmarshal(t *testing.T) {
	for _, ca := range cases {
		t.Run(ca.name, func(t *testing.T) {
			var v namespace.Namespace
			n, err := v.Unmarshal(ca.enc, version.Draft22)
			require.NoError(t, err)
			require.Equal(t, len(ca.enc), n)
			require.Equal(t, ca.dec, v)
		})
	}
}

func TestMarshal(t *testing.T) {
	for _, ca := range cases {
		t.Run(ca.name, func(t *testing.T) {
			buf := make([]byte, ca.dec.MarshalSize(version.Draft22))
			n, err := ca.dec.MarshalTo(buf, version.Draft22)
			require.NoError(t, err)
			require.Equal(t, len(ca.enc), n)
			require.Equal(t, ca.enc, buf)
		})
	}
}

func TestVersionSpecificLength(t *testing.T) {
	part := strings.Repeat("a", 128)
	ns := namespace.Namespace{part}

	for _, ca := range []struct {
		name      string
		version   version.Version
		lenPrefix []byte
	}{
		{"draft-16", version.Draft16, []byte{0x40, 0x80}},
		{"draft-17", version.Draft17, []byte{0x80, 0x80}},
		{"draft-22", version.Draft22, []byte{0x80, 0x80}},
	} {
		t.Run(ca.name, func(t *testing.T) {
			enc := append(append([]byte{0x01}, ca.lenPrefix...), part...)

			buf := make([]byte, ns.MarshalSize(ca.version))
			marshaled1, err := ns.MarshalTo(buf, ca.version)
			require.NoError(t, err)
			require.Equal(t, len(enc), marshaled1)
			require.Equal(t, enc, buf)

			var v namespace.Namespace
			n, err := v.Unmarshal(enc, ca.version)
			require.NoError(t, err)
			require.Equal(t, len(enc), n)
			require.Equal(t, ns, v)
		})
	}
}

func FuzzUnmarshal(f *testing.F) {
	for _, ca := range cases {
		f.Add(ca.enc)
	}

	f.Fuzz(func(t *testing.T, buf []byte) {
		var v namespace.Namespace
		_, err := v.Unmarshal(buf, version.Draft22)
		if err != nil {
			return
		}

		out := make([]byte, v.MarshalSize(version.Draft22))
		_, err = v.MarshalTo(out, version.Draft22)
		require.NoError(t, err)
	})
}
