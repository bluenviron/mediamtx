// Package rpicamera contains the Raspberry Pi Camera static source.
package rpicamera

import (
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/logger"
)

type parent interface {
	logger.Writer
	SetReady(req defs.PathSourceStaticSetReadyReq) defs.PathSourceStaticSetReadyRes
	AddReader(req defs.PathAddReaderReq) (*defs.PathAddReaderRes, error)
}

// Source is a Raspberry Pi Camera static source.
type Source struct {
	UDPMaxPayloadSize uint64
	RTSPEncryption    conf.Encryption
	LogLevel          conf.LogLevel
	Parent            parent
}

// Log implements logger.Writer.
func (s *Source) Log(level logger.Level, tags []string, format string, args ...any) {
	s.Parent.Log(level, append([]string{"RPI Camera source"}, tags...), format, args...)
}

// Info returns runtime information.
func (*Source) Info() defs.StaticSourceInfo {
	return defs.StaticSourceInfo{}
}

// APISourceDescribe implements StaticSource.
func (*Source) APISourceDescribe() *defs.APIPathSource {
	return &defs.APIPathSource{
		Type: defs.APIPathSourceTypeRPICameraSource,
		ID:   "",
	}
}
