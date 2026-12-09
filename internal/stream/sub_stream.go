package stream

import (
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"

	"github.com/bluenviron/mediamtx/internal/formatlabel"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/unit"
)

func formatMPEG4AudioConfig(asc *mpeg4audio.AudioSpecificConfig) string {
	return fmt.Sprintf("type=%d, sampleRate=%d, channelCount=%d",
		asc.Type, asc.SampleRate, asc.ChannelConfig)
}

func formatG711Config(f *format.G711) string {
	return fmt.Sprintf("MULaw=%v, sampleRate=%d, channelCount=%d",
		f.MULaw, f.SampleRate, f.ChannelCount)
}

func formatLPCMConfig(f *format.LPCM) string {
	return fmt.Sprintf("bitDepth=%d, sampleRate=%d, channelCount=%d",
		f.BitDepth, f.SampleRate, f.ChannelCount)
}

func mediasAreCompatible(medias1 []*description.Media, medias2 []*description.Media) error {
	if len(medias1) != len(medias2) {
		return fmt.Errorf("wants to publish %v, but stream expects %v",
			formatlabel.MediasToLabels(medias2), formatlabel.MediasToLabels(medias1))
	}

	for i := range medias1 {
		if len(medias1[i].Formats) != len(medias2[i].Formats) {
			return fmt.Errorf("wants to publish %v, but stream expects %v",
				formatlabel.MediasToLabels(medias2), formatlabel.MediasToLabels(medias1))
		}

		for j := range medias1[i].Formats {
			if reflect.TypeOf(medias1[i].Formats[j]) != reflect.TypeOf(medias2[i].Formats[j]) {
				return fmt.Errorf("wants to publish %v, but stream expects %v",
					formatlabel.MediasToLabels(medias2), formatlabel.MediasToLabels(medias1))
			}
		}
	}

	for i := range medias1 {
		for j := range medias1[i].Formats {
			switch format1 := medias1[i].Formats[j].(type) {
			case *format.MPEG4Audio:
				format2 := medias2[i].Formats[j].(*format.MPEG4Audio)

				if !reflect.DeepEqual(format1.Config, format2.Config) {
					return fmt.Errorf("MPEG-4 audio configuration does not match, is %s, but stream expects %s",
						formatMPEG4AudioConfig(format2.Config), formatMPEG4AudioConfig(format1.Config))
				}

			case *format.G711:
				format2 := medias2[i].Formats[j].(*format.G711)

				if format1.MULaw != format2.MULaw ||
					format1.SampleRate != format2.SampleRate ||
					format1.ChannelCount != format2.ChannelCount {
					return fmt.Errorf("G711 configuration does not match, is %s, but stream expects %s",
						formatG711Config(format2), formatG711Config(format1))
				}

			case *format.LPCM:
				format2 := medias2[i].Formats[j].(*format.LPCM)

				if format1.BitDepth != format2.BitDepth ||
					format1.SampleRate != format2.SampleRate ||
					format1.ChannelCount != format2.ChannelCount {
					return fmt.Errorf("LPCM configuration does not match, is %s, but stream expects %s",
						formatLPCMConfig(format2), formatLPCMConfig(format1))
				}
			}
		}
	}

	return nil
}

func lastStreamTime(medias map[*description.Media]*streamMedia) (time.Duration, time.Time, bool) {
	var lastPTS time.Duration
	var lastSystemTime time.Time
	var timeInitialized bool

	for _, sm := range medias {
		for _, sf := range sm.formats {
			if sf.timeInitialized {
				timeInitialized = true
				lastPTS = max(lastPTS, sf.lastPTS)
				if sf.lastSystemTime.After(lastSystemTime) {
					lastSystemTime = sf.lastSystemTime
				}
			}
		}
	}

	return lastPTS, lastSystemTime, timeInitialized
}

// SubStream is a Stream without interruptions.
type SubStream struct {
	Stream        *Stream
	InDesc        *description.Session
	UseRTPPackets bool

	// Standby makes Initialize skip the activation.
	// The SubStream then becomes active through ScheduleActivation.
	Standby bool

	// OnActivated is called after a scheduled activation took place.
	OnActivated func()

	medias map[*description.Media]*subStreamMedia

	firstUnitOnce sync.Once

	pendingActivation  atomic.Bool
	activationDeadline atomic.Int64
	closed             bool
}

