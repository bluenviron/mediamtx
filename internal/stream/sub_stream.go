package stream

import (
	"fmt"
	"reflect"
	"sync"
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

			if rate1, rate2 := medias1[i].Formats[j].ClockRate(), medias2[i].Formats[j].ClockRate(); rate1 != rate2 {
				return fmt.Errorf("clock rate does not match, is %d, but stream expects %d", rate2, rate1)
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

	// OnActivated is called after a scheduled activation took place.
	OnActivated func()

	medias map[*description.Media]*subStreamMedia

	firstUnitOnce sync.Once
}

// Initialize initializes the SubStream.
func (ss *SubStream) Initialize() error {
	if !ss.Stream.AlwaysAvailable && !ss.Stream.Swappable {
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

	if !ss.Stream.AlwaysAvailable && !ss.Stream.Swappable {
		ss.InDesc = ss.Stream.OrigDesc
	}

	ss.medias = make(map[*description.Media]*subStreamMedia)

	for i, inMedia := range ss.InDesc.Medias {
		origMedia := ss.Stream.OrigDesc.Medias[i]

		ssm := &subStreamMedia{
			inMedia:       inMedia,
			streamMedia:   ss.Stream.medias[origMedia],
			useRTPPackets: ss.UseRTPPackets,
		}
		err := ssm.initialize()
		if err != nil {
			return err
		}
		ss.medias[inMedia] = ssm
	}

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

	// in swappable streams, sub streams become active through ScheduleActivation.
	if ss.Stream.Swappable {
		return nil
	}

	ss.Stream.mutex.Lock()
	defer ss.Stream.mutex.Unlock()

	ss.Stream.subStream = ss

	return nil
}

// WriteUnit writes a Unit.
func (ss *SubStream) WriteUnit(inMedia *description.Media, inFormat format.Format, u *unit.Unit) {
	if p := ss.Stream.pendingActivation.Load(); p != nil && p.subStream == ss {
		if !p.isReached(inMedia, inFormat, u) {
			return
		}
		ss.activate(p)
	}

	ss.Stream.mutex.RLock()
	defer ss.Stream.mutex.RUnlock()

	if ss.Stream.subStream != ss {
		return
	}

	// In always-available streams, offsets are computed when the first unit
	// is received, in order to take into account the time elapsed since the
	// previous sub stream. Other writers wait until offsets are ready.
	if ss.Stream.AlwaysAvailable || ss.Stream.Swappable {
		ss.firstUnitOnce.Do(func() {
			lastPTS, lastSystemTime, timeInitialized := lastStreamTime(ss.Stream.medias)

			startPTS := lastPTS + time.Since(lastSystemTime)

			if ss.Stream.Swappable {
				// with absolute timestamps, the new source is placed on the clock of the previous one,
				// unless its clock is far ahead of the arrival time.
				if !ss.Stream.ReplaceNTP && !u.NTP.IsZero() {
					sf := ss.medias[inMedia].formats[inFormat].streamFormat
					if v, ok := sf.ntpEstimator.PTSAt(u.NTP); ok {
						pts := multiplyAndDivide2(time.Duration(v), time.Second, time.Duration(sf.outFormat.ClockRate()))
						if pts-startPTS <= maxClockLead {
							startPTS = pts
						}
					}
				}

				// the last frame of the previous sub stream lasts at least one frame duration.
				startPTS = max(startPTS, lastPTS+lastFrameDuration(ss.Stream.medias))
			}

			firstPTS := multiplyAndDivide2(time.Duration(u.PTS), time.Second, time.Duration(inFormat.ClockRate()))

			for _, ssm := range ss.medias {
				for _, ssf := range ssm.formats {
					ssf.initialize2(timeInitialized, startPTS, firstPTS, u.NTP)
				}
			}
		})
	}

	ssm := ss.medias[inMedia]
	ssf := ssm.formats[inFormat]

	ssf.writeUnit(u)
}
