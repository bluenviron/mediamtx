package stream

import (
	"errors"
	"fmt"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/format"

	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/unit"
)

type subStreamFormat struct {
	inFormat      format.Format
	streamFormat  *streamFormat
	useRTPPackets bool

	rtpDecoder rtpDecoder

	seqOffset    uint16
	seqOffsetSet bool

	lastPTS    time.Duration
	lastPTSSet bool
}

// maxFrameDuration is the largest timestamp distance that counts as a frame.
const maxFrameDuration = time.Second

// trackFrameDuration measures the frame duration within this sub stream only,
// so that gaps between sub streams do not count as frames.
func (ssf *subStreamFormat) trackFrameDuration(pts int64) {
	d := multiplyAndDivide2(time.Duration(pts), time.Second, time.Duration(ssf.streamFormat.outFormat.ClockRate()))

	if ssf.lastPTSSet && d > ssf.lastPTS && d-ssf.lastPTS <= maxFrameDuration {
		ssf.streamFormat.frameDuration = d - ssf.lastPTS
	}

	if !ssf.lastPTSSet || d > ssf.lastPTS {
		ssf.lastPTS = d
		ssf.lastPTSSet = true
	}
}

func (ssf *subStreamFormat) initialize() error {
	if ssf.useRTPPackets {
		var err error
		ssf.rtpDecoder, err = newRTPDecoder(ssf.inFormat)
		if err != nil {
			return err
		}
	}

	if ssf.streamFormat.rtpEncoder == nil && (!ssf.useRTPPackets ||
		ssf.streamFormat.alwaysAvailable ||
		ssf.streamFormat.forceRemux) {
		// once packets were passed through, the encoder is created on activation,
		// in order not to affect the sub stream that is writing.
		if ssf.streamFormat.swappable && ssf.streamFormat.seqInitialized {
			return nil
		}

		var err error
		ssf.streamFormat.rtpEncoder, err = newRTPEncoder(
			ssf.streamFormat.outFormat,
			ssf.streamFormat.rtspRTPMaxPayloadSize,
			nil,
			nil)
		if err != nil {
			return err
		}

		ssf.streamFormat.rtpTimeOffset, err = randUint32()
		if err != nil {
			return err
		}
	}

	return nil
}

// rewriteRTPPackets makes passed-through RTP packets of a swappable stream
// continue the sequence numbers, timestamps and payload type of previous sub streams.
// rtpTimestamp is the timestamp that u.PTS refers to.
func (ssf *subStreamFormat) rewriteRTPPackets(u *unit.Unit, rtpTimestamp uint32) {
	sf := ssf.streamFormat

	for _, pkt := range u.RTPPackets {
		if !sf.seqInitialized {
			sf.rtpTimeOffset = rtpTimestamp - uint32(u.PTS)
			sf.lastSeq = pkt.SequenceNumber - 1
			sf.seqInitialized = true
		}

		if !ssf.seqOffsetSet {
			ssf.seqOffset = sf.lastSeq + 1 - pkt.SequenceNumber
			ssf.seqOffsetSet = true
		}

		pkt.PayloadType = sf.outFormat.PayloadType()
		pkt.SequenceNumber += ssf.seqOffset
		pkt.Timestamp = sf.rtpTimeOffset + uint32(u.PTS) + pkt.Timestamp - rtpTimestamp

		if int16(pkt.SequenceNumber-sf.lastSeq) > 0 {
			sf.lastSeq = pkt.SequenceNumber
		}
	}
}

// packetizeUnit encodes a unit without RTP packets, like injected parameters,
// in a swappable stream that passes RTP packets through.
func (ssf *subStreamFormat) packetizeUnit(u *unit.Unit) error {
	sf := ssf.streamFormat

	if u.NilPayload() {
		return nil
	}

	enc, err := newRTPEncoder(sf.outFormat, sf.rtspRTPMaxPayloadSize, nil, new(sf.lastSeq+1))
	if err != nil {
		return err
	}

	u.RTPPackets, err = enc.encode(u.Payload)
	if err != nil {
		return err
	}

	for _, pkt := range u.RTPPackets {
		pkt.Timestamp += sf.rtpTimeOffset + uint32(u.PTS)
		sf.lastSeq = pkt.SequenceNumber
	}

	return nil
}

