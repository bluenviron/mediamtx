package webrtc

import (
	"strings"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/rtpsender"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

func outboundTrackExtensionID(params webrtc.RTPSendParameters, uri string) int {
	for _, ext := range params.HeaderExtensions {
		if ext.URI == uri {
			return ext.ID
		}
	}
	return 0
}

// OutboundTrack is an outgoing track.
type OutboundTrack struct {
	Caps webrtc.RTPCodecCapability

	track      *webrtc.TrackLocalStaticRTP
	sender     *webrtc.RTPSender
	ssrc       uint32
	rtcpSender *rtpsender.Sender

	absCaptureTimeExtIDFilled bool
	absCaptureTimeExtID       uint8
	absCaptureTimeExtProfile  uint16
}

func (t *OutboundTrack) isVideo() bool {
	return strings.Split(t.Caps.MimeType, "/")[0] == "video"
}

func (t *OutboundTrack) setup(p *PeerConnection) error {
	var trackID string
	if t.isVideo() {
		trackID = "video"
	} else {
		trackID = "audio"
	}

	var err error
	t.track, err = webrtc.NewTrackLocalStaticRTP(
		t.Caps,
		trackID,
		webrtcStreamID,
	)
	if err != nil {
		return err
	}

	sender, err := p.wr.AddTrack(t.track)
	if err != nil {
		return err
	}

	t.sender = sender
	t.ssrc = uint32(sender.GetParameters().Encodings[0].SSRC)

	t.rtcpSender = &rtpsender.Sender{
		ClockRate: int(t.track.Codec().ClockRate),
		Period:    1 * time.Second,
		TimeNow:   time.Now,
		WritePacketRTCP: func(pkt rtcp.Packet) {
			p.wr.WriteRTCP([]rtcp.Packet{pkt}) //nolint:errcheck
		},
	}
	t.rtcpSender.Initialize()

	// incoming RTCP packets must always be read to make interceptors work
	go func() {
		buf := make([]byte, 1500)
		for {
			n, _, err2 := sender.Read(buf)
			if err2 != nil {
				return
			}

			_, err2 = rtcp.Unmarshal(buf[:n])
			if err2 != nil {
				panic(err2)
			}
		}
	}()

	return nil
}

func (t *OutboundTrack) close() {
	if t.rtcpSender != nil {
		t.rtcpSender.Close()
	}
}

// WriteRTP writes a RTP packet.
func (t *OutboundTrack) WriteRTP(pkt *rtp.Packet) error {
	return t.WriteRTPWithNTP(pkt, time.Now())
}

// WriteRTPWithNTP writes a RTP packet.
func (t *OutboundTrack) WriteRTPWithNTP(pkt *rtp.Packet, ntp time.Time) error {
	// use right SSRC in packet to make rtcpSender work
	pkt.SSRC = t.ssrc

	t.rtcpSender.ProcessPacket(pkt, ntp, true)

	// extensions are negotiated after setup(), so the ID is filled on first write
	if !t.absCaptureTimeExtIDFilled {
		t.absCaptureTimeExtIDFilled = true

		params := t.sender.GetParameters()
		absCaptureTimeID := outboundTrackExtensionID(params, absCaptureTimeExtensionURI)
		twccID := outboundTrackExtensionID(params, twccExtensionURI)

		if absCaptureTimeID > 0 && absCaptureTimeID <= 255 {
			t.absCaptureTimeExtID = uint8(absCaptureTimeID)

			// one-byte headers can only encode IDs 1-14.
			// TWCC is added later by the interceptor and must fit in the same profile.
			if absCaptureTimeID > 14 || twccID > 14 {
				t.absCaptureTimeExtProfile = rtp.ExtensionProfileTwoByte
			} else {
				t.absCaptureTimeExtProfile = rtp.ExtensionProfileOneByte
			}
		}
	}

	// send the absolute timestamp of the packet to peers that asked for it
	if t.absCaptureTimeExtID != 0 {
		buf, err := rtp.NewAbsCaptureTimeExtension(ntp).Marshal()
		if err != nil {
			return err
		}

		// SetExtension() picks the profile by payload size on packets without extensions,
		// so the profile is set before.
		if !pkt.Extension {
			pkt.Extension = true
			pkt.ExtensionProfile = t.absCaptureTimeExtProfile
		}

		err = pkt.SetExtensionWithProfile(t.absCaptureTimeExtID, buf, t.absCaptureTimeExtProfile)
		if err != nil {
			return err
		}
	}

	return t.track.WriteRTP(pkt)
}
