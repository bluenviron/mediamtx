//nolint:dupl
package property

import (
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const timescalePropertyType = 0x08

// Timescale is the number of timestamp units per second.
// spec: draft-ietf-moq-loc-05, section 2.3.1.2
type Timescale uint64

func (t *Timescale) isProperty() {}

func (Timescale) propType() varint.Varint {
	return timescalePropertyType
}

func (t *Timescale) unmarshal(buf []byte, ver version.Version) (int, error) {
	var val varint.Varint
	n, err := val.Unmarshal(buf, ver)
	if err != nil {
		return 0, err
	}
	*t = Timescale(val)
	return n, nil
}

func (t Timescale) marshalSize(ver version.Version) int {
	return varint.Varint(t).MarshalSize(ver)
}

func (t Timescale) marshalTo(buf []byte, ver version.Version) (int, error) {
	return varint.Varint(t).MarshalTo(buf, ver)
}
