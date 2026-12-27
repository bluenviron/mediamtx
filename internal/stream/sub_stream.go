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

func mediaFormatsHaveSameTypes(media1, media2 *description.Media) bool {
	if media1.Type != media2.Type || len(media1.Formats) != len(media2.Formats) {
		return false
	}

	for i := range media1.Formats {
		if reflect.TypeOf(media1.Formats[i]) != reflect.TypeOf(media2.Formats[i]) {
			return false
		}
	}

	return true
}

func mediasAreCompatible(medias1 []*description.Media, medias2 []*description.Media) ([]*description.Media, error) {
	if len(medias1) != len(medias2) {
		return nil, fmt.Errorf("wants to publish %v, but stream expects %v",
			formatlabel.MediasToLabels(medias2), formatlabel.MediasToLabels(medias1))
	}

	matchedMedias := make([]*description.Media, len(medias2))
	used := make([]bool, len(medias1))
	// Media order is not significant in formats such as MPEG-TS. Match each
	// incoming media to the first unused media with the same type and formats.
	for i, media2 := range medias2 {
		for j, media1 := range medias1 {
			if !used[j] && mediaFormatsHaveSameTypes(media1, media2) {
				matchedMedias[i] = media1
				used[j] = true
				break
			}
		}

		if matchedMedias[i] == nil {
			return nil, fmt.Errorf("wants to publish %v, but stream expects %v",
				formatlabel.MediasToLabels(medias2), formatlabel.MediasToLabels(medias1))
		}
	}

	for i, media1 := range matchedMedias {
		media2 := medias2[i]

		for j := range media1.Formats {
			switch format1 := media1.Formats[j].(type) {
			case *format.MPEG4Audio:
				format2 := media2.Formats[j].(*format.MPEG4Audio)
				if !reflect.DeepEqual(format1.Config, format2.Config) {
					return nil, fmt.Errorf("MPEG-4 audio configuration does not match, is %s, but stream expects %s",
						formatMPEG4AudioConfig(format2.Config), formatMPEG4AudioConfig(format1.Config))
				}

			case *format.G711:
				format2 := media2.Formats[j].(*format.G711)
				if format1.MULaw != format2.MULaw ||
					format1.SampleRate != format2.SampleRate ||
					format1.ChannelCount != format2.ChannelCount {
					return nil, fmt.Errorf("G711 configuration does not match, is %s, but stream expects %s",
						formatG711Config(format2), formatG711Config(format1))
				}

			case *format.LPCM:
				format2 := media2.Formats[j].(*format.LPCM)
				if format1.BitDepth != format2.BitDepth ||
					format1.SampleRate != format2.SampleRate ||
					format1.ChannelCount != format2.ChannelCount {
					return nil, fmt.Errorf("LPCM configuration does not match, is %s, but stream expects %s",
						formatLPCMConfig(format2), formatLPCMConfig(format1))
				}
			}
		}
	}

	return matchedMedias, nil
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

	medias map[*description.Media]*subStreamMedia

	firstUnitOnce sync.Once
}

// Initialize initializes the SubStream.
func (ss *SubStream) Initialize() error {
	matchedMedias := ss.Stream.OrigDesc.Medias

	if !ss.Stream.AlwaysAvailable {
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

		var err error
		matchedMedias, err = mediasAreCompatible(ss.Stream.OrigDesc.Medias, ss.InDesc.Medias)
		if err != nil {
			return err
		}
	}

	if !ss.Stream.AlwaysAvailable {
		ss.InDesc = ss.Stream.OrigDesc
	}

	ss.medias = make(map[*description.Media]*subStreamMedia)

	for i, inMedia := range ss.InDesc.Medias {
		ssm := &subStreamMedia{
			inMedia:       inMedia,
			streamMedia:   ss.Stream.medias[matchedMedias[i]],
			useRTPPackets: ss.UseRTPPackets,
		}
		err := ssm.initialize()
		if err != nil {
			return err
		}
		ss.medias[inMedia] = ssm
	}

	if ss.Stream.AlwaysAvailable && ss.Stream.offlineSubStream != nil {
		ss.Stream.Parent.Log(logger.Info, "stream is online")

		// wait for the entire duration of the last sample of the offline sub stream
		// to minimize errors in clients.
		// TODO: it would be better in the future to wait for the last sample
		// of normal sub streams as well (this is currently impossible because
		// we don't know the duration of their samples).
		ss.Stream.offlineSubStream.close(true)
		ss.Stream.offlineSubStream = nil
	}

	ss.Stream.mutex.Lock()
	defer ss.Stream.mutex.Unlock()

	ss.Stream.subStream = ss

	return nil
}

// WriteUnit writes a Unit.
func (ss *SubStream) WriteUnit(inMedia *description.Media, inFormat format.Format, u *unit.Unit) {
	ss.Stream.mutex.RLock()
	defer ss.Stream.mutex.RUnlock()

	if ss.Stream.subStream != ss {
		return
	}

	// In always-available streams, offsets are computed when the first unit
	// is received, in order to take into account the time elapsed since the
	// previous sub stream. Other writers wait until offsets are ready.
	if ss.Stream.AlwaysAvailable {
		ss.firstUnitOnce.Do(func() {
			lastPTS, lastSystemTime, timeInitialized := lastStreamTime(ss.Stream.medias)

			firstPTS := multiplyAndDivide2(time.Duration(u.PTS), time.Second, time.Duration(inFormat.ClockRate()))

			for _, ssm := range ss.medias {
				for _, ssf := range ssm.formats {
					ssf.initialize2(timeInitialized, lastPTS, lastSystemTime, firstPTS)
				}
			}
		})
	}

	ssm := ss.medias[inMedia]
	ssf := ssm.formats[inFormat]

	ssf.writeUnit(u)
}
