package ui

import (
	"net"
	"strconv"

	"github.com/bluenviron/mediamtx/internal/conf"
)

func portOfAddress(address string) int {
	_, rawPort, err := net.SplitHostPort(address)
	if err != nil {
		return 0
	}
	port, err := strconv.Atoi(rawPort)
	if err != nil {
		return 0
	}
	return port
}

type parameters struct {
	LiveProtocol       string        `json:"liveProtocol"`
	AvailableProtocols []string      `json:"availableProtocols"`
	AllStreamsRows     int           `json:"allStreamsRows"`
	AllStreamsCols     int           `json:"allStreamsCols"`
	Host               string        `json:"host"`
	RTSPPort           int           `json:"rtspPort"`
	RTSPEncryptedOnly  bool          `json:"rtspEncryptedOnly"`
	RTMPPort           int           `json:"rtmpPort"`
	RTMPEncryptedOnly  bool          `json:"rtmpEncryptedOnly"`
	SRTPort            int           `json:"srtPort"`
	Views              []conf.UIView `json:"views"`
}
