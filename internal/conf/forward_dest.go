package conf

import (
	"fmt"
	"net/url"
	"strings"
)

// ForwardDest is a destination to which a path is forwarded.
type ForwardDest struct {
	Dest            string       `json:"dest"`
	DestFingerprint string       `json:"destFingerprint"`
	MoQTransport    MoQTransport `json:"moqTransport"`
	WHIPBearerToken string       `json:"whipBearerToken"`
}

func validateForwardDest(dest string) (*url.URL, error) {
	replaced := strings.ReplaceAll(dest, "$MTX_PATH", "path")

	return validateURL(replaced)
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

	u, err := validateForwardDest(p.Dest)
	if err != nil {
		return fmt.Errorf("'dest': %w", err)
	}

	switch u.Scheme {
	case "rtmp", "rtmps", "rtsp", "rtsps", "srt", "moqt", "whip", "whips":
	default:
		return fmt.Errorf(
			"unsupported scheme '%s', supported ones are rtmp, rtmps, rtsp, rtsps, srt, moqt, whip and whips",
			u.Scheme)
	}

	return nil
}
