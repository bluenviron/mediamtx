package conf

import (
	"fmt"
	"strings"
)

// ForwardDest is a destination to which a path is forwarded.
type ForwardDest struct {
	Dest            string       `json:"dest"`
	DestFingerprint string       `json:"destFingerprint"`
	MoQTransport    MoQTransport `json:"moqTransport"`
	WHIPBearerToken string       `json:"whipBearerToken"`
}

func (p *ForwardDest) validate() error {
	if p.Dest == "" {
		return fmt.Errorf("destination is empty")
	}

	if err := checkNotRedacted(p.WHIPBearerToken); err != nil {
		return fmt.Errorf("'whipBearerToken' %w", err)
	}

	if err := checkURLNotRedacted(p.Dest); err != nil {
		return fmt.Errorf("'dest' %w", err)
	}

	u, err := validateURL(strings.ReplaceAll(p.Dest, "$MTX_PATH", "path"))
	if err != nil {
		return fmt.Errorf("'dest': %w", err)
	}

	// use HasPrefix rather than u.Scheme in order to check for lowecase
	switch {
	case strings.HasPrefix(p.Dest, "rtmp://"), strings.HasPrefix(p.Dest, "rtmps://"),
		strings.HasPrefix(p.Dest, "rtsp://"), strings.HasPrefix(p.Dest, "rtsps://"),
		strings.HasPrefix(p.Dest, "rtsp+ws://"), strings.HasPrefix(p.Dest, "rtsps+ws://"),
		strings.HasPrefix(p.Dest, "srt://"), strings.HasPrefix(p.Dest, "moqt://"),
		strings.HasPrefix(p.Dest, "whip://"), strings.HasPrefix(p.Dest, "whips://"):
	default:
		return fmt.Errorf(
			"unsupported scheme '%s', supported ones are "+
				"rtmp, rtmps, rtsp, rtsps, rtsp+ws, rtsps+ws, srt, moqt, whip and whips",
			u.Scheme)
	}

	return nil
}
