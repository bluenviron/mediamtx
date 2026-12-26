package conf

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/conf/jsonwrapper"
)

// AuthProtocol is an authentication protocol.
type AuthProtocol string

// auth protocols.
const (
	AuthProtocolUndefined AuthProtocol = ""
	AuthProtocolRTSP      AuthProtocol = "rtsp"
	AuthProtocolRTMP      AuthProtocol = "rtmp"
	AuthProtocolHLS       AuthProtocol = "hls"
	AuthProtocolWebRTC    AuthProtocol = "webrtc"
	AuthProtocolSRT       AuthProtocol = "srt"
	AuthProtocolMoQ       AuthProtocol = "moq"
)

// UnmarshalJSON implements json.Unmarshaler.
func (d *AuthProtocol) UnmarshalJSON(b []byte) error {
	type alias AuthProtocol
	if err := jsonwrapper.Unmarshal(b, (*alias)(d)); err != nil {
		return err
	}

	switch *d {
	case AuthProtocolUndefined, AuthProtocolRTSP, AuthProtocolRTMP, AuthProtocolHLS,
		AuthProtocolWebRTC, AuthProtocolSRT, AuthProtocolMoQ:

	default:
		return fmt.Errorf("invalid auth protocol: '%s'", *d)
	}

	return nil
}

// UnmarshalEnv implements env.Unmarshaler.
func (d *AuthProtocol) UnmarshalEnv(_ string, v string) error {
	if v == "" {
		return fmt.Errorf("auth protocol cannot be empty in environment variables")
	}

	return d.UnmarshalJSON([]byte(`"` + v + `"`))
}
