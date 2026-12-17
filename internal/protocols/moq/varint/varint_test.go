package varint_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

type testCase struct {
	name string
	enc  []byte
	dec  varint.Varint
}

var cases = []testCase{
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

var draft17Cases = func() []testCase {
	ret := make([]testCase, 0, len(cases))
	for _, ca := range cases {
		if ca.name == "7 bytes" {
			ca.enc = []byte{0xfe, 0x00, 0x04, 0x00, 0x00, 0x00, 0x00, 0x00}
		}
		ret = append(ret, ca)
	}
	return ret
}()

// RFC 9000, appendix A.1.
var draft16Cases = []testCase{
	{
		name: "1 byte",
		enc:  []byte{0x25},
		dec:  37,
	},
	{
		name: "2 bytes",
		enc:  []byte{0x7b, 0xbd},
		dec:  15293,
	},
	{
		name: "4 bytes",
		enc:  []byte{0x9d, 0x7f, 0x3e, 0x7d},
		dec:  494878333,
	},
	{
		name: "8 bytes",
		enc:  []byte{0xc2, 0x19, 0x7c, 0x5e, 0xff, 0x14, 0xe8, 0x8c},
		dec:  151288809941952652,
	},
	{
		name: "2 byte boundary",
		enc:  []byte{0x40, 0x40},
		dec:  64,
	},
	{
		name: "group 255",
		enc:  []byte{0x40, 0xff},
		dec:  255,
	},
}

var versionCases = []struct {
	name    string
	version version.Version
	cases   []testCase
}{
	{"draft-16", version.Draft16, draft16Cases},
	{"draft-17", version.Draft17, draft17Cases},
	{"draft-18", version.Draft18, cases},
	{"draft-19", version.Draft19, cases},
	{"draft-20", version.Draft20, cases},
	{"draft-21", version.Draft21, cases},
	{"draft-22", version.Draft22, cases},
}

func TestRead(t *testing.T) {
	for _, vc := range versionCases {
		for _, ca := range vc.cases {
			t.Run(vc.name+"/"+ca.name, func(t *testing.T) {
				var v varint.Varint
				err := v.Read(bytes.NewReader(ca.enc), vc.version)
				require.NoError(t, err)
				require.Equal(t, ca.dec, v)
			})
		}
	}
}

func TestUnmarshal(t *testing.T) {
	for _, vc := range versionCases {
		for _, ca := range vc.cases {
			t.Run(vc.name+"/"+ca.name, func(t *testing.T) {
				var v varint.Varint
				n, err := v.Unmarshal(ca.enc, vc.version)
				require.NoError(t, err)
				require.Equal(t, len(ca.enc), n)
				require.Equal(t, ca.dec, v)
			})
		}
	}
}

func TestUnmarshalNonMinimal(t *testing.T) {
	for _, ca := range []struct {
		name    string
		version version.Version
		enc     []byte
	}{
		{"draft-16", version.Draft16, []byte{0x40, 0x25}},
		{"draft-17", version.Draft17, []byte{0x80, 0x25}},
		{"draft-18", version.Draft18, []byte{0x80, 0x25}},
		{"draft-22", version.Draft22, []byte{0xc0, 0x00, 0x25}},
	} {
		t.Run(ca.name, func(t *testing.T) {
			var v varint.Varint
			n, err := v.Unmarshal(ca.enc, ca.version)
			require.NoError(t, err)
			require.Equal(t, len(ca.enc), n)
			require.Equal(t, varint.Varint(37), v)
		})
	}
}

func TestUnmarshalDraft17SevenBytePrefix(t *testing.T) {
	enc := []byte{0xfc, 0x04, 0x00, 0x00, 0x00, 0x00, 0x00}

	var v varint.Varint
	_, err := v.Unmarshal(enc, version.Draft17)
	require.EqualError(t, err, "unsupported varint prefix: 0xFC")

	err = v.Read(bytes.NewReader(enc), version.Draft17)
	require.EqualError(t, err, "unsupported varint prefix: 0xFC")
}

func TestUnmarshalNotEnoughBytes(t *testing.T) {
	for _, ver := range version.List {
		var v varint.Varint
		_, err := v.Unmarshal(nil, ver)
		require.EqualError(t, err, "not enough bytes")

		_, err = v.Unmarshal([]byte{0xc0, 0x00}, ver)
		require.EqualError(t, err, "not enough bytes")
	}
}

func TestMarshal(t *testing.T) {
	for _, vc := range versionCases {
		for _, ca := range vc.cases {
			if ca.name == "group 255" {
				continue
			}
			t.Run(vc.name+"/"+ca.name, func(t *testing.T) {
				marshaled1, err := ca.dec.Marshal(vc.version)
				require.NoError(t, err)
				require.Equal(t, ca.enc, marshaled1)
				require.Equal(t, len(ca.enc), ca.dec.MarshalSize(vc.version))
			})
		}
	}
}

func TestMarshalDraft16Overflow(t *testing.T) {
	for _, v := range []varint.Varint{1 << 62, 1 << 63, 1<<64 - 1} {
		_, err := v.Marshal(version.Draft16)
		require.Error(t, err)

		buf := make([]byte, v.MarshalSize(version.Draft16))
		_, err = v.MarshalTo(buf, version.Draft16)
		require.Error(t, err)

		for _, ver := range version.List {
			if ver == version.Draft16 {
				continue
			}

			var enc []byte
			enc, err = v.Marshal(ver)
			require.NoError(t, err)
			require.Equal(t, v, roundTrip(t, v, ver))
			require.Len(t, enc, v.MarshalSize(ver))
		}
	}

	v := varint.Varint(1<<62 - 1)
	_, err := v.Marshal(version.Draft16)
	require.NoError(t, err)
}

func FuzzUnmarshal(f *testing.F) {
	for _, ca := range cases {
		f.Add(ca.enc)
	}

	f.Fuzz(func(t *testing.T, buf []byte) {
		for _, ver := range version.List {
			var v varint.Varint
			n, err := v.Unmarshal(buf, ver)
			if err != nil {
				continue
			}

			require.Equal(t, v, roundTrip(t, v, ver))
			require.LessOrEqual(t, n, len(buf))
		}
	})
}

func FuzzRead(f *testing.F) {
	for _, ca := range cases {
		f.Add(ca.enc)
	}

	f.Fuzz(func(t *testing.T, buf []byte) {
		for _, ver := range version.List {
			var v varint.Varint
			err := v.Read(bytes.NewReader(buf), ver)
			if err != nil {
				continue
			}

			require.Equal(t, v, roundTrip(t, v, ver))
		}
	})
}

func roundTrip(t *testing.T, v varint.Varint, ver version.Version) varint.Varint {
	t.Helper()

	enc, err := v.Marshal(ver)
	require.NoError(t, err)

	var out varint.Varint
	_, err = out.Unmarshal(enc, ver)
	require.NoError(t, err)
	return out
}
