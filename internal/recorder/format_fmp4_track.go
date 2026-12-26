package recorder

import (
	"fmt"
	"time"

	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
	mcodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"

	"github.com/bluenviron/mediamtx/internal/logger"
)

const (
	// this corresponds to concatenationTolerance
	maxBasetime = 1 * time.Second
)

// start next segment from the oldest next sample, in order to avoid negative basetimes (impossible) in fMP4.
// keep starting position within a certain distance from the newest next sample to avoid big basetimes.
func nextSegmentStartingPos(tracks []*formatFMP4Track) (time.Time, time.Duration) {
	var maxDTS time.Duration
	for _, track := range tracks {
		if track.nextSample != nil {
			dts := timestampToDuration(track.nextSample.dts, int(track.initTrack.TimeScale))
			if dts > maxDTS {
				maxDTS = dts
			}
		}
	}

	var oldestNTP time.Time
	oldestDTS := maxDTS

	for _, track := range tracks {
		if track.nextSample != nil {
			dts := timestampToDuration(track.nextSample.dts, int(track.initTrack.TimeScale))
			if (maxDTS-dts) <= maxBasetime && (dts <= oldestDTS) {
				oldestNTP = track.nextSample.ntp
				oldestDTS = dts
			}
		}
	}

	return oldestNTP, oldestDTS
}

type formatFMP4Track struct {
	f         *formatFMP4
	id        int
	clockRate uint32
	codec     mcodecs.Codec

	initTrack        *fmp4.InitTrack
	nextSample       *formatFMP4Sample
	startInitialized bool
	startDTS         time.Duration
	startNTP         time.Time
	startClock       clockReading

	// dtsOffset is subtracted from the DTS of every incoming sample. It changes each time the
	// recording is re-anchored, so that the recording keeps following absolute time.
	dtsOffset int64
}

func (t *formatFMP4Track) initialize() {
	t.initTrack = &fmp4.InitTrack{
		ID:        t.id,
		TimeScale: t.clockRate,
		Codec:     t.codec,
	}
}

func (t *formatFMP4Track) write(sample *formatFMP4Sample) error {
	// wait the first video sample before setting hasVideo
	if t.initTrack.Codec.IsVideo() {
		t.f.hasVideo = true
	}

	sample.dts -= t.dtsOffset

	if t.startInitialized {
		t.reanchorOnStreamTimeJump(sample, t.nextSample)
	}

	sample, t.nextSample = t.nextSample, sample
	if sample == nil {
		return nil
	}

	dts := timestampToDuration(sample.dts, int(t.initTrack.TimeScale))

	if !t.startInitialized {
		t.startDTS = dts
		t.startNTP = sample.ntp
		t.startClock = readClock()
		t.startInitialized = true
		t.reanchorOnStreamTimeJump(t.nextSample, sample)
	} else {
		drift := sample.ntp.Sub(t.startNTP) - (dts - t.startDTS)
		if drift < -ntpDriftTolerance || drift > ntpDriftTolerance {
			return fmt.Errorf("detected drift between recording duration and absolute time, resetting")
		}
	}

	duration := t.nextSample.dts - sample.dts
	if duration < 0 {
		t.nextSample.dts = sample.dts
		duration = 0
	} else {
		// This sample's duration is the gap until the next sample. When the
		// next sample's stream time has drifted from absolute time (e.g. an RTP
		// timestamp jump after packet loss) that gap can be arbitrarily large,
		// and it would inflate the segment duration by the size of the gap: the
		// drift is only caught on the following call, by which time the inflated
		// segment has already been flushed and reported. Zero the duration so
		// the segment isn't inflated; the drift detector above then resets the
		// recording when the next sample is processed.
		nextDTS := timestampToDuration(t.nextSample.dts, int(t.initTrack.TimeScale))
		nextDrift := t.nextSample.ntp.Sub(t.startNTP) - (nextDTS - t.startDTS)
		if nextDrift < -ntpDriftTolerance || nextDrift > ntpDriftTolerance {
			duration = 0
		}
	}

	sample.Duration = uint32(duration)

	if t.f.currentSegment == nil {
		t.f.currentSegment = &formatFMP4Segment{
			f:        t.f,
			startDTS: dts,
			startNTP: sample.ntp,
			number:   t.f.nextSegmentNumber,
		}
		t.f.currentSegment.initialize()
		t.f.nextSegmentNumber++
	} else if (dts - t.f.currentSegment.startDTS) < 0 { // BaseTime is negative, this is not supported by fMP4
		t.f.ri.Log(logger.Warn, "sample of track %d received too late, discarding", t.initTrack.ID)
		return nil
	}

	err := t.f.currentSegment.write(t, sample, dts)
	if err != nil {
		return err
	}

	nextDTS := timestampToDuration(t.nextSample.dts, int(t.initTrack.TimeScale))

	if (!t.f.hasVideo || t.initTrack.Codec.IsVideo()) &&
		!t.nextSample.IsNonSyncSample &&
		(nextDTS-t.f.currentSegment.startDTS) >= t.f.ri.segmentDuration {
		err = t.f.currentSegment.close()
		if err != nil {
			return err
		}

		oldestNTP, oldestDTS := nextSegmentStartingPos(t.f.tracks)

		t.f.currentSegment = &formatFMP4Segment{
			f:        t.f,
			startDTS: oldestDTS,
			startNTP: oldestNTP,
			number:   t.f.nextSegmentNumber,
		}
		t.f.currentSegment.initialize()
		t.f.nextSegmentNumber++
	}

	return nil
}

