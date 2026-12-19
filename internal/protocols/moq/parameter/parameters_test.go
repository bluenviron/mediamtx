//nolint:dupl
package parameter_test

import (
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/moqerrors"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	moqrange "github.com/bluenviron/mediamtx/internal/protocols/moq/range"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

var cases = []struct {
	name     string
	versions []version.Version
	enc      []byte
	dec      parameter.Parameters
}{
	{
		name:     "no parameters",
		versions: []version.Version{version.Draft19},
		enc:      []byte{},
		dec:      nil,
	},
	{
		name:     "authorization token",
		versions: []version.Version{version.Draft19},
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
	{
		name: "fill timeout",
		versions: []version.Version{
			version.Draft18, version.Draft19, version.Draft20, version.Draft21, version.Draft22,
		},
		enc: []byte{0x0a, 0x81, 0x00},
		dec: parameter.Parameters{&parameter.FillTimeout{Value: 256}},
	},
	{
		name:     "group order",
		versions: version.List,
		enc:      []byte{0x22, 0x02},
		dec:      parameter.Parameters{&parameter.GroupOrder{Value: 2}},
	},
	{
		name:     "fill parameters with timeout",
		versions: []version.Version{version.Draft20},
		enc:      []byte{0x23, 0x02, 0x0a, 0x05},
		dec: parameter.Parameters{
			&parameter.FillParameters{Parameters: parameter.Parameters{&parameter.FillTimeout{Value: 5}}},
		},
	},
	{
		name:     "fill parameters",
		versions: []version.Version{version.Draft20, version.Draft21},
		enc: []byte{
			0x23, 0x1c, // FILL_PARAMETERS, 28-byte payload
			0x0a, 0x81, 0x00, // FILL_TIMEOUT = 256 ms
			0x16, 0xff, // SUBSCRIBER_PRIORITY = 255
			0x01, 0x02, 0x05, 0x01, // LOCATION_FILTER, absolute start
			0x01, 0x02, // GROUP_ORDER, descending
			0x03, 0x02, 0x03, 0x05, // SUBGROUP_FILTER
			0x01, 0x02, 0x03, 0x06, // OBJECTID_FILTER
			0x01, 0x02, 0x03, 0x07, // PRIORITY_FILTER
			0x01, 0x03, 0x03, 0x02, 0x08, // OBJECT_PROPERTY_FILTER
		},
		dec: parameter.Parameters{
			&parameter.FillParameters{Parameters: parameter.Parameters{
				&parameter.FillTimeout{Value: 256},
				&parameter.SubscriberPriority{Value: 255},
				&parameter.LocationFilter{Fields: []uint64{5, 1}},
				&parameter.GroupOrder{Value: 2},
				&parameter.SubgroupFilter{SetID: 3, Ranges: moqrange.Ranges{{Start: 5}}},
				&parameter.ObjectIDFilter{SetID: 3, Ranges: moqrange.Ranges{{Start: 6}}},
				&parameter.PriorityFilter{SetID: 3, Ranges: moqrange.Ranges{{Start: 7}}},
				&parameter.ObjectPropertyFilter{SetID: 3, PropertyType: 2, Ranges: moqrange.Ranges{{Start: 8}}},
			}},
		},
	},
	{
		name:     "fill parameters",
		versions: []version.Version{version.Draft22},
		enc: []byte{
			0x23, 0x1c,
			0x0a, 0x81, 0x00,
			0x16, 0xff,
			0x01, 0x02, 0x05, 0x01,
			0x01, 0x02,
			0x03, 0x02, 0x03, 0x05,
			0x01, 0x02, 0x03, 0x06,
			0x01, 0x02, 0x03, 0x07,
			0x01, 0x03, 0x03, 0x02, 0x08,
		},
		dec: parameter.Parameters{
			&parameter.FillParameters{Parameters: parameter.Parameters{
				&parameter.FillTimeout{Value: 256},
				&parameter.SubscriberPriority{Value: 255},
				&parameter.LocationFilter{Type: 2, Fields: []uint64{5, 1}},
				&parameter.GroupOrder{Value: 2},
				&parameter.SubgroupFilter{SetID: 3, Ranges: moqrange.Ranges{{Start: 5}}},
				&parameter.ObjectIDFilter{SetID: 3, Ranges: moqrange.Ranges{{Start: 6}}},
				&parameter.PriorityFilter{SetID: 3, Ranges: moqrange.Ranges{{Start: 7}}},
				&parameter.ObjectPropertyFilter{SetID: 3, PropertyType: 2, Ranges: moqrange.Ranges{{Start: 8}}},
			}},
		},
	},
	{
		name:     "fill parameters",
		versions: []version.Version{version.Draft23},
		enc: []byte{
			0x23, 0x08,
			0x0a, 0x81, 0x00,
			0x16, 0xff,
			0x01, 0x02, 0x05, 0x01,
			0x01, 0x02,
			0x03, 0x02, 0x03, 0x05,
			0x01, 0x02, 0x03, 0x06,
			0x01, 0x02, 0x03, 0x07,
			0x01, 0x03, 0x03, 0x02, 0x08,
		},
		dec: parameter.Parameters{
			&parameter.FillParameters{Parameters: parameter.Parameters{
				&parameter.FillTimeout{Value: 256},
				&parameter.SubscriberPriority{Value: 255},
				&parameter.LocationFilter{Type: 2, Fields: []uint64{5, 1}},
				&parameter.GroupOrder{Value: 2},
				&parameter.SubgroupFilter{SetID: 3, Ranges: moqrange.Ranges{{Start: 5}}},
				&parameter.ObjectIDFilter{SetID: 3, Ranges: moqrange.Ranges{{Start: 6}}},
				&parameter.PriorityFilter{SetID: 3, Ranges: moqrange.Ranges{{Start: 7}}},
				&parameter.ObjectPropertyFilter{SetID: 3, PropertyType: 2, Ranges: moqrange.Ranges{{Start: 8}}},
			}},
		},
	},
	{
		name:     "fill parameters payload",
		versions: []version.Version{version.Draft20, version.Draft21},
		enc: []byte{
			0x0a, 0x81, 0x00,
			0x16, 0xff,
			0x01, 0x02, 0x05, 0x01,
			0x01, 0x02,
			0x03, 0x02, 0x03, 0x05,
			0x01, 0x02, 0x03, 0x06,
			0x01, 0x02, 0x03, 0x07,
			0x01, 0x03, 0x03, 0x02, 0x08,
		},
		dec: parameter.Parameters{
			&parameter.FillTimeout{Value: 256},
			&parameter.SubscriberPriority{Value: 255},
			&parameter.LocationFilter{Fields: []uint64{5, 1}},
			&parameter.GroupOrder{Value: 2},
			&parameter.SubgroupFilter{SetID: 3, Ranges: moqrange.Ranges{{Start: 5}}},
			&parameter.ObjectIDFilter{SetID: 3, Ranges: moqrange.Ranges{{Start: 6}}},
			&parameter.PriorityFilter{SetID: 3, Ranges: moqrange.Ranges{{Start: 7}}},
			&parameter.ObjectPropertyFilter{SetID: 3, PropertyType: 2, Ranges: moqrange.Ranges{{Start: 8}}},
		},
	},
	{
		name:     "fill parameters payload",
		versions: []version.Version{version.Draft22},
		enc: []byte{
			0x0a, 0x81, 0x00,
			0x16, 0xff,
			0x01, 0x02, 0x05, 0x01,
			0x01, 0x02,
			0x03, 0x02, 0x03, 0x05,
			0x01, 0x02, 0x03, 0x06,
			0x01, 0x02, 0x03, 0x07,
			0x01, 0x03, 0x03, 0x02, 0x08,
		},
		dec: parameter.Parameters{
			&parameter.FillTimeout{Value: 256},
			&parameter.SubscriberPriority{Value: 255},
			&parameter.LocationFilter{Type: 2, Fields: []uint64{5, 1}},
			&parameter.GroupOrder{Value: 2},
			&parameter.SubgroupFilter{SetID: 3, Ranges: moqrange.Ranges{{Start: 5}}},
			&parameter.ObjectIDFilter{SetID: 3, Ranges: moqrange.Ranges{{Start: 6}}},
			&parameter.PriorityFilter{SetID: 3, Ranges: moqrange.Ranges{{Start: 7}}},
			&parameter.ObjectPropertyFilter{SetID: 3, PropertyType: 2, Ranges: moqrange.Ranges{{Start: 8}}},
		},
	},
	{
		name:     "empty fill parameters followed by include properties",
		versions: []version.Version{version.Draft20, version.Draft21, version.Draft22, version.Draft23},
		enc:      []byte{0x23, 0x00, 0x12, 0x01},
		dec:      parameter.Parameters{&parameter.FillParameters{}, &parameter.IncludeProperties{Value: true}},
	},
	{
		name:     "include properties true",
		versions: []version.Version{version.Draft20},
		enc:      []byte{0x35, 0x01},
		dec:      parameter.Parameters{&parameter.IncludeProperties{Value: true}},
	},
	{
		name:     "include properties false",
		versions: []version.Version{version.Draft20, version.Draft21, version.Draft22, version.Draft23},
		enc:      []byte{0x35, 0x00},
		dec:      parameter.Parameters{&parameter.IncludeProperties{Value: false}},
	},
	{
		name:     "location filter",
		versions: []version.Version{version.Draft19, version.Draft20, version.Draft21},
		enc:      []byte{0x21, 0x02, 0x00, 0x00},
		dec:      parameter.Parameters{&parameter.LocationFilter{Fields: []uint64{0, 0}}},
	},
	{
		name:     "location filter",
		versions: []version.Version{version.Draft22},
		enc:      []byte{0x21, 0x05},
		dec:      parameter.Parameters{&parameter.LocationFilter{Type: 5}},
	},
	{
		name:     "range filters",
		versions: []version.Version{version.Draft19, version.Draft20, version.Draft21, version.Draft22, version.Draft23},
		enc: []byte{
			0x25, 0x05, 0xff, 0x03, 0x02, 0x05, 0x05,
			0x01, 0x02, 0x01, 0x06,
			0x01, 0x04, 0x02, 0x00, 0x80, 0xff,
			0x01, 0x04, 0x03, 0x81, 0x00, 0x08,
			0x01, 0x04, 0x04, 0x00, 0x00, 0x00,
		},
		dec: parameter.Parameters{
			&parameter.SubgroupFilter{SetID: 255, Ranges: moqrange.Ranges{
				{Start: 3, End: new(uint64(5))}, {Start: 10, End: new(uint64(15))},
			}},
			&parameter.ObjectIDFilter{SetID: 1, Ranges: moqrange.Ranges{{Start: 6}}},
			&parameter.PriorityFilter{SetID: 2, Ranges: moqrange.Ranges{{End: new(uint64(255))}}},
			&parameter.ObjectPropertyFilter{SetID: 3, PropertyType: 256, Ranges: moqrange.Ranges{{Start: 8}}},
			&parameter.TrackPropertyFilter{SetID: 4, Ranges: moqrange.Ranges{{End: new(uint64(0))}}},
		},
	},
	{
		name:     "zero-length range filters and no ranges",
		versions: []version.Version{version.Draft19, version.Draft20, version.Draft21, version.Draft22},
		enc:      []byte{0x25, 0x00, 0x03, 0x02, 0x01, 0x02, 0x01, 0x00},
		dec: parameter.Parameters{
			&parameter.SubgroupFilter{},
			&parameter.ObjectPropertyFilter{SetID: 1, PropertyType: 2, Ranges: moqrange.Ranges{}},
			&parameter.TrackPropertyFilter{},
		},
	},
	{
		name:     "maximum range end",
		versions: []version.Version{version.Draft19, version.Draft20, version.Draft21, version.Draft22},
		enc:      []byte{0x26, 0x0b, 0x00, 0x01, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xfe},
		dec: parameter.Parameters{
			&parameter.ObjectIDFilter{Ranges: moqrange.Ranges{{Start: 1, End: new(uint64(math.MaxUint64))}}},
		},
	},
	{
		name:     "paused",
		versions: []version.Version{version.Draft23},
		enc:      []byte{0x11, 0x01},
		dec:      parameter.Parameters{&parameter.Paused{Value: true}},
	},
	{
		name:     "expires zero",
		versions: version.List,
		enc:      []byte{0x08, 0x00},
		dec:      parameter.Parameters{&parameter.Expires{Value: 0}},
	},
	{
		name: "expires",
		versions: []version.Version{
			version.Draft17, version.Draft18, version.Draft19, version.Draft20, version.Draft21, version.Draft22,
		},
		enc: []byte{0x08, 0x81, 0x00},
		dec: parameter.Parameters{&parameter.Expires{Value: 256}},
	},
	{
		name: "subscriber priority",
		versions: []version.Version{
			version.Draft17, version.Draft18, version.Draft19, version.Draft20, version.Draft21, version.Draft22,
		},
		enc: []byte{0x20, 0x80},
		dec: parameter.Parameters{&parameter.SubscriberPriority{Value: 128}},
	},
	{
		name:     "largest object",
		versions: []version.Version{version.Draft17, version.Draft22},
		enc:      []byte{0x09, 0x80, 0xff, 0x05},
		dec:      parameter.Parameters{&parameter.LargestObject{Group: 255, Object: 5}},
	},
}

func TestUnmarshal(t *testing.T) {
	for _, ca := range cases {
		for _, ver := range ca.versions {
			t.Run(ver.String()+"/"+ca.name, func(t *testing.T) {
				var params parameter.Parameters
				n, err := params.Unmarshal(len(ca.dec), ca.enc, ver)
				require.NoError(t, err)
				require.Equal(t, len(ca.enc), n)
				require.Equal(t, ca.dec, params)
			})
		}
	}
}

func TestMarshal(t *testing.T) {
	for _, ca := range cases {
		for _, ver := range ca.versions {
			t.Run(ver.String()+"/"+ca.name, func(t *testing.T) {
				buf := make([]byte, ca.dec.MarshalSize(ver))
				n, err := ca.dec.MarshalTo(buf, ver)
				require.NoError(t, err)
				require.Equal(t, len(ca.enc), n)
				require.Equal(t, ca.enc, buf)
			})
		}
	}
}

func TestUnmarshalError(t *testing.T) {
	for _, ca := range []struct {
		name     string
		versions []version.Version
		count    int
		enc      []byte
		wantErr  string
	}{
		{
			"location filter before draft-19",
			[]version.Version{version.Draft18},
			1,
			[]byte{0x21, 0x02, 0x00, 0x00},
			"unsupported parameter type",
		},
		{
			"fill timeout before draft-18",
			[]version.Version{version.Draft17},
			1,
			[]byte{0x0a, 0x05},
			"unsupported parameter type",
		},
		{
			"fill parameters before draft-20",
			[]version.Version{version.Draft19},
			1,
			[]byte{0x23, 0x02, 0x0a, 0x05},
			"unsupported parameter type",
		},
		{
			"paused before draft-23",
			[]version.Version{version.Draft22},
			1,
			[]byte{0x11, 0x01},
			"unsupported parameter type",
		},
		{
			"truncated fill parameter count",
			[]version.Version{version.Draft23},
			1,
			[]byte{0x23, 0x02, 0x0a, 0x05},
			"invalid fill parameter count",
		},
		{
			"include properties before draft-20",
			[]version.Version{version.Draft19},
			1,
			[]byte{0x35, 0x01},
			"unsupported parameter type",
		},
		{
			"invalid include properties value",
			[]version.Version{version.Draft22},
			1,
			[]byte{0x35, 0x02},
			"invalid INCLUDE_PROPERTIES value",
		},
		{
			"truncated location filter",
			[]version.Version{version.Draft20},
			1,
			[]byte{0x21, 0x02, 0x00},
			"invalid location filter length",
		},
		{
			"truncated long location filter",
			[]version.Version{version.Draft20},
			1,
			[]byte{0x21, 0x05, 0x00},
			"invalid location filter length",
		},
		{
			"invalid location filter type",
			[]version.Version{version.Draft22},
			1,
			[]byte{0x21, 0x06},
			"invalid location filter type",
		},
		{
			"negative count",
			[]version.Version{version.Draft22},
			-1,
			[]byte{0x35, 0x00},
			"invalid parameter count",
		},
		{
			"count larger than buffer",
			[]version.Version{version.Draft22},
			2,
			[]byte{0x35, 0x00},
			"invalid parameter count",
		},
		{
			"huge count",
			[]version.Version{version.Draft22},
			math.MaxInt,
			[]byte{0x35, 0x00},
			"invalid parameter count",
		},
		{
			"misplaced fill parameter",
			[]version.Version{version.Draft22},
			1,
			[]byte{0x23, 0x02, 0x08, 0x05},
			"parameter *parameter.Expires is not allowed",
		},
		{
			"track property filter inside fill parameters",
			[]version.Version{version.Draft22},
			1,
			[]byte{0x23, 0x05, 0x29, 0x03, 0x00, 0x02, 0x01},
			"parameter *parameter.TrackPropertyFilter is not allowed",
		},
		{
			"recursive fill parameters",
			[]version.Version{version.Draft22},
			1,
			[]byte{0x23, 0x02, 0x23, 0x00},
			"parameter *parameter.FillParameters is not allowed",
		},
		{
			"truncated fill parameters",
			[]version.Version{version.Draft22},
			1,
			[]byte{0x23, 0x03, 0x0a, 0x05},
			"invalid fill parameters length",
		},
		{
			"truncated range filter inside fill parameters",
			[]version.Version{version.Draft22},
			1,
			[]byte{0x23, 0x03, 0x25, 0x02, 0x00},
			"invalid range filter length",
		},
		{
			"malformed track property filter inside fill parameters",
			[]version.Version{version.Draft22},
			1,
			[]byte{0x23, 0x03, 0x29, 0x01, 0x00},
			"invalid range filter: property type",
		},
		{
			"truncated fill parameter before next parameter",
			[]version.Version{version.Draft22},
			2,
			[]byte{0x23, 0x01, 0x0a, 0x12, 0x00},
			"failed to unmarshal parameter 10",
		},
		{"truncated expires", []version.Version{
			version.Draft17, version.Draft18, version.Draft19, version.Draft20, version.Draft21, version.Draft22,
		}, 1, []byte{0x08, 0x81}, "failed to unmarshal parameter 8"},
	} {
		for _, ver := range ca.versions {
			t.Run(ver.String()+"/"+ca.name, func(t *testing.T) {
				var params parameter.Parameters
				_, err := params.Unmarshal(ca.count, ca.enc, ver)
				require.ErrorContains(t, err, ca.wantErr)
				require.Empty(t, params)
			})
		}
	}
}

func TestUnmarshalUnknownParameter(t *testing.T) {
	for _, ca := range []struct {
		ver  version.Version
		code moqerrors.Code
	}{
		{version.Draft22, moqerrors.CodeProtocolViolation},
		{version.Draft23, moqerrors.CodeInvalidParameter},
	} {
		t.Run(ca.ver.String(), func(t *testing.T) {
			var params parameter.Parameters
			_, err := params.Unmarshal(1, []byte{0x3e, 0x00}, ca.ver)
			require.ErrorContains(t, err, "unsupported parameter type: 62")
			var codedErr *moqerrors.CodedError
			require.ErrorAs(t, err, &codedErr)
			require.Equal(t, ca.code, codedErr.Code)
		})
	}
}

func TestUnmarshalTypeOverflow(t *testing.T) {
	buf := []byte{0x35, 0x00, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}
	var params parameter.Parameters
	_, err := params.Unmarshal(2, buf, version.Draft22)
	require.ErrorContains(t, err, "parameter type overflow")
}

func TestRangeFilterUnmarshalUnsupported(t *testing.T) {
	for _, ver := range []version.Version{version.Draft17, version.Draft18} {
		t.Run(ver.String(), func(t *testing.T) {
			for _, typ := range []byte{0x25, 0x26, 0x27, 0x28, 0x29} {
				var params parameter.Parameters
				_, err := params.Unmarshal(1, []byte{typ, 0}, ver)
				require.ErrorContains(t, err, "unsupported parameter type")
			}
		})
	}
}

func TestRangeFilterUnmarshalError(t *testing.T) {
	for _, ca := range []struct {
		name string
		enc  []byte
	}{
		{"missing property type", []byte{0x28, 0x01, 0x03}},
		{"odd property type", []byte{0x29, 0x03, 0x03, 0x01, 0x08}},
		{"truncated start", []byte{0x25, 0x02, 0x03, 0x80}},
		{"truncated end", []byte{0x26, 0x03, 0x03, 0x01, 0x80}},
		{"priority start above 255", []byte{0x27, 0x03, 0x03, 0x81, 0x00}},
		{"priority end above 255", []byte{0x27, 0x04, 0x03, 0x80, 0xff, 0x01}},
		{"delta overflow at end", []byte{0x26, 0x0b, 0x00, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01}},
		{
			"delta overflow at next start",
			[]byte{0x25, 0x0c, 0x00, 0x00, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01},
		},
		{"invalid priority inside fill", []byte{0x23, 0x05, 0x27, 0x03, 0x03, 0x81, 0x00}},
	} {
		t.Run(ca.name, func(t *testing.T) {
			var params parameter.Parameters
			_, err := params.Unmarshal(1, ca.enc, version.Draft22)
			require.ErrorContains(t, err, "invalid range filter:")
		})
	}
}

func FuzzUnmarshal(f *testing.F) {
	for _, ca := range cases {
		if slices.Contains(ca.versions, version.Draft19) {
			f.Add(len(ca.dec), ca.enc)
		}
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
