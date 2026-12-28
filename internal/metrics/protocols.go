package metrics

import (
	"strconv"
	"strings"

	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/protocolstats"
)

// Keep lifetime counters independent of per-session labels.
func writeHTTPStats(out *strings.Builder, stats protocolstats.Snapshot, path string) {
	if path == "" {
		for _, v := range stats.Outputs {
			labels := formatLabels(map[string]string{"type": v.Type, "entry": v.Entry})
			metric(out, "http_live_connections", labels, int64(v.Active))
			metric(out, "http_live_requests_total", labels, int64(v.Requests))
			metric(out, "http_live_outbound_bytes_total", labels, int64(v.OutboundBytes))
			metric(out, "http_live_outbound_frames_discarded_total", labels, int64(v.OutboundFramesDiscarded))
		}
		for _, op := range stats.Operations {
			for _, result := range []string{"success", "failure"} {
				n := op.Success
				if result == "failure" {
					n = op.Failure
				}
				metric(out, "config_operations_total", formatLabels(map[string]string{
					"action": op.Action, "result": result,
				}), int64(n))
			}
		}
	}
	// Aggregate active readers by path to avoid an unbounded series per connection.
	type key struct{ name, typ, entry, mode string }
	type counters struct{ n, bytes, dropped int64 }
	counts := make(map[key]counters)
	var keys []key
	for _, c := range stats.Connections {
		if path != "" && c.Path != path {
			continue
		}
		k := key{c.Path, c.Type, c.Entry, c.HEVCMode}
		v, found := counts[k]
		if !found {
			keys = append(keys, k)
		}
		v.n++
		v.bytes += int64(c.OutboundBytes)
		v.dropped += int64(c.OutboundFramesDiscarded)
		counts[k] = v
	}
	for _, k := range keys {
		labels := formatLabels(map[string]string{"name": k.name, "type": k.typ, "entry": k.entry, "hevcMode": k.mode})
		v := counts[k]
		metric(out, "http_live_path_readers", labels, v.n)
		metric(out, "http_live_path_outbound_bytes", labels, v.bytes)
		metric(out, "http_live_path_outbound_frames_discarded", labels, v.dropped)
	}
}

func writePathStats(out *strings.Builder, paths []defs.APIPath, filter string) {
	seen := make(map[string]bool)
	for i := range paths {
		p := &paths[i]
		if filter != "" && filter != p.Name {
			continue
		}
		if p.Online {
			labels := map[string]string{"name": p.Name}
			if p.Source != nil {
				labels["source"] = string(p.Source.Type)
			}
			metric(out, "paths_inbound_video_frames", formatLabels(labels), int64(p.InboundVideoFrames))
			codecs := make(map[string]int64)
			for _, t := range p.Tracks2 {
				codecs[string(t.Codec)]++
			}
			for _, codec := range sortedKeys(codecs) {
				labels["codec"] = codec
				metric(out, "paths_tracks", formatLabels(labels), codecs[codec])
			}
		}
		if p.Source == nil || p.Source.GB28181 == nil {
			continue
		}
		g := p.Source.GB28181
		labels := formatLabels(map[string]string{
			"name": p.Name, "transport": g.Transport, "multiplex": strconv.FormatBool(g.Multiplex),
		})
		metric(out, "gb28181_inbound_bytes", labels, int64(g.InboundBytes))
		metric(out, "gb28181_rtp_packets", labels, int64(g.InboundRTPPackets))
		metric(out, "gb28181_rtp_packets_lost", labels, int64(g.InboundRTPPacketsLost))
		metric(out, "gb28181_rtp_packets_in_error", labels, int64(g.InboundRTPPacketsInError))
		metric(out, "gb28181_decode_errors", labels, int64(g.DecodeErrors))
		metric(out, "gb28181_queue_drops", labels, int64(g.QueueDrops))
		if g.SSRC != nil {
			metric(out, "gb28181_ssrc", labels, int64(*g.SSRC))
		}
		l := g.Listener
		if l == nil {
			continue
		}
		labels = formatLabels(map[string]string{"localAddr": g.LocalAddr, "transport": g.Transport})
		if seen[labels] {
			continue
		}
		seen[labels] = true
		metric(out, "gb28181_listener_routes", labels, int64(l.Routes))
		metric(out, "gb28181_listener_packets", labels, int64(l.Packets))
		metric(out, "gb28181_listener_bytes", labels, int64(l.Bytes))
		metric(out, "gb28181_listener_unknown_ssrc_packets", labels, int64(l.UnknownSSRC))
		metric(out, "gb28181_listener_filtered_packets", labels, int64(l.FilteredPackets))
		metric(out, "gb28181_listener_invalid_packets", labels, int64(l.InvalidPackets))
		metric(out, "gb28181_listener_queue_drops", labels, int64(l.QueueDrops))
	}
}
