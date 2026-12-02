package subgroup_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
)

var headerCases = []struct {
	name string
	enc  []byte
	dec  subgroup.Header
}{
	{
		name: "without properties",
		enc: []byte{
			0x30, // type (Properties=false, FirstObject=false)
			0x01, // TrackAlias = 1
			0x00, // GroupID = 0
		},
		dec: subgroup.Header{
			HasProperties: false,
			IsFirstObject: false,
			TrackAlias:    1,
			GroupID:       0,
		},
	},
	{
		name: "with properties",
		enc: []byte{
			0x31, // type (Properties=true)
			0x01, // TrackAlias = 1
			0x00, // GroupID = 0
		},
		dec: subgroup.Header{
			HasProperties: true,
			IsFirstObject: false,
			TrackAlias:    1,
			GroupID:       0,
		},
	},
}

func TestHeaderRead(t *testing.T) {
	for _, ca := range headerCases {
		t.Run(ca.name, func(t *testing.T) {
			var h subgroup.Header
			err := h.Read(bytes.NewReader(ca.enc))
			require.NoError(t, err)
			require.Equal(t, ca.dec, h)
		})
	}
}

func TestHeaderMarshal(t *testing.T) {
	for _, ca := range headerCases {
		t.Run(ca.name, func(t *testing.T) {
			require.Equal(t, ca.enc, ca.dec.Marshal())

			buf := make([]byte, ca.dec.MarshalSize())
			require.Equal(t, len(ca.enc), ca.dec.MarshalTo(buf))
			require.Equal(t, ca.enc, buf)
		})
	}
}

func TestHeaderFlags(t *testing.T) {
	for _, enc := range [][]byte{
		{0x14, 0x01, 0x00, 0x02, 0x80},
		{0x12, 0x01, 0x00, 0x80},
	} {
		var h subgroup.Header
		require.NoError(t, h.Read(bytes.NewReader(enc)))
		require.Equal(t, uint64(1), h.TrackAlias)
	}

	for _, flags := range []byte{0x16, 0x90, 0x00, 0x80} {
		var h subgroup.Header
		require.Error(t, h.Read(bytes.NewReader([]byte{flags, 0x01, 0x00})))
	}
}

func FuzzHeaderRead(f *testing.F) {
	for _, ca := range headerCases {
		f.Add(ca.enc)
	}

	f.Fuzz(func(_ *testing.T, buf []byte) {
		var h subgroup.Header
		h.Read(bytes.NewReader(buf)) //nolint:errcheck
	})
}
