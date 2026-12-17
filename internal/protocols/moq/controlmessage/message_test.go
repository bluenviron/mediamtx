//nolint:dupl
package controlmessage_test

import (
	"bytes"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/controlmessage"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/namespace"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

var cases = []struct {
	name     string
	versions []version.Version
	enc      []byte
	dec      controlmessage.Message
}{
	{
		name:     "draft-16 client setup",
		versions: []version.Version{version.Draft16},
		enc: []byte{
			0x20,       // type 0x20
			0x00, 0x01, // length = 1
			0x00, // Number of Parameters = 0
		},
		dec: &controlmessage.ClientSetup{},
	},
	{
		name:     "draft-16 client setup with path and authority",
		versions: []version.Version{version.Draft16},
		enc: []byte{
			0x20,       // type 0x20
			0x00, 0x0a, // length = 10
			0x02,                   // Number of Parameters = 2
			0x01,                   // delta type = PATH (0x01)
			0x04,                   // len
			0x2F, 0x66, 0x6F, 0x6F, // "/foo"
			0x04, // delta type = AUTHORITY (0x05)
			0x01, // len
			0x61, // "a"
		},
		dec: &controlmessage.ClientSetup{Path: "/foo", Authority: "a"},
	},
	{
		name:     "draft-16 server setup",
		versions: []version.Version{version.Draft16},
		enc: []byte{
			0x21,       // type 0x21
			0x00, 0x01, // length = 1
			0x00, // Number of Parameters = 0
		},
		dec: &controlmessage.ServerSetup{},
	},
	{
		name:     "setup",
		versions: []version.Version{version.Draft19},
		enc: []byte{
			0xAF, 0x00, // type 0x2F00 (2-byte varint)
			0x00, 0x00, // length = 0
		},
		dec: &controlmessage.Setup{},
	},
	{
		name:     "setup with path",
		versions: []version.Version{version.Draft19},
		enc: []byte{
			0xAF, 0x00, // type 0x2F00 (2-byte varint)
			0x00, 0x06, // length = 6
			0x01,                   // delta type = PATH (0x01)
			0x04,                   // option len
			0x2F, 0x66, 0x6F, 0x6F, // "/foo"
		},
		dec: &controlmessage.Setup{
			Path: "/foo",
		},
	},
	{
		name:     "setup with path and authority",
		versions: []version.Version{version.Draft19},
		enc: []byte{
			0xAF, 0x00, // type 0x2F00 (2-byte varint)
			0x00, 0x11, // length = 17
			0x01,                   // delta type = PATH (0x01 - 0 = 0x01)
			0x04,                   // option len
			0x2F, 0x66, 0x6F, 0x6F, // "/foo"
			0x04,                                                 // delta type = AUTHORITY (0x05 - 0x01 = 0x04)
			0x09,                                                 // option len
			0x6C, 0x6F, 0x63, 0x61, 0x6C, 0x68, 0x6F, 0x73, 0x74, // "localhost"
		},
		dec: &controlmessage.Setup{
			Path:      "/foo",
			Authority: "localhost",
		},
	},
	{
		name:     "subscribe",
		versions: []version.Version{version.Draft19},
		enc: []byte{
			0x03,       // type 0x03
			0x00, 0x0B, // length = 11
			0x01,                   // RequestID = 1
			0x01,                   // namespace count = 1
			0x03, 0x66, 0x6F, 0x6F, // namespace[0] = "foo"
			0x03, 0x62, 0x61, 0x72, // track name = "bar"
			0x00, // parameters count = 0
		},
		dec: &controlmessage.Subscribe{
			RequestID: 1,
			Namespace: namespace.Namespace{"foo"},
			TrackName: "bar",
		},
	},
	{
		name:     "subscribe with params",
		versions: []version.Version{version.Draft19},
		enc: []byte{
			0x03,       // type 0x03
			0x00, 0x15, // length = 21
			0x01,                   // RequestID = 1
			0x01,                   // namespace count = 1
			0x03, 0x66, 0x6F, 0x6F, // namespace[0] = "foo"
			0x03, 0x62, 0x61, 0x72, // track name = "bar"
			0x01,                               // parameters count = 1
			0x03,                               // type delta = 3 (AuthorizationToken)
			0x08,                               // inner length = 8
			0x03,                               // alias type = UseValue
			0x01,                               // token type = 1
			0x73, 0x65, 0x63, 0x72, 0x65, 0x74, // token value = "secret"
		},
		dec: &controlmessage.Subscribe{
			RequestID: 1,
			Namespace: namespace.Namespace{"foo"},
			TrackName: "bar",
			Parameters: []parameter.Parameter{
				&parameter.AuthorizationToken{
					AliasType:  parameter.AuthorizationTokenAliasTypeUseValue,
					TokenType:  1,
					TokenValue: []byte("secret"),
				},
			},
		},
	},
	{
		name:     "subscribe_ok",
		versions: []version.Version{version.Draft17, version.Draft19, version.Draft22},
		enc: []byte{
			0x04,       // type 0x04
			0x00, 0x02, // length = 2
			0x01, // TrackAlias = 1
			0x00, // Number of Parameters = 0
		},
		dec: &controlmessage.SubscribeOk{TrackAlias: 1},
	},
	{
		name: "subscribe_ok with expires and largest object",
		versions: []version.Version{
			version.Draft17, version.Draft18, version.Draft19, version.Draft20, version.Draft21, version.Draft22,
		},
		enc: []byte{
			0x04,       // type 0x04
			0x00, 0x08, // length = 8
			0x01,             // TrackAlias = 1
			0x02,             // Number of Parameters = 2
			0x08, 0x81, 0x00, // EXPIRES = 256 ms
			0x01, 0x05, 0x00, // LARGEST_OBJECT: Group = 5, Object = 0
		},
		dec: &controlmessage.SubscribeOk{
			TrackAlias: 1,
			Parameters: parameter.Parameters{
				&parameter.Expires{Value: 256},
				&parameter.LargestObject{Group: 5},
			},
		},
	},
	{
		name:     "request_error",
		versions: []version.Version{version.Draft17, version.Draft19, version.Draft22},
		enc: []byte{
			0x05,       // type 0x05
			0x00, 0x06, // length = 6
			0x01,                   // Code = 1
			0x00,                   // retryInterval = 0 (ignored)
			0x03, 0x66, 0x6F, 0x6F, // Reason = "foo"
		},
		dec: &controlmessage.RequestError{Code: controlmessage.RequestErrorCodeUnauthorized, Reason: "foo"},
	},
	{
		name:     "publish_ok",
		versions: []version.Version{version.Draft17, version.Draft19, version.Draft22},
		enc: []byte{
			0x1E,       // type 0x1E
			0x00, 0x01, // length = 1
			0x00, // Number of Parameters = 0
		},
		dec: &controlmessage.PublishOk{},
	},
	{
		name:     "request_ok",
		versions: []version.Version{version.Draft17, version.Draft19, version.Draft22},
		enc: []byte{
			0x07,       // type 0x07
			0x00, 0x01, // length = 1
			0x00, // Number of Parameters = 0
		},
		dec: &controlmessage.RequestOk{},
	},
	{
		name:     "publish",
		versions: []version.Version{version.Draft19},
		enc: []byte{
			0x1D,       // type 0x1D
			0x00, 0x0C, // length = 12
			0x01,                   // RequestID = 1
			0x01,                   // namespace count = 1
			0x03, 0x66, 0x6F, 0x6F, // namespace[0] = "foo"
			0x03, 0x62, 0x61, 0x72, // track name = "bar"
			0x02, // TrackAlias = 2
			0x00, // parameters count = 0
		},
		dec: &controlmessage.Publish{
			RequestID:  1,
			Namespace:  namespace.Namespace{"foo"},
			TrackName:  "bar",
			TrackAlias: 2,
		},
	},
	{
		name:     "publish with parameters",
		versions: []version.Version{version.Draft19},
		enc: []byte{
			0x1D,       // type 0x1D
			0x00, 0x16, // length = 22
			0x01,                   // RequestID = 1
			0x01,                   // namespace count = 1
			0x03, 0x66, 0x6F, 0x6F, // namespace[0] = "foo"
			0x03, 0x62, 0x61, 0x72, // track name = "bar"
			0x02,                               // TrackAlias = 2
			0x01,                               // parameters count = 1
			0x03,                               // type delta = 3 (AuthorizationToken)
			0x08,                               // inner length = 8
			0x03,                               // alias type = UseValue
			0x01,                               // token type = 1
			0x73, 0x65, 0x63, 0x72, 0x65, 0x74, // token value = "secret"
		},
		dec: &controlmessage.Publish{
			RequestID:  1,
			Namespace:  namespace.Namespace{"foo"},
			TrackName:  "bar",
			TrackAlias: 2,
			Parameters: []parameter.Parameter{
				&parameter.AuthorizationToken{
					AliasType:  parameter.AuthorizationTokenAliasTypeUseValue,
					TokenType:  1,
					TokenValue: []byte("secret"),
				},
			},
		},
	},
	{
		name:     "publish_state_notify",
		versions: []version.Version{version.Draft19, version.Draft20, version.Draft21, version.Draft22},
		enc:      []byte{0x22, 0x00, 0x01, 0x00},
		dec:      &controlmessage.PublishStateNotify{},
	},
	{
		name:     "subscribe with include properties",
		versions: []version.Version{version.Draft20, version.Draft21, version.Draft22},
		enc:      []byte{0x03, 0x00, 0x06, 0x01, 0x00, 0x00, 0x01, 0x35, 0x00},
		dec: &controlmessage.Subscribe{
			RequestID:  1,
			Namespace:  namespace.Namespace{},
			Parameters: parameter.Parameters{&parameter.IncludeProperties{Value: false}},
		},
	},
	{
		name:     "subscribe_ok with request ID",
		versions: []version.Version{version.Draft16},
		enc:      []byte{0x04, 0x00, 0x03, 0x02, 0x01, 0x00},
		dec:      &controlmessage.SubscribeOk{RequestID: 2, TrackAlias: 1},
	},
	{
		name:     "request_error with request ID",
		versions: []version.Version{version.Draft16},
		enc:      []byte{0x05, 0x00, 0x07, 0x02, 0x01, 0x00, 0x03, 'f', 'o', 'o'},
		dec: &controlmessage.RequestError{
			RequestID: 2,
			Code:      controlmessage.RequestErrorCodeUnauthorized,
			Reason:    "foo",
		},
	},
	{
		name:     "publish_ok with request ID",
		versions: []version.Version{version.Draft16},
		enc:      []byte{0x1e, 0x00, 0x02, 0x02, 0x00},
		dec:      &controlmessage.PublishOk{RequestID: 2},
	},
	{
		name:     "request_ok with request ID",
		versions: []version.Version{version.Draft16},
		enc:      []byte{0x07, 0x00, 0x02, 0x02, 0x00},
		dec:      &controlmessage.RequestOk{RequestID: 2},
	},
	{
		name:     "subscribe with required request ID delta",
		versions: []version.Version{version.Draft17},
		enc:      []byte{0x03, 0x00, 0x06, 0x04, 0x01, 0x00, 0x01, 'a', 0x00},
		dec: &controlmessage.Subscribe{
			RequestID:              4,
			RequiredRequestIDDelta: 1,
			Namespace:              namespace.Namespace{},
			TrackName:              "a",
		},
	},
	{
		name:     "subscribe without required request ID delta",
		versions: []version.Version{version.Draft16, version.Draft18, version.Draft22},
		enc:      []byte{0x03, 0x00, 0x05, 0x04, 0x00, 0x01, 'a', 0x00},
		dec:      &controlmessage.Subscribe{RequestID: 4, Namespace: namespace.Namespace{}, TrackName: "a"},
	},
	{
		name:     "publish with required request ID delta",
		versions: []version.Version{version.Draft17},
		enc:      []byte{0x1d, 0x00, 0x07, 0x04, 0x01, 0x00, 0x01, 'a', 0x07, 0x00},
		dec: &controlmessage.Publish{
			RequestID:              4,
			RequiredRequestIDDelta: 1,
			Namespace:              namespace.Namespace{},
			TrackName:              "a",
			TrackAlias:             7,
		},
	},
	{
		name:     "publish without required request ID delta",
		versions: []version.Version{version.Draft16, version.Draft18, version.Draft22},
		enc:      []byte{0x1d, 0x00, 0x06, 0x04, 0x00, 0x01, 'a', 0x07, 0x00},
		dec:      &controlmessage.Publish{RequestID: 4, Namespace: namespace.Namespace{}, TrackName: "a", TrackAlias: 7},
	},
	{
		name:     "subscribe with multi-byte request ID",
		versions: []version.Version{version.Draft16},
		enc:      []byte{0x03, 0x00, 0x05, 0x40, 0xc8, 0x00, 0x00, 0x00},
		dec:      &controlmessage.Subscribe{RequestID: 200, Namespace: namespace.Namespace{}},
	},
	{
		name:     "subscribe with multi-byte request ID",
		versions: []version.Version{version.Draft17},
		enc:      []byte{0x03, 0x00, 0x06, 0x80, 0xc8, 0x00, 0x00, 0x00, 0x00},
		dec:      &controlmessage.Subscribe{RequestID: 200, Namespace: namespace.Namespace{}},
	},
	{
		name:     "subscribe with multi-byte request ID",
		versions: []version.Version{version.Draft22},
		enc:      []byte{0x03, 0x00, 0x05, 0x80, 0xc8, 0x00, 0x00, 0x00},
		dec:      &controlmessage.Subscribe{RequestID: 200, Namespace: namespace.Namespace{}},
	},
	{
		name:     "subscribe_ok with expires and largest object",
		versions: []version.Version{version.Draft16},
		enc:      []byte{0x04, 0x00, 0x0a, 0x00, 0x01, 0x02, 0x08, 0x41, 0x00, 0x01, 0x02, 0x05, 0x00},
		dec: &controlmessage.SubscribeOk{
			TrackAlias: 1,
			Parameters: parameter.Parameters{
				&parameter.Expires{Value: 256},
				&parameter.LargestObject{Group: 5},
			},
		},
	},
	{
		name:     "publish with expires",
		versions: []version.Version{version.Draft16},
		enc:      []byte{0x1d, 0x00, 0x08, 0x00, 0x00, 0x00, 0x00, 0x01, 0x08, 0x41, 0x00},
		dec: &controlmessage.Publish{
			Namespace:  namespace.Namespace{},
			Parameters: parameter.Parameters{&parameter.Expires{Value: 256}},
		},
	},
	{
		name:     "publish with expires",
		versions: []version.Version{version.Draft17},
		enc:      []byte{0x1d, 0x00, 0x09, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x08, 0x81, 0x00},
		dec: &controlmessage.Publish{
			Namespace:  namespace.Namespace{},
			Parameters: parameter.Parameters{&parameter.Expires{Value: 256}},
		},
	},
	{
		name:     "publish with expires",
		versions: []version.Version{version.Draft18, version.Draft19, version.Draft20, version.Draft21, version.Draft22},
		enc:      []byte{0x1d, 0x00, 0x08, 0x00, 0x00, 0x00, 0x00, 0x01, 0x08, 0x81, 0x00},
		dec: &controlmessage.Publish{
			Namespace:  namespace.Namespace{},
			Parameters: parameter.Parameters{&parameter.Expires{Value: 256}},
		},
	},
	{
		name:     "subscribe with group order and priority",
		versions: []version.Version{version.Draft17},
		enc:      []byte{0x03, 0x00, 0x09, 0x00, 0x00, 0x00, 0x00, 0x02, 0x20, 0x80, 0x02, 0x01},
		dec: &controlmessage.Subscribe{
			Namespace:  namespace.Namespace{},
			Parameters: parameter.Parameters{&parameter.SubscriberPriority{Value: 128}, &parameter.GroupOrder{Value: 1}},
		},
	},
	{
		name:     "subscribe with object filters",
		versions: []version.Version{version.Draft19},
		enc:      []byte{0x03, 0x00, 0x0c, 0x00, 0x00, 0x00, 0x04, 0x25, 0x00, 0x01, 0x00, 0x01, 0x00, 0x01, 0x00},
		dec: &controlmessage.Subscribe{
			Namespace: namespace.Namespace{},
			Parameters: parameter.Parameters{
				&parameter.SubgroupFilter{},
				&parameter.ObjectIDFilter{},
				&parameter.PriorityFilter{},
				&parameter.ObjectPropertyFilter{},
			},
		},
	},
	{
		name:     "publish with location filter and largest object",
		versions: []version.Version{version.Draft20},
		enc:      []byte{0x1d, 0x00, 0x0d, 0x00, 0x00, 0x00, 0x00, 0x02, 0x09, 0x05, 0x00, 0x18, 0x03, 0x03, 0x00, 0x00},
		dec: &controlmessage.Publish{
			Namespace: namespace.Namespace{},
			Parameters: parameter.Parameters{
				&parameter.LargestObject{Group: 5},
				&parameter.LocationFilter{Fields: []uint64{3, 0, 0}},
			},
		},
	},
	{
		name:     "publish with group order",
		versions: []version.Version{version.Draft20},
		enc:      []byte{0x1d, 0x00, 0x07, 0x00, 0x00, 0x00, 0x00, 0x01, 0x22, 0x01},
		dec: &controlmessage.Publish{
			Namespace:  namespace.Namespace{},
			Parameters: parameter.Parameters{&parameter.GroupOrder{Value: 1}},
		},
	},
	{
		name:     "publish_ok with expires and group order",
		versions: []version.Version{version.Draft17},
		enc:      []byte{0x1e, 0x00, 0x06, 0x02, 0x08, 0x81, 0x00, 0x1a, 0x01},
		dec: &controlmessage.PublishOk{
			Parameters: parameter.Parameters{&parameter.Expires{Value: 256}, &parameter.GroupOrder{Value: 1}},
		},
	},
	{
		name:     "request_ok with expires and largest object",
		versions: []version.Version{version.Draft22},
		enc:      []byte{0x07, 0x00, 0x07, 0x02, 0x08, 0x81, 0x00, 0x01, 0x05, 0x00},
		dec: &controlmessage.RequestOk{
			Parameters: parameter.Parameters{&parameter.Expires{Value: 256}, &parameter.LargestObject{Group: 5}},
		},
	},
	{
		name:     "request_ok with location filter",
		versions: []version.Version{version.Draft19},
		enc:      []byte{0x07, 0x00, 0x06, 0x01, 0x21, 0x03, 0x03, 0x00, 0x00},
		dec: &controlmessage.RequestOk{
			Parameters: parameter.Parameters{&parameter.LocationFilter{Fields: []uint64{3, 0, 0}}},
		},
	},
	{
		name:     "publish_state_notify with largest object and location filter",
		versions: []version.Version{version.Draft22},
		enc:      []byte{0x22, 0x00, 0x06, 0x02, 0x09, 0x05, 0x00, 0x18, 0x05},
		dec: &controlmessage.PublishStateNotify{
			Parameters: parameter.Parameters{&parameter.LargestObject{Group: 5}, &parameter.LocationFilter{Type: 5}},
		},
	},
	{
		name:     "subscribe_ok with misplaced authorization",
		versions: []version.Version{version.Draft16},
		enc: []byte{
			0x04, 0x00, 0x10, // SUBSCRIBE_OK, length = 16
			0x00, 0x01, 0x02, // Request ID, Track Alias, Number of Parameters
			0x03, 0x07, 0x03, 0x01, 't', 'o', 'k', 'e', 'n', // AuthorizationToken
			0x06, 0x02, 0x05, 0x00, // LargestObject
		},
		dec: &controlmessage.SubscribeOk{
			TrackAlias: 1,
			Parameters: parameter.Parameters{
				&parameter.AuthorizationToken{
					AliasType:  parameter.AuthorizationTokenAliasTypeUseValue,
					TokenType:  1,
					TokenValue: []byte("token"),
				},
				&parameter.LargestObject{Group: 5},
			},
		},
	},
}

func TestUnmarshal(t *testing.T) {
	for _, ca := range cases {
		for _, ver := range ca.versions {
			t.Run(ver.String()+"/"+ca.name, func(t *testing.T) {
				m, err := controlmessage.Read(bytes.NewReader(ca.enc), ver)
				require.NoError(t, err)
				require.Equal(t, ca.dec, m)
			})
		}
	}
}

func TestUnmarshalInvalidSubscribeParameters(t *testing.T) {
	encoded := []byte{0x03, 0x00, 0x06, 0x01, 0x00, 0x00, 0x01, 0x35, 0x00}
	_, err := controlmessage.Read(bytes.NewReader(encoded), version.Draft19)
	require.ErrorContains(t, err, "unsupported parameter type")

	encoded[2]++
	_, err = controlmessage.Read(bytes.NewReader(append(encoded, 0x00)), version.Draft22)
	require.Error(t, err)
}

func TestMarshal(t *testing.T) {
	for _, ca := range cases {
		for _, ver := range ca.versions {
			t.Run(ver.String()+"/"+ca.name, func(t *testing.T) {
				buf, err := ca.dec.Marshal(ver)
				require.NoError(t, err)
				require.Equal(t, ca.enc, buf)
			})
		}
	}
}

func TestString(t *testing.T) {
	for _, ca := range []struct {
		message controlmessage.Message
		want    string
	}{
		{&controlmessage.Setup{Path: "/video", Authority: "example.com"}, "SETUP path=/video authority=example.com"},
		{&controlmessage.ClientSetup{Path: "/video"}, "CLIENT_SETUP path=/video authority="},
		{&controlmessage.ServerSetup{}, "SERVER_SETUP path= authority="},
		{
			&controlmessage.Subscribe{RequestID: 1, Namespace: namespace.Namespace{"news"}, TrackName: "audio"},
			"SUBSCRIBE requestID=1 namespace=[news] trackName=audio",
		},
		{&controlmessage.SubscribeOk{TrackAlias: 2}, "SUBSCRIBE_OK trackAlias=2"},
		{
			&controlmessage.RequestError{Code: controlmessage.RequestErrorCodeNotSupported, Reason: "unavailable"},
			"REQUEST_ERROR code=3 reason=unavailable",
		},
		{
			&controlmessage.Publish{RequestID: 3, Namespace: namespace.Namespace{"news"}, TrackName: "video", TrackAlias: 4},
			"PUBLISH requestID=3 namespace=[news] trackName=video trackAlias=4",
		},
		{&controlmessage.PublishOk{}, "PUBLISH_OK"},
		{&controlmessage.RequestOk{}, "REQUEST_OK"},
		{&controlmessage.PublishStateNotify{}, "PUBLISH_STATE_NOTIFY"},
	} {
		require.Equal(t, ca.want, ca.message.String())
	}
}

func TestDraft16SetupUnknownParameters(t *testing.T) {
	msg, err := controlmessage.Read(bytes.NewReader([]byte{
		0x21, 0x00, 0x03, // SERVER_SETUP, length = 3
		0x01, // Number of Parameters = 1
		0x02, // delta type = 2 (even, varint value)
		0x05, // value
	}), version.Draft16)
	require.NoError(t, err)
	require.Equal(t, &controlmessage.ServerSetup{}, msg)
}

func TestDraft16SetupCountMismatch(t *testing.T) {
	for _, enc := range [][]byte{
		{0x20, 0x00, 0x01, 0x01},
		{0x21, 0x00, 0x01, 0x01},
		{0x20, 0x00, 0x04, 0x00, 0x01, 0x01, 0x61},
		{0x21, 0x00, 0x04, 0x00, 0x01, 0x01, 0x61},
		{0x20, 0x00, 0x00},
	} {
		_, err := controlmessage.Read(bytes.NewReader(enc), version.Draft16)
		require.Error(t, err)
	}
}

func TestDraft16SetupOptionTypeOverflow(t *testing.T) {
	option := []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xfe, 0x00} // delta type = 2^62-2, value = 0
	payload := make([]byte, 0, 1+len(option)*5)
	payload = append(payload, 0x05)
	for range 5 {
		payload = append(payload, option...)
	}

	msg := append([]byte{0x20, 0x00, byte(len(payload))}, payload...)
	_, err := controlmessage.Read(bytes.NewReader(msg), version.Draft16)
	require.EqualError(t, err, "setup option type overflow")
}

func FuzzUnmarshal(f *testing.F) {
	for _, ca := range cases {
		if slices.Contains(ca.versions, version.Draft19) {
			f.Add(ca.enc)
		}
	}

	f.Fuzz(func(t *testing.T, buf []byte) {
		m, err := controlmessage.Read(bytes.NewReader(buf), version.Draft19)
		if err != nil {
			return
		}

		_, err = m.Marshal(version.Draft19)
		require.NoError(t, err)
	})
}
