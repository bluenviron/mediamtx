package property_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

var cases = []struct {
	name string
	enc  []byte
	dec  property.Properties
}{
	{
		name: "no properties",
		enc:  []byte{},
		dec:  nil,
	},
	{
		name: "timestamp",
		enc: []byte{
			0x10,       // type delta = 0x10 (Timestamp)
			0x83, 0xe8, // value = 1000
		},
		dec: property.Properties{
			new(property.Timestamp(1000)),
		},
	},
	{
		name: "timescale and timestamp",
		enc: []byte{
			0x08,             // type delta = 0x08 (Timescale)
			0xc0, 0xbb, 0x80, // value = 48000
			0x08,       // type delta = 0x10 - 0x08 (Timestamp)
			0x83, 0xc0, // value = 960
		},
		dec: property.Properties{
			new(property.Timescale(48000)),
			new(property.Timestamp(960)),
		},
	},
}

func TestUnmarshal(t *testing.T) {
	for _, ca := range cases {
		t.Run(ca.name, func(t *testing.T) {
			var props property.Properties
			err := props.Unmarshal(ca.enc, version.Draft22)
			require.NoError(t, err)
			require.Equal(t, ca.dec, props)
		})
	}
}

func TestMarshal(t *testing.T) {
	for _, ca := range cases {
		t.Run(ca.name, func(t *testing.T) {
			buf := make([]byte, ca.dec.MarshalSize(version.Draft22))
			_, err := ca.dec.MarshalTo(buf, version.Draft22)
			require.NoError(t, err)
			require.Equal(t, ca.enc, buf)
		})
	}
}

func FuzzUnmarshal(f *testing.F) {
	for _, ca := range cases {
		f.Add(ca.enc)
	}

	f.Fuzz(func(t *testing.T, buf []byte) {
		var props property.Properties
		err := props.Unmarshal(buf, version.Draft22)
		if err != nil {
			return
		}

		buf = make([]byte, props.MarshalSize(version.Draft22))
		_, err = props.MarshalTo(buf, version.Draft22)
		require.NoError(t, err)
	})
}