// clockReading is a reading of the system clock, which can be changed, together with the monotonic
// clock, which can't.
type clockReading struct {
	system    time.Time
	monotonic time.Time
}

var readClock = func() clockReading {
	now := time.Now()
	return clockReading{system: now.Round(0), monotonic: now}
}

// systemClockChange returns how much the system clock was changed between prev and r.
func (r clockReading) systemClockChange(prev clockReading) time.Duration {
	return r.system.Sub(prev.system) - r.monotonic.Sub(prev.monotonic)
}

// reanchorOnStreamTimeJump handles a sample whose stream time jumped away from absolute time while
// absolute time itself is steady, as when a source (for example an NVR channel) delivers its stream
// in bursts. Resetting the recording would close the segment and lose the stream until the recorder
// restarts and the next key frame arrives. Instead, the stream time is moved to absolute time, but
// never to or before the previous sample, and drift is measured from this sample on.
//
// Absolute time is considered steady only when it is estimated from the system clock (ReplaceNTP)
// and the system clock has not been changed. In any other case the sample is left untouched and
// the drift check resets the recording as before, so that a change of the system clock, or of the
// source clock when absolute timestamps are used, still starts a new segment named after the new time.
func (t *formatFMP4Track) reanchorOnStreamTimeJump(sample *formatFMP4Sample, prev *formatFMP4Sample) {
	if !t.f.ri.stream.ReplaceNTP {
		return
	}

	dts := timestampToDuration(sample.dts, int(t.initTrack.TimeScale))
	drift := sample.ntp.Sub(t.startNTP) - (dts - t.startDTS)
	if drift >= -ntpDriftTolerance && drift <= ntpDriftTolerance {
		return
	}

	now := readClock()
	clockChange := now.systemClockChange(t.startClock)
	if clockChange < -ntpDriftTolerance || clockChange > ntpDriftTolerance {
		return
	}

	delta := durationToTimestamp(drift, int(t.initTrack.TimeScale))
	if prev != nil && sample.dts+delta <= prev.dts {
		delta = prev.dts + 1 - sample.dts
	}

	sample.dts += delta
	t.dtsOffset -= delta
	t.startDTS = timestampToDuration(sample.dts, int(t.initTrack.TimeScale))
	t.startNTP = sample.ntp
	t.startClock = now

	t.f.ri.Log(logger.Warn, "stream time of track %d jumped by %v from absolute time, re-anchoring",
		t.initTrack.ID, -drift)
}
