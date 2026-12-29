package mpegts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/asticode/go-astits"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts"
	tscodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts/codecs"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts/substructs"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/test"
	"github.com/bluenviron/mediamtx/internal/unit"
)

func TestToStream(t *testing.T) {
	for _, ca := range []string{
		"h265",
		"h264",
		"mpeg-4 audio latm",
	} {
		t.Run(ca, func(t *testing.T) {
			var buf bytes.Buffer
			mux := astits.NewMuxer(context.Background(), &buf)

			switch ca {
			case "h265":
				err := mux.AddElementaryStream(astits.PMTElementaryStream{
					ElementaryPID: 122,
					StreamType:    astits.StreamTypeH265Video,
				})
				require.NoError(t, err)

				mux.SetPCRPID(122)

				_, err = mux.WriteTables()
				require.NoError(t, err)

			case "h264":
				err := mux.AddElementaryStream(astits.PMTElementaryStream{
					ElementaryPID: 122,
					StreamType:    astits.StreamTypeH264Video,
				})
				require.NoError(t, err)

				mux.SetPCRPID(122)

				_, err = mux.WriteTables()
				require.NoError(t, err)

			case "mpeg-4 audio latm":
				err := mux.AddElementaryStream(astits.PMTElementaryStream{
					ElementaryPID: 122,
					StreamType:    astits.StreamTypeAACLATMAudio,
				})
				require.NoError(t, err)

				mux.SetPCRPID(122)

				enc1, err := mpeg4audio.AudioMuxElement{
					MuxConfigPresent: true,
					StreamMuxConfig: &mpeg4audio.StreamMuxConfig{
						Programs: []*mpeg4audio.StreamMuxConfigProgram{{
							Layers: []*mpeg4audio.StreamMuxConfigLayer{{
								AudioSpecificConfig: &mpeg4audio.AudioSpecificConfig{
									Type:          2,
									SampleRate:    48000,
									ChannelConfig: 2,
									ChannelCount:  2, //nolint:staticcheck
								},
								LatmBufferFullness: 255,
							}},
						}},
					},
					Payloads: [][][][]byte{{{{1, 2, 3, 4}}}},
				}.Marshal()
				require.NoError(t, err)

				enc2, err := mpeg4audio.AudioSyncStream{
					AudioMuxElements: [][]byte{enc1},
				}.Marshal()
				require.NoError(t, err)

				_, err = mux.WriteData(&astits.MuxerData{
					PID: 122,
					PES: &astits.PESData{
						Header: &astits.PESHeader{
							OptionalHeader: &astits.PESOptionalHeader{
								MarkerBits:      2,
								PTSDTSIndicator: astits.PTSDTSIndicatorOnlyPTS,
								PTS:             &astits.ClockReference{Base: 90000},
							},
							StreamID: 192,
						},
						Data: enc2,
					},
				})
				require.NoError(t, err)
			}

			r := &mpegts.Reader{R: &buf}
			err := r.Initialize()
			require.NoError(t, err)

			desc, err := ToStream(r, nil, nil)
			require.NoError(t, err)

			switch ca {
			case "h265":
				require.Equal(t, []*description.Media{{
					Type: description.MediaTypeVideo,
					Formats: []format.Format{&format.H265{
						PayloadTyp: 96,
					}},
				}}, desc)

			case "h264":
				require.Equal(t, []*description.Media{{
					Type: description.MediaTypeVideo,
					Formats: []format.Format{&format.H264{
						PayloadTyp:        96,
						PacketizationMode: 1,
					}},
				}}, desc)

			case "mpeg-4 audio latm":
				require.Equal(t, []*description.Media{{
					Type: description.MediaTypeAudio,
					Formats: []format.Format{&format.MPEG4AudioLATM{
						PayloadTyp:     96,
						ProfileLevelID: 30,
						StreamMuxConfig: &mpeg4audio.StreamMuxConfig{
							Programs: []*mpeg4audio.StreamMuxConfigProgram{{
								Layers: []*mpeg4audio.StreamMuxConfigLayer{{
									AudioSpecificConfig: &mpeg4audio.AudioSpecificConfig{
										Type:          2,
										SampleRate:    48000,
										ChannelCount:  2, //nolint:staticcheck
										ChannelConfig: 2,
									},
									LatmBufferFullness: 255,
								}},
							}},
						},
					}},
				}}, desc)
			}
		})
	}
}

func TestToStreamLanguage(t *testing.T) {
	var buf bytes.Buffer
	mux := astits.NewMuxer(context.Background(), &buf)

	err := mux.AddElementaryStream(astits.PMTElementaryStream{
		ElementaryPID: 122,
		StreamType:    astits.StreamTypeH264Video,
		ElementaryStreamDescriptors: []*astits.Descriptor{{
			Length: 4,
			Tag:    astits.DescriptorTagISO639LanguageAndAudioType,
			ISO639LanguageAndAudioType: &astits.DescriptorISO639LanguageAndAudioType{
				Language: []byte("ita"),
			},
		}},
	})
	require.NoError(t, err)

	mux.SetPCRPID(122)

	_, err = mux.WriteTables()
	require.NoError(t, err)

	r := &mpegts.Reader{R: &buf}
	err = r.Initialize()
	require.NoError(t, err)

	medias, err := ToStream(r, nil, nil)
	require.NoError(t, err)
	require.Len(t, medias, 1)
	require.Equal(t, "it", medias[0].Language)
}

