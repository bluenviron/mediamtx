package parameter

import (
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeExpires = 0x08

// Expires is the advisory time until a subscription expires, in milliseconds. Zero means no known expiry.
// spec:
// - draft-16, section 9.2.2.6
// - draft-17, section 9.3.8
// - draft-18, section 10.2.10
// - draft-19, section 10.2.15
// - draft-20, section 10.2.16
// - draft-21, section 9.20.17
// - draft-22, section 9.20.16
type Expires struct {
	Value uint64
}

func (*Expires) isParameter() {}

func (*Expires) paramType() uint64 { return typeExpires }

func (p *Expires) unmarshal(buf []byte, ver version.Version) (int, error) {
	var value varint.Varint
	n, err := value.Unmarshal(buf, ver)
	if err != nil {
		return 0, err
	}
	p.Value = uint64(value)
	return n, nil
}

func (p Expires) marshalSize(ver version.Version) int {
	return varint.Varint(p.Value).MarshalSize(ver)
}

func (p Expires) marshalTo(buf []byte, ver version.Version) (int, error) {
	return varint.Varint(p.Value).MarshalTo(buf, ver)
}
