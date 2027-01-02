package reorderer

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
)

type nopLogger struct{}

func (nopLogger) Log(logger.Level, []string, string, ...any) {}

func newTestReorderer(maxPendingSubGroups int, maxPendingBytes int) *Reorderer {
	o := &Orchestrator{Parent: nopLogger{}, maxPendingBytes: maxPendingBytes}
	o.Initialize()

	r := &Reorderer{Parent: o, maxPendingSubGroups: maxPendingSubGroups}
	r.Initialize()

	return r
}

func makeSG(groupID uint64) pendingSubGroup {
	return pendingSubGroup{
		header: subgroup.Header{GroupID: groupID},
	}
}

func makeSGWithPayload(groupID uint64, size int) pendingSubGroup {
	return pendingSubGroup{
		header: subgroup.Header{GroupID: groupID},
		objects: subgroup.Objects{{
			Payload: make([]byte, size),
		}},
	}
}

func push(r *Reorderer, sg pendingSubGroup) ([]pendingSubGroup, error) {
	var out []pendingSubGroup

	err := r.Push(sg.header, sg.objects, func(h subgroup.Header, objs subgroup.Objects) error {
		out = append(out, pendingSubGroup{header: h, objects: objs})
		return nil
	})

	return out, err
}

func TestReordererFirstPush(t *testing.T) {
	r := newTestReorderer(5, 100000)

	sg0 := makeSG(0)
	out, err := push(r, sg0)
	require.NoError(t, err)
	require.Equal(t, []pendingSubGroup{sg0}, out)
}

func TestReordererInOrder(t *testing.T) {
	r := newTestReorderer(5, 100000)

	sg0 := makeSG(0)
	out, err := push(r, sg0)
	require.NoError(t, err)
	require.Equal(t, []pendingSubGroup{sg0}, out)

	sg1 := makeSG(1)
	out, err = push(r, sg1)
	require.NoError(t, err)
	require.Equal(t, []pendingSubGroup{sg1}, out)

	sg2 := makeSG(2)
	out, err = push(r, sg2)
	require.NoError(t, err)
	require.Equal(t, []pendingSubGroup{sg2}, out)
}

func TestReordererStale(t *testing.T) {
	r := newTestReorderer(5, 100000)

	sg5 := makeSG(5)
	out, err := push(r, sg5)
	require.NoError(t, err)
	require.Equal(t, []pendingSubGroup{sg5}, out)

	// same GroupID again
	out, err = push(r, makeSG(5))
	require.NoError(t, err)
	require.Nil(t, out)

	// older GroupID
	out, err = push(r, makeSG(3))
	require.NoError(t, err)
	require.Nil(t, out)
}

func TestReordererOutOfOrderPending(t *testing.T) {
	r := newTestReorderer(5, 100000)

	sg0 := makeSG(0)
	out, err := push(r, sg0)
	require.NoError(t, err)
	require.Equal(t, []pendingSubGroup{sg0}, out)

	// sg2 arrives before sg1; held in pending
	out, err = push(r, makeSG(2))
	require.NoError(t, err)
	require.Nil(t, out)
}

func TestReordererOutOfOrderFilled(t *testing.T) {
	r := newTestReorderer(5, 100000)

	sg0 := makeSG(0)
	out, err := push(r, sg0)
	require.NoError(t, err)
	require.Equal(t, []pendingSubGroup{sg0}, out)

	// sg2 arrives out of order, held in pending
	sg2 := makeSG(2)
	out, err = push(r, sg2)
	require.NoError(t, err)
	require.Nil(t, out)

	// sg1 (the missing piece) arrives; gap is now filled; sg1 and the
	// already-pending sg2 are both returned together
	sg1 := makeSG(1)
	out, err = push(r, sg1)
	require.NoError(t, err)
	require.Equal(t, []pendingSubGroup{sg1, sg2}, out)
}

func TestReordererDrainAfterFill(t *testing.T) { //nolint:dupl
	r := newTestReorderer(5, 100000)

	sg0 := makeSG(0)
	out, err := push(r, sg0)
	require.NoError(t, err)
	require.Equal(t, []pendingSubGroup{sg0}, out)

	// sg2 and sg3 arrive before sg1
	sg2 := makeSG(2)
	out, err = push(r, sg2)
	require.NoError(t, err)
	require.Nil(t, out)

	sg3 := makeSG(3)
	out, err = push(r, sg3)
	require.NoError(t, err)
	require.Nil(t, out)

	// sg1 arrives; fills the gap; sg1, sg2, and sg3 are all returned together
	sg1 := makeSG(1)
	out, err = push(r, sg1)
	require.NoError(t, err)
	require.Equal(t, []pendingSubGroup{sg1, sg2, sg3}, out)
}

func TestReorderermaxPendingSubGroups(t *testing.T) { //nolint:dupl
	r := newTestReorderer(2, 100000)

	sg0 := makeSG(0)
	out, err := push(r, sg0)
	require.NoError(t, err)
	require.Equal(t, []pendingSubGroup{sg0}, out)

	// first out-of-order item (pending=1, not over limit)
	sg2 := makeSG(2)
	out, err = push(r, sg2)
	require.NoError(t, err)
	require.Nil(t, out)

	// second out-of-order item (pending=2, not over limit)
	sg4 := makeSG(4)
	out, err = push(r, sg4)
	require.NoError(t, err)
	require.Nil(t, out)

	// third out-of-order item pushes pending to 3, which exceeds maxPendingSubGroups=2;
	// all available items are flushed in order, skipping the missing ones (1, 3)
	sg5 := makeSG(5)
	out, err = push(r, sg5)
	require.NoError(t, err)
	require.Equal(t, []pendingSubGroup{sg2, sg4, sg5}, out)
}

func TestReorderermaxPendingBytes(t *testing.T) {
	r := newTestReorderer(10, 100)

	sg0 := makeSG(0)
	out, err := push(r, sg0)
	require.NoError(t, err)
	require.Equal(t, []pendingSubGroup{sg0}, out)

	sg2 := makeSGWithPayload(2, 60)
	out, err = push(r, sg2)
	require.NoError(t, err)
	require.Nil(t, out)

	sg4 := makeSGWithPayload(4, 60)
	out, err = push(r, sg4)
	require.NoError(t, err)
	require.Equal(t, []pendingSubGroup{sg2, sg4}, out)
}
