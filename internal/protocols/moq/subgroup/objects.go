package subgroup

import (
	"fmt"
	"io"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

// Objects is a list of subgroup objects.
// spec:
// - draft-16/17, section 10.4.2
// - draft-18/19/20, section 11.4.2
// - draft-21/22, section 11.3.1
type Objects []Object

func (os *Objects) Read(r io.Reader, h *Header, versio version.Version) error {
	// for the moment, support reading a single object only.

	var o1 Object
	err := o1.read(r, h, versio)
	if err != nil {
		return err
	}
	*os = []Object{o1}

	if len(o1.Payload) == 0 {
		return fmt.Errorf("unexpected empty object")
	}

	var o2 Object
	err = o2.read(r, h, versio)
	if err != nil {
		return err
	}

	if len(o2.Payload) != 0 {
		return fmt.Errorf("unexpected second object")
	}

	return nil
}

// MarshalSize returns the encoded size of the objects, including the end marker.
func (os Objects) MarshalSize(h *Header, versio version.Version) int {
	n := 0

	for _, o := range os {
		n += o.MarshalSize(h, versio)
	}

	n += Object{Payload: nil}.MarshalSize(h, versio)

	return n
}

// MarshalTo encodes the objects and end marker into buf and returns the number of bytes written.
func (os Objects) MarshalTo(buf []byte, h *Header, versio version.Version) int {
	n := 0

	for _, o := range os {
		n += o.MarshalTo(buf[n:], h, versio)
	}

	n += Object{Payload: nil}.MarshalTo(buf[n:], h, versio)

	return n
}

// Marshal encodes Objects.
func (os Objects) Marshal(h *Header, versio version.Version) []byte {
	buf := make([]byte, os.MarshalSize(h, versio))
	os.MarshalTo(buf, h, versio)
	return buf
}
