package catalog_test

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/catalog"
)

const (
	maxCatalogSize   = 128 * 1024
	maxCatalogTracks = 50
)

func makeCatalog(t *testing.T, trackCount int) (catalog.Catalog, []byte) {
	t.Helper()

	cat := catalog.Catalog{Version: 1, Tracks: make([]catalog.Track, trackCount)}
	for i := range cat.Tracks {
		cat.Tracks[i] = catalog.Track{Name: strconv.Itoa(i), Packaging: "loc", IsLive: true}
	}
	enc, err := json.Marshal(cat)
	require.NoError(t, err)
	return cat, enc
}

func TestUnmarshal(t *testing.T) {
	atLimit, encAtLimit := makeCatalog(t, maxCatalogTracks)
	encAtLimit = append(encAtLimit, strings.Repeat(" ", maxCatalogSize-len(encAtLimit))...)

	for _, ca := range []struct {
		name string
		enc  []byte
		dec  catalog.Catalog
	}{
		{
			name: "video and audio tracks",
			enc: []byte(`{
				"version": 1,
				"tracks": [
					{
						"name": "video", "packaging": "loc", "isLive": true,
						"namespace": "test", "codec": "avc3.640028", "bitrate": 1500000,
						"width": 1920, "height": 1080, "framerate": 29.97, "initData": "AQID"
					},
					{
						"name": "audio", "packaging": "loc", "isLive": true,
						"codec": "opus", "samplerate": 48000, "channels": 2, "clockrate": 48000
					}
				]
			}`),
			dec: catalog.Catalog{
				Version: 1,
				Tracks: []catalog.Track{
					{
						Name: "video", Packaging: "loc", IsLive: true,
						Namespace: "test", Codec: "avc3.640028", Bitrate: 1500000,
						Width: 1920, Height: 1080, Framerate: 29.97, InitData: "AQID",
					},
					{
						Name: "audio", Packaging: "loc", IsLive: true,
						Codec: "opus", Samplerate: 48000, Channels: 2, ClockRate: 48000,
					},
				},
			},
		},
		{
			name: "at size and track limits",
			enc:  encAtLimit,
			dec:  atLimit,
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			var cat catalog.Catalog
			require.NoError(t, cat.Unmarshal(ca.enc))
			require.Equal(t, ca.dec, cat)
		})
	}
}

func TestUnmarshalErrors(t *testing.T) {
	_, tooManyTracks := makeCatalog(t, maxCatalogTracks+1)

	for _, ca := range []struct {
		name    string
		enc     []byte
		wantErr string
	}{
		{"truncated JSON", []byte(`{"version":1`), "failed to parse catalog JSON: unexpected end of JSON input"},
		{"wrong field type", []byte(`{"tracks":true}`), "failed to parse catalog JSON: json: cannot unmarshal bool"},
		{"payload too large", []byte(strings.Repeat(" ", maxCatalogSize+1)), "catalog payload too large: 131073"},
		{"too many tracks", tooManyTracks, "too many catalog tracks: 51"},
		{
			"duplicate track name", []byte(`{"tracks":[{"name":"video"},{"name":"audio"},{"name":"video"}]}`),
			`duplicate catalog track name: "video"`,
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			var cat catalog.Catalog
			require.ErrorContains(t, cat.Unmarshal(ca.enc), ca.wantErr)
		})
	}
}
