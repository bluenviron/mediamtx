package logger

import (
	"bytes"
	"io"
	"os"
	"time"

	"golang.org/x/term"
)

type destinationStdout struct {
	entryFmt entryFormat
	stdout   io.Writer
	useColor bool
	buf      bytes.Buffer
}

func newDestionationStdout(entryFmt entryFormat, stdout io.Writer) destination {
	return &destinationStdout{
		entryFmt: entryFmt,
		stdout:   stdout,
		useColor: term.IsTerminal(int(os.Stdout.Fd())),
	}
}

func (d *destinationStdout) log(t time.Time, level Level, tags []string, format string, args ...any) {
	d.buf.Reset()
	writeEntry(&d.buf, t, level, tags, d.entryFmt, d.useColor, format, args...)
	d.stdout.Write(d.buf.Bytes()) //nolint:errcheck
}

func (d *destinationStdout) close() {
}