// Initialize initializes the SubStream.
func (ss *SubStream) Initialize() error {
	if !ss.Stream.AlwaysAvailable && !ss.Standby {
		if ss.Stream.subStream != nil {
			panic("should not happen")
		}

		if ss.InDesc != nil {
			panic("should not happen")
		}
	} else {
		if ss.InDesc == nil {
			panic("should not happen")
		}

		err := mediasAreCompatible(ss.Stream.OrigDesc.Medias, ss.InDesc.Medias)
		if err != nil {
			return err
		}
	}

	if !ss.Stream.AlwaysAvailable && !ss.Standby {
		ss.InDesc = ss.Stream.OrigDesc
	}

	ss.medias = make(map[*description.Media]*subStreamMedia)

	// stream formats are shared with the sub stream that is currently writing.
	ss.Stream.mutex.Lock()

	for i, inMedia := range ss.InDesc.Medias {
		origMedia := ss.Stream.OrigDesc.Medias[i]

		ssm := &subStreamMedia{
			inMedia:       inMedia,
			streamMedia:   ss.Stream.medias[origMedia],
			useRTPPackets: ss.UseRTPPackets,
		}
		err := ssm.initialize()
		if err != nil {
			ss.Stream.mutex.Unlock()
			return err
		}
		ss.medias[inMedia] = ssm
	}

	ss.Stream.mutex.Unlock()

	if ss.Stream.AlwaysAvailable {
		if ss.Stream.offlineSubStream != nil {
			ss.Stream.Parent.Log(logger.Info, "stream is online")

			// wait for the entire duration of the last sample of the offline sub stream
			// to minimize errors in clients.
			// TODO: it would be better in the future to wait for the last sample
			// of normal sub streams as well (this is currently impossible because
			// we don't know the duration of their samples).
			ss.Stream.offlineSubStream.close(true)
			ss.Stream.offlineSubStream = nil
		}
	}

	if ss.Standby {
		return nil
	}

	ss.Stream.mutex.Lock()
	defer ss.Stream.mutex.Unlock()

	ss.Stream.subStream = ss

	return nil
}

// WriteUnit writes a Unit.
func (ss *SubStream) WriteUnit(inMedia *description.Media, inFormat format.Format, u *unit.Unit) {
	if ss.pendingActivation.Load() {
		if !ss.isActivationPoint(inMedia, inFormat, u) {
			return
		}
		ss.activateIfPending()
	}

	ss.Stream.mutex.RLock()
	defer ss.Stream.mutex.RUnlock()

	if ss.Stream.subStream != ss || ss.closed {
		return
	}

	// In always-available streams, offsets are computed when the first unit
	// is received, in order to take into account the time elapsed since the
	// previous sub stream. Other writers wait until offsets are ready.
	if ss.Stream.AlwaysAvailable || ss.Stream.Swappable {
		ss.firstUnitOnce.Do(func() {
			lastPTS, lastSystemTime, timeInitialized := lastStreamTime(ss.Stream.medias)

			// with absolute timestamps, the new source is placed on the clock of the previous one.
			if ss.Stream.Swappable && !ss.Stream.ReplaceNTP && !u.NTP.IsZero() {
				sf := ss.medias[inMedia].formats[inFormat].streamFormat
				if pts, ok := sf.ntpEstimator.PTSAt(u.NTP); ok {
					elapsed := multiplyAndDivide2(time.Duration(pts), time.Second, time.Duration(sf.outFormat.ClockRate())) - lastPTS

					// a clock far ahead of the arrival time is not followed.
					if elapsed-time.Since(lastSystemTime) <= maxClockLead {
						lastSystemTime = time.Now().Add(-elapsed)
					}
				}
			}

			// the last frame of the previous sub stream lasts at least one frame duration.
			if ss.Stream.Swappable {
				if t := time.Now().Add(-lastFrameDuration(ss.Stream.medias)); t.Before(lastSystemTime) {
					lastSystemTime = t
				}
			}

			firstPTS := multiplyAndDivide2(time.Duration(u.PTS), time.Second, time.Duration(inFormat.ClockRate()))

			for _, ssm := range ss.medias {
				for _, ssf := range ssm.formats {
					ssf.initialize2(timeInitialized, lastPTS, lastSystemTime, firstPTS, u.NTP)
				}
			}
		})
	}

	ssm := ss.medias[inMedia]
	ssf := ssm.formats[inFormat]

	ssf.writeUnit(u)
}
