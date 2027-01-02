package logger

// Writer is an object that provides a log method.
type Writer interface {
	Log(level Level, tags []string, format string, args ...any)
}

// InlineWriter is a Writer that can be created inline.
type InlineWriter struct {
	Parent Writer
	Tag    string
}

// Log implements Writer.
func (w *InlineWriter) Log(level Level, tags []string, format string, args ...any) {
	w.Parent.Log(level, append([]string{w.Tag}, tags...), format, args...)
}
