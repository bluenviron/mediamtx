//nolint:dupl
package controlmessage_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/controlmessage"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/moqerrors"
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
		versions: []version.Version{version.Draft18, version.Draft22},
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
		versions: []version.Version{version.Draft18, version.Draft22},
		enc:      []byte{0x1d, 0x00, 0x06, 0x04, 0x00, 0x01, 'a', 0x07, 0x00},
		dec:      &controlmessage.Publish{RequestID: 4, Namespace: namespace.Namespace{}, TrackName: "a", TrackAlias: 7},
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
		name: "publish_done",
		versions: []version.Version{
			version.Draft17, version.Draft18, version.Draft19, version.Draft20, version.Draft21, version.Draft22,
		},
		enc: []byte{0x0B, 0x00, 0x07, 0x02, 0x01, 0x04, 'd', 'o', 'n', 'e'},
		dec: &controlmessage.PublishDone{
			StatusCode:  controlmessage.PublishDoneStatusTrackEnded,
			StreamCount: 1,
			Reason:      "done",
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
		name:     "publish_namespace",
		versions: []version.Version{version.Draft17},
		enc:      []byte{0x06, 0x00, 0x07, 0x04, 0x01, 0x01, 0x02, 'n', 's', 0x00},
		dec: &controlmessage.PublishNamespace{
			RequestID:              4,
			RequiredRequestIDDelta: 1,
			Namespace:              namespace.Namespace{"ns"},
		},
	},
	{
		name:     "publish_namespace",
		versions: []version.Version{version.Draft18, version.Draft19, version.Draft20, version.Draft21, version.Draft22},
		enc:      []byte{0x06, 0x00, 0x06, 0x04, 0x01, 0x02, 'n', 's', 0x00},
		dec:      &controlmessage.PublishNamespace{RequestID: 4, Namespace: namespace.Namespace{"ns"}},
	},
	{
		name:     "publish_namespace",
		versions: []version.Version{version.Draft23},
		enc:      []byte{0x06, 0x06, 0x04, 0x01, 0x02, 'n', 's', 0x00},
		dec:      &controlmessage.PublishNamespace{RequestID: 4, Namespace: namespace.Namespace{"ns"}},
	},
	{
		name:     "track_status",
		versions: []version.Version{version.Draft17},
		enc:      []byte{0x0d, 0x00, 0x09, 0x04, 0x01, 0x01, 0x02, 'n', 's', 0x01, 'a', 0x00},
		dec: &controlmessage.TrackStatus{
			RequestID:              4,
			RequiredRequestIDDelta: 1,
			Namespace:              namespace.Namespace{"ns"},
			TrackName:              "a",
		},
	},
	{
		name:     "track_status",
		versions: []version.Version{version.Draft18, version.Draft19, version.Draft20, version.Draft21, version.Draft22},
		enc:      []byte{0x0d, 0x00, 0x08, 0x04, 0x01, 0x02, 'n', 's', 0x01, 'a', 0x00},
		dec:      &controlmessage.TrackStatus{RequestID: 4, Namespace: namespace.Namespace{"ns"}, TrackName: "a"},
	},
	{
		name:     "track_status with include properties",
		versions: []version.Version{version.Draft23},
		enc:      []byte{0x0d, 0x0a, 0x04, 0x01, 0x02, 'n', 's', 0x01, 'a', 0x01, 0x35, 0x01},
		dec: &controlmessage.TrackStatus{
			RequestID:  4,
			Namespace:  namespace.Namespace{"ns"},
			TrackName:  "a",
			Parameters: parameter.Parameters{&parameter.IncludeProperties{Value: true}},
		},
	},
	{
		name:     "standalone fetch",
		versions: []version.Version{version.Draft17},
		enc: []byte{
			0x16, 0x00, 0x0e, 0x04, 0x01, 0x01, 0x01, 0x02, 'n', 's', 0x01, 'a',
			0x01, 0x02, 0x03, 0x04, 0x00,
		},
		dec: &controlmessage.Fetch{
			RequestID:              4,
			RequiredRequestIDDelta: 1,
			Type:                   controlmessage.FetchTypeStandalone,
			Standalone:             controlmessage.FetchStandalone{StartGroup: 1, StartObject: 2, EndGroup: 3, EndObject: 4},
			Namespace:              namespace.Namespace{"ns"},
			TrackName:              "a",
		},
	},
	{
		name:     "standalone fetch",
		versions: []version.Version{version.Draft18, version.Draft19},
		enc: []byte{
			0x16, 0x00, 0x0f, 0x04, 0x01, 0x01, 0x02, 'n', 's', 0x01, 'a',
			0x01, 0x02, 0x03, 0x04, 0x01, 0x0a, 0x05,
		},
		dec: &controlmessage.Fetch{
			RequestID:  4,
			Type:       controlmessage.FetchTypeStandalone,
			Standalone: controlmessage.FetchStandalone{StartGroup: 1, StartObject: 2, EndGroup: 3, EndObject: 4},
			Namespace:  namespace.Namespace{"ns"},
			TrackName:  "a",
			Parameters: parameter.Parameters{&parameter.FillTimeout{Value: 5}},
		},
	},
	{
		name:     "relative joining fetch",
		versions: []version.Version{version.Draft17},
		enc:      []byte{0x16, 0x00, 0x06, 0x04, 0x01, 0x02, 0x02, 0x05, 0x00},
		dec: &controlmessage.Fetch{
			RequestID:              4,
			RequiredRequestIDDelta: 1,
			Type:                   controlmessage.FetchTypeRelativeJoining,
			Joining:                controlmessage.FetchJoining{RequestID: 2, Start: 5},
		},
	},
	{
		name:     "absolute joining fetch",
		versions: []version.Version{version.Draft18, version.Draft19},
		enc:      []byte{0x16, 0x00, 0x05, 0x04, 0x03, 0x02, 0x05, 0x00},
		dec: &controlmessage.Fetch{
			RequestID: 4,
			Type:      controlmessage.FetchTypeAbsoluteJoining,
			Joining:   controlmessage.FetchJoining{RequestID: 2, Start: 5},
		},
	},
	{
		name:     "fetch",
		versions: []version.Version{version.Draft20, version.Draft21, version.Draft22},
		enc:      []byte{0x16, 0x00, 0x08, 0x04, 0x01, 0x02, 'n', 's', 0x01, 'a', 0x00},
		dec:      &controlmessage.Fetch{RequestID: 4, Namespace: namespace.Namespace{"ns"}, TrackName: "a"},
	},
	{
		name:     "fetch with location filter",
		versions: []version.Version{version.Draft23},
		enc:      []byte{0x16, 0x0a, 0x04, 0x01, 0x02, 'n', 's', 0x01, 'a', 0x01, 0x21, 0x05},
		dec: &controlmessage.Fetch{
			RequestID:  4,
			Namespace:  namespace.Namespace{"ns"},
			TrackName:  "a",
			Parameters: parameter.Parameters{&parameter.LocationFilter{Type: 5}},
		},
	},
	{
		name:     "subscribe_namespace",
		versions: []version.Version{version.Draft17},
		enc:      []byte{0x11, 0x00, 0x08, 0x04, 0x01, 0x01, 0x02, 'n', 's', 0x02, 0x00},
		dec: &controlmessage.SubscribeNamespace{
			RequestID:              4,
			RequiredRequestIDDelta: 1,
			NamespacePrefix:        namespace.Namespace{"ns"},
			Options:                controlmessage.SubscribeNamespaceOptionsBoth,
		},
	},
	{
		name:     "subscribe_namespace",
		versions: []version.Version{version.Draft18, version.Draft19, version.Draft20, version.Draft21, version.Draft22},
		enc:      []byte{0x50, 0x00, 0x03, 0x04, 0x00, 0x00},
		dec:      &controlmessage.SubscribeNamespace{RequestID: 4, NamespacePrefix: namespace.Namespace{}},
	},
	{
		name:     "subscribe_namespace with authorization token",
		versions: []version.Version{version.Draft23},
		enc:      []byte{0x50, 0x0b, 0x04, 0x01, 0x02, 'n', 's', 0x01, 0x03, 0x03, 0x03, 0x01, 't'},
		dec: &controlmessage.SubscribeNamespace{
			RequestID:       4,
			NamespacePrefix: namespace.Namespace{"ns"},
			Parameters: parameter.Parameters{&parameter.AuthorizationToken{
				AliasType:  parameter.AuthorizationTokenAliasTypeUseValue,
				TokenType:  1,
				TokenValue: []byte("t"),
			}},
		},
	},
	{
		name:     "subscribe_tracks",
		versions: []version.Version{version.Draft18, version.Draft19, version.Draft20, version.Draft21, version.Draft22},
		enc:      []byte{0x51, 0x00, 0x06, 0x04, 0x01, 0x02, 'n', 's', 0x00},
		dec:      &controlmessage.SubscribeTracks{RequestID: 4, NamespacePrefix: namespace.Namespace{"ns"}},
	},
	{
		name:     "subscribe_tracks with paused and group order",
		versions: []version.Version{version.Draft23},
		enc:      []byte{0x51, 0x0a, 0x04, 0x01, 0x02, 'n', 's', 0x02, 0x11, 0x01, 0x11, 0x02},
		dec: &controlmessage.SubscribeTracks{
			RequestID:       4,
			NamespacePrefix: namespace.Namespace{"ns"},
			Parameters:      parameter.Parameters{&parameter.Paused{Value: true}, &parameter.GroupOrder{Value: 2}},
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

func TestSetupUnknownParameters(t *testing.T) {
	msg, err := controlmessage.Read(bytes.NewReader([]byte{
		0xAF, 0x00, 0x00, 0x02, // SETUP, length = 2
		0x02, // delta type = 2 (even, varint value)
		0x05, // value
	}), version.Draft17)
	require.NoError(t, err)
	require.Equal(t, &controlmessage.Setup{}, msg)
}

func TestSetupOptionTypeOverflow(t *testing.T) {
	_, err := controlmessage.Read(bytes.NewReader([]byte{
		0xAF, 0x00, 0x00, 0x0B, // SETUP, length = 11
		0xFF, 0x3F, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, // delta type = 2^62 - 1
		0x00, // value length = 0
		0x01, // delta type overflows
	}), version.Draft17)
	require.EqualError(t, err, "setup option type overflow")
}

func TestWireFramingVersions(t *testing.T) {
	for _, ca := range []struct {
		name string
		v22  []byte
		v23  []byte
		msg  controlmessage.Message
	}{
		{
			"setup",
			[]byte{0xaf, 0x00, 0x00, 0x04, 0x01, 0x02, '/', 'p'},
			[]byte{0xaf, 0x00, 0x04, 0x01, 0x02, '/', 'p'},
			&controlmessage.Setup{Path: "/p"},
		},
		{
			"subscribe",
			[]byte{0x03, 0x00, 0x07, 0x02, 0x01, 0x01, 'n', 0x01, 't', 0x00},
			[]byte{0x03, 0x07, 0x02, 0x01, 0x01, 'n', 0x01, 't', 0x00},
			&controlmessage.Subscribe{RequestID: 2, Namespace: namespace.Namespace{"n"}, TrackName: "t"},
		},
		{
			"subscribe ok",
			[]byte{0x04, 0x00, 0x03, 0x80, 0x80, 0x00},
			[]byte{0x04, 0x03, 0x80, 0x80, 0x00},
			&controlmessage.SubscribeOk{TrackAlias: 128},
		},
		{
			"publish",
			[]byte{0x1d, 0x00, 0x08, 0x00, 0x01, 0x01, 'n', 0x01, 't', 0x01, 0x00},
			[]byte{0x1d, 0x08, 0x00, 0x01, 0x01, 'n', 0x01, 't', 0x01, 0x00},
			&controlmessage.Publish{Namespace: namespace.Namespace{"n"}, TrackName: "t", TrackAlias: 1},
		},
		{
			"request ok",
			[]byte{0x07, 0x00, 0x01, 0x00},
			[]byte{0x07, 0x01, 0x00},
			&controlmessage.RequestOk{},
		},
		{
			"publish done",
			[]byte{0x0b, 0x00, 0x05, 0x02, 0x01, 0x02, 'o', 'k'},
			[]byte{0x0b, 0x05, 0x02, 0x01, 0x02, 'o', 'k'},
			&controlmessage.PublishDone{StatusCode: controlmessage.PublishDoneStatusTrackEnded, StreamCount: 1, Reason: "ok"},
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			for _, fixture := range []struct {
				versio version.Version
				wire   []byte
			}{
				{version.Draft22, ca.v22},
				{version.Draft23, ca.v23},
			} {
				r := bytes.NewReader(fixture.wire)
				m, err := controlmessage.Read(r, fixture.versio)
				require.NoError(t, err)
				require.Equal(t, ca.msg, m)
				require.Zero(t, r.Len())

				encoded, err := ca.msg.Marshal(fixture.versio)
				require.NoError(t, err)
				require.Equal(t, fixture.wire, encoded)
			}
		})
	}
}

func TestRequestErrorMarshalReasonSize(t *testing.T) {
	atLimit := strings.Repeat("x", 1024)
	belowLimit := atLimit[:1023]
	for _, ca := range []struct {
		name   string
		reason string
		want   string
	}{
		{"at limit", atLimit, atLimit},
		{"over limit", atLimit + "x", atLimit},
		{"split UTF-8 character", belowLimit + "é", belowLimit},
	} {
		for _, ver := range version.List {
			t.Run(ver.String()+"/"+ca.name, func(t *testing.T) {
				msg := &controlmessage.RequestError{Reason: ca.reason}
				wire, err := msg.Marshal(ver)
				require.NoError(t, err)
				r := bytes.NewReader(wire)
				got, err := controlmessage.Read(r, ver)
				require.NoError(t, err)
				require.Equal(t, &controlmessage.RequestError{Reason: ca.want}, got)
				require.Zero(t, r.Len())
				require.Equal(t, ca.reason, msg.Reason)
			})
		}
	}
}

func TestRequestErrorUnmarshalReasonSize(t *testing.T) {
	const reasonSize = 1025
	for _, ver := range version.List {
		t.Run(ver.String(), func(t *testing.T) {
			wire := make([]byte, 0, 7+reasonSize)
			wire = append(wire, 0x05, 0x04, 0x05, 0x00, 0x00, 0x84, 0x01)
			code := moqerrors.CodeProtocolViolation
			if ver >= version.Draft23 {
				wire[1] = 0x84
				code = moqerrors.CodeFieldLengthExceeded
			}
			wire = append(wire, strings.Repeat("x", reasonSize)...)
			_, err := controlmessage.Read(bytes.NewReader(wire), ver)
			var codedErr *moqerrors.CodedError
			require.ErrorAs(t, err, &codedErr)
			require.Equal(t, code, codedErr.Code)
		})
	}
}

func TestPublishDoneRejectsTrailingParameter(t *testing.T) {
	wire := []byte{0x0b, 0x05, 0x02, 0x01, 0x00, 0x08, 0x01}
	_, err := controlmessage.Read(bytes.NewReader(wire), version.Draft23)
	require.ErrorContains(t, err, "unexpected bytes after PUBLISH_DONE reason phrase")
}

func TestWireFramingBodyLimits(t *testing.T) {
	for _, ca := range []struct {
		versio version.Version
		prefix []byte
		path   string
	}{
		{version.Draft22, []byte{0xaf, 0x00, 0xff, 0xff, 0x01, 0xc0, 0xff, 0xfb}, strings.Repeat("x", 65531)},
		{version.Draft23, []byte{0xaf, 0x00, 0x7f, 0x01, 0x7d}, strings.Repeat("x", 125)},
		{version.Draft23, []byte{0xaf, 0x00, 0x80, 0x80, 0x01, 0x7e}, strings.Repeat("x", 126)},
		{version.Draft23, []byte{0xaf, 0x00, 0xc0, 0xff, 0xff, 0x01, 0xc0, 0xff, 0xfb}, strings.Repeat("x", 65531)},
	} {
		wire := append(bytes.Clone(ca.prefix), ca.path...)
		m := &controlmessage.Setup{Path: ca.path}
		r := bytes.NewReader(wire)
		got, err := controlmessage.Read(r, ca.versio)
		require.NoError(t, err)
		require.Equal(t, m, got)
		require.Zero(t, r.Len())

		out, err := m.Marshal(ca.versio)
		require.NoError(t, err)
		require.Equal(t, wire, out)
	}

	for _, wire := range [][]byte{
		{0xaf, 0x00, 0xc1, 0x00, 0x00, 0x42},
		{0x03, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x42},
	} {
		r := bytes.NewReader(wire)
		_, err := controlmessage.Read(r, version.Draft23)
		var codedErr *moqerrors.CodedError
		require.ErrorAs(t, err, &codedErr)
		require.Equal(t, moqerrors.CodeFieldLengthExceeded, codedErr.Code)
		require.Equal(t, 1, r.Len())
	}

	for _, ca := range []struct {
		ver  version.Version
		code moqerrors.Code
	}{
		{version.Draft22, 0},
		{version.Draft23, moqerrors.CodeFieldLengthExceeded},
	} {
		out, err := (&controlmessage.Setup{Path: strings.Repeat("x", 65532)}).Marshal(ca.ver)
		var codedErr *moqerrors.CodedError
		require.ErrorAs(t, err, &codedErr)
		require.Equal(t, ca.code, codedErr.Code)
		require.Nil(t, out)
	}
}

func TestWireFramingTruncated(t *testing.T) {
	for _, wire := range [][]byte{
		{0xaf, 0x00},
		{0xaf, 0x00, 0x80},
		{0xaf, 0x00, 0x02},
		{0xaf, 0x00, 0x02, 0x01},
	} {
		_, err := controlmessage.Read(bytes.NewReader(wire), version.Draft23)
		require.Error(t, err)
	}
}

func TestSetupMaxControlMessageSize(t *testing.T) {
	for _, ca := range []struct {
		wire  []byte
		limit uint64
	}{
		{[]byte{0xaf, 0x00, 0x08, 0x01, 0x01, '/', 0x08, 0x03, 0xc0, 0xff, 0xff}, 65535},
		{[]byte{0xaf, 0x00, 0x08, 0x01, 0x01, '/', 0x08, 0x03, 0xc1, 0x00, 0x00}, 65536},
	} {
		m := &controlmessage.Setup{Path: "/", MaxControlMessageSize: ca.limit}
		decoded, err := controlmessage.Read(bytes.NewReader(ca.wire), version.Draft23)
		require.NoError(t, err)
		require.Equal(t, m, decoded)
		encoded, err := m.Marshal(version.Draft23)
		require.NoError(t, err)
		require.Equal(t, ca.wire, encoded)
	}

	for _, wire := range [][]byte{
		{0xaf, 0x00, 0x05, 0x09, 0x03, 0xc0, 0xff, 0xfe},       // too small
		{0xaf, 0x00, 0x06, 0x09, 0x04, 0xc0, 0xff, 0xff, 0x00}, // trailing bytes
		{0xaf, 0x00, 0x04, 0x09, 0x02, 0xc0, 0xff},             // truncated varint
	} {
		_, err := controlmessage.Read(bytes.NewReader(wire), version.Draft23)
		require.ErrorContains(t, err, "MAX_CONTROL_MESSAGE_SIZE")
	}

	m, err := controlmessage.Read(bytes.NewReader([]byte{0xaf, 0x00, 0x00, 0x03, 0x09, 0x01, 0x01}), version.Draft22)
	require.NoError(t, err)
	require.Equal(t, &controlmessage.Setup{}, m)
}

func TestDraft23TrackNames(t *testing.T) {
	for _, wire := range [][]byte{
		{0x03, 0x04, 0x00, 0x00, 0x00, 0x00},
		{0x1d, 0x05, 0x00, 0x00, 0x00, 0x01, 0x00},
	} {
		_, err := controlmessage.Read(bytes.NewReader(wire), version.Draft23)
		require.ErrorContains(t, err, "invalid track name length")

		legacy := append([]byte{wire[0], 0x00}, wire[1:]...)
		_, err = controlmessage.Read(bytes.NewReader(legacy), version.Draft22)
		require.NoError(t, err)
	}
}

func TestDraft23Pause(t *testing.T) {
	for _, ca := range []struct {
		wire []byte
		msg  controlmessage.Message
	}{
		{
			[]byte{0x03, 0x07, 0x02, 0x00, 0x01, 't', 0x01, 0x11, 0x00},
			&controlmessage.Subscribe{
				RequestID: 2, Namespace: namespace.Namespace{}, TrackName: "t",
				Parameters: parameter.Parameters{&parameter.Paused{}},
			},
		},
		{
			[]byte{0x1d, 0x08, 0x02, 0x00, 0x01, 't', 0x01, 0x01, 0x11, 0x01},
			&controlmessage.Publish{
				RequestID: 2, Namespace: namespace.Namespace{}, TrackName: "t", TrackAlias: 1,
				Parameters: parameter.Parameters{&parameter.Paused{Value: true}},
			},
		},
	} {
		m, err := controlmessage.Read(bytes.NewReader(ca.wire), version.Draft23)
		require.NoError(t, err)
		require.Equal(t, ca.msg, m)
		encoded, err := m.Marshal(version.Draft23)
		require.NoError(t, err)
		require.Equal(t, ca.wire, encoded)
	}

	wire := []byte{0x03, 0x07, 0x02, 0x00, 0x01, 't', 0x01, 0x11, 0x02}
	m, err := controlmessage.Read(bytes.NewReader(wire), version.Draft23)
	require.Error(t, err)
	require.Nil(t, m)
}

func TestFillParametersVersions(t *testing.T) {
	draft22 := []byte{0x03, 0x00, 0x0d, 0x02, 0x00, 0x01, 't', 0x02, 0x23, 0x04, 0x0a, 0x05, 0x17, 0x05, 0x12, 0x00}
	draft23 := []byte{0x03, 0x0d, 0x02, 0x00, 0x01, 't', 0x02, 0x23, 0x02, 0x0a, 0x05, 0x17, 0x05, 0x12, 0x00}
	params := parameter.Parameters{
		&parameter.FillParameters{Parameters: parameter.Parameters{
			&parameter.FillTimeout{Value: 5},
			&parameter.LocationFilter{Type: 5},
		}},
		&parameter.IncludeProperties{},
	}
	m, err := controlmessage.Read(bytes.NewReader(draft22), version.Draft22)
	require.NoError(t, err)
	require.Equal(t, params, m.(*controlmessage.Subscribe).Parameters)
	encoded23, err := m.Marshal(version.Draft23)
	require.NoError(t, err)
	require.Equal(t, draft23, encoded23)

	m, err = controlmessage.Read(bytes.NewReader(draft23), version.Draft23)
	require.NoError(t, err)
	require.Equal(t, params, m.(*controlmessage.Subscribe).Parameters)
	encoded22, err := m.Marshal(version.Draft22)
	require.NoError(t, err)
	require.Equal(t, draft22, encoded22)
}

func TestDraft23AdvisoryParameters(t *testing.T) {
	wire := []byte{0x04, 0x09, 0x00, 0x02, 0x08, 0x81, 0x00, 0x01, 0x80, 0x80, 0x23}
	msg := &controlmessage.SubscribeOk{
		Parameters: parameter.Parameters{
			&parameter.Expires{Value: 256},
			&parameter.LargestObject{Group: 128, Object: 35},
		},
	}
	m, err := controlmessage.Read(bytes.NewReader(wire), version.Draft23)
	require.NoError(t, err)
	require.Equal(t, msg, m)
	encoded, err := msg.Marshal(version.Draft23)
	require.NoError(t, err)
	require.Equal(t, wire, encoded)
}

func TestDraft23RequestErrorDetails(t *testing.T) {
	redirectWire := []byte{
		0x05, 0x0d, 0x34, 0x00, 0x01, 'r', // REQUEST_ERROR REDIRECT
		0x01, 0x07, 0x00, 0x01, 0x01, 'n', 0x02, 'v', '2', // REDIRECT detail (same session, new track)
	}
	r := bytes.NewReader(append(bytes.Clone(redirectWire), 0x07, 0x01, 0x00))
	m, err := controlmessage.Read(r, version.Draft23)
	require.NoError(t, err)
	require.Equal(t, &controlmessage.RequestError{
		Code:   controlmessage.RequestErrorCodeRedirect,
		Reason: "r",
		Redirect: &controlmessage.RequestErrorRedirect{
			Namespace: namespace.Namespace{"n"},
			TrackName: "v2",
		},
	}, m)
	encoded, err := m.Marshal(version.Draft23)
	require.NoError(t, err)
	require.Equal(t, redirectWire, encoded)

	m, err = controlmessage.Read(r, version.Draft23)
	require.NoError(t, err)
	require.Equal(t, &controlmessage.RequestOk{}, m)

	m, err = controlmessage.Read(bytes.NewReader([]byte{
		0x05, 0x0e, 0x33, 0x00, 0x00, // REQUEST_ERROR UNSUPPORTED_EXTENSION
		0x01, 0x00, // REDIRECT detail ignored for this error code
		0x01, 0x07, 0x00, 0x81, 0x00, // two UNSUPPORTED_PROPERTY details
		0x02, 0x7f, 0x00, 0x01, // repeated unknown even type 0x04
	}), version.Draft23)
	require.NoError(t, err)
	require.Equal(t, &controlmessage.RequestError{Code: controlmessage.RequestErrorCodeUnsupportedExtension}, m)

	for _, ca := range []struct {
		wire []byte
		code moqerrors.Code
	}{
		{[]byte{0x05, 0x03, 0x34, 0x00, 0x00}, moqerrors.CodeMalformedMessage},
		{[]byte{0x05, 0x06, 0x34, 0x00, 0x00, 0x01, 0x01, 0x00}, moqerrors.CodeMalformedKeyValue},
	} {
		_, readErr := controlmessage.Read(bytes.NewReader(ca.wire), version.Draft23)
		var codedErr *moqerrors.CodedError
		require.ErrorAs(t, readErr, &codedErr)
		require.Equal(t, ca.code, codedErr.Code)
	}

	for _, wire := range [][]byte{
		{0x05, 0x05, 0x03, 0x00, 0x00, 0x03, 0x01}, // odd detail missing value
		{0x05, 0x05, 0x03, 0x00, 0x00, 0x04, 0x80}, // even detail truncated varint
	} {
		_, readErr := controlmessage.Read(bytes.NewReader(wire), version.Draft23)
		require.Error(t, readErr)
	}
}

func TestUnmarshalVersionSpecificTypes(t *testing.T) {
	for _, ca := range []struct {
		name string
		ver  version.Version
		enc  []byte
	}{
		{"draft 17 subscribe_namespace", version.Draft18, []byte{0x11, 0x00, 0x03, 0x04, 0x00, 0x00}},
		{"draft 18 subscribe_namespace", version.Draft17, []byte{0x50, 0x00, 0x03, 0x04, 0x00, 0x00}},
		{"subscribe_tracks", version.Draft17, []byte{0x51, 0x00, 0x03, 0x04, 0x00, 0x00}},
	} {
		t.Run(ca.name, func(t *testing.T) {
			_, err := controlmessage.Read(bytes.NewReader(ca.enc), ca.ver)
			require.ErrorContains(t, err, "unknown message type")
		})
	}
}

func TestUnmarshalInvalidFetchType(t *testing.T) {
	_, err := controlmessage.Read(bytes.NewReader([]byte{0x16, 0x00, 0x03, 0x04, 0x04, 0x00}), version.Draft19)
	require.EqualError(t, err, "invalid fetch type: 4")
	var codedErr *moqerrors.CodedError
	require.ErrorAs(t, err, &codedErr)
	require.Equal(t, moqerrors.CodeProtocolViolation, codedErr.Code)
}

func TestUnmarshalParameterPlacement(t *testing.T) {
	largest := &parameter.LargestObject{Group: 5}
	location := &parameter.LocationFilter{Fields: []uint64{3, 0, 0}}
	fill := &parameter.FillParameters{}
	auth := &parameter.AuthorizationToken{
		AliasType:  parameter.AuthorizationTokenAliasTypeUseValue,
		TokenType:  1,
		TokenValue: []byte("token"),
	}

	for _, ca := range []struct {
		name string
		ver  version.Version
		msg  controlmessage.Message
		err  string
	}{
		{
			"largest object in subscribe", version.Draft17,
			&controlmessage.Subscribe{Namespace: namespace.Namespace{}, Parameters: parameter.Parameters{largest}},
			"not allowed",
		},
		{
			"authorization in subscribe ok", version.Draft22,
			&controlmessage.SubscribeOk{Parameters: parameter.Parameters{auth}}, "not allowed",
		},
		{
			"location filter in draft 19 publish", version.Draft19,
			&controlmessage.Publish{Namespace: namespace.Namespace{}, Parameters: parameter.Parameters{location}},
			"not allowed",
		},
		{
			"location filter in draft 20 publish", version.Draft20,
			&controlmessage.Publish{
				Namespace:  namespace.Namespace{},
				Parameters: parameter.Parameters{largest, location},
			}, "",
		},
		{
			"fill parameters in publish", version.Draft22,
			&controlmessage.Publish{Namespace: namespace.Namespace{}, Parameters: parameter.Parameters{fill}},
			"not allowed",
		},
		{
			"fill parameters in draft 23 publish", version.Draft23,
			&controlmessage.Publish{
				Namespace: namespace.Namespace{},
				TrackName: "t",
				Parameters: parameter.Parameters{
					&parameter.FillParameters{Parameters: parameter.Parameters{&parameter.FillTimeout{Value: 5}}},
				},
			}, "",
		},
		{
			"object filter in subscribe", version.Draft23,
			&controlmessage.Subscribe{
				Namespace:  namespace.Namespace{},
				TrackName:  "t",
				Parameters: parameter.Parameters{&parameter.ObjectIDFilter{}},
			}, "",
		},
		{
			"track property filter in subscribe", version.Draft23,
			&controlmessage.Subscribe{
				Namespace:  namespace.Namespace{},
				TrackName:  "t",
				Parameters: parameter.Parameters{&parameter.TrackPropertyFilter{}},
			}, "not allowed",
		},
		{
			"expires in draft 17 publish ok", version.Draft17,
			&controlmessage.PublishOk{Parameters: parameter.Parameters{&parameter.Expires{Value: 256}}}, "",
		},
		{
			"expires in draft 23 request ok", version.Draft23,
			&controlmessage.RequestOk{Parameters: parameter.Parameters{&parameter.Expires{Value: 256}}}, "",
		},
		{
			"paused in draft 23 notify", version.Draft23,
			&controlmessage.PublishStateNotify{Parameters: parameter.Parameters{&parameter.Paused{Value: true}}}, "",
		},
		{
			"largest object in publish ok", version.Draft17,
			&controlmessage.PublishOk{Parameters: parameter.Parameters{largest}}, "not allowed",
		},
		{
			"largest object in request ok", version.Draft22,
			&controlmessage.RequestOk{Parameters: parameter.Parameters{largest}}, "",
		},
		{
			"location filter in draft 19 request ok", version.Draft19,
			&controlmessage.RequestOk{Parameters: parameter.Parameters{location}}, "",
		},
		{
			"location filter in draft 20 request ok", version.Draft20,
			&controlmessage.RequestOk{Parameters: parameter.Parameters{location}}, "not allowed",
		},
		{
			"publisher state parameters in notify", version.Draft22,
			&controlmessage.PublishStateNotify{
				Parameters: parameter.Parameters{largest, &parameter.LocationFilter{Type: 5}},
			}, "",
		},
		{
			"fill parameters in notify", version.Draft22,
			&controlmessage.PublishStateNotify{Parameters: parameter.Parameters{fill}},
			"not allowed",
		},
		{
			"expires in publish namespace", version.Draft22,
			&controlmessage.PublishNamespace{Parameters: parameter.Parameters{&parameter.Expires{Value: 256}}},
			"not allowed",
		},
		{
			"subscriber priority in track status", version.Draft23,
			&controlmessage.TrackStatus{
				TrackName:  "t",
				Parameters: parameter.Parameters{&parameter.SubscriberPriority{Value: 1}},
			}, "not allowed",
		},
		{
			"location filter in draft 19 fetch", version.Draft19,
			&controlmessage.Fetch{
				Type:       controlmessage.FetchTypeStandalone,
				Parameters: parameter.Parameters{location},
			}, "not allowed",
		},
		{
			"group order in subscribe namespace", version.Draft23,
			&controlmessage.SubscribeNamespace{Parameters: parameter.Parameters{&parameter.GroupOrder{Value: 1}}},
			"not allowed",
		},
		{
			"group order in draft 18 subscribe tracks", version.Draft18,
			&controlmessage.SubscribeTracks{Parameters: parameter.Parameters{&parameter.GroupOrder{Value: 1}}},
			"not allowed",
		},
		{
			"track property filter in subscribe tracks", version.Draft19,
			&controlmessage.SubscribeTracks{
				NamespacePrefix: namespace.Namespace{},
				Parameters:      parameter.Parameters{&parameter.TrackPropertyFilter{}},
			}, "",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			encoded, err := ca.msg.Marshal(ca.ver)
			require.NoError(t, err)

			decoded, err := controlmessage.Read(bytes.NewReader(encoded), ca.ver)
			if ca.err != "" {
				require.ErrorContains(t, err, ca.err)
				var codedErr *moqerrors.CodedError
				require.ErrorAs(t, err, &codedErr)
				if ca.ver < version.Draft23 {
					require.Equal(t, moqerrors.CodeProtocolViolation, codedErr.Code)
				} else {
					require.Equal(t, moqerrors.CodeInvalidParameter, codedErr.Code)
				}
				return
			}
			require.NoError(t, err)
			require.Equal(t, ca.msg, decoded)
		})
	}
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
