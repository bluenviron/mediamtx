package moq

import (
	"encoding/base64"
	"fmt"
	"math"
	"math/bits"
	"slices"
	"strconv"
	"strings"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/av1"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/catalog"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/unit"
)

const maxAACSampleRate = 1<<24 - 1

func findProperty[T property.Property](props property.Properties) T {
	for _, prop := range props {
		if match, ok := prop.(T); ok {
			return match
		}
	}
	var zero T
	return zero
}

func findInlineInitDataIndex(entries []catalog.InitData, id string) int {
	return slices.IndexFunc(entries, func(entry catalog.InitData) bool {
		return entry.ID == id && entry.Type == "inline"
	})
}

func decodePTS(props property.Properties, scale, clockRate uint64) (int64, error) {
	timestamp := findProperty[*property.Timestamp](props)
	if timestamp == nil {
		return 0, fmt.Errorf("timestamp property is required")
	}

	hi, lo := bits.Mul64(uint64(*timestamp), clockRate)
	if hi >= scale {
		return 0, fmt.Errorf("timestamp out of range")
	}
	pts, _ := bits.Div64(hi, lo, scale)
	if pts > math.MaxInt64 {
		return 0, fmt.Errorf("timestamp out of range")
	}
	return int64(pts), nil
}

// ToStreamWriteObjectsFunc is a function to write objects.
type ToStreamWriteObjectsFunc func(objs subgroup.Objects) error

// ToStreamSetupTrackFunc is a function to setup an inbound track.
type ToStreamSetupTrackFunc func(trackProps property.Properties) (ToStreamWriteObjectsFunc, error)

