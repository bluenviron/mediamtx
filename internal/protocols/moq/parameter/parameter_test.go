package parameter_test

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

var cases = []struct {
	name  string
	count int
	enc   []byte
	dec   parameter.Parameters
}{
	{
		name:  "no parameters",
		count: 0,
		enc:   []byte{},
		dec:   nil,
	},
	{
		name:  "authorization token",
		count: 1,
		enc: []byte{
			0x03,                               // type delta = 3 (AuthorizationToken)
			0x08,                               // inner length = 8
			0x03,                               // alias type = UseValue
			0x01,                               // token type = 1
			0x73, 0x65, 0x63, 0x72, 0x65, 0x74, // token value = "secret"
		},
		dec: parameter.Parameters{
			&parameter.AuthorizationToken{
				AliasType:  parameter.AuthorizationTokenAliasTypeUseValue,
				TokenType:  1,
				TokenValue: []byte("secret"),
			},
		},
	},
}

func TestUnmarshal(t *testing.T) {
	for _, ca := range cases {
		t.Run(ca.name, func(t *testing.T) {
			var params parameter.Parameters
			_, err := params.Unmarshal(ca.count, ca.enc, version.Draft19)
			require.NoError(t, err)
			require.Equal(t, ca.dec, params)
		})
	}
}

func TestMarshal(t *testing.T) {
	for _, ca := range cases {
		t.Run(ca.name, func(t *testing.T) {
			buf := make([]byte, ca.dec.MarshalSize(version.Draft19))
			_, err := ca.dec.MarshalTo(buf, version.Draft19)
			require.NoError(t, err)
			require.Equal(t, ca.enc, buf)
		})
	}
}

func TestUnmarshalMinimumVersion(t *testing.T) {
	for _, ca := range []struct {
		name       string
		minVersion version.Version
		encoded    []byte
		decoded    parameter.Parameter
	}{
		{
			name:       "location filter",
			minVersion: version.Draft19,
			encoded:    []byte{0x21, 0x02, 0x00, 0x00},
			decoded:    &parameter.LocationFilter{Fields: []uint64{0, 0}},
		},
		{
			name:       "fill parameters",
			minVersion: version.Draft20,
			encoded:    []byte{0x23, 0x02, 0x0a, 0x05},
			decoded:    &parameter.FillParameters{Value: []byte{0x0a, 0x05}},
		},
		{
			name:       "include properties",
			minVersion: version.Draft20,
			encoded:    []byte{0x35, 0x01},
			decoded:    &parameter.IncludeProperties{Value: true},
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			var params parameter.Parameters
			_, err := params.Unmarshal(1, ca.encoded, ca.minVersion-1)
			require.ErrorContains(t, err, "unsupported parameter type")
			require.Empty(t, params)

			n, err := params.Unmarshal(1, ca.encoded, ca.minVersion)
			require.NoError(t, err)
			require.Equal(t, len(ca.encoded), n)
			require.Equal(t, parameter.Parameters{ca.decoded}, params)
		})
	}
}

func TestIncludeProperties(t *testing.T) {
	for _, versio := range []version.Version{version.Draft20, version.Draft21, version.Draft22} {
		var params parameter.Parameters
		n, err := params.Unmarshal(1, []byte{0x35, 0x00}, versio)
		require.NoError(t, err)
		require.Equal(t, 2, n)
		require.Equal(t, parameter.Parameters{&parameter.IncludeProperties{Value: false}}, params)

		buf := make([]byte, params.MarshalSize(versio))
		_, err = params.MarshalTo(buf, versio)
		require.NoError(t, err)
		require.Equal(t, []byte{0x35, 0x00}, buf)
	}

	var params parameter.Parameters
	_, err := params.Unmarshal(1, []byte{0x35, 0x02}, version.Draft22)
	require.Error(t, err)
}

