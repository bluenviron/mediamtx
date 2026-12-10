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

	dest := strings.ReplaceAll(p.Dest, "$MTX_PATH", "path")
	dest = replaceURLPlaceholders(dest)

	switch {
	case strings.HasPrefix(p.Dest, "srt://"):
		err := srtValidateURL(dest)
		if err != nil {
			return fmt.Errorf("'dest': %w", err)
		}

	case strings.HasPrefix(p.Dest, "rtsp://"), strings.HasPrefix(p.Dest, "rtsps://"),
		strings.HasPrefix(p.Dest, "rtsp+http://"), strings.HasPrefix(p.Dest, "rtsps+http://"),
		strings.HasPrefix(p.Dest, "rtsp+ws://"), strings.HasPrefix(p.Dest, "rtsps+ws://"):
		_, err := rtspValidateURL(dest, true)
		if err != nil {
			return fmt.Errorf("'dest': %w", err)
		}

	case strings.HasPrefix(p.Dest, "rtmp://"), strings.HasPrefix(p.Dest, "rtmps://"),
		strings.HasPrefix(p.Dest, "moqt://"):
		_, err := validateURL(dest)
		if err != nil {
			return fmt.Errorf("'dest': %w", err)
		}

	case strings.HasPrefix(p.Dest, "whip://"), strings.HasPrefix(p.Dest, "whips://"):
		_, err := webrtcValidateURL(dest)
		if err != nil {
			return fmt.Errorf("'dest': %w", err)
		}

	default:
		return fmt.Errorf("unsupported scheme in dest")
	}

	return nil
}
