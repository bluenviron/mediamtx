package subgroup_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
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
	{
		name:   "multiple objects",
		header: subgroup.Header{HasProperties: true, TrackAlias: 1},
		enc: []byte{
			0x00,       // object 1 IDDelta = 0
			0x03,       // properties length = 3
			0x10,       // property type delta = 0x10 (Timestamp)
			0x83, 0xe8, // Timestamp value = 1000
			0x05,                         // payload length = 5
			0x68, 0x65, 0x6c, 0x6c, 0x6f, // payload = "hello"
			0x01,       // object 2 IDDelta = 1
			0x03,       // properties length = 3
			0x10,       // property type delta = 0x10 (Timestamp)
			0x87, 0xd0, // Timestamp value = 2000
			0x05,                         // payload length = 5
			0x77, 0x6f, 0x72, 0x6c, 0x64, // payload = "world"
			0x00, // end-of-stream IDDelta = 0
			0x00, // properties length = 0
			0x00, // payload length = 0 (end-of-stream)
			0x03, // status = EndOfGroup
		},
		dec: subgroup.Objects{
			{
				Properties: property.Properties{
					new(property.Timestamp(1000)),
				},
				Payload: []byte("hello"),
			},
			{
				IDDelta: 1,
				Properties: property.Properties{
					new(property.Timestamp(2000)),
				},
				Payload: []byte("world"),
			},
		},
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

	for _, ca := range []struct {
		name   string
		header subgroup.Header
		enc    []byte
		dec    subgroup.Objects
	}{
		{
			name:   "single object without end marker",
			header: subgroup.Header{TrackAlias: 1},
			enc:    []byte{0x00, 0x05, 'h', 'e', 'l', 'l', 'o'},
			dec: subgroup.Objects{{
				Payload: []byte("hello"),
			}},
		},
		{
			name:   "multiple objects without end marker",
			header: subgroup.Header{TrackAlias: 1},
			enc:    []byte{0x00, 0x05, 'h', 'e', 'l', 'l', 'o', 0x02, 0x05, 'w', 'o', 'r', 'l', 'd'},
			dec: subgroup.Objects{
				{
					Payload: []byte("hello"),
				},
				{
					IDDelta: 2,
					Payload: []byte("world"),
				},
			},
		},
		{
			name:   "end of track status",
			header: subgroup.Header{TrackAlias: 1},
			enc:    []byte{0x00, 0x05, 'h', 'e', 'l', 'l', 'o', 0x00, 0x00, 0x04},
			dec: subgroup.Objects{{
				Payload: []byte("hello"),
			}},
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			var objs subgroup.Objects
			err := objs.Read(bytes.NewReader(ca.enc), &ca.header, version.Draft22)
			require.NoError(t, err)
			require.Equal(t, ca.dec, objs)
		})
	}
}

func TestObjectsReadErrors(t *testing.T) {
	sixMiB := 6 * 1024 * 1024
	lenEnc, err := varint.Varint(sixMiB).Marshal(version.Draft22)
	require.NoError(t, err)

	oneSixMiBObj := make([]byte, 0, 1+len(lenEnc)+sixMiB)
	oneSixMiBObj = append(oneSixMiBObj, 0x00)
	oneSixMiBObj = append(oneSixMiBObj, lenEnc...)
	oneSixMiBObj = append(oneSixMiBObj, make([]byte, sixMiB)...)

	for _, ca := range []struct {
		name      string
		enc       []byte
		targetErr error
	}{
		{
			name:      "empty stream",
			enc:       []byte{},
			targetErr: io.EOF,
		},
		{
			name: "empty object",
			enc:  []byte{0x00, 0x00, 0x03},
		},
		{
			name:      "truncated first object",
			enc:       []byte{0x00},
			targetErr: io.ErrUnexpectedEOF,
		},
		{
			name:      "truncated second object",
			enc:       []byte{0x00, 0x01, 'a', 0x00},
			targetErr: io.ErrUnexpectedEOF,
		},
		{
			name:      "truncated varint in second object",
			enc:       []byte{0x00, 0x01, 'a', 0x80},
			targetErr: io.ErrUnexpectedEOF,
		},
		{
			name: "too many objects",
			enc:  bytes.Repeat([]byte{0x00, 0x01, 'a'}, 4097),
		},
		{
			name: "total payload too large",
			enc:  bytes.Repeat(oneSixMiBObj, 2),
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			var objs subgroup.Objects
			readErr := objs.Read(bytes.NewReader(ca.enc), &subgroup.Header{TrackAlias: 1}, version.Draft22)
			require.Error(t, readErr)
			if ca.targetErr != nil {
				require.ErrorIs(t, readErr, ca.targetErr)
			}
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
