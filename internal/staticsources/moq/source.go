// Package moq contains the MoQ static source.
package moq

import (
	"context"
	"fmt"
	"net/url"
	"sync"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/description"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/logger"
	protomoq "github.com/bluenviron/mediamtx/internal/protocols/moq"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/catalog"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/reorderer"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
	ptls "github.com/bluenviron/mediamtx/internal/protocols/tls"
	"github.com/bluenviron/mediamtx/internal/stream"
)

type parent interface {
	logger.Writer
	SetReady(req defs.PathSourceStaticSetReadyReq) defs.PathSourceStaticSetReadyRes
}

// Source is a MoQ static source.
type Source struct {
	ReadTimeout       conf.Duration
	WriteTimeout      conf.Duration
	UDPMaxPayloadSize uint64
	Parent            parent

	mutex        sync.RWMutex
	client       *protomoq.Client
	transport    string
	inboundBytes uint64
}

// Log implements logger.Writer.
func (s *Source) Log(level logger.Level, tags []string, format string, args ...any) {
	s.Parent.Log(level, append([]string{"MoQ source"}, tags...), format, args...)
}

func (s *Source) addInboundBytes(objects subgroup.Objects) {
	n := 0
	for _, obj := range objects {
		n += len(obj.Payload)
	}

	s.mutex.Lock()
	defer s.mutex.Unlock()

	s.inboundBytes += uint64(n)
}

// Info returns runtime information.
func (s *Source) Info() defs.StaticSourceInfo {
	s.mutex.RLock()
	defer s.mutex.RUnlock()

	if s.transport == "" {
		return defs.StaticSourceInfo{}
	}

	return defs.StaticSourceInfo{
		TypeSpecific: &defs.APIStaticSourceTypeSpecificMoQ{
			RemoteAddr:   s.client.RemoteAddr().String(),
			Transport:    s.transport,
			InboundBytes: s.inboundBytes,
		},
	}
}

// Run implements StaticSource.
func (s *Source) Run(params defs.StaticSourceRunParams) error {
	u, err := url.Parse(params.ResolvedSource)
	if err != nil {
		return err
	}

	transport := params.Conf.MoQTransport
	if transport == "" {
		transport = conf.MoQTransportQUIC
	}

	client := &protomoq.Client{
		URL:               u,
		Transport:         params.Conf.MoQTransport,
		TLSConfig:         ptls.MakeConfig(params.Conf.SourceFingerprint),
		ReadTimeout:       time.Duration(s.ReadTimeout),
		WriteTimeout:      time.Duration(s.WriteTimeout),
		Log:               s,
		UDPMaxPayloadSize: s.UDPMaxPayloadSize,
	}
	if err = client.Initialize(params.Context); err != nil {
		return err
	}
	defer client.Close()

	clientErr := make(chan error, 1)
	go func() {
		clientErr <- client.Wait()
	}()

	s.mutex.Lock()
	s.client = client
	s.transport = string(transport)
	s.mutex.Unlock()

	defer func() {
		s.mutex.Lock()
		s.client = nil
		s.transport = ""
		s.inboundBytes = 0
		s.mutex.Unlock()
	}()

	catalogObjs := make(chan subgroup.Objects, 1)
	err = client.Subscribe(
		params.Context, "catalog",
		func(_ property.Properties) (protomoq.OnSubGroupFunc, error) {
			return func(ctx context.Context, _ subgroup.Header, objs subgroup.Objects) error {
				s.addInboundBytes(objs)

				select {
				case catalogObjs <- objs:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}, nil
		})
	if err != nil {
		return err
	}

	var objs subgroup.Objects
	select {
	case objs = <-catalogObjs:
	case err = <-clientErr:
		return err
	case <-params.Context.Done():
		return nil
	}

	if len(objs) == 0 {
		return fmt.Errorf("received empty catalog")
	}

	var cat catalog.Catalog
	err = cat.Unmarshal(objs[0].Payload)
	if err != nil {
		return err
	}

	var subStream *stream.SubStream
	medias, setupTracks, err := protomoq.ToStream(&cat, &subStream)
	if err != nil {
		return err
	}

	res := s.Parent.SetReady(defs.PathSourceStaticSetReadyReq{
		Desc:          &description.Session{Medias: medias},
		UseRTPPackets: false,
		ReplaceNTP:    !params.Conf.UseAbsoluteTimestamp,
	})
	if res.Err != nil {
		return res.Err
	}
	subStream = res.SubStream

	orchestrator := &reorderer.Orchestrator{Parent: s}
	orchestrator.Initialize()

	for _, track := range cat.Tracks {
		setupTrack := setupTracks[track.Name]

		err = client.Subscribe(
			params.Context, track.Name,
			func(trackProps property.Properties) (protomoq.OnSubGroupFunc, error) {
				writer, err2 := setupTrack(trackProps)
				if err2 != nil {
					return nil, err2
				}

				track := &inboundTrack{
					onSubGroup:      writer,
					orchestrator:    orchestrator,
					addInboundBytes: s.addInboundBytes,
				}
				track.initialize()

				return track.push, nil
			})
		if err != nil {
			return err
		}
	}

	for {
		select {
		case err = <-clientErr:
			return err

		case <-params.ReloadConf:

		case <-params.Context.Done():
			return nil
		}
	}
}

// APISourceDescribe implements StaticSource.
func (*Source) APISourceDescribe() *defs.APIPathSource {
	return &defs.APIPathSource{
		Type: defs.APIPathSourceTypeMoQSource,
		ID:   "",
	}
}
