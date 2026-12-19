package moq

import (
	"github.com/bluenviron/mediamtx/internal/protocols/moq"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/reorderer"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
)

type inboundTrack struct {
	writeObjects moq.ToStreamWriteObjectsFunc
	orchestrator *reorderer.Orchestrator

	reorderer *reorderer.Reorderer
}

func (t *inboundTrack) initialize() {
	t.reorderer = &reorderer.Reorderer{
		Parent: t.orchestrator,
	}
	t.reorderer.Initialize()
}

func (t *inboundTrack) push(h subgroup.Header, objs subgroup.Objects) error {
	return t.reorderer.Push(h, objs, func(_ subgroup.Header, objs subgroup.Objects) error {
		return t.writeObjects(objs)
	})
}
