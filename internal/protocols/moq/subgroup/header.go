// Package subgroup implements the subgroup stream.
package subgroup

import (
	"fmt"
	"io"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

// Header is the SUBGROUP_HEADER structure.
// spec:
// - draft-16/17, section 10.4.2
// - draft-18/19/20, section 11.4.2
// - draft-21/22, section 11.3.1
type Header struct {
	HasProperties bool
	IsFirstObject bool
	TrackAlias    uint64
	GroupID       uint64
}

func (h *Header) Read(r io.Reader, versio version.Version) error {
	var streamType varint.Varint
	if err := streamType.Read(r, versio); err != nil {
		return err
	}

	if streamType&^0x6f != 0x10 || streamType&0x06 == 0x06 {
		return fmt.Errorf("invalid subgroup type: 0x%x", streamType)
	}

	h.HasProperties = (streamType & 0x01) != 0
	h.IsFirstObject = (streamType & 0x40) != 0
	hasSubgroupID := streamType&0x06 == 0x04
	hasPriority := streamType&0x20 == 0

	var trackAlias varint.Varint
	if err := trackAlias.Read(r, versio); err != nil {
		return err
	}
	h.TrackAlias = uint64(trackAlias)

	var groupID varint.Varint
	if err := groupID.Read(r, versio); err != nil {
		return err
	}
	h.GroupID = uint64(groupID)

	if hasSubgroupID {
		var subgroupID varint.Varint
		if err := subgroupID.Read(r, versio); err != nil {
			return err
		}
	}

	if hasPriority {
		var priority [1]byte
		if _, err := io.ReadFull(r, priority[:]); err != nil {
			return err
		}
	}

	return nil
}

// MarshalSize returns the encoded size of the header.
func (h Header) MarshalSize(versio version.Version) int {
	st := varint.Varint(0x30)
	if h.HasProperties {
		st |= 0x01
	}
	if h.IsFirstObject {
		st |= 0x40
	}
	return st.MarshalSize(versio) +
		varint.Varint(h.TrackAlias).MarshalSize(versio) +
		varint.Varint(h.GroupID).MarshalSize(versio)
}

// MarshalTo encodes the header into buf and returns the number of bytes written.
func (h Header) MarshalTo(buf []byte, versio version.Version) int {
	st := varint.Varint(0x30)
	if h.HasProperties {
		st |= 0x01
	}
	if h.IsFirstObject {
		st |= 0x40
	}
	pos := st.MarshalTo(buf, versio)
	pos += varint.Varint(h.TrackAlias).MarshalTo(buf[pos:], versio)
	pos += varint.Varint(h.GroupID).MarshalTo(buf[pos:], versio)
	return pos
}

// Marshal encodes a Header.
func (h Header) Marshal(versio version.Version) []byte {
	buf := make([]byte, h.MarshalSize(versio))
	h.MarshalTo(buf, versio)
	return buf
}
