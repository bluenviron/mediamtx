package controlmessage_test

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/controlmessage"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/namespace"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

var cases = []struct {
	name string
	enc  []byte
	dec  controlmessage.Message
}{
	{
		name: "draft-16 client setup",
		enc: []byte{
			0x20,       // type 0x20
			0x00, 0x00, // length = 0
		},
		dec: &controlmessage.ClientSetup{},
	},
	{
		name: "draft-16 server setup",
		enc: []byte{
			0x21,       // type 0x21
			0x00, 0x00, // length = 0
		},
		dec: &controlmessage.ServerSetup{},
	},
	{
		name: "setup",
		enc: []byte{
			0xAF, 0x00, // type 0x2F00 (2-byte varint)
			0x00, 0x00, // length = 0
		},
		dec: &controlmessage.Setup{},
	},
	{
		name: "setup with path",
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
		name: "setup with path and authority",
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
		name: "subscribe",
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
		name: "subscribe with params",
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
		name: "subscribe_ok",
		enc: []byte{
			0x04,       // type 0x04
			0x00, 0x02, // length = 2
			0x01, // TrackAlias = 1
			0x00, // Number of Parameters = 0
		},
		dec: &controlmessage.SubscribeOk{
			TrackAlias: 1,
		},
	},
	{
		name: "request_error",
		enc: []byte{
			0x05,       // type 0x05
			0x00, 0x06, // length = 6
			0x01,                   // Code = 1
			0x00,                   // retryInterval = 0 (ignored)
			0x03, 0x66, 0x6F, 0x6F, // Reason = "foo"
		},
		dec: &controlmessage.RequestError{
			Code:   1,
			Reason: "foo",
		},
	},
	{
		name: "publish_ok",
		enc: []byte{
			0x1E,       // type 0x1E
			0x00, 0x01, // length = 1
			0x00, // Number of Parameters = 0
		},
		dec: &controlmessage.PublishOk{},
	},
	{
		name: "request_ok",
		enc: []byte{
			0x07,       // type 0x07
			0x00, 0x01, // length = 1
			0x00, // Number of Parameters = 0
		},
		dec: &controlmessage.RequestOk{},
	},
	{
		name: "publish",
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
		name: "publish with parameters",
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
}

func TestUnmarshal(t *testing.T) {
	for _, ca := range cases {
		t.Run(ca.name, func(t *testing.T) {
			m, err := controlmessage.Read(bytes.NewReader(ca.enc), version.Draft19)
			require.NoError(t, err)
			require.Equal(t, ca.dec, m)
			require.NotEmpty(t, m.Marshal(version.Draft19))
		})
	}
}

func TestPublishStateNotify(t *testing.T) {
	encoded := []byte{0x22, 0x00, 0x01, 0x00}
	for _, versio := range []version.Version{version.Draft19, version.Draft20, version.Draft21, version.Draft22} {
		msg, err := controlmessage.Read(bytes.NewReader(encoded), versio)
		require.NoError(t, err)
		require.Equal(t, &controlmessage.PublishStateNotify{}, msg)
		require.Equal(t, encoded, msg.Marshal(versio))
	}
}

func TestVersionedSubscribeParameters(t *testing.T) {
	encoded := []byte{0x03, 0x00, 0x06, 0x01, 0x00, 0x00, 0x01, 0x35, 0x00}
	for _, versio := range []version.Version{version.Draft20, version.Draft21, version.Draft22} {
		msg, err := controlmessage.Read(bytes.NewReader(encoded), versio)
		require.NoError(t, err)
		require.Equal(t, &controlmessage.Subscribe{
			RequestID:  1,
			Namespace:  namespace.Namespace{},
			Parameters: parameter.Parameters{&parameter.IncludeProperties{Value: false}},
		}, msg)
	}
	_, err := controlmessage.Read(bytes.NewReader(encoded), version.Draft19)
	require.ErrorContains(t, err, "unsupported parameter type")

	encoded[2]++
	_, err = controlmessage.Read(bytes.NewReader(append(encoded, 0x00)), version.Draft22)
	require.Error(t, err)
}

func TestMarshal(t *testing.T) {
	for _, ca := range cases {
		t.Run(ca.name, func(t *testing.T) {
			buf := ca.dec.Marshal(version.Draft19)
			require.Equal(t, ca.enc, buf)
		})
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
			nil,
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
				if fixture.wire == nil {
					continue
				}
				r := bytes.NewReader(fixture.wire)
				m, err := controlmessage.Read(r, fixture.versio)
				require.NoError(t, err)
				require.Equal(t, ca.msg, m)
				require.Zero(t, r.Len())

				encoded, err := controlmessage.Marshal(ca.msg, fixture.versio)
				require.NoError(t, err)
				require.Equal(t, fixture.wire, encoded)
				require.Equal(t, fixture.wire, ca.msg.Marshal(fixture.versio))
			}
		})
	}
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

		out, err := controlmessage.Marshal(m, ca.versio)
		require.NoError(t, err)
		require.Equal(t, wire, out)
	}

	for _, wire := range [][]byte{
		{0xaf, 0x00, 0xc1, 0x00, 0x00, 0x42},
		{0x03, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x42},
	} {
		r := bytes.NewReader(wire)
		_, err := controlmessage.Read(r, version.Draft23)
		require.ErrorIs(t, err, controlmessage.ErrFieldLengthExceeded)
		require.Equal(t, 1, r.Len())
	}

	for _, versio := range []version.Version{version.Draft22, version.Draft23} {
		out, err := controlmessage.Marshal(&controlmessage.Setup{Path: strings.Repeat("x", 65532)}, versio)
		require.ErrorIs(t, err, controlmessage.ErrFieldLengthExceeded)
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
		require.ErrorIs(t, err, io.ErrUnexpectedEOF)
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
		require.Equal(t, ca.wire, m.Marshal(version.Draft23))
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

func TestDraft23PauseAndFill(t *testing.T) {
	for _, ca := range []struct {
		wire []byte
		msg  controlmessage.Message
		err  error
	}{
		{
			[]byte{0x03, 0x07, 0x02, 0x00, 0x01, 't', 0x01, 0x11, 0x00},
			&controlmessage.Subscribe{
				RequestID: 2, Namespace: namespace.Namespace{}, TrackName: "t",
				Parameters: parameter.Parameters{&parameter.Paused{}},
			},
			nil,
		},
		{
			[]byte{0x1d, 0x08, 0x02, 0x00, 0x01, 't', 0x01, 0x01, 0x11, 0x01},
			&controlmessage.Publish{
				RequestID: 2, Namespace: namespace.Namespace{}, TrackName: "t", TrackAlias: 1,
				Parameters: parameter.Parameters{&parameter.Paused{Value: true}},
			},
			controlmessage.ErrUnsupportedRequest,
		},
		{
			[]byte{0x03, 0x0d, 0x02, 0x00, 0x01, 't', 0x02, 0x23, 0x02, 0x0a, 0x05, 0x17, 0x05, 0x12, 0x00},
			&controlmessage.Subscribe{
				RequestID: 2, Namespace: namespace.Namespace{}, TrackName: "t",
				Parameters: parameter.Parameters{
					&parameter.FillParameters{Count: 2, Value: []byte{0x0a, 0x05, 0x17, 0x05}},
					&parameter.IncludeProperties{},
				},
			},
			controlmessage.ErrUnsupportedRequest,
		},
	} {
		m, err := controlmessage.Read(bytes.NewReader(ca.wire), version.Draft23)
		require.ErrorIs(t, err, ca.err)
		require.Equal(t, ca.msg, m)
		require.Equal(t, ca.wire, m.Marshal(version.Draft23))
	}

	for _, wire := range [][]byte{
		{0x03, 0x07, 0x02, 0x00, 0x01, 't', 0x01, 0x11, 0x02},
		{0x03, 0x09, 0x02, 0x00, 0x01, 't', 0x01, 0x23, 0x02, 0x0a, 0x05},
	} {
		m, err := controlmessage.Read(bytes.NewReader(wire), version.Draft23)
		require.Error(t, err)
		require.NotErrorIs(t, err, controlmessage.ErrUnsupportedRequest)
		require.Nil(t, m)
	}

	legacy := []byte{0x03, 0x00, 0x09, 0x02, 0x00, 0x01, 't', 0x01, 0x23, 0x02, 0x0a, 0x05}
	m, err := controlmessage.Read(bytes.NewReader(legacy), version.Draft22)
	require.NoError(t, err)
	require.Equal(t, parameter.Parameters{&parameter.FillParameters{Value: []byte{0x0a, 0x05}}},
		m.(*controlmessage.Subscribe).Parameters)
	require.Equal(t, legacy, m.Marshal(version.Draft22))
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
	require.Equal(t, wire, msg.Marshal(version.Draft23))
}

func TestDraft23RequestErrorDetails(t *testing.T) {
	r := bytes.NewReader([]byte{
		0x05, 0x0f, 0x34, 0x00, 0x01, 'r', // REQUEST_ERROR REDIRECT
		0x01, 0x07, 0x00, 0x01, 0x01, 'n', 0x02, 'v', '2', // REDIRECT detail (same session, new track)
		0x03, 0x7f, // unknown even type 0x04
		0x07, 0x01, 0x00, // following frame
	})
	m, err := controlmessage.Read(r, version.Draft23)
	require.NoError(t, err)
	require.Equal(t, &controlmessage.RequestError{Code: 0x34, Reason: "r"}, m)
	m, err = controlmessage.Read(r, version.Draft23)
	require.NoError(t, err)
	require.Equal(t, &controlmessage.RequestOk{}, m)

	for _, wire := range [][]byte{
		{0x05, 0x05, 0x03, 0x00, 0x00, 0x03, 0x01}, // odd detail missing value
		{0x05, 0x05, 0x03, 0x00, 0x00, 0x04, 0x80}, // even detail truncated varint
	} {
		_, readErr := controlmessage.Read(bytes.NewReader(wire), version.Draft23)
		require.Error(t, readErr)
	}
}

func FuzzUnmarshal(f *testing.F) {
	for _, ca := range cases {
		f.Add(ca.enc)
	}

	f.Fuzz(func(_ *testing.T, buf []byte) {
		m, err := controlmessage.Read(bytes.NewReader(buf), version.Draft19)
		if err != nil {
			return
		}

		m.Marshal(version.Draft19)
	})
}
