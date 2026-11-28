package core_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAPIConfigPathsLegacyCredentialsToggle(t *testing.T) {
	_, hc := newConfigAPI(t, "paths:\n  cam:\n")
	hc.Timeout = 10 * time.Second

	configAPIRequest(t, hc, http.MethodPatch, "paths/patch/cam",
		map[string]any{"readUser": "user", "readPass": "pass"}, http.StatusOK)

	got := configAPIRequest(t, hc, http.MethodGet, "paths/get/cam", nil, http.StatusOK)
	require.Equal(t, "user", got["readUser"])

	configAPIRequest(t, hc, http.MethodPost, "paths/replace/cam", map[string]any{}, http.StatusOK)

	got = configAPIRequest(t, hc, http.MethodGet, "paths/get/cam", nil, http.StatusOK)
	require.Nil(t, got["readUser"])
}
