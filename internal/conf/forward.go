package conf

import (
	"fmt"
)

// Forward is a list of ForwardDest.
type Forward []ForwardDest

func (p Forward) validate() error {
	for i, entry := range p {
		err := entry.validate()
		if err != nil {
			return fmt.Errorf("entry %d: %w", i, err)
		}
	}

	return nil
}
