package asc

import (
	"sync"
	"time"

	"github.com/bluenviron/mediamtx/internal/conf"
)

// ResolvedDest holds a resolved ASC forward target.
type ResolvedDest struct {
	URL      string
	ConfigID string
}

type storeKey struct {
	PathName string
	Dest     conf.ForwardDest
}

// StoreEntry is a stored ASC forward target.
type StoreEntry struct {
	URL        string
	ConfigID   string
	ExpiresAt  time.Time
	Generation uint64
}

// Store stores resolved ASC forward targets.
type Store struct {
	mutex       sync.Mutex
	entries     map[storeKey]StoreEntry
	waiters     map[storeKey]map[chan struct{}]struct{}
	generations map[storeKey]uint64
}

func (s *Store) initLocked() {
	if s.entries == nil {
		s.entries = make(map[storeKey]StoreEntry)
	}
	if s.waiters == nil {
		s.waiters = make(map[storeKey]map[chan struct{}]struct{})
	}
	if s.generations == nil {
		s.generations = make(map[storeKey]uint64)
	}
}

func (s *Store) pruneExpiredLocked(now time.Time) {
	for key, entry := range s.entries {
		if !now.Before(entry.ExpiresAt) {
			delete(s.entries, key)
			delete(s.generations, key)
		}
	}
}

func (s *Store) wakeWaitersLocked(key storeKey) {
	ws, ok := s.waiters[key]
	if !ok {
		return
	}
	for ch := range ws {
		close(ch)
	}
	delete(s.waiters, key)
}

// ReplacePath replaces stored ASC targets for a path.
func (s *Store) ReplacePath(pathName string, resolved map[conf.ForwardDest]ResolvedDest, ttl time.Duration) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	s.initLocked()
	now := time.Now()
	s.pruneExpiredLocked(now)

	toWake := make(map[storeKey]struct{})

	for key := range s.entries {
		if key.PathName != pathName {
			continue
		}
		if _, keep := resolved[key.Dest]; !keep {
			delete(s.entries, key)
			toWake[key] = struct{}{}
		}
	}

	for dest, res := range resolved {
		key := storeKey{
			PathName: pathName,
			Dest:     dest,
		}
		s.generations[key]++
		s.entries[key] = StoreEntry{
			URL:        res.URL,
			ConfigID:   res.ConfigID,
			ExpiresAt:  now.Add(ttl),
			Generation: s.generations[key],
		}
		toWake[key] = struct{}{}
	}

	for key := range toWake {
		s.wakeWaitersLocked(key)
	}
}

// ClearPath clears stored ASC targets for a path.
func (s *Store) ClearPath(pathName string) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	if s.entries == nil {
		return
	}

	for key := range s.entries {
		if key.PathName == pathName {
			delete(s.entries, key)
			s.wakeWaitersLocked(key)
		}
	}
}

// ClearAll clears all stored ASC targets.
func (s *Store) ClearAll() {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	for key := range s.entries {
		delete(s.entries, key)
		s.wakeWaitersLocked(key)
	}
	for key := range s.waiters {
		s.wakeWaitersLocked(key)
	}
}

// Watch returns the current entry and a channel closed on the next update.
func (s *Store) Watch(pathName string, dest conf.ForwardDest) (StoreEntry, bool, <-chan struct{}, func()) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	s.initLocked()
	now := time.Now()
	key := storeKey{
		PathName: pathName,
		Dest:     dest,
	}

	entry, ok := s.entries[key]
	if ok && !now.Before(entry.ExpiresAt) {
		delete(s.entries, key)
		delete(s.generations, key)
		entry = StoreEntry{}
		ok = false
	}

	ch := make(chan struct{})
	if s.waiters[key] == nil {
		s.waiters[key] = make(map[chan struct{}]struct{})
	}
	s.waiters[key][ch] = struct{}{}

	cancel := func() {
		s.mutex.Lock()
		defer s.mutex.Unlock()

		ws, exists := s.waiters[key]
		if !exists {
			return
		}
		delete(ws, ch)
		if len(ws) == 0 {
			delete(s.waiters, key)
		}
	}

	return entry, ok, ch, cancel
}
