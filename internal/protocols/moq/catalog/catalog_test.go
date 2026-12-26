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

	cat := catalog.Catalog{Version: "draft-02", Tracks: make([]catalog.Track, trackCount)}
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
				"version": "draft-02",
				"tracks": [
					{
						"name": "video", "packaging": "loc", "isLive": true,
						"namespace": "test", "role": "video", "codec": "avc3.640028", "bitrate": 1500000,
						"width": 1920, "height": 1080, "framerate": 29.97, "initRef": "video-config"
					},
					{
						"name": "audio", "packaging": "loc", "isLive": true,
						"role": "audio", "codec": "opus", "bitrate": 32000, "samplerate": 48000, "channelConfig": "2"
					}
				],
				"initDataList": [{"id": "video-config", "type": "inline", "data": "AQID"}]
			}`),
			dec: catalog.Catalog{
				Version: "draft-02",
				Tracks: []catalog.Track{
					{
						Name: "video", Packaging: "loc", IsLive: true,
						Namespace: "test", Role: "video", Codec: "avc3.640028", Bitrate: 1500000,
						Width: 1920, Height: 1080, Framerate: 29.97, InitRef: "video-config",
					},
					{
						Name: "audio", Packaging: "loc", IsLive: true,
						Role: "audio", Codec: "opus", Bitrate: 32000, Samplerate: 48000, ChannelConfig: "2",
					},
				},
				InitDataList: []catalog.InitData{{ID: "video-config", Type: "inline", Data: "AQID"}},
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

			enc, err := json.Marshal(cat)
			require.NoError(t, err)
			require.JSONEq(t, string(ca.enc), string(enc))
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
		{"truncated JSON", []byte(`{"version":"draft-02"`), "failed to parse catalog JSON: unexpected end of JSON input"},
		{
			"legacy version", []byte(`{"version":1,"tracks":[]}`),
			"failed to parse catalog JSON: json: cannot unmarshal number",
		},
		{"unsupported version", []byte(`{"version":"draft-03","tracks":true}`), `unsupported catalog version: "draft-03"`},
		{"missing version", []byte(`{"tracks":[]}`), `unsupported catalog version: ""`},
		{"missing tracks", []byte(`{"version":"draft-02"}`), "catalog tracks are required"},
		{
			"wrong field type", []byte(`{"version":"draft-02","tracks":true}`),
			"failed to parse catalog JSON: json: cannot unmarshal bool",
		},
		{
			"numeric channel configuration", []byte(`{"version":"draft-02","tracks":[{"name":"audio","channelConfig":2}]}`),
			"failed to parse catalog JSON: json: cannot unmarshal number",
		},
		{"payload too large", []byte(strings.Repeat(" ", maxCatalogSize+1)), "catalog payload too large: 131073"},
		{"too many tracks", tooManyTracks, "too many catalog tracks: 51"},
		{"empty track name", []byte(`{"version":"draft-02","tracks":[{}]}`), "catalog track name is required"},
		{
			"duplicate track name",
			[]byte(`{"version":"draft-02","tracks":[{"name":"video"},{"name":"audio"},{"name":"video"}]}`),
			`duplicate catalog track name: "video"`,
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			var cat catalog.Catalog
			require.ErrorContains(t, cat.Unmarshal(ca.enc), ca.wantErr)
		})
	}
}
