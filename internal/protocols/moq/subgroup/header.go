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
// - draft-17, section 10.4.2
// - draft-18/19/20, section 11.4.2
// - draft-21/22/23, section 11.3.1
type Header struct {
	HasProperties bool
	IsFirstObject bool // only from draft-18 onwards
	TrackAlias    uint64
	GroupID       uint64
}

func (h *Header) Read(r io.Reader, ver version.Version) error {
	var b [1]byte
	_, err := io.ReadFull(r, b[:])
	if err != nil {
		return err
	}

	if b[0]&0x90 != 0x10 || b[0]&0x06 == 0x06 || (b[0]&0x40 != 0 && ver < version.Draft18) {
		return fmt.Errorf("invalid subgroup type: 0x%x", b[0])
	}

	h.HasProperties = (b[0] & 0x01) != 0
	h.IsFirstObject = (b[0] & 0x40) != 0
	hasSubgroupID := b[0]&0x06 == 0x04
	hasPriority := b[0]&0x20 == 0

	var trackAlias varint.Varint
	err = trackAlias.Read(r, ver)
	if err != nil {
		return err
	}
	h.TrackAlias = uint64(trackAlias)

	var groupID varint.Varint
	err = groupID.Read(r, ver)
	if err != nil {
		return err
	}
	h.GroupID = uint64(groupID)

	if hasSubgroupID {
		var subgroupID varint.Varint
		err = subgroupID.Read(r, ver)
		if err != nil {
			return err
		}
	}

	if hasPriority {
		var priority [1]byte
		_, err = io.ReadFull(r, priority[:])
		if err != nil {
			return err
		}
	}

	return nil
}

func (h Header) subgroupType(ver version.Version) varint.Varint {
	st := varint.Varint(0x30)
	if h.HasProperties {
		st |= 0x01
	}
	if h.IsFirstObject && ver >= version.Draft18 {
		st |= 0x40
	}
	return st
}

// MarshalSize returns the encoded size of the header.
func (h Header) MarshalSize(ver version.Version) int {
	return h.subgroupType(ver).MarshalSize(ver) +
		varint.Varint(h.TrackAlias).MarshalSize(ver) +
		varint.Varint(h.GroupID).MarshalSize(ver)
}

// MarshalTo encodes the header into buf and returns the number of bytes written.
func (h Header) MarshalTo(buf []byte, ver version.Version) (int, error) {
	pos, err := h.subgroupType(ver).MarshalTo(buf, ver)
	if err != nil {
		return 0, err
	}
	k, err := varint.Varint(h.TrackAlias).MarshalTo(buf[pos:], ver)
	if err != nil {
		return 0, err
	}
	pos += k
	k, err = varint.Varint(h.GroupID).MarshalTo(buf[pos:], ver)
	if err != nil {
		return 0, err
	}
	pos += k
	return pos, nil
}

// Marshal encodes a Header.
func (h Header) Marshal(ver version.Version) ([]byte, error) {
	buf := make([]byte, h.MarshalSize(ver))
	_, err := h.MarshalTo(buf, ver)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