func TestToStreamNoSupportedCodecs(t *testing.T) {
	var buf bytes.Buffer
	mux := astits.NewMuxer(context.Background(), &buf)

	err := mux.AddElementaryStream(astits.PMTElementaryStream{
		ElementaryPID: 122,
		StreamType:    astits.StreamTypeDTSAudio,
	})
	require.NoError(t, err)

	mux.SetPCRPID(122)

	_, err = mux.WriteTables()
	require.NoError(t, err)

	r := &mpegts.Reader{R: &buf}
	err = r.Initialize()
	require.NoError(t, err)

	l := test.Logger(func(logger.Level, string, ...any) {
		t.Error("should not happen")
	})
	_, err = ToStream(r, nil, l)
	require.Equal(t, errNoSupportedCodecs, err)
}

func TestToStreamSkipUnsupportedTracks(t *testing.T) {
	var buf bytes.Buffer
	mux := astits.NewMuxer(context.Background(), &buf)

	err := mux.AddElementaryStream(astits.PMTElementaryStream{
		ElementaryPID: 122,
		StreamType:    astits.StreamTypeDTSAudio,
	})
	require.NoError(t, err)

	err = mux.AddElementaryStream(astits.PMTElementaryStream{
		ElementaryPID: 123,
		StreamType:    astits.StreamTypeH264Video,
	})
	require.NoError(t, err)

	mux.SetPCRPID(122)

	_, err = mux.WriteTables()
	require.NoError(t, err)

	r := &mpegts.Reader{R: &buf}
	err = r.Initialize()
	require.NoError(t, err)

	n := 0

	l := test.Logger(func(l logger.Level, format string, args ...any) {
		require.Equal(t, logger.Warn, l)
		if n == 0 {
			require.Equal(t, "skipping track 1 (unsupported codec)", fmt.Sprintf(format, args...))
		}
		n++
	})

	_, err = ToStream(r, nil, l)
	require.NoError(t, err)
}

func TestToStreamTrackTiming(t *testing.T) {
	for _, offset := range []int64{-13500, 13500} {
		t.Run(fmt.Sprint(offset), func(t *testing.T) {
			var buf bytes.Buffer
			video := &mpegts.Track{Codec: &tscodecs.H264{}}
			audio := &mpegts.Track{Codec: &tscodecs.Opus{Desc: &substructs.OpusAudioDescriptor{ChannelConfigCode: 2}}}
			w := &mpegts.Writer{W: &buf, Tracks: []*mpegts.Track{video, audio}}
			require.NoError(t, w.Initialize())

			// Interleave audio 150 ms before or after the first video PTS in one burst.
			require.NoError(t, w.WriteH264(video, 180000, 180000, [][]byte{{5, 1}}))
			require.NoError(t, w.WriteH264(video, 183000, 183000, [][]byte{{1, 2}}))
			require.NoError(t, w.WriteOpus(audio, 180000+offset, [][]byte{{0xf8, 0xff, 0xfe}}))

			r := &mpegts.Reader{R: &buf}
			require.NoError(t, r.Initialize())
			var ss *stream.SubStream
			medias, err := ToStream(r, &ss, test.NilLogger)
			require.NoError(t, err)

			strm := &stream.Stream{
				OrigDesc:          &description.Session{Medias: medias},
				WriteQueueSize:    16,
				UDPMaxPayloadSize: 1462,
				Parent:            test.NilLogger,
			}
			require.NoError(t, strm.Initialize())
			defer strm.Close()

			ss = &stream.SubStream{Stream: strm}
			require.NoError(t, ss.Initialize())

			units := make(chan *unit.Unit, 3)
			reader := &stream.Reader{Parent: test.NilLogger}
			for _, media := range medias {
				reader.OnData(media, media.Formats[0], func(u *unit.Unit) error {
					units <- u
					return nil
				})
			}
			strm.AddReader(reader)
			defer strm.RemoveReader(reader)

			for {
				err = r.Read()
				if errors.Is(err, io.EOF) {
					break
				}
				require.NoError(t, err)
			}
			require.Eventually(t, func() bool {
				return len(units) == 3
			}, time.Second, time.Millisecond)
			first := <-units
			second := <-units
			third := <-units
			require.Equal(t, int64(180000), first.PTS)
			require.Equal(t, (180000+offset)*48000/90000, second.PTS)
			require.Equal(t, int64(183000), third.PTS)
			require.Equal(t, time.Duration(offset)*time.Second/90000, second.NTP.Sub(first.NTP))
			require.Equal(t, time.Second/30, third.NTP.Sub(first.NTP))
		})
	}
}
