package version_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

func TestParse(t *testing.T) {
	v, ok := version.Parse("moqt-19")
	require.True(t, ok)
	require.Equal(t, version.Draft19, v)

	v, ok = version.Parse("moqt-23")
	require.True(t, ok)
	require.Equal(t, version.Draft23, v)

	for _, invalid := range []string{"moq-30", "moqt-24"} {
		v, ok = version.Parse(invalid)
		require.False(t, ok)
		require.Zero(t, v)
	}
}

func TestOldestSupportedVersion(t *testing.T) {
	oldest := version.Draft17
	previous := (oldest - 1).String()
	require.Contains(t, version.ListAsString, oldest.String())
	require.NotContains(t, version.ListAsString, previous)

	v, ok := version.Parse(oldest.String())
	require.True(t, ok)
	require.Equal(t, oldest, v)

	_, ok = version.Parse(previous)
	require.False(t, ok)
}

func TestPreference(t *testing.T) {
	require.Equal(t, []string{
		"moqt-23", "moqt-22", "moqt-21", "moqt-20", "moqt-19", "moqt-18", "moqt-17",
	}, version.ListAsString)
}
