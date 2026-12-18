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

	v, ok = version.Parse("moq-30")
	require.False(t, ok)
	require.Zero(t, v)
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
