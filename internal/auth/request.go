package auth

import (
	"net"

	"github.com/google/uuid"

	"github.com/bluenviron/mediamtx/internal/conf"
)

// Protocol is a protocol.
type Protocol = conf.AuthProtocol

// protocols.
const (
	ProtocolRTSP   = conf.AuthProtocolRTSP
	ProtocolRTMP   = conf.AuthProtocolRTMP
	ProtocolHLS    = conf.AuthProtocolHLS
	ProtocolWebRTC = conf.AuthProtocolWebRTC
	ProtocolSRT    = conf.AuthProtocolSRT
	ProtocolMoQ    = conf.AuthProtocolMoQ
)

// Request is an authentication request.
type Request struct {
	Action               conf.AuthAction
	Path                 string // only for ActionPublish, ActionRead, ActionPlayback
	Query                string
	Protocol             Protocol   // only for ActionPublish, ActionRead
	ID                   *uuid.UUID // only for ActionPublish, ActionRead
	UserAgent            string
	Credentials          *Credentials
	IP                   net.IP
	CustomVerifyFunc     func(expectedUser string, expectedPass string) bool
	EnableAskCredentials bool
}
