package stream

import (
	"sync"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h265"

	"github.com/bluenviron/mediamtx/internal/unit"
)

func isH264KeyframeNALUType(typ byte) bool {
	return typ == 5 || typ == 7 // IDR, SPS
}

func isH265KeyframeNALUType(typ byte) bool {
	return (typ >= 16 && typ <= 21) || typ == 32 || typ == 33 // BLA, IDR, CRA, VPS, SPS
}

// h264PacketStartsKeyframe checks whether an RTP payload starts an access unit with a keyframe.
func h264PacketStartsKeyframe(payload []byte) bool {
	if len(payload) < 1 {
		return false
	}

	switch typ := payload[0] & 0x1F; typ {
	case 24: // STAP-A
		payload = payload[1:]
		for len(payload) >= 3 {
			size := int(payload[0])<<8 | int(payload[1])
			payload = payload[2:]
			if size == 0 || size > len(payload) {
				return false
			}
			if isH264KeyframeNALUType(payload[0] & 0x1F) {
				return true
			}
			payload = payload[size:]
		}
		return false

	case 28: // FU-A
		return len(payload) >= 2 && payload[1]&0x80 != 0 && isH264KeyframeNALUType(payload[1]&0x1F)

	default:
		return isH264KeyframeNALUType(typ)
	}
}

// h265PacketStartsKeyframe checks whether an RTP payload starts an access unit with a keyframe.
func h265PacketStartsKeyframe(payload []byte) bool {
	if len(payload) < 2 {
		return false
	}

	switch typ := (payload[0] >> 1) & 0x3F; typ {
	case 48: // aggregation packet
		payload = payload[2:]
		for len(payload) >= 4 {
			size := int(payload[0])<<8 | int(payload[1])
			payload = payload[2:]
			if size < 2 || size > len(payload) {
				return false
			}
			if isH265KeyframeNALUType((payload[0] >> 1) & 0x3F) {
				return true
			}
			payload = payload[size:]
		}
		return false

	case 49: // fragmentation unit
		return len(payload) >= 3 && payload[2]&0x80 != 0 && isH265KeyframeNALUType(payload[2]&0x3F)

	default:
		return isH265KeyframeNALUType(typ)
	}
}

// isKeyframeStart checks whether a unit starts with a keyframe.
// Units of RTP sources carry RTP packets only, so the packet is checked.
func isKeyframeStart(forma format.Format, u *unit.Unit) bool {
	if u.NilPayload() {
		if len(u.RTPPackets) == 0 {
			return false
		}

		switch forma.(type) {
		case *format.H264:
			return h264PacketStartsKeyframe(u.RTPPackets[0].Payload)

		case *format.H265:
			return h265PacketStartsKeyframe(u.RTPPackets[0].Payload)

		default:
			return true
		}
	}

	switch p := u.Payload.(type) {
	case unit.PayloadH264:
		return h264.IsRandomAccess(p)

	case unit.PayloadH265:
		return h265.IsRandomAccess(p)

	default:
		return true
	}
}

// maxClockLead is how far ahead of the arrival time the clock of a new source may place it.
const maxClockLead = 5 * time.Second

// lastFrameDuration returns the video frame duration, since sparse tracks have no meaningful one.
func lastFrameDuration(medias map[*description.Media]*streamMedia) time.Duration {
	var d time.Duration

	for _, sm := range medias {
		if sm.origMedia.Type == description.MediaTypeVideo {
			for _, sf := range sm.formats {
				d = max(d, sf.frameDuration)
			}
		}
	}

	return d
}

func (ss *SubStream) hasVideo() bool {
	for _, m := range ss.InDesc.Medias {
		if m.Type == description.MediaTypeVideo {
			return true
		}
	}
	return false
}

// isActivationPoint checks whether a pending activation can take place with this unit.
func (ss *SubStream) isActivationPoint(inMedia *description.Media, inFormat format.Format, u *unit.Unit) bool {
	if time.Now().UnixNano() >= ss.activationDeadline.Load() {
		return true
	}

	if !ss.hasVideo() {
		return true
	}

	return inMedia.Type == description.MediaTypeVideo && isKeyframeStart(inFormat, u)
}

// activate makes the SubStream the active one. Stream.mutex must be locked.
func (ss *SubStream) activate() {
	ss.Stream.subStream = ss

	// offsets are computed again on the first unit after every activation.
	ss.firstUnitOnce = sync.Once{}
}

func (ss *SubStream) activateIfPending() {
	ss.Stream.mutex.Lock()
	activated := !ss.closed && ss.pendingActivation.CompareAndSwap(true, false)
	if activated {
		ss.activate()
	}
	ss.Stream.mutex.Unlock()

	if activated && ss.OnActivated != nil {
		ss.OnActivated()
	}
}

// ScheduleActivation makes the SubStream active on the next keyframe,
// or on the next unit after maxWait. It does nothing if the SubStream is active.
func (ss *SubStream) ScheduleActivation(maxWait time.Duration) {
	ss.Stream.mutex.Lock()
	defer ss.Stream.mutex.Unlock()

	if ss.Stream.subStream == ss || ss.closed {
		ss.pendingActivation.Store(false)
		return
	}

	ss.activationDeadline.Store(time.Now().Add(maxWait).UnixNano())
	ss.pendingActivation.Store(true)
}

// CancelActivation cancels a pending ScheduleActivation.
func (ss *SubStream) CancelActivation() {
	ss.pendingActivation.Store(false)
}

// Close stops the SubStream from writing and from becoming active.
func (ss *SubStream) Close() {
	ss.Stream.mutex.Lock()
	defer ss.Stream.mutex.Unlock()

	ss.closed = true
	ss.pendingActivation.Store(false)
}
