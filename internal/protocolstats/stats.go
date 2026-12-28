// Package protocolstats combines live media sessions with process-lifetime counters.
package protocolstats

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bluenviron/mediamtx/internal/defs"
)

// Connection contains only monitoring fields. Do not expose the URL query or credentials.
type Connection struct {
	GB28181                 *defs.APIStaticSourceTypeSpecificGB28181 `json:"gb28181,omitempty"`
	ID                      string                                   `json:"id"`
	Type                    string                                   `json:"type"`
	Path                    string                                   `json:"path"`
	State                   string                                   `json:"state"`
	Created                 time.Time                                `json:"created"`
	RemoteAddr              string                                   `json:"remoteAddr"`
	Entry                   string                                   `json:"entry"`
	HEVCMode                string                                   `json:"hevcMode"`
	Codecs                  []string                                 `json:"codecs"`
	InboundBytes            uint64                                   `json:"inboundBytes"`
	OutboundBytes           uint64                                   `json:"outboundBytes"`
	OutboundFramesDiscarded uint64                                   `json:"outboundFramesDiscarded"`
	Kickable                bool                                     `json:"kickable"`
}

// Output aggregates HTTP response bodies, including finished requests.
type Output struct {
	Type                    string `json:"type"`
	Entry                   string `json:"entry"`
	Requests                uint64 `json:"requests"`
	Active                  uint64 `json:"active"`
	OutboundBytes           uint64 `json:"outboundBytes"`
	OutboundFramesDiscarded uint64 `json:"outboundFramesDiscarded"`
}

// Operation is a configuration operation counter.
type Operation struct {
	Action      string    `json:"action"`
	Success     uint64    `json:"success"`
	Failure     uint64    `json:"failure"`
	LastTime    time.Time `json:"lastTime"`
	LastSuccess bool      `json:"lastSuccess"`
}

// Snapshot is shared by the Control API and dashboard.
type Snapshot struct {
	Connections []Connection `json:"connections"`
	Outputs     []Output     `json:"outputs"`
	Operations  []Operation  `json:"operations"`
}

// Registry lives across configuration reloads. Its zero value is ready to use.
type Registry struct {
	mu         sync.Mutex
	active     map[string]*Response
	outputs    map[[2]string]Output
	operations map[string]Operation
}

type entryKey struct{}

// WithEntry identifies a mounted playback handler independently of request headers.
func WithEntry(r *http.Request, entry string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), entryKey{}, entry))
}

// Response counts the actual bytes accepted by the HTTP writer.
type Response struct {
	http.ResponseWriter
	info      Connection
	bytes     atomic.Uint64
	discarded func() uint64
	cancel    context.CancelFunc
}

func (w *Response) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *Response) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.bytes.Add(uint64(n))
	return n, err
}

// Entry returns the HTTP entry point used to establish a session.
func Entry(req *http.Request) string {
	entry, _ := req.Context().Value(entryKey{}).(string)
	if entry == "" {
		return "direct"
	}
	return entry
}

// Track registers a playback connection after its stream.Reader has started.
func (r *Registry) Track(req *http.Request, res *Response, c Connection,
	dropped func() uint64, cancel context.CancelFunc,
) func() {
	if r == nil {
		return func() {}
	}
	entry := Entry(req)
	c.Entry = entry
	res.info, res.discarded, res.cancel = c, dropped, cancel
	key := [2]string{c.Type, entry}
	r.mu.Lock()
	if r.active == nil {
		r.active = make(map[string]*Response)
		r.outputs = make(map[[2]string]Output)
	}
	r.active[c.ID] = res
	o := r.outputs[key]
	o.Type, o.Entry = c.Type, entry
	o.Requests++
	r.outputs[key] = o
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.active, c.ID)
		v := r.outputs[key]
		v.OutboundBytes += res.bytes.Load()
		v.OutboundFramesDiscarded += dropped()
		r.outputs[key] = v
	}
}

// Record counts a completed configuration operation, without retaining its payload.
func (r *Registry) Record(action string, ok bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.operations == nil {
		r.operations = make(map[string]Operation)
	}
	op := r.operations[action]
	op.Action, op.LastTime, op.LastSuccess = action, time.Now(), ok
	if ok {
		op.Success++
	} else {
		op.Failure++
	}
	r.operations[action] = op
}

// Snapshot reads active counters once, under the same lock as completion.
func (r *Registry) Snapshot() Snapshot {
	s := Snapshot{Connections: []Connection{}, Outputs: []Output{}, Operations: []Operation{}}
	if r == nil {
		return s
	}
	r.mu.Lock()
	totals := make(map[[2]string]Output, len(r.outputs))
	maps.Copy(totals, r.outputs)
	for _, w := range r.active {
		c := w.info
		c.OutboundBytes, c.OutboundFramesDiscarded = w.bytes.Load(), w.discarded()
		s.Connections = append(s.Connections, c)
		k := [2]string{c.Type, c.Entry}
		o := totals[k]
		o.Active++
		o.OutboundBytes += c.OutboundBytes
		o.OutboundFramesDiscarded += c.OutboundFramesDiscarded
		totals[k] = o
	}
	for _, o := range totals {
		s.Outputs = append(s.Outputs, o)
	}
	for _, op := range r.operations {
		s.Operations = append(s.Operations, op)
	}
	r.mu.Unlock()
	slices.SortFunc(s.Outputs, func(a, b Output) int { return strings.Compare(a.Type+a.Entry, b.Type+b.Entry) })
	slices.SortFunc(s.Operations, func(a, b Operation) int { return strings.Compare(a.Action, b.Action) })
	return s
}
