package protocolstats

import (
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/bluenviron/mediamtx/internal/defs"
)

// Servers holds stable references for the lifetime of a dashboard or API server.
type Servers struct {
	Registry *Registry
	Paths    defs.APIPathManager
	RTMP     defs.APIRTMPServer
	RTMPS    defs.APIRTMPServer
	RTSP     defs.APIRTSPServer
	RTSPS    defs.APIRTSPServer
	SRT      defs.APISRTServer
	WebRTC   defs.APIWebRTCServer
	MoQ      defs.APIMoQServer
	HLS      defs.APIHLSServer
}

// Kick disconnects a single session, never the listener of a shared source.
func (s Servers) Kick(kind, id string) bool {
	uid, err := uuid.Parse(id)
	if err != nil {
		return false
	}
	switch kind {
	case "httpFlvConn", "httpFmp4Conn":
		if s.Registry == nil {
			return false
		}
		r := s.Registry
		r.mu.Lock()
		w := r.active[id]
		r.mu.Unlock()
		if w != nil && w.info.Type == kind {
			w.cancel()
			return true
		}
	case "rtmpConn":
		return s.RTMP != nil && s.RTMP.APIConnsKick(uid) == nil
	case "rtmpsConn":
		return s.RTMPS != nil && s.RTMPS.APIConnsKick(uid) == nil
	case "rtspSession":
		return s.RTSP != nil && s.RTSP.APISessionsKick(uid) == nil
	case "rtspsSession":
		return s.RTSPS != nil && s.RTSPS.APISessionsKick(uid) == nil
	case "srtConn":
		return s.SRT != nil && s.SRT.APIConnsKick(uid) == nil
	case "webRTCSession":
		return s.WebRTC != nil && s.WebRTC.APISessionsKick(uid) == nil
	case "moqSession":
		return s.MoQ != nil && s.MoQ.APISessionsKick(uid) == nil
	case "hlsSession":
		return s.HLS != nil && s.HLS.APISessionsKick(uid) == nil
	}
	return false
}

