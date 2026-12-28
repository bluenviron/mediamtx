package dashboard

import (
	"runtime"
	"runtime/metrics"
	"slices"
	"sync"
	"time"

	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/protocolstats"
)

type point struct {
	Time    int64   `json:"time"`
	In      float64 `json:"in"`
	Out     float64 `json:"out"`
	Online  int     `json:"online"`
	Readers uint64  `json:"readers"`
}

type snapshot struct {
	Stats      protocolstats.Snapshot `json:"stats"`
	Version    string                 `json:"version"`
	Started    time.Time              `json:"started"`
	Endpoints  map[string]string      `json:"endpoints"`
	CPU        *float64               `json:"cpu"`
	Heap       uint64                 `json:"heap"`
	Goroutines int                    `json:"goroutines"`
	Paths      []defs.APIPath         `json:"paths"`
	History    []point                `json:"history"`
}

type sampler struct {
	mu     sync.Mutex
	last   time.Time
	cpu    float64
	latest *snapshot
}

// Sample only while the dashboard is being viewed. Share samples across tabs.
func (m *sampler) snapshot(s *Server) (*snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if time.Since(m.last) < time.Second {
		return m.latest, nil
	}
	list, err := s.PathManager.APIPathsList()
	if err != nil {
		return nil, err
	}

	now := time.Now()
	samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(samples)
	data := &snapshot{
		Version: s.Version, Started: s.Started, Endpoints: s.endpoints,
		Heap: samples[0].Value.Uint64(), Goroutines: runtime.NumGoroutine(),
		Paths: list.Items, Stats: s.Protocols.Snapshot(list.Items),
	}
	cpu := cpuSeconds()
	elapsed := now.Sub(m.last)
	var previous []defs.APIPath
	if m.latest != nil && elapsed < 10*time.Second {
		previous = m.latest.Paths
		if cpu >= m.cpu && m.cpu >= 0 {
			percent := 100 * (cpu - m.cpu) / elapsed.Seconds()
			data.CPU = &percent
		}
		history := m.latest.History
		for len(history) > 0 && history[0].Time < now.Add(-15*time.Minute).UnixMilli() {
			history = history[1:]
		}
		data.History = slices.Clone(history)
	}
	data.History = append(data.History, measure(previous, data.Paths, now, elapsed))
	m.cpu, m.last, m.latest = cpu, now, data
	return data, nil
}

// Compare counters per path so a disconnected publisher can't erase other traffic.
func measure(previous, paths []defs.APIPath, now time.Time, elapsed time.Duration) point {
	old := make(map[string]*defs.APIPath, len(previous))
	for i := range previous {
		old[previous[i].Name] = &previous[i]
	}
	p := point{Time: now.UnixMilli()}
	for i := range paths {
		cur := &paths[i]
		if cur.Online {
			p.Online++
		}
		p.Readers += cur.ReaderCount
		prev := old[cur.Name]
		if prev == nil || prev.AvailableTime == nil || cur.AvailableTime == nil ||
			!prev.AvailableTime.Equal(*cur.AvailableTime) || elapsed <= 0 {
			continue
		}
		if cur.InboundBytes >= prev.InboundBytes {
			p.In += float64(cur.InboundBytes-prev.InboundBytes) * 8 / elapsed.Seconds()
		}
		if cur.OutboundBytes >= prev.OutboundBytes {
			p.Out += float64(cur.OutboundBytes-prev.OutboundBytes) * 8 / elapsed.Seconds()
		}
	}
	return p
}
