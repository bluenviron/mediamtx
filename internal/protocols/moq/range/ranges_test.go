package moqrange_test

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	moqrange "github.com/bluenviron/mediamtx/internal/protocols/moq/range"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

var cases = []struct {
	name string
	enc  []byte
	dec  moqrange.Ranges
}{
	{
		name: "empty",
		enc:  []byte{},
		dec:  moqrange.Ranges{},
	},
	{
		name: "closed ranges",
		enc:  []byte{3, 2, 5, 5},
		dec: moqrange.Ranges{
			{Start: 3, End: new(uint64(5))},
			{Start: 10, End: new(uint64(15))},
		},
	},
	{
		name: "open-ended range after a closed range",
		enc:  []byte{3, 2, 5},
		dec: moqrange.Ranges{
			{Start: 3, End: new(uint64(5))},
			{Start: 10},
		},
	},
	{
		name: "single value",
		enc:  []byte{0, 0},
		dec:  moqrange.Ranges{{End: new(uint64(0))}},
	},
	{
		name: "maximum end",
		enc:  []byte{1, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xfe},
		dec:  moqrange.Ranges{{Start: 1, End: new(uint64(math.MaxUint64))}},
	},
}

func TestUnmarshal(t *testing.T) {
	for _, ca := range cases {
		t.Run(ca.name, func(t *testing.T) {
			var rs moqrange.Ranges
			err := rs.Unmarshal(ca.enc, version.Draft22, math.MaxUint64)
			require.NoError(t, err)
			require.Equal(t, ca.dec, rs)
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

func TestUnmarshalError(t *testing.T) {
	for _, ca := range []struct {
		name     string
		enc      []byte
		maxValue uint64
		wantErr  string
	}{
		{"truncated start", []byte{0x80}, math.MaxUint64, "range start: not enough bytes"},
		{"truncated end", []byte{0x01, 0x80}, math.MaxUint64, "range end: not enough bytes"},
		{"start above maximum", []byte{0x00, 0x80, 0xff, 0x01}, math.MaxUint8, "range start exceeds 255"},
		{"end above maximum", []byte{0x80, 0xff, 0x01}, math.MaxUint8, "range end exceeds 255"},
		{
			"end overflow",
			[]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01},
			math.MaxUint64,
			"range end exceeds 18446744073709551615",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			var rs moqrange.Ranges
			err := rs.Unmarshal(ca.enc, version.Draft22, ca.maxValue)
			require.ErrorContains(t, err, ca.wantErr)
		})
	}
}

func FuzzUnmarshal(f *testing.F) {
	for _, ca := range cases {
		f.Add(ca.enc)
	}

	f.Fuzz(func(t *testing.T, buf []byte) {
		for _, maxValue := range []uint64{math.MaxUint8, math.MaxUint64} {
			var rs moqrange.Ranges
			err := rs.Unmarshal(buf, version.Draft22, maxValue)
			if err != nil {
				continue
			}

			encoded := make([]byte, rs.MarshalSize(version.Draft22))
			n, err := rs.MarshalTo(encoded, version.Draft22)
			require.NoError(t, err)
			require.Equal(t, len(encoded), n)

			var decoded moqrange.Ranges
			err = decoded.Unmarshal(encoded, version.Draft22, maxValue)
			require.NoError(t, err)
			require.Equal(t, rs, decoded)
		}
	})
}