func TestLocationFilterVersions(t *testing.T) {
	for _, ca := range []struct {
		version version.Version
		encoded []byte
		filter  *parameter.LocationFilter
	}{
		{version.Draft20, []byte{0x21, 0x02, 0x00, 0x00}, &parameter.LocationFilter{Fields: []uint64{0, 0}}},
		{version.Draft21, []byte{0x21, 0x02, 0x00, 0x00}, &parameter.LocationFilter{Fields: []uint64{0, 0}}},
		{version.Draft22, []byte{0x21, 0x05}, &parameter.LocationFilter{Type: 5}},
	} {
		var params parameter.Parameters
		n, err := params.Unmarshal(1, ca.encoded, ca.version)
		require.NoError(t, err)
		require.Equal(t, len(ca.encoded), n)
		require.Equal(t, ca.filter, params[0])
	}

	for _, encoded := range [][]byte{{0x21, 0x02, 0x00}, {0x21, 0x05, 0x00}} {
		var params parameter.Parameters
		_, err := params.Unmarshal(1, encoded, version.Draft20)
		require.Error(t, err)
	}
	var params parameter.Parameters
	_, err := params.Unmarshal(1, []byte{0x21, 0x06}, version.Draft22)
	require.Error(t, err)
}

func TestUnmarshalInvalidCount(t *testing.T) {
	for _, ca := range []struct {
		name  string
		count int
		buf   []byte
	}{
		{"negative", -1, []byte{0x35, 0x00}},
		{"larger than buffer", 2, []byte{0x35, 0x00}},
		{"huge", math.MaxInt, []byte{0x35, 0x00}},
	} {
		t.Run(ca.name, func(t *testing.T) {
			var params parameter.Parameters
			_, err := params.Unmarshal(ca.count, ca.buf, version.Draft22)
			require.ErrorContains(t, err, "invalid parameter count")
		})
	}
}

func TestUnmarshalTypeOverflow(t *testing.T) {
	buf := []byte{0x35, 0x00, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}
	var params parameter.Parameters
	_, err := params.Unmarshal(2, buf, version.Draft22)
	require.ErrorContains(t, err, "parameter type overflow")
}

func TestExpires(t *testing.T) {
	for _, ver := range version.List {
		t.Run(ver.String(), func(t *testing.T) {
			encoded := []byte{0x08, 0x81, 0x00}
			if ver == version.Draft16 {
				encoded = []byte{0x08, 0x41, 0x00}
			}

			for _, ca := range []struct {
				value   uint64
				encoded []byte
			}{
				{0, []byte{0x08, 0x00}},
				{256, encoded},
			} {
				var params parameter.Parameters
				n, err := params.Unmarshal(1, ca.encoded, ver)
				require.NoError(t, err)
				require.Equal(t, len(ca.encoded), n)
				require.Equal(t, parameter.Parameters{&parameter.Expires{Value: ca.value}}, params)

				buf := make([]byte, params.MarshalSize(ver))
				n, err = params.MarshalTo(buf, ver)
				require.NoError(t, err)
				require.Equal(t, len(buf), n)
				require.Equal(t, ca.encoded, buf)
			}

			var params parameter.Parameters
			_, err := params.Unmarshal(1, encoded[:2], ver)
			require.Error(t, err)
		})
	}
}

func FuzzUnmarshal(f *testing.F) {
	for _, ca := range cases {
		f.Add(ca.count, ca.enc)
	}

	f.Fuzz(func(t *testing.T, count int, buf []byte) {
		var params parameter.Parameters
		_, err := params.Unmarshal(count, buf, version.Draft19)
		if err != nil {
			return
		}

		buf = make([]byte, params.MarshalSize(version.Draft19))
		_, err = params.MarshalTo(buf, version.Draft19)
		require.NoError(t, err)
	})
}

func TestLargestObject(t *testing.T) {
	for _, ca := range []struct {
		name string
		ver  version.Version
		enc  []byte
	}{
		{
			name: "draft-16",
			ver:  version.Draft16,
			enc:  []byte{0x09, 0x03, 0x40, 0xff, 0x05},
		},
		{
			name: "draft-17",
			ver:  version.Draft17,
			enc:  []byte{0x09, 0x80, 0xff, 0x05},
		},
		{
			name: "draft-22",
			ver:  version.Draft22,
			enc:  []byte{0x09, 0x80, 0xff, 0x05},
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			var params parameter.Parameters
			n, err := params.Unmarshal(1, ca.enc, ca.ver)
			require.NoError(t, err)
			require.Equal(t, len(ca.enc), n)
			require.Equal(t, parameter.Parameters{&parameter.LargestObject{Group: 255, Object: 5}}, params)

			buf := make([]byte, params.MarshalSize(ca.ver))
			n, err = params.MarshalTo(buf, ca.ver)
			require.NoError(t, err)
			require.Equal(t, ca.enc, buf[:n])
		})
	}
}
