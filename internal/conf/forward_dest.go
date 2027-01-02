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
	ASCURL          string       `json:"ascURL"`
	ASCKey          string       `json:"ascKey"`
}

func (p *ForwardDest) validate() error {
	if err := checkNotRedacted(p.WHIPBearerToken); err != nil {
		return fmt.Errorf("'whipBearerToken' %w", err)
	}

	if err := checkNotRedacted(p.ASCKey); err != nil {
		return fmt.Errorf("'ascKey' %w", err)
	}

	if err := checkURLNotRedacted(p.ASCURL); err != nil {
		return fmt.Errorf("'ascURL' %w", err)
	}

	if p.ASCURL != "" {
		if p.Dest != "" {
			return fmt.Errorf("'dest' and 'ascURL' cannot be set together")
		}

		ascURL := strings.ReplaceAll(p.ASCURL, "$MTX_PATH", "path")
		ascURL = replaceURLPlaceholders(ascURL)

		if !strings.HasPrefix(p.ASCURL, "http://") &&
			!strings.HasPrefix(p.ASCURL, "https://") {
			return fmt.Errorf("unsupported scheme in ascURL")
		}

		_, err := validateURL(ascURL)
		if err != nil {
			return fmt.Errorf("'ascURL': %w", err)
		}

		return nil
	}

	if p.ASCKey != "" {
		return fmt.Errorf("'ascKey' requires 'ascURL'")
	}

	if p.Dest == "" {
		return fmt.Errorf("destination is empty")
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
