// Package catalog contains a media catalog.
package catalog

import (
	"encoding/json"
	"fmt"
)

const (
	maxCatalogSize   = 128 * 1024
	maxCatalogTracks = 50
)

// Catalog is a media catalog.
// spec: draft-ietf-moq-msf-00, section 5.1
type Catalog struct {
	Version int     `json:"version"`
	Tracks  []Track `json:"tracks"`
}

// Unmarshal decodes an incoming JSON catalog and enforces the size and track limits.
func (c *Catalog) Unmarshal(payload []byte) error {
	if len(payload) > maxCatalogSize {
		return fmt.Errorf("catalog payload too large: %d", len(payload))
	}

	err := json.Unmarshal(payload, c)
	if err != nil {
		return fmt.Errorf("failed to parse catalog JSON: %w", err)
	}

	if len(c.Tracks) > maxCatalogTracks {
		return fmt.Errorf("too many catalog tracks: %d", len(c.Tracks))
	}

	return nil
}