// initialize2 is called when the first unit of the sub stream is received.
// firstPTS is the PTS of the first unit.
func (ssf *subStreamFormat) initialize2(
	timeInitialized bool,
	lastPTS time.Duration,
	lastSystemTime time.Time,
	firstPTS time.Duration,
	firstNTP time.Time,
) {
	if ssf.streamFormat.alwaysAvailable || ssf.streamFormat.swappable {
		clockRate := int64(ssf.streamFormat.outFormat.ClockRate())

		// continue from the end of the previous sub stream, including the time elapsed since then.
		if timeInitialized {
			ptsOffsetGo := lastPTS + time.Since(lastSystemTime)
			ssf.streamFormat.ptsOffset = multiplyAndDivide(int64(ptsOffsetGo), clockRate, int64(time.Second))
		}

		if ssf.streamFormat.swappable {
			// the sub stream may have been active before and must not reuse old state.
			ssf.seqOffsetSet = false
			ssf.lastPTSSet = false
			if ssf.rtpDecoder != nil {
				if dec, err := newRTPDecoder(ssf.inFormat); err == nil {
					ssf.rtpDecoder = dec
				}
			}

			switch {
			case ssf.useRTPPackets && !ssf.streamFormat.forceRemux:
				// packets are passed through again, also after a source that needed remuxing.
				ssf.streamFormat.rtpEncoder = nil

			case ssf.streamFormat.rtpEncoder == nil:
				enc, err := newRTPEncoder(ssf.streamFormat.outFormat, ssf.streamFormat.rtspRTPMaxPayloadSize,
					nil, new(ssf.streamFormat.lastSeq+1))
				if err == nil {
					ssf.streamFormat.rtpEncoder = enc
				}
			}
		}

		// transfer parameters from inFormat to outFormat by writing them in the stream.
		switch inFormat := ssf.inFormat.(type) {
		case *format.H265:
			if inFormat.VPS != nil && inFormat.SPS != nil && inFormat.PPS != nil {
				ssf.writeUnit(&unit.Unit{
					PTS:        0,
					NTP:        firstNTP,
					RTPPackets: nil,
					Payload:    unit.PayloadH265([][]byte{inFormat.VPS, inFormat.SPS, inFormat.PPS}),
				})
			}

		case *format.H264:
			if inFormat.SPS != nil && inFormat.PPS != nil {
				ssf.writeUnit(&unit.Unit{
					PTS:        0,
					NTP:        firstNTP,
					RTPPackets: nil,
					Payload:    unit.PayloadH264([][]byte{inFormat.SPS, inFormat.PPS}),
				})
			}
		}

		// timestamps of sub streams need to start from zero.
		// Subtract the first timestamp from every subsequent timestamp.
		ssf.streamFormat.ptsOffset -= multiplyAndDivide(int64(firstPTS), clockRate, int64(time.Second))
	}
}

func (ssf *subStreamFormat) writeUnit(u *unit.Unit) {
	err := ssf.writeUnitInner(u)
	if err != nil {
		ssf.streamFormat.inboundFramesInError.Add(err)
		return
	}
}