// Snapshot joins protocol-level byte counters with the path's media description.
func (s Servers) Snapshot(paths []defs.APIPath) Snapshot {
	out := s.Registry.Snapshot()
	add := func(c Connection) {
		if c.State != "read" && c.State != "publish" {
			return
		}
		c.Kickable = true
		out.Connections = append(out.Connections, c)
	}
	for kind, server := range map[string]defs.APIRTMPServer{"rtmpConn": s.RTMP, "rtmpsConn": s.RTMPS} {
		if server == nil {
			continue
		}

		if list, err := server.APIConnsList(); err == nil {
			for _, c := range list.Items {
				add(Connection{
					Type:                    kind,
					ID:                      c.ID.String(),
					Path:                    c.Path,
					State:                   string(c.State),
					RemoteAddr:              c.RemoteAddr,
					Created:                 c.Created,
					InboundBytes:            c.InboundBytes,
					OutboundBytes:           c.OutboundBytes,
					OutboundFramesDiscarded: c.OutboundFramesDiscarded,
					HEVCMode:                c.HEVCMode,
				})
			}
		}
	}
	for kind, server := range map[string]defs.APIRTSPServer{"rtspSession": s.RTSP, "rtspsSession": s.RTSPS} {
		if server == nil {
			continue
		}

		if list, err := server.APISessionsList(); err == nil {
			for _, c := range list.Items {
				add(Connection{
					Type:          kind,
					ID:            c.ID.String(),
					Path:          c.Path,
					State:         string(c.State),
					RemoteAddr:    c.RemoteAddr,
					Created:       c.Created,
					InboundBytes:  c.InboundBytes,
					OutboundBytes: c.OutboundBytes,
				})
			}
		}
	}
	if s.SRT != nil {
		if list, err := s.SRT.APIConnsList(); err == nil {
			for _, c := range list.Items {
				add(Connection{
					Type:                    "srtConn",
					ID:                      c.ID.String(),
					Path:                    c.Path,
					State:                   string(c.State),
					RemoteAddr:              c.RemoteAddr,
					Created:                 c.Created,
					InboundBytes:            c.BytesReceived,
					OutboundBytes:           c.BytesSent,
					OutboundFramesDiscarded: c.OutboundFramesDiscarded,
				})
			}
		}
	}
	if s.WebRTC != nil {
		if list, err := s.WebRTC.APISessionsList(); err == nil {
			for _, c := range list.Items {
				add(Connection{
					Type:                    "webRTCSession",
					ID:                      c.ID.String(),
					Path:                    c.Path,
					State:                   string(c.State),
					RemoteAddr:              c.RemoteAddr,
					Created:                 c.Created,
					InboundBytes:            c.InboundBytes,
					OutboundBytes:           c.OutboundBytes,
					OutboundFramesDiscarded: c.OutboundFramesDiscarded,
					Entry:                   c.Entry,
				})
			}
		}
	}
	if s.MoQ != nil {
		if list, err := s.MoQ.APISessionsList(); err == nil {
			for _, c := range list.Items {
				add(Connection{
					Type:          "moqSession",
					ID:            c.ID.String(),
					Path:          c.Path,
					State:         string(c.State),
					RemoteAddr:    c.RemoteAddr,
					Created:       c.Created,
					InboundBytes:  c.InboundBytes,
					OutboundBytes: c.OutboundBytes,
				})
			}
		}
	}
	if s.HLS != nil {
		if list, err := s.HLS.APISessionsList(); err == nil {
			for _, c := range list.Items {
				add(Connection{
					Type:          "hlsSession",
					ID:            c.ID.String(),
					Path:          c.Path,
					State:         "read",
					RemoteAddr:    c.RemoteAddr,
					Created:       c.Created,
					OutboundBytes: c.OutboundBytes,
					Entry:         c.Entry,
				})
			}
		}
	}
	codecs := make(map[string][]string, len(paths))
	for i := range paths {
		p := &paths[i]
		for _, track := range p.Tracks2 {
			codecs[p.Name] = append(codecs[p.Name], string(track.Codec))
		}
		if p.Online && p.Source != nil && p.Source.GB28181 != nil && p.OnlineTime != nil {
			g := p.Source.GB28181
			out.Connections = append(out.Connections, Connection{
				ID: p.Name, Type: string(p.Source.Type), Path: p.Name, State: "publish",
				Created: *p.OnlineTime, RemoteAddr: g.RemoteAddr, InboundBytes: g.InboundBytes, GB28181: g,
			})
		}
		if p.ForwardDestCount != 0 && s.Paths != nil {
			if list, err := s.Paths.APIForwardDestsList(p.Name); err == nil {
				for _, dest := range list.Items {
					if dest.State != defs.APIForwardDestStateForwarding {
						continue
					}
					c := Connection{
						ID: dest.ID.String(), Type: string(dest.Type), Path: p.Name, State: "forward",
						Created: dest.Created, OutboundBytes: dest.OutboundBytes,
					}
					switch v := dest.TypeSpecific.(type) {
					case *defs.APIForwardDestTypeSpecificMoQ:
						c.RemoteAddr = v.RemoteAddr
					case *defs.APIForwardDestTypeSpecificRTSP:
						c.RemoteAddr = v.RemoteAddr
					case *defs.APIForwardDestTypeSpecificSRT:
						c.RemoteAddr = v.RemoteAddr
					case *defs.APIForwardDestTypeSpecificWebRTC:
						c.RemoteAddr = v.RemoteAddr
					case *defs.APIForwardDestTypeSpecificRTMP:
						c.HEVCMode = v.HEVCMode
						c.RemoteAddr = v.RemoteAddr
					}
					out.Connections = append(out.Connections, c)
				}
			}
		}
	}
	for i := range out.Connections {
		c := &out.Connections[i]
		if c.Codecs == nil {
			c.Codecs = codecs[c.Path]
		}
	}
	slices.SortFunc(out.Connections, func(a, b Connection) int {
		if d := a.Created.Compare(b.Created); d != 0 {
			return d
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}
