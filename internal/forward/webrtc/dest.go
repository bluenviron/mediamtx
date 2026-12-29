// Package webrtc contains the WebRTC/WHIP forward destination.
package webrtc

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp"
	ptls "github.com/bluenviron/mediamtx/internal/protocols/tls"
	pwebrtc "github.com/bluenviron/mediamtx/internal/protocols/webrtc"
	"github.com/bluenviron/mediamtx/internal/protocols/whip"
	"github.com/bluenviron/mediamtx/internal/stream"
)

func whipToHTTP(dest string) (string, error) {
	if rest, ok := strings.CutPrefix(dest, "whip://"); ok {
		return "http://" + rest, nil
	}

	if rest, ok := strings.CutPrefix(dest, "whips://"); ok {
		return "https://" + rest, nil
	}

	return "", fmt.Errorf("unsupported scheme")
}

// Dest is a WebRTC/WHIP forward destination.
type Dest struct {
	Stream            *stream.Stream
	Dest              string
	DestFingerprint   string
	ReadTimeout       conf.Duration
	BearerToken       string
	UDPMaxPayloadSize uint64
	Parent            logger.Writer

	mutex  sync.RWMutex
	client *whip.Client
	reader *stream.Reader
}

// Log implements logger.Writer.
func (d *Dest) Log(level logger.Level, tags []string, format string, args ...any) {
	d.Parent.Log(level, tags, format, args...)
}

// Info returns runtime information.
func (d *Dest) Info() defs.ForwardDestInfo {
	d.mutex.RLock()
	client := d.client
	reader := d.reader
	d.mutex.RUnlock()

	if client == nil || client.PeerConnection() == nil {
		return defs.ForwardDestInfo{}
	}

	pc := client.PeerConnection()
	stats := pc.Stats()
	outboundFramesDiscarded := uint64(0)
	if reader != nil {
		outboundFramesDiscarded = reader.OutboundFramesDiscarded()
	}

	return defs.ForwardDestInfo{
		OutboundBytes: stats.BytesSent,
		TypeSpecific: &defs.APIForwardDestTypeSpecificWebRTC{
			RemoteAddr:                client.URL.Host,
			PeerConnectionEstablished: true,
			LocalCandidate:            pc.LocalCandidate(),
			RemoteCandidate:           pc.RemoteCandidate(),
			InboundBytes:              stats.BytesReceived,
			InboundRTPPackets:         stats.RTPPacketsReceived,
			InboundRTPPacketsLost:     stats.RTPPacketsLost,
			InboundRTPPacketsJitter:   stats.RTPPacketsJitter,
			InboundRTCPPackets:        stats.RTCPPacketsReceived,
			OutboundBytes:             stats.BytesSent,
			OutboundRTPPackets:        stats.RTPPacketsSent,
			OutboundRTCPPackets:       stats.RTCPPacketsSent,
			OutboundFramesDiscarded:   outboundFramesDiscarded,
		},
	}
}

// Run runs the destination.
func (d *Dest) Run(ctx context.Context) error {
	httpDest, err := whipToHTTP(d.Dest)
	if err != nil {
		return err
	}

	u, err := httpp.ParseURL(httpDest)
	if err != nil {
		return err
	}

	r := &stream.Reader{Parent: d}
	pc := &pwebrtc.PeerConnection{UDPMaxPayloadSize: d.UDPMaxPayloadSize}

	err = pwebrtc.FromStream(d.Stream.OrigDesc, r, pc)
	if err != nil {
		return err
	}

	tr := &http.Transport{
		TLSClientConfig: ptls.MakeConfig(d.DestFingerprint),
	}
	defer tr.CloseIdleConnections()

	client := &whip.Client{
		URL:                  u,
		Publish:              true,
		OutboundTracks:       pc.OutboundTracks,
		OutboundDataChannels: pc.OutboundDataChannels,
		HTTPClient: &http.Client{
			Timeout:       time.Duration(d.ReadTimeout),
			Transport:     &httpp.LoggerTransport{Transport: tr, Log: d},
			CheckRedirect: httpp.CheckRedirect,
		},
		BearerToken: d.BearerToken,
		Log:         d,
	}
	if err = client.Initialize(ctx); err != nil {
		return err
	}
	defer client.Close() //nolint:errcheck

	d.Stream.AddReader(r)
	defer d.Stream.RemoveReader(r)

	d.mutex.Lock()
	d.client = client
	d.reader = r
	d.mutex.Unlock()

	defer func() {
		d.mutex.Lock()
		d.client = nil
		d.reader = nil
		d.mutex.Unlock()
	}()

	clientErr := make(chan error, 1)
	go func() {
		clientErr <- client.Wait()
	}()

	select {
	case err = <-r.Error():
		return err

	case err = <-clientErr:
		return err

	case <-ctx.Done():
		return fmt.Errorf("terminated")
	}
}
