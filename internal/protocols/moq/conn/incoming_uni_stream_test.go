package conn

import (
	"bufio"
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

func TestIsSubGroupDraft16(t *testing.T) {
	encoded := []byte{0x40, 0x30, 0x40, 0x40, 0x00}
	s := IncomingUniStream{reader: bufio.NewReader(bytes.NewReader(encoded)), conn: &Conn{Version: version.Draft16}}
	isSubGroup, err := s.IsSubGroup()
	require.NoError(t, err)
	require.True(t, isSubGroup)
	header, err := s.ReadSubGroupHeader()
	require.NoError(t, err)
	require.Equal(t, uint64(64), header.TrackAlias)
}
