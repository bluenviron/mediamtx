package property

import (
	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const timestampPropertyType = 0x06

// Timestamp is the timestamp property.
// spec: draft-ietf-moq-loc, section 2.3.1.1
type Timestamp int64

func (t *Timestamp) isProperty() {}

func (Timestamp) propType() varint.Varint {
	return timestampPropertyType
}

func (t *Timestamp) unmarshal(buf []byte, versio version.Version) (int, error) {
	var val varint.Varint
	n, err := val.Unmarshal(buf, versio)
	if err != nil {
		return 0, err
	}
	*t = Timestamp(val)
	return n, nil
}

func (t Timestamp) marshalSize(versio version.Version) int {
	return varint.Varint(t).MarshalSize(versio)
}

func (t Timestamp) marshalTo(buf []byte, versio version.Version) int {
	return varint.Varint(t).MarshalTo(buf, versio)
}
