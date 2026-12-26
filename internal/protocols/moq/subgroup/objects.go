package subgroup

import (
	"fmt"
	"io"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

// Objects is a list of subgroup objects.
// spec:
// - draft-17, section 10.4.2
// - draft-18/19/20, section 11.4.2
// - draft-21/22/23, section 11.3.1
type Objects []Object

func (os *Objects) Read(r io.Reader, h *Header, ver version.Version) error {
	// for the moment, support reading a single object only.

	var o1 Object
	err := o1.read(r, h, ver)
	if err != nil {
		return err
	}
	*os = []Object{o1}

	if len(o1.Payload) == 0 {
		return fmt.Errorf("unexpected empty object")
	}

	var o2 Object
	err = o2.read(r, h, ver)
	if err != nil {
		return err
	}

	if len(o2.Payload) != 0 {
		return fmt.Errorf("unexpected second object")
	}

	return nil
}

// MarshalSize returns the encoded size of the objects, including the end marker.
func (os Objects) MarshalSize(h *Header, ver version.Version) int {
	n := 0

	for _, o := range os {
		n += o.MarshalSize(h, ver)
	}

	n += Object{Payload: nil}.MarshalSize(h, ver)

	return n
}

// MarshalTo encodes the objects and end marker into buf and returns the number of bytes written.
func (os Objects) MarshalTo(buf []byte, h *Header, ver version.Version) (int, error) {
	var k int
	var err error
	n := 0

	for _, o := range os {
		k, err = o.MarshalTo(buf[n:], h, ver)
		if err != nil {
			return 0, err
		}
		n += k
	}

	k, err = Object{Payload: nil}.MarshalTo(buf[n:], h, ver)
	if err != nil {
		return 0, err
	}
	n += k

	return n, nil
}

// Marshal encodes Objects.
func (os Objects) Marshal(h *Header, ver version.Version) ([]byte, error) {
	buf := make([]byte, os.MarshalSize(h, ver))
	_, err := os.MarshalTo(buf, h, ver)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
