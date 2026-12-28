package main

import (
	"testing"

	"github.com/goccy/go-yaml/parser"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/defs"
)

func TestControlAPIPaths(t *testing.T) {
	const prefix = defs.ControlAPIPrefix
	for _, route := range []string{prefix + "/gb28181/open", "/api/v1/gb28181/open", prefix + "0/stats", "/stats"} {
		t.Run(route, func(t *testing.T) {
			doc := "paths:\n  " + prefix + "/info: {}\n  " + route + ": {}\n"
			file, err := parser.ParseBytes([]byte(doc), 0)
			require.NoError(t, err)
			err = checkControlAPIPaths(file)
			if route == prefix+"/gb28181/open" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, route)
			}
		})
	}
}