// ToStream maps a Media-over-QUIC catalog and published tracks to a MediaMTX stream.
func ToStream(
	cat *catalog.Catalog,
	subStream **stream.SubStream,
) ([]*description.Media, map[string]ToStreamSetupTrackFunc, error) {
	var medias []*description.Media
	trackFuncs := make(map[string]ToStreamSetupTrackFunc)

	wrap := func(
		forma format.Format,
		wrapped func(payload []byte, pts int64) error,
	) ToStreamSetupTrackFunc {
		clockRate := uint64(forma.ClockRate())

		return func(trackProps property.Properties) (ToStreamWriteObjectsFunc, error) {
			timescale := findProperty[*property.Timescale](trackProps)
			if timescale == nil {
				return nil, fmt.Errorf("timescale track property is required")
			}

			scale := uint64(*timescale)
			if scale == 0 {
				return nil, fmt.Errorf("timescale must be positive")
			}

			return func(objs subgroup.Objects) error {
				for _, obj := range objs {
					pts, err := decodePTS(obj.Properties, scale, clockRate)
					if err != nil {
						return err
					}

					err = wrapped(obj.Payload, pts)
					if err != nil {
						return err
					}
				}

				return nil
			}, nil
		}
	}

	for _, track := range cat.Tracks {
		switch {
		case strings.HasPrefix(track.Codec, "av01"):
			forma := &format.AV1{
				PayloadTyp: 96,
			}
			media := &description.Media{
				Type:    description.MediaTypeVideo,
				Formats: []format.Format{forma},
			}
			medias = append(medias, media)

			trackFuncs[track.Name] = wrap(forma, func(payload []byte, pts int64) error {
				var bs av1.Bitstream
				err := bs.Unmarshal(payload)
				if err != nil {
					return err
				}

				(*subStream).WriteUnit(media, forma, &unit.Unit{PTS: pts, Payload: unit.PayloadAV1(bs)})
				return nil
			})

		case strings.HasPrefix(track.Codec, "vp09"):
			forma := &format.VP9{
				PayloadTyp: 96,
			}
			media := &description.Media{
				Type:    description.MediaTypeVideo,
				Formats: []format.Format{forma},
			}
			medias = append(medias, media)

			trackFuncs[track.Name] = wrap(forma, func(payload []byte, pts int64) error {
				(*subStream).WriteUnit(media, forma, &unit.Unit{PTS: pts, Payload: unit.PayloadVP9(payload)})
				return nil
			})

		case track.Codec == "vp8":
			forma := &format.VP8{
				PayloadTyp: 96,
			}
			media := &description.Media{
				Type:    description.MediaTypeVideo,
				Formats: []format.Format{forma},
			}
			medias = append(medias, media)

			trackFuncs[track.Name] = wrap(forma, func(payload []byte, pts int64) error {
				(*subStream).WriteUnit(media, forma, &unit.Unit{PTS: pts, Payload: unit.PayloadVP8(payload)})
				return nil
			})
		case strings.HasPrefix(track.Codec, "avc1") || strings.HasPrefix(track.Codec, "avc3"):
			forma := &format.H264{
				PayloadTyp:        96,
				PacketizationMode: 1,
			}
			media := &description.Media{
				Type:    description.MediaTypeVideo,
				Formats: []format.Format{forma},
			}
			medias = append(medias, media)

			trackFuncs[track.Name] = wrap(forma, func(payload []byte, pts int64) error {
				var nalus h264.AVCC
				err := nalus.Unmarshal(payload)
				if err != nil {
					return err
				}

				(*subStream).WriteUnit(media, forma, &unit.Unit{PTS: pts, Payload: unit.PayloadH264(nalus)})
				return nil
			})

		case strings.HasPrefix(track.Codec, "hvc1") || strings.HasPrefix(track.Codec, "hev1"):
			forma := &format.H265{
				PayloadTyp: 96,
			}
			media := &description.Media{
				Type:    description.MediaTypeVideo,
				Formats: []format.Format{forma},
			}
			medias = append(medias, media)

			trackFuncs[track.Name] = wrap(forma, func(payload []byte, pts int64) error {
				var nalus h264.AVCC
				err := nalus.Unmarshal(payload)
				if err != nil {
					return err
				}

				(*subStream).WriteUnit(media, forma, &unit.Unit{PTS: pts, Payload: unit.PayloadH265(nalus)})
				return nil
			})

		case track.Codec == "opus":
			channels, err := strconv.Atoi(track.ChannelConfig)
			if err != nil || channels <= 0 {
				return nil, nil, fmt.Errorf("invalid Opus channel count: %q", track.ChannelConfig)
			}
			forma := &format.Opus{
				PayloadTyp:   96,
				ChannelCount: channels,
			}
			media := &description.Media{
				Type:    description.MediaTypeAudio,
				Formats: []format.Format{forma},
			}
			medias = append(medias, media)

			trackFuncs[track.Name] = wrap(forma, func(payload []byte, pts int64) error {
				(*subStream).WriteUnit(media, forma, &unit.Unit{PTS: pts, Payload: unit.PayloadOpus{payload}})
				return nil
			})

		case strings.HasPrefix(track.Codec, "mp4a"):
			if track.Samplerate <= 0 || track.Samplerate > maxAACSampleRate {
				return nil, nil, fmt.Errorf("invalid AAC sample rate: %d", track.Samplerate)
			}

			var config mpeg4audio.AudioSpecificConfig
			if track.InitRef != "" {
				index := findInlineInitDataIndex(cat.InitDataList, track.InitRef)
				if index < 0 {
					return nil, nil, fmt.Errorf("unsupported AAC initialization reference: %q", track.InitRef)
				}

				data, err := base64.StdEncoding.DecodeString(cat.InitDataList[index].Data)
				if err != nil {
					return nil, nil, fmt.Errorf("invalid AAC initialization data: %w", err)
				}

				if err = config.Unmarshal(data); err != nil {
					return nil, nil, fmt.Errorf("invalid AAC initialization data: %w", err)
				}
			} else {
				channels, err := strconv.ParseUint(track.ChannelConfig, 10, 8)
				if err != nil {
					return nil, nil, fmt.Errorf("invalid AAC channel count: %q", track.ChannelConfig)
				}

				channelConfig := uint8(channels)

				if channels == 8 {
					channelConfig = 7
				}

				config = mpeg4audio.AudioSpecificConfig{
					Type:          mpeg4audio.ObjectTypeAACLC,
					SampleRate:    track.Samplerate,
					ChannelConfig: channelConfig,
				}
			}

			forma := &format.MPEG4Audio{
				PayloadTyp:       96,
				Config:           &config,
				SizeLength:       13,
				IndexLength:      3,
				IndexDeltaLength: 3,
			}
			media := &description.Media{
				Type:    description.MediaTypeAudio,
				Formats: []format.Format{forma},
			}
			medias = append(medias, media)

			trackFuncs[track.Name] = wrap(forma, func(payload []byte, pts int64) error {
				(*subStream).WriteUnit(media, forma, &unit.Unit{PTS: pts, Payload: unit.PayloadMPEG4Audio{payload}})
				return nil
			})

		default:
			return nil, nil, fmt.Errorf("unsupported codec: %s", track.Codec)
		}
	}

	return medias, trackFuncs, nil
}