func (ssf *subStreamFormat) writeUnitInner(u *unit.Unit) error {
	var rtpTimestamp uint32
	var delta int32

	if len(u.RTPPackets) != 0 {
		pkt := u.RTPPackets[0]
		rtpTimestamp = pkt.Timestamp

		if ssf.rtpDecoder != nil {
			var err error
			u.Payload, rtpTimestamp, err = ssf.rtpDecoder.decode(pkt)
			if err != nil {
				return err
			}

			// the decoded payload can belong to a previous RTP timestamp.
			delta = int32(rtpTimestamp - pkt.Timestamp)
			u.PTS += int64(delta)

			if !u.NTP.IsZero() {
				u.NTP = u.NTP.Add(time.Duration(multiplyAndDivide(int64(delta),
					int64(time.Second), int64(ssf.streamFormat.outFormat.ClockRate()))))
			}
		}
	}

	if ssf.streamFormat.alwaysAvailable || ssf.streamFormat.swappable {
		u.PTS += ssf.streamFormat.ptsOffset

		if ssf.streamFormat.swappable {
			ssf.trackFrameDuration(u.PTS)
		}

		// passed-through packets can be one frame ahead of the decoded unit.
		lastPTS := u.PTS
		if ssf.streamFormat.swappable {
			lastPTS -= int64(delta)
		}

		ssf.streamFormat.timeInitialized = true
		ssf.streamFormat.lastPTS = max(ssf.streamFormat.lastPTS,
			multiplyAndDivide2(time.Duration(lastPTS),
				time.Second, time.Duration(ssf.streamFormat.outFormat.ClockRate())))
		ssf.streamFormat.lastSystemTime = time.Now()
	}

	// in swappable streams, sources without absolute timestamps continue the clock
	// of the previous source, so that RTP timestamps and NTP keep one mapping.
	if ssf.streamFormat.replaceNTP || (ssf.streamFormat.swappable && u.NTP.IsZero()) {
		u.NTP = ssf.streamFormat.ntpEstimator.Estimate(u.PTS)
	} else if ssf.streamFormat.swappable {
		ssf.streamFormat.ntpEstimator.Set(u.PTS, u.NTP)
	}

	if len(u.RTPPackets) != 0 {
		if ssf.streamFormat.swappable && ssf.streamFormat.rtpEncoder == nil {
			ssf.rewriteRTPPackets(u, rtpTimestamp)
		}

		if ssf.streamFormat.rtpEncoder == nil {
			maxPacketSize := ssf.streamFormat.rtspRTPMaxUnencryptedPacketSize
			for _, pkt := range u.RTPPackets {
				if packetSize := pkt.MarshalSize(); packetSize > maxPacketSize {
					var err error
					ssf.streamFormat.rtpEncoder, err = newRTPEncoder(ssf.streamFormat.outFormat,
						ssf.streamFormat.rtspRTPMaxPayloadSize,

						new(pkt.SSRC), new(pkt.SequenceNumber))
					if err != nil {
						if _, ok := errors.AsType[rtpEncoderNotAvailableError](err); ok {
							return fmt.Errorf("RTP packet size (%d) is greater than maximum allowed (%d)",
								packetSize, maxPacketSize)
						}
						return err
					}

					// swappable streams keep their offset, so that timestamps continue.
					if !ssf.streamFormat.swappable {
						ssf.streamFormat.rtpTimeOffset = rtpTimestamp - uint32(u.PTS)
					}

					ssf.streamFormat.parent.Log(logger.Info,
						"RTP packets are too big (%d > %d), remuxing them into smaller ones",
						packetSize, maxPacketSize)
					break
				}
			}
		}

		if ssf.streamFormat.rtpEncoder != nil {
			u.RTPPackets = nil
		}
	}

	if !u.NilPayload() {
		ssf.streamFormat.formatUpdater(ssf.streamFormat.outFormat, u.Payload, ssf.streamFormat.updateOutDesc)

		// injected parameters are packetized before the remuxer removes them.
		if ssf.streamFormat.swappable && ssf.streamFormat.rtpEncoder == nil && len(u.RTPPackets) == 0 {
			// before the first packet, readers know the parameters from the description.
			if !ssf.streamFormat.seqInitialized {
				return nil
			}

			err := ssf.packetizeUnit(u)
			if err != nil {
				return err
			}
		}

		u.Payload = ssf.streamFormat.unitRemuxer(ssf.streamFormat.outFormat, u.Payload)

		if ssf.streamFormat.rtpEncoder != nil && !u.NilPayload() {
			var err error
			u.RTPPackets, err = ssf.streamFormat.rtpEncoder.encode(u.Payload)
			if err != nil {
				return err
			}

			for _, pkt := range u.RTPPackets {
				pkt.Timestamp += ssf.streamFormat.rtpTimeOffset + uint32(u.PTS)
			}

			if ssf.streamFormat.swappable && len(u.RTPPackets) != 0 {
				ssf.streamFormat.lastSeq = u.RTPPackets[len(u.RTPPackets)-1].SequenceNumber
				ssf.streamFormat.seqInitialized = true
			}
		}
	}

	size := unitSize(u)
	ssf.streamFormat.inboundBytes.Add(size)

	ssf.streamFormat.writeRTSP(u.RTPPackets, u.NTP)

	for sr, onData := range ssf.streamFormat.onDatas {
		sr.push(func() error {
			if !sr.SkipOutboundBytes {
				ssf.streamFormat.outboundBytes.Add(size)
			}
			return onData(u)
		})
	}

	return nil
}
