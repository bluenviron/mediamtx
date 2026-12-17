package subgroup_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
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
			err := h.Read(bytes.NewReader(ca.enc), version.Draft22)
			require.NoError(t, err)
			require.Equal(t, ca.dec, h)
		})
	}
}

func TestHeaderMarshal(t *testing.T) {
	for _, ca := range headerCases {
		t.Run(ca.name, func(t *testing.T) {
			marshaled1, err := ca.dec.Marshal(version.Draft22)
			require.NoError(t, err)
			require.Equal(t, ca.enc, marshaled1)

			buf := make([]byte, ca.dec.MarshalSize(version.Draft22))
			marshaled2, err := ca.dec.MarshalTo(buf, version.Draft22)
			require.NoError(t, err)
			require.Equal(t, len(ca.enc), marshaled2)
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
		require.NoError(t, h.Read(bytes.NewReader(enc), version.Draft22))
		require.Equal(t, uint64(1), h.TrackAlias)
	}

	for _, flags := range []byte{0x16, 0x90, 0x00, 0x80} {
		var h subgroup.Header
		require.Error(t, h.Read(bytes.NewReader([]byte{flags, 0x01, 0x00}), version.Draft22))
	}
}

func TestHeaderVersionSpecific(t *testing.T) {
	h := subgroup.Header{TrackAlias: 1, GroupID: 255}

	for _, ca := range []struct {
		name    string
		version version.Version
		enc     []byte
	}{
		{"draft-16", version.Draft16, []byte{0x30, 0x01, 0x40, 0xff}},
		{"draft-17", version.Draft17, []byte{0x30, 0x01, 0x80, 0xff}},
		{"draft-22", version.Draft22, []byte{0x30, 0x01, 0x80, 0xff}},
	} {
		t.Run(ca.name, func(t *testing.T) {
			marshaled3, err := h.Marshal(ca.version)
			require.NoError(t, err)
			require.Equal(t, ca.enc, marshaled3)

			var dec subgroup.Header
			require.NoError(t, dec.Read(bytes.NewReader(ca.enc), ca.version))
			require.Equal(t, h, dec)
		})
	}
}

func TestHeaderFirstObjectBit(t *testing.T) {
	h := subgroup.Header{IsFirstObject: true, TrackAlias: 1}

	for _, ver := range []version.Version{version.Draft16, version.Draft17} {
		marshaled4, err := h.Marshal(ver)
		require.NoError(t, err)
		require.Equal(t, []byte{0x30, 0x01, 0x00}, marshaled4)

		var dec subgroup.Header
		require.Error(t, dec.Read(bytes.NewReader([]byte{0x70, 0x01, 0x00}), ver))
	}

	for _, ver := range []version.Version{version.Draft18, version.Draft22} {
		marshaled5, err := h.Marshal(ver)
		require.NoError(t, err)
		require.Equal(t, []byte{0x70, 0x01, 0x00}, marshaled5)

		var dec subgroup.Header
		require.NoError(t, dec.Read(bytes.NewReader([]byte{0x70, 0x01, 0x00}), ver))
		require.Equal(t, h, dec)
	}
}

func FuzzHeaderRead(f *testing.F) {
	for _, ca := range headerCases {
		f.Add(ca.enc)
	}

	f.Fuzz(func(_ *testing.T, buf []byte) {
		var h subgroup.Header
		h.Read(bytes.NewReader(buf), version.Draft22) //nolint:errcheck
	})
}
