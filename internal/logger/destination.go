package logger

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"

	"github.com/gookit/color"
)

// https://golang.org/src/log/log.go#L78
func itoa(i int, wid int) []byte {
	// Assemble decimal in reverse order.
	var b [20]byte
	bp := len(b) - 1
	for i >= 10 || wid > 1 {
		wid--
		q := i / 10
		b[bp] = byte('0' + i - q*10)
		bp--
		i = q
	}
	// i < 10
	b[bp] = byte('0' + i)
	return b[bp:]
}

func writePlainTime(buf *bytes.Buffer, t time.Time, useColor bool) {
	var intbuf bytes.Buffer

	// date
	year, month, day := t.Date()
	intbuf.Write(itoa(year, 4))
	intbuf.WriteByte('/')
	intbuf.Write(itoa(int(month), 2))
	intbuf.WriteByte('/')
	intbuf.Write(itoa(day, 2))
	intbuf.WriteByte(' ')

	// time
	hour, minute, sec := t.Clock()
	intbuf.Write(itoa(hour, 2))
	intbuf.WriteByte(':')
	intbuf.Write(itoa(minute, 2))
	intbuf.WriteByte(':')
	intbuf.Write(itoa(sec, 2))
	intbuf.WriteByte(' ')

	if useColor {
		buf.WriteString(color.RenderString(color.Gray.Code(), intbuf.String()))
	} else {
		buf.WriteString(intbuf.String())
	}
}

func levelString(level Level, useColor bool) string {
	switch level {
	case Debug:
		if useColor {
			return color.RenderString(color.Debug.Code(), "DEB")
		}
		return "DEB"

	case Info:
		if useColor {
			return color.RenderString(color.Green.Code(), "INF")
		}
		return "INF"

	case Warn:
		if useColor {
			return color.RenderString(color.Warn.Code(), "WAR")
		}
		return "WAR"

	case Error:
		if useColor {
			return color.RenderString(color.Error.Code(), "ERR")
		}
		return "ERR"
	}

	return ""
}

func writePlainMessage(buf *bytes.Buffer, tags []string, format string, args ...any) {
	for _, tag := range tags {
		buf.WriteByte('[')
		buf.WriteString(tag)
		buf.WriteString("] ")
	}
	fmt.Fprintf(buf, format, args...)
}

func writeEntry(buf *bytes.Buffer, t time.Time, level Level, tags []string, entryFmt entryFormat, useColor bool,
	format string, args ...any,
) {
	if entryFmt == entryFormatPlain {
		writePlainTime(buf, t, useColor)
		buf.WriteString(levelString(level, useColor))
		buf.WriteByte(' ')
		writePlainMessage(buf, tags, format, args...)
		buf.WriteByte('\n')
		return
	}

	var message string
	if entryFmt == entryFormatStructuredSeparateTags {
		if tags == nil {
			tags = []string{}
		}
		message = fmt.Sprintf(format, args...)
	} else {
		var msg bytes.Buffer
		writePlainMessage(&msg, tags, format, args...)
		message = msg.String()
		tags = nil
	}

	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(struct {
		Timestamp string   `json:"timestamp"`
		Level     string   `json:"level"`
		Tags      []string `json:"tags,omitzero"`
		Message   string   `json:"message"`
	}{
		Timestamp: t.Format(time.RFC3339Nano),
		Level:     levelString(level, false),
		Tags:      tags,
		Message:   message,
	})
}

type entryFormat int

const (
	entryFormatPlain entryFormat = iota
	entryFormatStructured
	entryFormatStructuredSeparateTags
)

// Destination is a log destination.
type Destination int

const (
	// DestinationStdout writes logs to the standard output.
	DestinationStdout Destination = iota

	// DestinationFile writes logs to a file.
	DestinationFile

	// DestinationSyslog writes logs to the system logger.
	DestinationSyslog
)

type destination interface {
	log(time.Time, Level, []string, string, ...any)
	close()
}
