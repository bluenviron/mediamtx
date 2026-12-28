// Package gb28181 implements the GB/T 28181 media transport.
package gb28181

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
)

// URL describes one PS-over-RTP session.
type URL struct {
	Address     string
	TCP         bool
	Active      bool
	Source      net.IP
	SSRC        *uint32
	PayloadType uint8
}

// ListenerKey identifies a shared listening socket.
type ListenerKey struct {
	TCP     bool
	Address string
}

// ListenerKey groups paths by transport and local address.
func (u *URL) ListenerKey() ListenerKey {
	return ListenerKey{TCP: u.TCP, Address: u.Address}
}

// ParseURL parses a GB28181 source URL.
func ParseURL(raw string) (*URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "udp+gb28181" && u.Scheme != "tcp+gb28181") ||
		u.Hostname() == "" || u.User != nil || u.Path != "" || u.Fragment != "" {
		return nil, fmt.Errorf("invalid GB28181 URL")
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil {
		return nil, fmt.Errorf("invalid GB28181 port")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, fmt.Errorf("invalid GB28181 query")
	}
	ret := &URL{Address: u.Host, TCP: u.Scheme == "tcp+gb28181", PayloadType: 96}
	for key, values := range q {
		if len(values) != 1 {
			return nil, fmt.Errorf("duplicate GB28181 parameter %q", key)
		}
		value := values[0]
		switch key {
		case "ssrc":
			v, err := strconv.ParseUint(value, 10, 32)
			if err != nil {
				return nil, fmt.Errorf("invalid GB28181 SSRC")
			}
			ret.SSRC = new(uint32(v))

		case "pt":
			v, err := strconv.ParseUint(value, 10, 7)
			if err != nil || v < 96 {
				return nil, fmt.Errorf("GB28181 payload type must be between 96 and 127")
			}
			ret.PayloadType = uint8(v)

		case "source":
			ret.Source = net.ParseIP(value)
			if ret.Source == nil {
				return nil, fmt.Errorf("invalid GB28181 source IP")
			}

		case "mode":
			if !ret.TCP || (value != "active" && value != "passive") {
				return nil, fmt.Errorf("GB28181 mode must be active or passive and requires TCP")
			}
			ret.Active = value == "active"

		default:
			return nil, fmt.Errorf("unknown GB28181 parameter %q", key)
		}
	}
	if ret.Active && port == 0 {
		return nil, fmt.Errorf("GB28181 active TCP requires a nonzero remote port")
	}
	if ret.Active && ret.Source != nil {
		return nil, fmt.Errorf("GB28181 source IP filter requires a listener")
	}
	return ret, nil
}
