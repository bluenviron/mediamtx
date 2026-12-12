package varint_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

var cases = []struct {
	name string
	enc  []byte
	dec  varint.Varint
}{
	{
		name: "1 byte",
		enc:  []byte{0x00},
		dec:  0,
	},
	{
		name: "2 bytes",
		enc:  []byte{0x83, 0xe8},
		dec:  1000,
	},
	{
		name: "3 bytes",
		enc:  []byte{0xc0, 0x40, 0x00},
		dec:  16384,
	},
	{
		name: "4 bytes",
		enc:  []byte{0xe0, 0x20, 0x00, 0x00},
		dec:  2097152,
	},
	{
		name: "5 bytes",
		enc:  []byte{0xf0, 0x10, 0x00, 0x00, 0x00},
		dec:  268435456,
	},
	{
		name: "6 bytes",
		enc:  []byte{0xf8, 0x08, 0x00, 0x00, 0x00, 0x00},
		dec:  34359738368,
	},
	{
		name: "7 bytes",
		enc:  []byte{0xfc, 0x04, 0x00, 0x00, 0x00, 0x00, 0x00},
		dec:  4398046511104,
	},
	{
		name: "8 bytes",
		enc:  []byte{0xfe, 0x02, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
		dec:  562949953421312,
	},
	{
		name: "9 bytes",
		enc:  []byte{0xff, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
		dec:  72057594037927936,
	},
}

func TestRead(t *testing.T) {
	for _, ca := range cases {
		t.Run(ca.name, func(t *testing.T) {
			var v varint.Varint
			err := v.Read(bytes.NewReader(ca.enc), version.Draft19)
			require.NoError(t, err)
			require.Equal(t, ca.dec, v)
		})
	}
}

func TestUnmarshal(t *testing.T) {
	for _, ca := range cases {
		t.Run(ca.name, func(t *testing.T) {
			var v varint.Varint
			n, err := v.Unmarshal(ca.enc, version.Draft19)
			require.NoError(t, err)
			require.Equal(t, len(ca.enc), n)
			require.Equal(t, ca.dec, v)
		})
	}
}

func TestMarshal(t *testing.T) {
	for _, ca := range cases {
		t.Run(ca.name, func(t *testing.T) {
			require.Equal(t, ca.enc, ca.dec.Marshal(version.Draft19))
		})
	}
}

func TestVersion(t *testing.T) {
	for _, ca := range []struct {
		name   string
		versio version.Version
		enc    []byte
		dec    varint.Varint
	}{
		{"draft-16 1 byte", version.Draft16, []byte{0x25}, 37},
		{"draft-16 2 bytes", version.Draft16, []byte{0x7b, 0xbd}, 15293},
		{"draft-16 4 bytes", version.Draft16, []byte{0x9d, 0x7f, 0x3e, 0x7d}, 494878333},
		{
			"draft-16 8 bytes", version.Draft16,
			[]byte{0xc2, 0x19, 0x7c, 0x5e, 0xff, 0x14, 0xe8, 0x8c},
			151288809941952652,
		},
		{"draft-17 6 bytes", version.Draft17, []byte{0xfb, 0xff, 0xff, 0xff, 0xff, 0xff}, 1<<42 - 1},
		{
			"draft-17 8 bytes instead of 7", version.Draft17,
			[]byte{0xfe, 0x01, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff},
			1<<49 - 1,
		},
		{"draft-17 8 bytes", version.Draft17, []byte{0xfe, 0x02, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}, 1 << 49},
		{"draft-18 7 bytes", version.Draft18, []byte{0xfc, 0x04, 0x00, 0x00, 0x00, 0x00, 0x00}, 1 << 42},
		{"draft-22 2 bytes", version.Draft22, []byte{0x83, 0xe8}, 1000},
	} {
		t.Run(ca.name, func(t *testing.T) {
			var v varint.Varint
			n, err := v.Unmarshal(ca.enc, ca.versio)
			require.NoError(t, err)
			require.Equal(t, len(ca.enc), n)
			require.Equal(t, ca.dec, v)

			require.Equal(t, len(ca.enc), ca.dec.MarshalSize(ca.versio))
			buf := make([]byte, len(ca.enc))
			require.Equal(t, len(ca.enc), ca.dec.MarshalTo(buf, ca.versio))
			require.Equal(t, ca.enc, buf)

			var streamed varint.Varint
			require.NoError(t, streamed.Read(bytes.NewReader(ca.enc), ca.versio))
			require.Equal(t, ca.dec, streamed)
		})
	}
}

func TestVersionErrors(t *testing.T) {
	for _, ca := range []struct {
		name   string
		versio version.Version
		enc    []byte
	}{
		{"draft-16 empty", version.Draft16, []byte{}},
		{"draft-16 truncated", version.Draft16, []byte{0x80, 0x00, 0x00}},
		{"draft-17 7-byte prefix", version.Draft17, []byte{0xfc, 0x04, 0x00, 0x00, 0x00, 0x00, 0x00}},
		{"draft-17 7-byte prefix with high bit", version.Draft17, []byte{0xfd, 0x04, 0x00, 0x00, 0x00, 0x00, 0x00}},
		{"draft-22 empty", version.Draft22, []byte{}},
	} {
		t.Run(ca.name, func(t *testing.T) {
			var v varint.Varint
			_, err := v.Unmarshal(ca.enc, ca.versio)
			require.Error(t, err)
			require.Error(t, v.Read(bytes.NewReader(ca.enc), ca.versio))
		})
	}
}

func FuzzUnmarshal(f *testing.F) {
	for _, ca := range cases {
		f.Add(ca.enc)
	}

	f.Fuzz(func(_ *testing.T, buf []byte) {
		var v varint.Varint
		_, err := v.Unmarshal(buf, version.Draft19)
		if err != nil {
			return
		}

		v.Marshal(version.Draft19)
	})
}

func FuzzRead(f *testing.F) {
	for _, ca := range cases {
		f.Add(ca.enc)
	}

	f.Fuzz(func(_ *testing.T, buf []byte) {
		var v varint.Varint
		err := v.Read(bytes.NewReader(buf), version.Draft19)
		if err != nil {
			return
		}

		v.Marshal(version.Draft19)
	})
}
