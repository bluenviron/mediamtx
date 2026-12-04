package moq

import (
	"github.com/bluenviron/mediamtx/internal/protocols/moq/reorderer"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
)

type inboundTrack struct {
	onSubGroup      func(h subgroup.Header, objs subgroup.Objects) error
	orchestrator    *reorderer.Orchestrator
	addInboundBytes func(objects subgroup.Objects)

	reorderer *reorderer.Reorderer
}

func (t *inboundTrack) initialize() {
	t.reorderer = &reorderer.Reorderer{
		Parent: t.orchestrator,
	}
	t.reorderer.Initialize()
}

func (t *inboundTrack) push(h subgroup.Header, objs subgroup.Objects) error {
	t.addInboundBytes(objs)

	return t.reorderer.Push(h, objs, t.onSubGroup)
}
