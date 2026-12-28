package defs

import (
	"context"
	"errors"
	"time"
)

// ErrGB28181Conflict indicates a stream or socket is already in use.
var ErrGB28181Conflict = errors.New("GB28181 session conflict")

// APIGB28181Open describes a temporary media receiver.
type APIGB28181Open struct {
	// Path name used for playback, for example gb/cam01.
	Stream string `json:"stream"`
	// Local IP for listeners. Defaults to 0.0.0.0.
	IP string `json:"ip"`
	// Listening port. Zero selects an available port.
	Port uint16 `json:"port"`
	// Nonzero uint32 as a decimal string. Empty generates a live SSRC.
	SSRC string `json:"ssrc"`
	// udp (default), tcp-passive (alias tcp) or tcp-active.
	Transport string `json:"transport"`
	// Required peer IP:port for tcp-active only.
	RemoteAddr string `json:"remoteAddr"`
	// Share a listener by SSRC. Only for UDP and passive TCP.
	Multiplex bool `json:"multiplex"`
	// Seconds without matching RTP before removal. Zero disables idle expiry.
	Timeout uint32 `json:"timeout"`
}

// APIGB28181Close can target a specific generation of a stream.
type APIGB28181Close struct {
	Stream string `json:"stream"`
	// Optional ID from open. Refuses to close a newer session with the same name.
	ID string `json:"id"`
}

// APIGB28181Session describes a bound listener or an established outgoing TCP connection.
type APIGB28181Session struct {
	ID         string    `json:"id"`
	Stream     string    `json:"stream"`
	Created    time.Time `json:"created"`
	LocalAddr  string    `json:"localAddr"`
	RemoteAddr string    `json:"remoteAddr"`
	Port       uint16    `json:"port"`
	SSRC       string    `json:"ssrc"`
	Transport  string    `json:"transport"`
	Multiplex  bool      `json:"multiplex"`
	Timeout    uint32    `json:"timeout"`
	// True for bound listeners and false for outgoing TCP.
	Listening bool `json:"listening"`
	// True when the media stream is online.
	Online bool `json:"online"`
}

// APIGB28181Manager controls temporary sessions independently of configuration files.
type APIGB28181Manager interface {
	GB28181Open(context.Context, APIGB28181Open) (*APIGB28181Session, error)
	GB28181Close(context.Context, APIGB28181Close) error
	GB28181List(context.Context, string) ([]APIGB28181Session, error)
}
