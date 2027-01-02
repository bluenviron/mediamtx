// Package moq contains Media-over-QUIC utilities.
package moq

import (
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/av1"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/flac"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/g711"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h265"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/vp8"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/vp9"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/catalog"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/unit"
)

// Use generous bitrate estimates for compressed formats whose peak rate is unknown.
// spec: draft-ietf-moq-msf-02, section 5.2.23
const (
	videoBitrateEstimate      = 200_000_000
	lossyAudioBitrateEstimate = 10_000_000
	flacBitrateEstimate       = 100_000_000
)

type onDataFunc func(payload []byte, pts int64) error

// FromStreamSetupTrackFunc is a function to setup an outbound track.
type FromStreamSetupTrackFunc func(r *stream.Reader, writeData onDataFunc) int

// FromStream maps a MediaMTX stream to a Media-over-QUIC catalog and subscribed tracks.
func FromStream(desc *description.Session) (*catalog.Catalog, []FromStreamSetupTrackFunc, error) {
	cat := &catalog.Catalog{
		Version: catalog.Version,
		Tracks:  []catalog.Track{},
	}

	addInlineInitData := func(data []byte) string {
		id := strconv.Itoa(len(cat.InitDataList))
		cat.InitDataList = append(cat.InitDataList, catalog.InitData{
			ID:   id,
			Type: "inline",
			Data: base64.StdEncoding.EncodeToString(data),
		})
		return id
	}

	var setupTracks []FromStreamSetupTrackFunc

	addTrack := func(
		media *description.Media,
		forma format.Format,
		track catalog.Track,
		genParsePayload func(writeData onDataFunc) func(u *unit.Unit) error,
	) {
		track.Name = strconv.Itoa(len(cat.Tracks))
		track.Packaging = "loc"
		track.IsLive = true

		setup := func(r *stream.Reader, writeData onDataFunc) int {
			parsePayload := genParsePayload(writeData)

			r.OnData(media, forma, func(u *unit.Unit) error {
				return parsePayload(u)
			})
			return forma.ClockRate()
		}

		cat.Tracks = append(cat.Tracks, track)
		setupTracks = append(setupTracks, setup)
	}

	for _, media := range desc.Medias {
		for _, forma := range media.Formats {
			switch forma := forma.(type) {
			case *format.AV1:
				addTrack(
					media,
					forma,
					catalog.Track{
						Codec:   "av01.0.04M.08",
						Bitrate: videoBitrateEstimate,
					},
					func(writeData onDataFunc) func(u *unit.Unit) error {
						firstRandomAccess := false

						return func(u *unit.Unit) error {
							if u.NilPayload() {
								return nil
							}

							if !firstRandomAccess && !av1.IsRandomAccess2(u.Payload.(unit.PayloadAV1)) {
								return nil
							}
							firstRandomAccess = true

							payload, err := av1.Bitstream([][]byte(u.Payload.(unit.PayloadAV1))).Marshal()
							if err != nil {
								return err
							}

							return writeData(payload, u.PTS)
						}
					},
				)

			case *format.VP9:
				addTrack(
					media,
					forma,
					catalog.Track{
						Codec:   "vp09.00.10.08",
						Bitrate: videoBitrateEstimate,
					},
					func(writeData onDataFunc) func(u *unit.Unit) error {
						firstRandomAccess := false

						return func(u *unit.Unit) error {
							if u.NilPayload() {
								return nil
							}

							if !firstRandomAccess && !vp9.IsRandomAccess(u.Payload.(unit.PayloadVP9)) {
								return nil
							}
							firstRandomAccess = true

							return writeData(u.Payload.(unit.PayloadVP9), u.PTS)
						}
					},
				)

			case *format.VP8:
				addTrack(
					media,
					forma,
					catalog.Track{
						Codec:   "vp8",
						Bitrate: videoBitrateEstimate,
					},
					func(writeData onDataFunc) func(u *unit.Unit) error {
						firstRandomAccess := false

						return func(u *unit.Unit) error {
							if u.NilPayload() {
								return nil
							}

							if !firstRandomAccess && !vp8.IsRandomAccess(u.Payload.(unit.PayloadVP8)) {
								return nil
							}
							firstRandomAccess = true

							return writeData(u.Payload.(unit.PayloadVP8), u.PTS)
						}
					},
				)

			case *format.H265:
				addTrack(
					media,
					forma,
					catalog.Track{
						Codec:   "hev1.1.6.L93.B0",
						Bitrate: videoBitrateEstimate,
					},
					func(writeData onDataFunc) func(u *unit.Unit) error {
						firstRandomAccess := false

						return func(u *unit.Unit) error {
							if u.NilPayload() {
								return nil
							}

							if !firstRandomAccess && !h265.IsRandomAccess(u.Payload.(unit.PayloadH265)) {
								return nil
							}
							firstRandomAccess = true

							payload, err := h264.AVCC(u.Payload.(unit.PayloadH265)).Marshal()
							if err != nil {
								return err
							}

							return writeData(payload, u.PTS)
						}
					},
				)

			case *format.H264:
				addTrack(
					media,
					forma,
					catalog.Track{
						// avc1 (out-of-band parameters) is the only one supported by iOS Safari (iOS 26.6).
						// use that even though we should be using avc3 (in-band parameters).
						// in-band parameters seem to be supported anyway by calling #videoDecoder.configure()
						// when receiving them.
						Codec:   "avc1.640028",
						Bitrate: videoBitrateEstimate,
					},
					func(writeData onDataFunc) func(u *unit.Unit) error {
						firstRandomAccess := false

						return func(u *unit.Unit) error {
							if u.NilPayload() {
								return nil
							}

							if !firstRandomAccess && !h264.IsRandomAccess(u.Payload.(unit.PayloadH264)) {
								return nil
							}
							firstRandomAccess = true

							payload, err := h264.AVCC(u.Payload.(unit.PayloadH264)).Marshal()
							if err != nil {
								return err
							}

							return writeData(payload, u.PTS)
						}
					},
				)

			case *format.Opus:
				addTrack(
					media,
					forma,
					catalog.Track{
						Codec:         "opus",
						Bitrate:       lossyAudioBitrateEstimate,
						Samplerate:    48000,
						ChannelConfig: strconv.Itoa(forma.ChannelCount),
					},
					func(writeData onDataFunc) func(u *unit.Unit) error {
						return func(u *unit.Unit) error {
							if u.NilPayload() {
								return nil
							}

							for _, pkt := range u.Payload.(unit.PayloadOpus) {
								err := writeData(pkt, u.PTS)
								if err != nil {
									return err
								}
							}
							return nil
						}
					},
				)

			case *format.Generic:
				if strings.HasPrefix(strings.ToLower(forma.RTPMap()), "flac/") {
					enc, err := hex.DecodeString(forma.FMT["streaminfo"])
					if err != nil {
						return nil, nil, err
					}

					var streamInfo flac.StreamInfo
					err = streamInfo.Unmarshal(enc)
					if err != nil {
						return nil, nil, err
					}

					addTrack(
						media,
						forma,
						catalog.Track{
							Codec:         "flac",
							Bitrate:       flacBitrateEstimate,
							Samplerate:    int(streamInfo.SampleRate),
							ChannelConfig: strconv.Itoa(int(streamInfo.ChannelCount)),
							InitRef:       addInlineInitData(enc),
						},
						func(writeData onDataFunc) func(u *unit.Unit) error {
							return func(u *unit.Unit) error {
								if u.NilPayload() {
									return nil
								}

								return writeData(u.Payload.(unit.PayloadFLAC), u.PTS)
							}
						},
					)
				}

			case *format.MPEG4Audio:
				if forma.Config != nil {
					config := *forma.Config
					config.ChannelCount = 0 //nolint:staticcheck

					enc, err := config.Marshal()
					if err != nil {
						return nil, nil, err
					}

					channels := int(forma.Config.ChannelConfig)

					// channel configuration 7 stands for 8 channels
					if forma.Config.ChannelConfig == 7 {
						channels = 8
					}

					addTrack(
						media,
						forma,
						catalog.Track{
							Codec:         "mp4a.40.2",
							Bitrate:       lossyAudioBitrateEstimate,
							Samplerate:    forma.Config.SampleRate,
							ChannelConfig: strconv.Itoa(channels),
							InitRef:       addInlineInitData(enc),
						},
						func(writeData onDataFunc) func(u *unit.Unit) error {
							return func(u *unit.Unit) error {
								if u.NilPayload() {
									return nil
								}

								pts := u.PTS

								for _, au := range u.Payload.(unit.PayloadMPEG4Audio) {
									err2 := writeData(au, pts)
									if err2 != nil {
										return err2
									}

									pts += mpeg4audio.SamplesPerAccessUnit
								}
								return nil
							}
						},
					)
				}

			case *format.G711:
				addTrack(
					media,
					forma,
					catalog.Track{
						Codec:         "pcm-s16",
						Bitrate:       forma.SampleRate * forma.ChannelCount * 16,
						Samplerate:    forma.SampleRate,
						ChannelConfig: strconv.Itoa(forma.ChannelCount),
					},
					func(writeData onDataFunc) func(u *unit.Unit) error {
						return func(u *unit.Unit) error {
							if u.NilPayload() {
								return nil
							}

							var bigEndian []byte
							if forma.MULaw {
								var mu g711.Mulaw
								mu.Unmarshal(u.Payload.(unit.PayloadG711))
								bigEndian = mu
							} else {
								var al g711.Alaw
								al.Unmarshal(u.Payload.(unit.PayloadG711))
								bigEndian = al
							}

							swapped := make([]byte, len(bigEndian))
							for i := 0; i+2 <= len(bigEndian); i += 2 {
								swapped[i], swapped[i+1] = bigEndian[i+1], bigEndian[i]
							}

							return writeData(swapped, u.PTS)
						}
					},
				)

			case *format.LPCM:
				var codec string
				switch forma.BitDepth {
				case 8:
					codec = "pcm-u8"
				case 16:
					codec = "pcm-s16"
				case 24:
					codec = "pcm-s24"
				default: // 32
					codec = "pcm-s32"
				}

				addTrack(
					media,
					forma,
					catalog.Track{
						Codec:         codec,
						Bitrate:       forma.SampleRate * forma.ChannelCount * forma.BitDepth,
						Samplerate:    forma.SampleRate,
						ChannelConfig: strconv.Itoa(forma.ChannelCount),
					},
					func(writeData onDataFunc) func(u *unit.Unit) error {
						return func(u *unit.Unit) error {
							if u.NilPayload() {
								return nil
							}

							src := []byte(u.Payload.(unit.PayloadLPCM))
							byteDepth := forma.BitDepth / 8
							swapped := make([]byte, len(src))
							for i := 0; i+byteDepth <= len(src); i += byteDepth {
								for j := range byteDepth {
									swapped[i+j] = src[i+byteDepth-1-j]
								}
							}

							return writeData(swapped, u.PTS)
						}
					},
				)
			}
		}
	}

	return cat, setupTracks, nil
}
