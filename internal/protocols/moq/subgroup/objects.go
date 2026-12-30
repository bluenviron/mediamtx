package subgroup

import (
	"errors"
	"fmt"
	"io"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const (
	maxObjects = 4096
)

type byteCounter struct {
	r io.Reader
	n int
}

func (c *byteCounter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

// Objects is a list of subgroup objects.
// spec:
// - draft-17, section 10.4.2
// - draft-18/19/20, section 11.4.2
// - draft-21/22/23, section 11.3.1
type Objects []Object

// Read decodes Objects from a Reader until an end status marker or EOF.
func (os *Objects) Read(r io.Reader, h *Header, ver version.Version) error {
	var objs []Object
	totalPayloadSize := 0
	cr := &byteCounter{r: r}

	for {
		cr.n = 0

		var o Object
		err := o.read(cr, h, ver)
		if err != nil {
			if errors.Is(err, io.EOF) {
				if cr.n == 0 && len(objs) > 0 {
					*os = objs
					return nil
				}
				if cr.n > 0 {
					return io.ErrUnexpectedEOF
				}
			}
			return err
		}

		if len(o.Payload) == 0 {
			if len(objs) == 0 {
				return fmt.Errorf("unexpected empty object")
			}
			*os = objs
			return nil
		}

		if len(objs) >= maxObjects {
			return fmt.Errorf("too many objects: %d", len(objs)+1)
		}

		totalPayloadSize += len(o.Payload)
		if totalPayloadSize > maxPayloadSize {
			return fmt.Errorf("payload too large: %d", totalPayloadSize)
		}

		objs = append(objs, o)
	}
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
