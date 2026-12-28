package conf

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/bluenviron/mediamtx/internal/logger"
)

// GB28181Ports returns the inclusive range for automatic listener allocation.
func (c *Conf) GB28181Ports() (int, int, error) {
	if c.GB28181PortRange == "" {
		return 0, 0, nil
	}
	left, right, _ := strings.Cut(c.GB28181PortRange, "-")
	first, err1 := strconv.ParseUint(left, 10, 16)
	last, err2 := strconv.ParseUint(right, 10, 16)
	if err1 != nil || err2 != nil || first == 0 || last < first {
		return 0, 0, fmt.Errorf("invalid gb28181PortRange, expected first-last within 1..65535")
	}
	return int(first), int(last), nil
}

// GB28181Path uses the current path defaults without adding a persisted configuration.
func (c *Conf) GB28181Path(name, source string, multiplex bool, l logger.Writer) (*Path, error) {
	p := c.PathDefaults.Clone()
	p.Source = source
	p.SourceOnDemand = false
	p.AlwaysAvailable = false
	p.GB28181Multiplex = multiplex
	if err := p.validate(c, name, rtspDigestEnabled(c), l); err != nil {
		return nil, err
	}
	return p, nil
}
