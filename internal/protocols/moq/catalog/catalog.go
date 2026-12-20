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

// Version is the supported Media-over-QUIC Streaming Format catalog version.
const Version = "draft-02"

// Catalog is a media catalog.
// spec: draft-ietf-moq-msf-02, section 5.1
type Catalog struct {
	Version      string     `json:"version"`
	Tracks       []Track    `json:"tracks"`
	InitDataList []InitData `json:"initDataList,omitempty"`
}

// Unmarshal decodes and validates an incoming JSON catalog.
func (c *Catalog) Unmarshal(payload []byte) error {
	if len(payload) > maxCatalogSize {
		return fmt.Errorf("catalog payload too large: %d", len(payload))
	}

	var version struct {
		Version string `json:"version"`
	}
	err := json.Unmarshal(payload, &version)
	if err != nil {
		return fmt.Errorf("failed to parse catalog JSON: %w", err)
	}

	if version.Version != Version {
		return fmt.Errorf("unsupported catalog version: %q", version.Version)
	}

	var dec Catalog
	err = json.Unmarshal(payload, &dec)
	if err != nil {
		return fmt.Errorf("failed to parse catalog JSON: %w", err)
	}

	if dec.Tracks == nil {
		return fmt.Errorf("catalog tracks are required")
	}

	if len(dec.Tracks) > maxCatalogTracks {
		return fmt.Errorf("too many catalog tracks: %d", len(dec.Tracks))
	}

	names := make(map[string]struct{}, len(dec.Tracks))
	for _, track := range dec.Tracks {
		if track.Name == "" {
			return fmt.Errorf("catalog track name is required")
		}

		if _, ok := names[track.Name]; ok {
			return fmt.Errorf("duplicate catalog track name: %q", track.Name)
		}
		names[track.Name] = struct{}{}
	}

	*c = dec
	return nil
}
