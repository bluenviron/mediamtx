package reorderer_test

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/reorderer"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
)

func TestOrchestratorDeliveryPerTrack(t *testing.T) {
	o := &reorderer.Orchestrator{}
	o.Initialize()
	firstTrack := &reorderer.Reorderer{Parent: o}
	firstTrack.Initialize()
	otherTrack := &reorderer.Reorderer{Parent: o}
	otherTrack.Initialize()

	firstEntered := make(chan struct{})
	firstRelease := make(chan struct{})
	releaseFirst := sync.OnceFunc(func() { close(firstRelease) })
	defer releaseFirst()

	objects := subgroup.Objects{{Payload: []byte{1}}}
	firstDone := make(chan error, 1)
	delivered := make(chan uint64, 2)
	go func() {
		firstDone <- firstTrack.Push(subgroup.Header{GroupID: 0}, objects, func(h subgroup.Header, _ subgroup.Objects) error {
			close(firstEntered)
			<-firstRelease
			delivered <- h.GroupID
			return nil
		})
	}()
	<-firstEntered

	secondPushing := make(chan struct{})
	secondEntered := make(chan struct{})
	secondDone := make(chan error, 1)
	go func() {
		close(secondPushing)
		secondDone <- firstTrack.Push(subgroup.Header{GroupID: 1}, objects,
			func(h subgroup.Header, _ subgroup.Objects) error {
				close(secondEntered)
				delivered <- h.GroupID
				return nil
			})
	}()
	<-secondPushing

	// Blocking delivery on the first track must not block a different track.
	otherDone := make(chan error, 1)
	go func() {
		otherDone <- otherTrack.Push(subgroup.Header{GroupID: 0}, objects,
			func(subgroup.Header, subgroup.Objects) error {
				return nil
			})
	}()
	select {
	case err := <-otherDone:
		require.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("delivery on a different track is blocked")
	}

	select {
	case <-secondEntered:
		t.Fatal("callbacks on the same track overlap")
	case <-time.After(100 * time.Millisecond):
	}

	releaseFirst()
	require.NoError(t, <-firstDone)
	require.NoError(t, <-secondDone)
	require.Equal(t, uint64(0), <-delivered)
	require.Equal(t, uint64(1), <-delivered)
}
