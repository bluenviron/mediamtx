package logger

import (
	"bytes"
	"os"
	"time"
)

type destinationFile struct {
	entryFmt entryFormat
	file     *os.File
	buf      bytes.Buffer
}

func newDestinationFile(entryFmt entryFormat, filePath string) (destination, error) {
	f, err := os.OpenFile(filePath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}

	return &destinationFile{
		entryFmt: entryFmt,
		file:     f,
	}, nil
}

func (d *destinationFile) log(t time.Time, level Level, tags []string, format string, args ...any) {
	d.buf.Reset()
	writeEntry(&d.buf, t, level, tags, d.entryFmt, false, format, args...)
	d.file.Write(d.buf.Bytes()) //nolint:errcheck
}

func (d *destinationFile) close() {
	d.file.Close()
}
