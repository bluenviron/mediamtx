package test

import (
	"context"

	"github.com/bluenviron/mediamtx/internal/logger"
)

type nilLogger struct{}

func (nilLogger) Log(_ logger.Level, _ []string, _ string, _ ...any) {
}

func (nilLogger) OnFatalError(context.Context, error) {
}

// NilLogger is a logger to /dev/null
var NilLogger = &nilLogger{}

type testLogger struct {
	cb func(level logger.Level, tags []string, format string, args ...any)
}

func (l *testLogger) Log(level logger.Level, tags []string, format string, args ...any) {
	l.cb(level, tags, format, args...)
}

// Logger returns a dummy logger.
func Logger(cb func(logger.Level, []string, string, ...any)) logger.Writer {
	return &testLogger{cb: cb}
}
