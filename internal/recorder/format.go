package recorder

import "os"

type format interface {
	initialize() bool
	close()
}

// createSegmentFile creates a new segment file and fails if a file with the
// same name already exists, so that a completed recording is never truncated.
func createSegmentFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
}
