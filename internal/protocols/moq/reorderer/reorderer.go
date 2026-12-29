// Package reorderer contains a subgroup reorderer.
package reorderer

import (
	"slices"
	"sync"

	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
)

const (
	maxPendingSubGroups = 50
)

type pendingSubGroup struct {
	header  subgroup.Header
	objects subgroup.Objects
}

func (p pendingSubGroup) payloadSize() int {
	n := 0
	for _, obj := range p.objects {
		n += len(obj.Payload)
	}
	return n
}

// Reorderer is a subgroup reorderer.
type Reorderer struct {
	Parent *Orchestrator

	maxPendingSubGroups int

	initialized bool
	mu          sync.Mutex
	curGroupID  uint64
	pending     map[uint64]pendingSubGroup
}

// Initialize initializes the reorderer.
func (r *Reorderer) Initialize() {
	if r.maxPendingSubGroups == 0 {
		r.maxPendingSubGroups = maxPendingSubGroups
	}

	r.pending = make(map[uint64]pendingSubGroup)
}

// Push pushes a subgroup and delivers ready subgroups in order.
// Calls to onReady are serialized per Reorderer. onReady must not call Push on it.
func (r *Reorderer) Push(
	h subgroup.Header,
	objs subgroup.Objects,
	onReady func(subgroup.Header, subgroup.Objects) error,
) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	ready := r.push(pendingSubGroup{header: h, objects: objs})

	for _, sg := range ready {
		err := onReady(sg.header, sg.objects)
		if err != nil {
			return err
		}
	}

	return nil
}

func (r *Reorderer) push(sg pendingSubGroup) []pendingSubGroup {
	groupID := sg.header.GroupID

	if !r.initialized {
		r.initialized = true
		r.curGroupID = groupID
		return []pendingSubGroup{sg}
	}

	switch {
	case groupID <= r.curGroupID:
		r.Parent.Parent.Log(logger.Warn, nil, "skipping out-of-order subgroup")

	case groupID == r.curGroupID+1 && len(r.pending) == 0:
		r.curGroupID = groupID
		return []pendingSubGroup{sg}

	default:
		if prev, ok := r.pending[groupID]; ok {
			r.Parent.removePendingBytes(prev.payloadSize())
		}
		r.pending[groupID] = sg
		withinLimit := r.Parent.addPendingBytes(sg.payloadSize())

		diff := groupID - r.curGroupID

		var countInRange uint64
		for id := range r.pending {
			if id <= groupID {
				countInRange++
			}
		}

		switch {
		case countInRange == diff:
			return r.flushUpTo(groupID)

		case len(r.pending) > r.maxPendingSubGroups:
			r.Parent.Parent.Log(logger.Warn, nil, "too many reordered subgroups, flushing")
			return r.flushUpTo(groupID)

		case !withinLimit:
			r.Parent.Parent.Log(logger.Warn, nil, "too many reordered bytes, flushing")
			return r.flushUpTo(groupID)
		}
	}

	return nil
}

func (r *Reorderer) flushUpTo(maxGroupID uint64) []pendingSubGroup {
	ids := make([]uint64, 0, len(r.pending))
	for id := range r.pending {
		if id > r.curGroupID && id <= maxGroupID {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)

	out := make([]pendingSubGroup, 0, len(ids))
	for _, id := range ids {
		out = append(out, r.pending[id])
		r.Parent.removePendingBytes(r.pending[id].payloadSize())
		delete(r.pending, id)
	}

	r.curGroupID = maxGroupID

	for {
		next, ok := r.pending[r.curGroupID+1]
		if !ok {
			break
		}
		out = append(out, next)
		r.Parent.removePendingBytes(next.payloadSize())
		delete(r.pending, r.curGroupID+1)
		r.curGroupID++
	}

	return out
}
