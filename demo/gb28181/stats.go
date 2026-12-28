package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// The platform mutex protects both the gauges and the event counters.
type statistics struct {
	Devices         int    `json:"devices"`
	Sessions        int    `json:"sessions"`
	Registrations   uint64 `json:"registrations"`
	Unregistrations uint64 `json:"unregistrations"`
	Expirations     uint64 `json:"expirations"`
	Heartbeats      uint64 `json:"heartbeats"`
	Catalogs        uint64 `json:"catalogs"`
	PlaySuccess     uint64 `json:"playSuccess"`
	PlayFailure     uint64 `json:"playFailure"`
}

func (p *platform) snapshot() statistics {
	p.mu.Lock()
	defer p.mu.Unlock()
	v := p.stats
	now := time.Now()
	for _, d := range p.devices {
		if now.Before(d.Expires) {
			v.Devices++
		}
	}
	for _, c := range p.calls {
		if c.dialog != nil {
			v.Sessions++
		}
	}
	return v
}

func (p *platform) statsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /stats", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(p.snapshot())
	})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		v := p.snapshot()
		fmt.Fprintf(w, `gb28181_sip_devices %d
gb28181_sip_sessions %d
gb28181_sip_registrations_total %d
gb28181_sip_unregistrations_total %d
gb28181_sip_expirations_total %d
gb28181_sip_heartbeats_total %d
gb28181_sip_catalog_messages_total %d
gb28181_sip_play_total{result="success"} %d
gb28181_sip_play_total{result="failure"} %d
`, v.Devices, v.Sessions, v.Registrations, v.Unregistrations, v.Expirations, v.Heartbeats, v.Catalogs, v.PlaySuccess, v.PlayFailure)
	})
}
