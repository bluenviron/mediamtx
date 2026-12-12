package subgroup_test

import (
	"bytes"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

var objectsCases = []struct {
	name   string
	versio version.Version
	header subgroup.Header
	enc    []byte
	dec    subgroup.Objects
}{
	{
		name:   "without properties",
		versio: version.Draft19,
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
		versio: version.Draft19,
		header: subgroup.Header{HasProperties: true, TrackAlias: 1},
		enc: []byte{
			0x00,       // object IDDelta = 0
			0x03,       // properties length = 3
			0x06,       // property type delta = 6 (Timestamp)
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
	{
		name:   "draft 16 multi-byte fields",
		versio: version.Draft16,
		header: subgroup.Header{HasProperties: true, TrackAlias: 1},
		enc: slices.Concat(
			[]byte{
				0x40, 0x40, // object IDDelta = 64
				0x03,       // properties length = 3
				0x06,       // property type delta = 6 (Timestamp)
				0x43, 0xe8, // Timestamp value = 1000
				0x40, 0x40, // payload length = 64
			},
			bytes.Repeat([]byte{'a'}, 64),
			[]byte{0x00, 0x00, 0x00, 0x03}, // end-of-stream object
		),
		dec: subgroup.Objects{{
			IDDelta:    64,
			Properties: property.Properties{new(property.Timestamp(1000))},
			Payload:    bytes.Repeat([]byte{'a'}, 64),
		}},
	},
}

func TestObjectsRead(t *testing.T) {
	for _, ca := range objectsCases {
		t.Run(ca.name, func(t *testing.T) {
			var objs subgroup.Objects
			err := objs.Read(bytes.NewReader(ca.enc), &ca.header, ca.versio)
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
			err := objs.Read(bytes.NewReader(ca.enc), &subgroup.Header{TrackAlias: 1}, version.Draft19)
			require.Error(t, err)
		})
	}
}

func TestObjectsMarshal(t *testing.T) {
	for _, ca := range objectsCases {
		t.Run(ca.name, func(t *testing.T) {
			require.Equal(t, ca.enc, ca.dec.Marshal(&ca.header, ca.versio))
		})
	}
}

func FuzzObjectsRead(f *testing.F) {
	for _, ca := range objectsCases {
		f.Add(int(ca.versio), ca.header.HasProperties, ca.enc)
	}

	f.Fuzz(func(t *testing.T, versio int, hasProperties bool, buf []byte) {
		h := subgroup.Header{HasProperties: hasProperties, TrackAlias: 1}

		var objs subgroup.Objects
		err := objs.Read(bytes.NewReader(buf), &h, version.Version(versio))
		if err != nil {
			return
		}

		require.NotEmpty(t, objs)

		for _, obj := range objs {
			require.NotEmpty(t, obj.Payload)
		}

		objs.Marshal(&h, version.Version(versio))
	})
}
