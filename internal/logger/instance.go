package logger

import (
	"io"
	"time"
)

type instance struct {
	Level                  Level
	Destinations           []Destination
	Structured             bool
	StructuredSeparateTags bool
	File                   string
	SysLogPrefix           string
	Stdout                 io.Writer

	dests []destination
}

func (i *instance) initialize() error {
	entryFmt := entryFormatPlain
	if i.Structured {
		entryFmt = entryFormatStructured
		if i.StructuredSeparateTags {
			entryFmt = entryFormatStructuredSeparateTags
		}
	}

	for _, destType := range i.Destinations {
		switch destType {
		case DestinationStdout:
			i.dests = append(i.dests, newDestionationStdout(entryFmt, i.Stdout))

		case DestinationFile:
			dest, err := newDestinationFile(entryFmt, i.File)
			if err != nil {
				i.close()
				return err
			}
			i.dests = append(i.dests, dest)

		case DestinationSyslog:
			dest, err := newDestinationSyslog(i.SysLogPrefix)
			if err != nil {
				i.close()
				return err
			}
			i.dests = append(i.dests, dest)
		}
	}

	return nil
}

func (i *instance) close() {
	for _, dest := range i.dests {
		dest.close()
	}
	i.dests = nil
}

func (i *instance) log(t time.Time, level Level, tags []string, format string, args ...any) {
	if level < i.Level {
		return
	}

	for _, dest := range i.dests {
		dest.log(t, level, tags, format, args...)
	}
}
