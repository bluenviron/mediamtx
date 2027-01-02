package asc

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
)

func TestStoreReplaceWatchClear(t *testing.T) {
	store := &Store{}
	destA := conf.ForwardDest{ASCURL: "https://example.com/asc"}
	destB := conf.ForwardDest{ASCURL: "https://example.com/asc", ASCKey: "key-b"}

	// Initially missing; watcher channel must remain open until ReplacePath
	entry, ok, waitCh, cancel := store.Watch("live", destA)
	require.False(t, ok)
	require.Empty(t, entry.URL)

	select {
	case <-waitCh:
		t.Fatal("waitCh should not be closed yet")
	default:
	}

	store.ReplacePath("live", map[conf.ForwardDest]ResolvedDest{
		destA: {URL: "rtmps://edge/app#tokenA", ConfigID: "cfg-a"},
		destB: {URL: "rtmps://edge/app#tokenB", ConfigID: "cfg-b"},
	}, time.Minute)

	select {
	case <-waitCh:
	case <-time.After(time.Second):
		t.Fatal("waitCh was not notified on ReplacePath")
	}
	cancel()

	entryA, okA, waitChA, cancelA := store.Watch("live", destA)
	require.True(t, okA)
	require.Equal(t, "rtmps://edge/app#tokenA", entryA.URL)
	require.Equal(t, "cfg-a", entryA.ConfigID)
	require.Equal(t, uint64(1), entryA.Generation)

	entryB, okB, waitChB, cancelB := store.Watch("live", destB)
	require.True(t, okB)
	require.Equal(t, "rtmps://edge/app#tokenB", entryB.URL)

	// Second ReplacePath omitting destB must remove destB and wake both watchers
	store.ReplacePath("live", map[conf.ForwardDest]ResolvedDest{
		destA: {URL: "rtmps://edge/app#tokenA2", ConfigID: "cfg-a2"},
	}, time.Minute)

	<-waitChA
	<-waitChB
	cancelA()
	cancelB()

	entryA2, okA2, _, cancelA2 := store.Watch("live", destA)
	defer cancelA2()
	require.True(t, okA2)
	require.Equal(t, "rtmps://edge/app#tokenA2", entryA2.URL)
	require.Equal(t, uint64(2), entryA2.Generation)

	_, okB2, _, cancelB2 := store.Watch("live", destB)
	defer cancelB2()
	require.False(t, okB2)

	// ClearPath wakes waiters and removes entries for the target path only
	store.ReplacePath("other", map[conf.ForwardDest]ResolvedDest{
		destA: {URL: "rtmps://edge/app#otherToken", ConfigID: "cfg-other"},
	}, time.Minute)
	store.ClearPath("live")

	_, okAfterClear, _, cancelAfterClear := store.Watch("live", destA)
	defer cancelAfterClear()
	require.False(t, okAfterClear)

	otherEntry, okOther, _, cancelOther := store.Watch("other", destA)
	defer cancelOther()
	require.True(t, okOther)
	require.Equal(t, "rtmps://edge/app#otherToken", otherEntry.URL)

	store.ClearAll()
	_, okOther2, _, cancelOther2 := store.Watch("other", destA)
	defer cancelOther2()
	require.False(t, okOther2)
}

func TestStoreExpiryAndWaiterCleanup(t *testing.T) {
	store := &Store{}
	dest := conf.ForwardDest{ASCURL: "https://example.com/asc"}

	store.ReplacePath("live", map[conf.ForwardDest]ResolvedDest{
		dest: {URL: "rtmps://edge/app#shortLived", ConfigID: "cfg-short"},
	}, 20*time.Millisecond)

	time.Sleep(40 * time.Millisecond)

	// ReplacePath on another path prunes expired entries from the store
	store.ReplacePath("other", map[conf.ForwardDest]ResolvedDest{
		dest: {URL: "rtmps://edge/app#fresh", ConfigID: "cfg-fresh"},
	}, time.Minute)

	_, ok, _, cancel := store.Watch("live", dest)
	require.False(t, ok)
	cancel()

	// ClearPath on a brand new empty store is a no-op
	(&Store{}).ClearPath("missing")

	// Verify cancelling removes the waiter map entry completely (no leak)
	store.mutex.Lock()
	require.Empty(t, store.waiters)
	store.mutex.Unlock()
}

func TestStoreConcurrentAccess(t *testing.T) {
	store := &Store{}
	destA := conf.ForwardDest{ASCURL: "https://example.com/asc"}
	destB := conf.ForwardDest{ASCURL: "https://example.com/asc", ASCKey: "key-b"}

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := range 200 {
				switch {
				case (id+j)%3 == 0:
					store.ReplacePath("live", map[conf.ForwardDest]ResolvedDest{
						destA: {URL: "rtmps://edge/app#a", ConfigID: "cfg-a"},
						destB: {URL: "rtmps://edge/app#b", ConfigID: "cfg-b"},
					}, time.Minute)
				case (id+j)%5 == 0:
					store.ClearPath("live")
				default:
					_, _, ch, cancel := store.Watch("live", destA)
					select {
					case <-ch:
					default:
					}
					cancel()
				}
			}
		}(i)
	}
	wg.Wait()

	store.mutex.Lock()
	require.Empty(t, store.waiters)
	store.mutex.Unlock()
}
