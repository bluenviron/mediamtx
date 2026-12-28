package recorder

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/test"
)

func TestFormatMPEGTSSegmentCollision(t *testing.T) {
	dir := t.TempDir()

	newSegment := func() *formatMPEGTSSegment {
		s := &formatMPEGTSSegment{
			pathFormat2:       filepath.Join(dir, "%s.ts"),
			location:          time.UTC,
			flush:             func() error { return nil },
			onSegmentCreate:   func(string) {},
			onSegmentComplete: func(string, time.Duration) {},
			startNTP:          time.Unix(1700000000, 0),
			log:               test.Logger(func(logger.Level, string, ...any) {}),
		}
		s.initialize()
		return s
	}

	s1 := newSegment()
	_, err := s1.Write([]byte("first"))
	require.NoError(t, err)
	require.NoError(t, s1.close())

	s2 := newSegment()
	_, err = s2.Write([]byte("second"))
	require.ErrorIs(t, err, os.ErrExist)

	data, err := os.ReadFile(filepath.Join(dir, "1700000000.ts"))
	require.NoError(t, err)
	require.Equal(t, []byte("first"), data)
}
