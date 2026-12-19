package subgroup_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

var objectsCases = []struct {
	name   string
	header subgroup.Header
	enc    []byte
	dec    subgroup.Objects
}{
	{
		name:   "without properties",
		header: subgroup.Header{TrackAlias: 1},
		enc: []byte{
			0x00,                         // object IDDelta = 0
			0x05,                         // payload length = 5
			0x68, 0x65, 0x6c, 0x6c, 0x6f, // payload = "hello"
			0x00, // end-of-stream IDDelta = 0
			0x00, // payload length = 0 (end-of-stream)
			0x03, // status = EndOfGroup
		},
		dec: subgroup.Objects{{
			Payload: []byte("hello"),
		}},
	},
	{
		name:   "with properties",
		header: subgroup.Header{HasProperties: true, TrackAlias: 1},
		enc: []byte{
			0x00,       // object IDDelta = 0
			0x03,       // properties length = 3
			0x10,       // property type delta = 0x10 (Timestamp)
			0x83, 0xe8, // Timestamp value = 1000
			0x05,                         // payload length = 5
			0x68, 0x65, 0x6c, 0x6c, 0x6f, // payload = "hello"
			0x00, // end-of-stream IDDelta = 0
			0x00, // properties length = 0
			0x00, // payload length = 0 (end-of-stream)
			0x03, // status = EndOfGroup
		},
		dec: subgroup.Objects{{
			Properties: property.Properties{
				new(property.Timestamp(1000)),
			},
			Payload: []byte("hello"),
		}},
	},
}

func TestObjectsRead(t *testing.T) {
	for _, ca := range objectsCases {
		t.Run(ca.name, func(t *testing.T) {
			var objs subgroup.Objects
			err := objs.Read(bytes.NewReader(ca.enc), &ca.header, version.Draft22)
			require.NoError(t, err)
			require.Equal(t, ca.dec, objs)
		})
	}
}

func TestObjectsReadErrors(t *testing.T) {
	for _, ca := range []struct {
		name string
		enc  []byte
	}{
		{
			name: "empty object",
			enc:  []byte{0x00, 0x00, 0x03},
		},
		{
			name: "second object",
			enc:  []byte{0x00, 0x01, 'a', 0x00, 0x01, 'b'},
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			var objs subgroup.Objects
			err := objs.Read(bytes.NewReader(ca.enc), &subgroup.Header{TrackAlias: 1}, version.Draft22)
			require.Error(t, err)
		})
	}
}

func TestObjectsMarshal(t *testing.T) {
	for _, ca := range objectsCases {
		t.Run(ca.name, func(t *testing.T) {
			marshaled1, err := ca.dec.Marshal(&ca.header, version.Draft22)
			require.NoError(t, err)
			require.Equal(t, ca.enc, marshaled1)
		})
	}
}

func FuzzObjectsRead(f *testing.F) {
	for _, ca := range objectsCases {
		f.Add(ca.header.HasProperties, ca.enc)
	}

	f.Fuzz(func(t *testing.T, hasProperties bool, buf []byte) {
		h := subgroup.Header{HasProperties: hasProperties, TrackAlias: 1}

		var objs subgroup.Objects
		err := objs.Read(bytes.NewReader(buf), &h, version.Draft22)
		if err != nil {
			return
		}

		require.NotEmpty(t, objs)

		for _, obj := range objs {
			require.NotEmpty(t, obj.Payload)
		}

		_, err = objs.Marshal(&h, version.Draft22)
		require.NoError(t, err)
	})
}
