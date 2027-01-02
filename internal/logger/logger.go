// Package logger contains a logger implementation.
package logger

import (
	"io"
	"os"
	"sync"
	"time"
)

// Logger is a log handler.
type Logger struct {
	Level                  Level
	Destinations           []Destination
	Structured             bool
	StructuredSeparateTags bool
	File                   string
	SysLogPrefix           string

	// for tests only
	TimeNow func() time.Time
	Stdout  io.Writer

	instance *instance
	mutex    sync.Mutex
}

// Initialize initializes Logger.
func (l *Logger) Initialize() error {
	if l.TimeNow == nil {
		l.TimeNow = time.Now
	}
	if l.Stdout == nil {
		l.Stdout = os.Stdout
	}

	return l.createInstance()
}

func (l *Logger) createInstance() error {
	i := &instance{
		Level:                  l.Level,
		Destinations:           l.Destinations,
		Structured:             l.Structured,
		StructuredSeparateTags: l.StructuredSeparateTags,
		File:                   l.File,
		SysLogPrefix:           l.SysLogPrefix,
		Stdout:                 l.Stdout,
	}
	err := i.initialize()
	if err != nil {
		return err
	}

	l.instance = i
	return nil
}

// Reload applies the current values of the configuration fields.
func (l *Logger) Reload() error {
	l.mutex.Lock()
	defer l.mutex.Unlock()

	old := l.instance
	l.closeInstance()

	err := l.createInstance()
	if err != nil {
		// restore the previous instance
		l.Level = old.Level
		l.Destinations = old.Destinations
		l.Structured = old.Structured
		l.StructuredSeparateTags = old.StructuredSeparateTags
		l.File = old.File
		l.SysLogPrefix = old.SysLogPrefix
		l.createInstance() //nolint:errcheck
		return err
	}

	return nil
}

func (l *Logger) closeInstance() {
	l.instance.close()
	l.instance = nil
}

// Close closes a log handler.
func (l *Logger) Close() {
	l.mutex.Lock()
	defer l.mutex.Unlock()

	l.closeInstance()
}

// Log writes a log entry.
func (l *Logger) Log(level Level, tags []string, format string, args ...any) {
	l.mutex.Lock()
	defer l.mutex.Unlock()

	l.instance.log(l.TimeNow(), level, tags, format, args...)
}
