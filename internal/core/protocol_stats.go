package core

import "github.com/bluenviron/mediamtx/internal/protocolstats"

func (p *Core) protocolServers() protocolstats.Servers {
	s := protocolstats.Servers{Registry: &p.stats, Paths: p.pathManager}
	if p.rtmpServer != nil {
		s.RTMP = p.rtmpServer
	}
	if p.rtmpsServer != nil {
		s.RTMPS = p.rtmpsServer
	}
	if p.rtspServer != nil {
		s.RTSP = p.rtspServer
	}
	if p.rtspsServer != nil {
		s.RTSPS = p.rtspsServer
	}
	if p.srtServer != nil {
		s.SRT = p.srtServer
	}
	if p.webRTCServer != nil {
		s.WebRTC = p.webRTCServer
	}
	if p.moqServer != nil {
		s.MoQ = p.moqServer
	}
	if p.hlsServer != nil {
		s.HLS = p.hlsServer
	}
	return s
}
