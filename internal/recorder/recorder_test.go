package recorder

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	amp4 "github.com/abema/go-mp4"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	rtspformat "github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
	mcodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts"
	tscodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts/codecs"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/recordstore"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/test"
	"github.com/bluenviron/mediamtx/internal/unit"
)

func TestRecorder(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{
		{
			Type: description.MediaTypeVideo,
			Formats: []rtspformat.Format{&rtspformat.H264{
				PayloadTyp:        96,
				PacketizationMode: 1,
			}},
		},
		{
			Type: description.MediaTypeVideo,
			Formats: []rtspformat.Format{&rtspformat.H265{
				PayloadTyp: 96,
			}},
		},
		{
			Type: description.MediaTypeAudio,
			Formats: []rtspformat.Format{&rtspformat.MPEG4Audio{
				PayloadTyp: 96,
				Config: &mpeg4audio.AudioSpecificConfig{
					Type:          2,
					SampleRate:    44100,
					ChannelConfig: 2,
				},
				SizeLength:       13,
				IndexLength:      3,
				IndexDeltaLength: 3,
			}},
		},
		{
			Type: description.MediaTypeAudio,
			Formats: []rtspformat.Format{&rtspformat.G711{
				PayloadTyp:   8,
				MULaw:        false,
				SampleRate:   8000,
				ChannelCount: 1,
			}},
		},
		{
			Type: description.MediaTypeAudio,
			Formats: []rtspformat.Format{&rtspformat.LPCM{
				PayloadTyp:   96,
				BitDepth:     16,
				SampleRate:   44100,
				ChannelCount: 2,
			}},
		},
	}}

	writeToStream := func(subStream *stream.SubStream, startDTS int64, startNTP time.Time) {
		for i := range 2 {
			pts := startDTS + int64(i)*100*90000/1000
			ntp := startNTP.Add(time.Duration(i*100) * time.Millisecond)

			subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
				PTS: pts,
				NTP: ntp,
				Payload: unit.PayloadH264{
					test.FormatH264.SPS,
					test.FormatH264.PPS,
					{5}, // IDR
				},
			})

			subStream.WriteUnit(desc.Medias[1], desc.Medias[1].Formats[0], &unit.Unit{
				PTS: pts,
				Payload: unit.PayloadH265{
					{
						0x40, 0x01, 0x0c, 0x01, 0xff, 0xff, 0x01, 0x60,
						0x00, 0x00, 0x03, 0x00, 0x90, 0x00, 0x00, 0x03,
						0x00, 0x00, 0x03, 0x00, 0x78, 0xba, 0x02, 0x40,
					},
					{
						0x42, 0x01, 0x01, 0x01, 0x60, 0x00, 0x00, 0x03,
						0x00, 0x90, 0x00, 0x00, 0x03, 0x00, 0x00, 0x03,
						0x00, 0x78, 0xa0, 0x03, 0xc0, 0x80, 0x11, 0x07,
						0xcb, 0x96, 0xe9, 0x29, 0x30, 0xbc, 0x05, 0xa0,
						0x20, 0x00, 0x00, 0x03, 0x00, 0x20, 0x00, 0x00,
						0x03, 0x03, 0xc1,
					},
					{
						0x44, 0x01, 0xc0, 0x73, 0xc1, 0x89,
					},
					{0x26, 0x1, 0xaf, 0x8, 0x42, 0x23, 0x48, 0x8a, 0x43, 0xe2},
				},
			})

			subStream.WriteUnit(desc.Medias[2], desc.Medias[2].Formats[0], &unit.Unit{
				PTS:     pts * int64(desc.Medias[2].Formats[0].ClockRate()) / 90000,
				Payload: unit.PayloadMPEG4Audio{{1, 2, 3, 4}},
			})

			subStream.WriteUnit(desc.Medias[3], desc.Medias[3].Formats[0], &unit.Unit{
				PTS:     pts * int64(desc.Medias[3].Formats[0].ClockRate()) / 90000,
				Payload: unit.PayloadG711{1, 2, 3, 4},
			})

			subStream.WriteUnit(desc.Medias[4], desc.Medias[4].Formats[0], &unit.Unit{
				PTS:     pts * int64(desc.Medias[4].Formats[0].ClockRate()) / 90000,
				Payload: unit.PayloadLPCM{1, 2, 3, 4},
			})
		}
	}

	for _, ca := range []string{"fmp4", "mpegts"} {
		t.Run(ca, func(t *testing.T) {
			strm := &stream.Stream{
				OrigDesc:          desc,
				WriteQueueSize:    512,
				UDPMaxPayloadSize: 1462,
				Parent:            test.NilLogger,
			}
			err := strm.Initialize()
			require.NoError(t, err)
			defer strm.Close()

			subStream := &stream.SubStream{
				Stream:        strm,
				UseRTPPackets: false,
			}
			err = subStream.Initialize()
			require.NoError(t, err)

			dir := t.TempDir()

			recordPath := filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f")

			segCreated := make(chan struct{}, 4)
			segDone := make(chan struct{}, 4)

			var f conf.RecordFormat
			if ca == "fmp4" {
				f = conf.RecordFormatFMP4
			} else {
				f = conf.RecordFormatMPEGTS
			}

			var ext string
			if ca == "fmp4" {
				ext = "mp4"
			} else {
				ext = "ts"
			}

			n := 0

			w := &Recorder{
				location:        time.UTC,
				PathFormat:      recordPath,
				Format:          f,
				PartDuration:    100 * time.Millisecond,
				MaxPartSize:     50 * 1024 * 1024,
				SegmentDuration: 1 * time.Second,
				PathName:        "mypath",
				Stream:          strm,
				OnSegmentCreate: func(segPath string) {
					switch n {
					case 0:
						require.Equal(t, filepath.Join(dir, "mypath", "2008-05-20_22-15-25-000000."+ext), segPath)
					case 1:
						require.Equal(t, filepath.Join(dir, "mypath", "2008-05-20_22-15-27-000000."+ext), segPath)
					default:
						require.Equal(t, filepath.Join(dir, "mypath", "2010-05-20_22-15-25-000000."+ext), segPath)
					}
					segCreated <- struct{}{}
				},
				OnSegmentComplete: func(segPath string, du time.Duration) {
					switch n {
					case 0:
						require.Equal(t, filepath.Join(dir, "mypath", "2008-05-20_22-15-25-000000."+ext), segPath)
						require.Equal(t, 2*time.Second, du)
					case 1:
						require.Equal(t, filepath.Join(dir, "mypath", "2008-05-20_22-15-27-000000."+ext), segPath)
						require.Equal(t, 100*time.Millisecond, du)
					default:
						require.Equal(t, filepath.Join(dir, "mypath", "2010-05-20_22-15-25-000000."+ext), segPath)
						require.Equal(t, 100*time.Millisecond, du)
					}
					n++
					segDone <- struct{}{}
				},
				Parent:       test.NilLogger,
				restartPause: 1 * time.Millisecond,
			}
			w.Initialize()

			writeToStream(subStream,
				50*90000,
				time.Date(2008, 5, 20, 22, 15, 25, 0, time.UTC))

			writeToStream(subStream,
				52*90000,
				time.Date(2008, 5, 20, 22, 15, 27, 0, time.UTC))

			// simulate a write error
			subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
				PTS: 0,
				Payload: unit.PayloadH264{
					{5}, // IDR
				},
			})

			for range 2 {
				<-segCreated
				<-segDone
			}

			if ca == "fmp4" {
				var init fmp4.Init

				func() {
					f, err2 := os.Open(filepath.Join(dir, "mypath", "2008-05-20_22-15-25-000000."+ext))
					require.NoError(t, err2)
					defer f.Close()

					err2 = init.Unmarshal(f)
					require.NoError(t, err2)
				}()

				require.Equal(t, fmp4.Init{
					Tracks: []*fmp4.InitTrack{
						{
							ID:        1,
							TimeScale: 90000,
							Codec: &mcodecs.H264{
								SPS: test.FormatH264.SPS,
								PPS: test.FormatH264.PPS,
							},
						},
						{
							ID:        2,
							TimeScale: 90000,
							Codec: &mcodecs.H265{
								VPS: []byte{
									0x40, 0x01, 0x0c, 0x01, 0xff, 0xff, 0x01, 0x60,
									0x00, 0x00, 0x03, 0x00, 0x90, 0x00, 0x00, 0x03,
									0x00, 0x00, 0x03, 0x00, 0x78, 0xba, 0x02, 0x40,
								},
								SPS: []byte{
									0x42, 0x01, 0x01, 0x01, 0x60, 0x00, 0x00, 0x03,
									0x00, 0x90, 0x00, 0x00, 0x03, 0x00, 0x00, 0x03,
									0x00, 0x78, 0xa0, 0x03, 0xc0, 0x80, 0x11, 0x07,
									0xcb, 0x96, 0xe9, 0x29, 0x30, 0xbc, 0x05, 0xa0,
									0x20, 0x00, 0x00, 0x03, 0x00, 0x20, 0x00, 0x00,
									0x03, 0x03, 0xc1,
								},
								PPS: []byte{
									0x44, 0x01, 0xc0, 0x73, 0xc1, 0x89,
								},
							},
						},
						{
							ID:        3,
							TimeScale: 44100,
							Codec: &mcodecs.MPEG4Audio{
								Config: mpeg4audio.AudioSpecificConfig{
									Type:          2,
									SampleRate:    44100,
									ChannelCount:  2, //nolint:staticcheck
									ChannelConfig: 2,
								},
							},
						},
						{
							ID:        4,
							TimeScale: 8000,
							Codec: &mcodecs.LPCM{
								BitDepth:     16,
								SampleRate:   8000,
								ChannelCount: 1,
							},
						},
						{
							ID:        5,
							TimeScale: 44100,
							Codec: &mcodecs.LPCM{
								BitDepth:     16,
								SampleRate:   44100,
								ChannelCount: 2,
							},
						},
					},
					UserData: []amp4.IBox{
						&recordstore.Mtxi{
							StreamID: init.UserData[0].(*recordstore.Mtxi).StreamID,
							DTS:      50000000000,
							NTP:      1211321725000000000,
						},
					},
				}, init)

				_, err = os.Stat(filepath.Join(dir, "mypath", "2008-05-20_22-15-27-000000."+ext))
				require.NoError(t, err)
			} else {
				_, err = os.Stat(filepath.Join(dir, "mypath", "2008-05-20_22-15-25-000000."+ext))
				require.NoError(t, err)

				_, err = os.Stat(filepath.Join(dir, "mypath", "2008-05-20_22-15-27-000000."+ext))
				require.NoError(t, err)
			}

			time.Sleep(50 * time.Millisecond)

			writeToStream(subStream,
				300*90000,
				time.Date(2010, 5, 20, 22, 15, 25, 0, time.UTC))

			time.Sleep(50 * time.Millisecond)

			w.Close()

			<-segCreated
			<-segDone

			_, err = os.Stat(filepath.Join(dir, "mypath", "2010-05-20_22-15-25-000000."+ext))
			require.NoError(t, err)

			if ca == "fmp4" {
				var byts []byte
				byts, err = os.ReadFile(filepath.Join(dir, "mypath", "2008-05-20_22-15-25-000000.mp4"))
				require.NoError(t, err)

				var parts fmp4.Parts
				err = parts.Unmarshal(byts)
				require.NoError(t, err)

				for _, part := range parts {
					for _, track := range part.Tracks {
						track.Samples = nil
					}
				}

				require.Equal(t, fmp4.Parts{
					{
						Tracks: []*fmp4.PartTrack{{
							ID: 1,
						}},
					},
					{
						SequenceNumber: 1,
						Tracks: []*fmp4.PartTrack{{
							ID: 2,
						}},
					},
					{
						SequenceNumber: 2,
						Tracks: []*fmp4.PartTrack{{
							ID: 3,
						}},
					},
					{
						SequenceNumber: 3,
						Tracks: []*fmp4.PartTrack{{
							ID: 4,
						}},
					},
					{
						SequenceNumber: 4,
						Tracks: []*fmp4.PartTrack{{
							ID: 5,
						}},
					},
					{
						SequenceNumber: 5,
						Tracks: []*fmp4.PartTrack{{
							ID:       1,
							BaseTime: 9000,
						}},
					},
				}, parts)
			}
		})
	}
}

func TestRecorderFMP4NegativeInitialDTS(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{
		{
			Type: description.MediaTypeVideo,
			Formats: []rtspformat.Format{&rtspformat.H264{
				PayloadTyp:        96,
				PacketizationMode: 1,
			}},
		},
		{
			Type: description.MediaTypeAudio,
			Formats: []rtspformat.Format{&rtspformat.MPEG4Audio{
				PayloadTyp: 96,
				Config: &mpeg4audio.AudioSpecificConfig{
					Type:          2,
					SampleRate:    44100,
					ChannelConfig: 2,
				},
				SizeLength:       13,
				IndexLength:      3,
				IndexDeltaLength: 3,
			}},
		},
	}}

	strm := &stream.Stream{
		OrigDesc:          desc,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	subStream := &stream.SubStream{
		Stream:        strm,
		UseRTPPackets: false,
	}
	err = subStream.Initialize()
	require.NoError(t, err)

	dir := t.TempDir()

	recordPath := filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f")

	w := &Recorder{
		location:        time.UTC,
		PathFormat:      recordPath,
		Format:          conf.RecordFormatFMP4,
		PartDuration:    100 * time.Millisecond,
		MaxPartSize:     50 * 1024 * 1024,
		SegmentDuration: 1 * time.Second,
		PathName:        "mypath",
		Stream:          strm,
		Parent:          test.NilLogger,
	}
	w.Initialize()

	for i := range 3 {
		subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
			PTS: -50*90000/1000 + (int64(i) * 200 * 90000 / 1000),
			NTP: time.Date(2008, 5, 20, 22, 15, 25, 0, time.UTC),
			Payload: unit.PayloadH264{
				test.FormatH264.SPS,
				test.FormatH264.PPS,
				{5}, // IDR
			},
		})

		subStream.WriteUnit(desc.Medias[1], desc.Medias[1].Formats[0], &unit.Unit{
			PTS:     -100*44100/1000 + (int64(i) * 200 * 44100 / 1000),
			Payload: unit.PayloadMPEG4Audio{{1, 2, 3, 4}},
		})
	}

	time.Sleep(50 * time.Millisecond)

	w.Close()

	byts, err := os.ReadFile(filepath.Join(dir, "mypath", "2008-05-20_22-15-25-000000.mp4"))
	require.NoError(t, err)

	var parts fmp4.Parts
	err = parts.Unmarshal(byts)
	require.NoError(t, err)

	found := false

	for _, part := range parts {
		for _, track := range part.Tracks {
			if track.ID == 2 {
				require.Equal(t, uint64(6615), track.BaseTime)
				found = true
			}
		}
	}

	require.True(t, found)
}

func TestRecorderFMP4H264RecoveryPoint(t *testing.T) {
	forma := &rtspformat.H264{
		PayloadTyp:        96,
		PacketizationMode: 1,
		SPS: []byte{
			0x67, 0x64, 0x00, 0x28, 0xac, 0xd9, 0x40, 0x78,
			0x02, 0x27, 0xe5, 0x84, 0x00, 0x00, 0x03, 0x00,
			0x04, 0x00, 0x00, 0x03, 0x00, 0xf0, 0x3c, 0x60,
			0xc6, 0x58,
		},
		PPS: []byte{0x68, 0xce, 0x3c, 0x80},
	}

	desc := &description.Session{Medias: []*description.Media{{
		Type:    description.MediaTypeVideo,
		Formats: []rtspformat.Format{forma},
	}}}

	strm := &stream.Stream{
		OrigDesc:          desc,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	subStream := &stream.SubStream{
		Stream:        strm,
		UseRTPPackets: false,
	}
	err = subStream.Initialize()
	require.NoError(t, err)

	dir := t.TempDir()

	recordPath := filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f")

	w := &Recorder{
		location:        time.UTC,
		PathFormat:      recordPath,
		Format:          conf.RecordFormatFMP4,
		PartDuration:    100 * time.Millisecond,
		MaxPartSize:     50 * 1024 * 1024,
		SegmentDuration: 1 * time.Second,
		PathName:        "mypath",
		Stream:          strm,
		Parent:          test.NilLogger,
	}
	w.Initialize()

	// the stream has no IDR, random access is signaled by a recovery point SEI
	payloads := []unit.PayloadH264{
		{
			{0x06, 0x06, 0x01, 0xc4, 0x80},
			{0x41, 0xe0, 0x04},
		},
		{{0x41, 0x9a, 0x21, 0x6c, 0x45, 0xff}},
		{{0x41, 0x9a, 0x42, 0x3c, 0x21, 0x93}},
		{{0x41, 0x9a, 0x63, 0x49, 0xe1, 0x0f}},
	}

	for i, payload := range payloads {
		subStream.WriteUnit(desc.Medias[0], forma, &unit.Unit{
			PTS:     int64(i) * 3000,
			NTP:     time.Date(2008, 5, 20, 22, 15, 25, 0, time.UTC),
			Payload: payload,
		})
	}

	time.Sleep(50 * time.Millisecond)

	w.Close()

	byts, err := os.ReadFile(filepath.Join(dir, "mypath", "2008-05-20_22-15-25-000000.mp4"))
	require.NoError(t, err)

	var parts fmp4.Parts
	err = parts.Unmarshal(byts)
	require.NoError(t, err)

	var samples []*fmp4.Sample
	for _, part := range parts {
		for _, track := range part.Tracks {
			samples = append(samples, track.Samples...)
		}
	}

	require.Len(t, samples, 3)
	require.False(t, samples[0].IsNonSyncSample)
	require.True(t, samples[1].IsNonSyncSample)
	require.True(t, samples[2].IsNonSyncSample)
}

func TestRecorderFMP4VP9Size(t *testing.T) {
	forma := &rtspformat.VP9{
		PayloadTyp: 96,
	}

	desc := &description.Session{Medias: []*description.Media{{
		Type:    description.MediaTypeVideo,
		Formats: []rtspformat.Format{forma},
	}}}

	strm := &stream.Stream{
		OrigDesc:          desc,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	subStream := &stream.SubStream{
		Stream:        strm,
		UseRTPPackets: false,
	}
	err = subStream.Initialize()
	require.NoError(t, err)

	dir := t.TempDir()

	recordPath := filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f")

	w := &Recorder{
		location:        time.UTC,
		PathFormat:      recordPath,
		Format:          conf.RecordFormatFMP4,
		PartDuration:    100 * time.Millisecond,
		MaxPartSize:     50 * 1024 * 1024,
		SegmentDuration: 1 * time.Second,
		PathName:        "mypath",
		Stream:          strm,
		Parent:          test.NilLogger,
	}
	w.Initialize()

	// key frames of a 1920x804 stream
	for i := range 2 {
		subStream.WriteUnit(desc.Medias[0], forma, &unit.Unit{
			PTS: int64(i) * 3000,
			NTP: time.Date(2008, 5, 20, 22, 15, 25, 0, time.UTC),
			Payload: unit.PayloadVP9{
				0x82, 0x49, 0x83, 0x42, 0x00, 0x77, 0xf0, 0x32,
				0x34, 0x30, 0x38, 0x24, 0x1c, 0x19, 0x40, 0x18,
				0x03, 0x40, 0x5f, 0xb4,
			},
		})
	}

	time.Sleep(50 * time.Millisecond)

	w.Close()

	var init fmp4.Init

	func() {
		f, err2 := os.Open(filepath.Join(dir, "mypath", "2008-05-20_22-15-25-000000.mp4"))
		require.NoError(t, err2)
		defer f.Close()

		err2 = init.Unmarshal(f)
		require.NoError(t, err2)
	}()

	require.Equal(t, []*fmp4.InitTrack{{
		ID:        1,
		TimeScale: 90000,
		Codec: &mcodecs.VP9{
			Width:             1920,
			Height:            804,
			Profile:           0,
			BitDepth:          8,
			ChromaSubsampling: 1,
		},
	}}, init.Tracks)
}

func TestRecorderFMP4MPEG1AudioDuration(t *testing.T) {
	forma := &rtspformat.MPEG1Audio{}

	desc := &description.Session{Medias: []*description.Media{{
		Type:    description.MediaTypeAudio,
		Formats: []rtspformat.Format{forma},
	}}}

	strm := &stream.Stream{
		OrigDesc:          desc,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	subStream := &stream.SubStream{
		Stream:        strm,
		UseRTPPackets: false,
	}
	err = subStream.Initialize()
	require.NoError(t, err)

	dir := t.TempDir()

	recordPath := filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f")

	w := &Recorder{
		location:        time.UTC,
		PathFormat:      recordPath,
		Format:          conf.RecordFormatFMP4,
		PartDuration:    100 * time.Millisecond,
		MaxPartSize:     50 * 1024 * 1024,
		SegmentDuration: 1 * time.Second,
		PathName:        "mypath",
		Stream:          strm,
		Parent:          test.NilLogger,
	}
	w.Initialize()

	// frames of 1152 samples at 44100 Hz are 2351 ticks apart
	for i := range 3 {
		subStream.WriteUnit(desc.Medias[0], forma, &unit.Unit{
			PTS: int64(i) * 2 * 2351,
			NTP: time.Date(2008, 5, 20, 22, 15, 25, 0, time.UTC),
			Payload: unit.PayloadMPEG1Audio{
				{0xff, 0xfb, 0x90, 0x00, 0x00},
				{0xff, 0xfb, 0x90, 0x00, 0x00},
			},
		})
	}

	time.Sleep(50 * time.Millisecond)

	w.Close()

	byts, err := os.ReadFile(filepath.Join(dir, "mypath", "2008-05-20_22-15-25-000000.mp4"))
	require.NoError(t, err)

	var parts fmp4.Parts
	err = parts.Unmarshal(byts)
	require.NoError(t, err)

	var samples []*fmp4.Sample
	for _, part := range parts {
		for _, track := range part.Tracks {
			samples = append(samples, track.Samples...)
		}
	}

	require.Len(t, samples, 5)
	for _, sample := range samples {
		require.Equal(t, uint32(2351), sample.Duration)
	}
}

func TestRecorderMPEGTSOpusChannelCount(t *testing.T) {
	for _, channelCount := range []int{1, 2, 6} {
		t.Run(fmt.Sprintf("%d", channelCount), func(t *testing.T) {
			forma := &rtspformat.Opus{
				PayloadTyp:   96,
				ChannelCount: channelCount,
			}

			desc := &description.Session{Medias: []*description.Media{{
				Type:    description.MediaTypeAudio,
				Formats: []rtspformat.Format{forma},
			}}}

			strm := &stream.Stream{
				OrigDesc:          desc,
				WriteQueueSize:    512,
				UDPMaxPayloadSize: 1462,
				Parent:            test.NilLogger,
			}
			err := strm.Initialize()
			require.NoError(t, err)
			defer strm.Close()

			subStream := &stream.SubStream{
				Stream:        strm,
				UseRTPPackets: false,
			}
			err = subStream.Initialize()
			require.NoError(t, err)

			dir := t.TempDir()

			recordPath := filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f")

			w := &Recorder{
				location:        time.UTC,
				PathFormat:      recordPath,
				Format:          conf.RecordFormatMPEGTS,
				PartDuration:    100 * time.Millisecond,
				MaxPartSize:     50 * 1024 * 1024,
				SegmentDuration: 1 * time.Second,
				PathName:        "mypath",
				Stream:          strm,
				Parent:          test.NilLogger,
			}
			w.Initialize()

			for i := range 3 {
				subStream.WriteUnit(desc.Medias[0], forma, &unit.Unit{
					PTS: int64(i) * 960,
					NTP: time.Date(2008, 5, 20, 22, 15, 25, 0, time.UTC),
					Payload: unit.PayloadOpus{
						{0xf8, 0xff, 0xfe},
					},
				})
			}

			time.Sleep(50 * time.Millisecond)

			w.Close()

			byts, err := os.ReadFile(filepath.Join(dir, "mypath", "2008-05-20_22-15-25-000000.ts"))
			require.NoError(t, err)

			r := &mpegts.Reader{R: bytes.NewReader(byts)}
			err = r.Initialize()
			require.NoError(t, err)

			tracks := r.Tracks()
			require.Len(t, tracks, 1)

			codec, ok := tracks[0].Codec.(*tscodecs.Opus)
			require.True(t, ok)
			require.NotNil(t, codec.Desc)
			require.Equal(t, channelCount, codec.Desc.ChannelCount())
		})
	}
}

func TestRecorderFMP4NegativeDTSDiff(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{
		{
			Type: description.MediaTypeVideo,
			Formats: []rtspformat.Format{&rtspformat.MPEG4Audio{
				PayloadTyp: 96,
				Config: &mpeg4audio.AudioSpecificConfig{
					Type:          2,
					SampleRate:    44100,
					ChannelConfig: 2,
				},
				SizeLength:       13,
				IndexLength:      3,
				IndexDeltaLength: 3,
			}},
		},
	}}

	strm := &stream.Stream{
		OrigDesc:          desc,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	subStream := &stream.SubStream{
		Stream:        strm,
		UseRTPPackets: false,
	}
	err = subStream.Initialize()
	require.NoError(t, err)

	dir := t.TempDir()

	recordPath := filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f")

	w := &Recorder{
		location:        time.UTC,
		PathFormat:      recordPath,
		Format:          conf.RecordFormatFMP4,
		PartDuration:    100 * time.Millisecond,
		MaxPartSize:     50 * 1024 * 1024,
		SegmentDuration: 2 * time.Second,
		PathName:        "mypath",
		Stream:          strm,
		Parent:          test.NilLogger,
	}
	w.Initialize()

	subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
		PTS:     44100,
		NTP:     time.Date(2008, 5, 20, 22, 15, 25, 0, time.UTC),
		Payload: unit.PayloadMPEG4Audio{{1, 2}},
	})

	subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
		PTS:     3 * 44100,
		NTP:     time.Date(2008, 5, 20, 22, 15, 25, 0, time.UTC),
		Payload: unit.PayloadMPEG4Audio{{1, 2}},
	})

	subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
		PTS:     2 * 44100,
		NTP:     time.Date(2008, 5, 20, 22, 15, 25, 0, time.UTC),
		Payload: unit.PayloadMPEG4Audio{{1, 2}},
	})

	subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
		PTS:     4 * 44100,
		NTP:     time.Date(2008, 5, 20, 22, 15, 25, 0, time.UTC),
		Payload: unit.PayloadMPEG4Audio{{1, 2}},
	})

	time.Sleep(50 * time.Millisecond)

	w.Close()

	byts, err := os.ReadFile(filepath.Join(dir, "mypath", "2008-05-20_22-15-25-000000.mp4"))
	require.NoError(t, err)

	var parts fmp4.Parts
	err = parts.Unmarshal(byts)
	require.NoError(t, err)

	require.Equal(t, fmp4.Parts{{
		Tracks: []*fmp4.PartTrack{{
			ID: 1,
			Samples: []*fmp4.Sample{
				{
					Payload: []byte{1, 2},
				},
				{
					Duration: 44100,
					Payload:  []byte{1, 2},
				},
			},
		}},
	}}, parts)
}

// TestRecorderFMP4TimestampJump reproduces a stream-time discontinuity (e.g. an
// RTP timestamp jump after packet loss) while absolute time keeps advancing
// normally. The sample preceding the jump must not be given a duration equal to
// the size of the jump, which would otherwise make the recorder report (and
// stamp into the fMP4 header) a multi-hour segment duration before the drift
// detector resets the recording on the following sample.
func TestRecorderFMP4TimestampJump(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{
		{
			Type: description.MediaTypeVideo,
			Formats: []rtspformat.Format{&rtspformat.H264{
				PayloadTyp:        96,
				PacketizationMode: 1,
			}},
		},
	}}

	strm := &stream.Stream{
		OrigDesc:          desc,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	subStream := &stream.SubStream{
		Stream:        strm,
		UseRTPPackets: false,
	}
	err = subStream.Initialize()
	require.NoError(t, err)

	dir := t.TempDir()
	recordPath := filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f")

	segDone := make(chan struct{}, 10)
	var mutex sync.Mutex
	var reported []time.Duration

	w := &Recorder{
		PathFormat:      recordPath,
		Format:          conf.RecordFormatFMP4,
		PartDuration:    100 * time.Millisecond,
		MaxPartSize:     50 * 1024 * 1024,
		SegmentDuration: 1 * time.Second,
		PathName:        "mypath",
		Stream:          strm,
		OnSegmentComplete: func(_ string, d time.Duration) {
			mutex.Lock()
			reported = append(reported, d)
			mutex.Unlock()
			select {
			case segDone <- struct{}{}:
			default:
			}
		},
		Parent:       test.NilLogger,
		restartPause: 10 * time.Millisecond,
	}
	w.Initialize()

	startNTP := time.Date(2008, 5, 20, 22, 15, 25, 0, time.UTC)

	writeSample := func(dts int64, ntp time.Time) {
		subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
			PTS: dts,
			NTP: ntp,
			Payload: unit.PayloadH264{
				test.FormatH264.SPS,
				test.FormatH264.PPS,
				{5}, // IDR
			},
		})
	}

	const step = int64(90000 / 10) // 100ms at 90kHz

	// 15 samples, 100ms apart in both stream time and absolute time: crosses the
	// 1s segment boundary, so a well-formed ~1s segment is completed.
	for i := range 15 {
		writeSample(int64(i)*step, startNTP.Add(time.Duration(i)*100*time.Millisecond))
	}

	// A sample whose stream time jumps ~2h ahead while absolute time advances
	// normally -- the RTP-discontinuity signature.
	jumpDTS := int64(15)*step + int64(2*3600)*90000
	writeSample(jumpDTS, startNTP.Add(1600*time.Millisecond))

	// Two further samples to drive the drift-reset path.
	writeSample(jumpDTS+step, startNTP.Add(1700*time.Millisecond))
	writeSample(jumpDTS+2*step, startNTP.Add(1800*time.Millisecond))

	select {
	case <-segDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for a completed segment")
	}

	time.Sleep(100 * time.Millisecond)
	w.Close()

	mutex.Lock()
	defer mutex.Unlock()
	require.NotEmpty(t, reported)
	for _, d := range reported {
		require.Less(t, d, 5*time.Second,
			"segment duration inflated by timestamp jump: %v", d)
	}
}

func TestRecorderSkipTracksPartial(t *testing.T) {
	for _, ca := range []string{"fmp4", "mpegts"} {
		t.Run(ca, func(t *testing.T) {
			desc := &description.Session{Medias: []*description.Media{
				{
					Type:    description.MediaTypeVideo,
					Formats: []rtspformat.Format{&rtspformat.H264{PacketizationMode: 1}},
				},
				{
					Type:    description.MediaTypeVideo,
					Formats: []rtspformat.Format{&rtspformat.VP8{}},
				},
			}}

			strm := &stream.Stream{
				OrigDesc:          desc,
				WriteQueueSize:    512,
				UDPMaxPayloadSize: 1462,
				Parent:            test.NilLogger,
			}
			err := strm.Initialize()
			require.NoError(t, err)
			defer strm.Close()

			subStream := &stream.SubStream{
				Stream:        strm,
				UseRTPPackets: false,
			}
			err = subStream.Initialize()
			require.NoError(t, err)

			dir := t.TempDir()

			recordPath := filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f")

			n := 0

			l := test.Logger(func(l logger.Level, format string, args ...any) {
				if n == 0 {
					require.Equal(t, logger.Warn, l)
					require.Equal(t, "[recorder] skipping track 2 (VP8)", fmt.Sprintf(format, args...))
				}
				n++
			})

			var fo conf.RecordFormat
			if ca == "fmp4" {
				fo = conf.RecordFormatFMP4
			} else {
				fo = conf.RecordFormatMPEGTS
			}

			w := &Recorder{
				location:        time.UTC,
				PathFormat:      recordPath,
				Format:          fo,
				PartDuration:    100 * time.Millisecond,
				MaxPartSize:     50 * 1024 * 1024,
				SegmentDuration: 1 * time.Second,
				PathName:        "mypath",
				Stream:          strm,
				Parent:          l,
			}
			w.Initialize()
			defer w.Close()

			require.Equal(t, 2, n)
		})
	}
}

func TestRecorderSkipTracksFull(t *testing.T) {
	for _, ca := range []string{"fmp4", "mpegts"} {
		t.Run(ca, func(t *testing.T) {
			desc := &description.Session{Medias: []*description.Media{
				{
					Type:    description.MediaTypeVideo,
					Formats: []rtspformat.Format{&rtspformat.VP8{}},
				},
			}}

			strm := &stream.Stream{
				OrigDesc:          desc,
				WriteQueueSize:    512,
				UDPMaxPayloadSize: 1462,
				Parent:            test.NilLogger,
			}
			err := strm.Initialize()
			require.NoError(t, err)
			defer strm.Close()

			subStream := &stream.SubStream{
				Stream:        strm,
				UseRTPPackets: false,
			}
			err = subStream.Initialize()
			require.NoError(t, err)

			dir := t.TempDir()

			recordPath := filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f")

			n := 0

			l := test.Logger(func(l logger.Level, format string, args ...any) {
				if n == 0 {
					require.Equal(t, logger.Warn, l)
					require.Equal(t, "[recorder] no supported tracks found, skipping recording", fmt.Sprintf(format, args...))
				}
				n++
			})

			var fo conf.RecordFormat
			if ca == "fmp4" {
				fo = conf.RecordFormatFMP4
			} else {
				fo = conf.RecordFormatMPEGTS
			}

			w := &Recorder{
				location:        time.UTC,
				PathFormat:      recordPath,
				Format:          fo,
				PartDuration:    100 * time.Millisecond,
				MaxPartSize:     50 * 1024 * 1024,
				SegmentDuration: 1 * time.Second,
				PathName:        "mypath",
				Stream:          strm,
				Parent:          l,
			}
			w.Initialize()
			defer w.Close()

			require.Equal(t, 1, n)
		})
	}
}

func TestRecorderFMP4SegmentSwitch(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{
		{
			Type:    description.MediaTypeVideo,
			Formats: []rtspformat.Format{test.FormatH264},
		},
		{
			Type:    description.MediaTypeAudio,
			Formats: []rtspformat.Format{test.FormatMPEG4Audio},
		},
	}}

	strm := &stream.Stream{
		OrigDesc:          desc,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	subStream := &stream.SubStream{
		Stream:        strm,
		UseRTPPackets: false,
	}
	err = subStream.Initialize()
	require.NoError(t, err)

	dir := t.TempDir()

	n := 0

	w := &Recorder{
		location:        time.UTC,
		PathFormat:      filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f"),
		Format:          conf.RecordFormatFMP4,
		PartDuration:    100 * time.Millisecond,
		MaxPartSize:     50 * 1024 * 1024,
		SegmentDuration: 1 * time.Second,
		PathName:        "mypath",
		Stream:          strm,
		Parent:          test.NilLogger,
		OnSegmentCreate: func(segPath string) {
			switch n {
			case 0:
				require.Equal(t, filepath.Join(dir, "mypath", "2008-05-20_22-15-25-000000.mp4"), segPath)
			case 1:
				require.Equal(t, filepath.Join(dir, "mypath", "2008-05-20_22-15-25-700000.mp4"), segPath) // +0.7s
			}
			n++
		},
	}
	w.Initialize()

	pts := 50 * time.Second
	ntp := time.Date(2008, 5, 20, 22, 15, 25, 0, time.UTC)

	subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
		PTS: int64(pts) * 90000 / int64(time.Second),
		NTP: ntp,
		Payload: unit.PayloadH264{
			{5}, // IDR
		},
	})

	pts += 700 * time.Millisecond
	ntp = ntp.Add(700 * time.Millisecond)

	subStream.WriteUnit(desc.Medias[1], desc.Medias[1].Formats[0], &unit.Unit{ // segment switch should happen here
		PTS:     int64(pts) * 44100 / int64(time.Second),
		NTP:     ntp,
		Payload: unit.PayloadMPEG4Audio{{1, 2}},
	})

	pts += 400 * time.Millisecond
	ntp = ntp.Add(400 * time.Millisecond)

	subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
		PTS: int64(pts) * 90000 / int64(time.Second),
		NTP: ntp,
		Payload: unit.PayloadH264{
			{5}, // IDR
		},
	})

	pts += 100 * time.Millisecond
	ntp = ntp.Add(100 * time.Millisecond)

	subStream.WriteUnit(desc.Medias[1], desc.Medias[1].Formats[0], &unit.Unit{
		PTS:     int64(pts) * 44100 / int64(time.Second),
		NTP:     ntp,
		Payload: unit.PayloadMPEG4Audio{{3, 4}},
	})

	pts += 400 * time.Millisecond
	ntp = ntp.Add(400 * time.Millisecond)

	subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
		PTS: int64(pts) * 90000 / int64(time.Second),
		NTP: ntp,
		Payload: unit.PayloadH264{
			{5}, // IDR
		},
	})

	time.Sleep(100 * time.Millisecond)

	w.Close()

	require.Equal(t, 2, n)
}

func TestRecorderTimeDriftDetector(t *testing.T) {
	for _, ca := range []string{"fmp4", "mpegts"} {
		t.Run(ca, func(t *testing.T) {
			desc := &description.Session{Medias: []*description.Media{
				{
					Type: description.MediaTypeVideo,
					Formats: []rtspformat.Format{&rtspformat.H264{
						PayloadTyp:        96,
						PacketizationMode: 1,
					}},
				},
				{
					Type: description.MediaTypeAudio,
					Formats: []rtspformat.Format{&rtspformat.MPEG4Audio{
						PayloadTyp: 96,
						Config: &mpeg4audio.AudioSpecificConfig{
							Type:          2,
							SampleRate:    44100,
							ChannelConfig: 2,
						},
						SizeLength:       13,
						IndexLength:      3,
						IndexDeltaLength: 3,
					}},
				},
			}}

			strm := &stream.Stream{
				OrigDesc:          desc,
				WriteQueueSize:    512,
				UDPMaxPayloadSize: 1462,
				Parent:            test.NilLogger,
			}
			err := strm.Initialize()
			require.NoError(t, err)
			defer strm.Close()

			subStream := &stream.SubStream{
				Stream:        strm,
				UseRTPPackets: false,
			}
			err = subStream.Initialize()
			require.NoError(t, err)

			dir := t.TempDir()

			recordPath := filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f")

			var ext string
			if ca == "fmp4" {
				ext = "mp4"
			} else {
				ext = "ts"
			}

			segCreated := make(chan struct{}, 10)
			segDone := make(chan struct{}, 10)

			var f conf.RecordFormat
			if ca == "fmp4" {
				f = conf.RecordFormatFMP4
			} else {
				f = conf.RecordFormatMPEGTS
			}

			w := &Recorder{
				location:        time.UTC,
				PathFormat:      recordPath,
				Format:          f,
				PartDuration:    100 * time.Millisecond,
				MaxPartSize:     50 * 1024 * 1024,
				SegmentDuration: 1 * time.Second,
				PathName:        "mypath",
				Stream:          strm,
				OnSegmentCreate: func(_ string) {
					select {
					case segCreated <- struct{}{}:
					default:
					}
				},
				OnSegmentComplete: func(_ string, _ time.Duration) {
					select {
					case segDone <- struct{}{}:
					default:
					}
				},
				Parent:       test.NilLogger,
				restartPause: 10 * time.Millisecond,
			}
			w.Initialize()

			// Write initial samples with correct timing
			startDTS := int64(50 * 90000)
			startNTP := time.Date(2008, 5, 20, 22, 15, 25, 0, time.UTC)

			for i := range 3 {
				pts := startDTS + int64(i)*100*90000/1000
				ntp := startNTP.Add(time.Duration(i*100) * time.Millisecond)

				subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
					PTS: pts,
					NTP: ntp,
					Payload: unit.PayloadH264{
						test.FormatH264.SPS,
						test.FormatH264.PPS,
						{5}, // IDR
					},
				})

				subStream.WriteUnit(desc.Medias[1], desc.Medias[1].Formats[0], &unit.Unit{
					PTS:     pts * int64(desc.Medias[1].Formats[0].ClockRate()) / 90000,
					NTP:     ntp,
					Payload: unit.PayloadMPEG4Audio{{1, 2, 3, 4}},
				})
			}

			// Wait for first segment to be created
			select {
			case <-segCreated:
			case <-time.After(2 * time.Second):
				t.Fatal("timeout waiting for first segment")
			}

			// Write more samples to ensure segment has data
			for i := 3; i < 15; i++ {
				pts := startDTS + int64(i)*100*90000/1000
				ntp := startNTP.Add(time.Duration(i*100) * time.Millisecond)

				subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
					PTS: pts,
					NTP: ntp,
					Payload: unit.PayloadH264{
						test.FormatH264.SPS,
						test.FormatH264.PPS,
						{5}, // IDR
					},
				})

				subStream.WriteUnit(desc.Medias[1], desc.Medias[1].Formats[0], &unit.Unit{
					PTS:     pts * int64(desc.Medias[1].Formats[0].ClockRate()) / 90000,
					NTP:     ntp,
					Payload: unit.PayloadMPEG4Audio{{1, 2, 3, 4}},
				})
			}

			// Simulate a time drift by advancing NTP time by more than 5 seconds
			// while keeping DTS progression normal (only 100ms forward)
			driftedPTS := startDTS + 15*100*90000/1000
			driftedNTP := startNTP.Add(15*100*time.Millisecond + 6*time.Second) // 6 second drift

			subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
				PTS: driftedPTS,
				NTP: driftedNTP,
				Payload: unit.PayloadH264{
					test.FormatH264.SPS,
					test.FormatH264.PPS,
					{5}, // IDR
				},
			})

			// Wait for the recorder to detect the drift, complete the segment, and restart
			select {
			case <-segDone:
			case <-time.After(2 * time.Second):
				t.Fatal("timeout waiting for segment completion after drift")
			}

			// Give the recorder time to restart
			time.Sleep(100 * time.Millisecond)

			// Write samples after restart with corrected timing
			restartDTS := int64(60 * 90000)
			restartNTP := time.Date(2008, 5, 20, 22, 15, 35, 0, time.UTC)

			for i := range 3 {
				pts := restartDTS + int64(i)*100*90000/1000
				ntp := restartNTP.Add(time.Duration(i*100) * time.Millisecond)

				subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
					PTS: pts,
					NTP: ntp,
					Payload: unit.PayloadH264{
						test.FormatH264.SPS,
						test.FormatH264.PPS,
						{5}, // IDR
					},
				})

				subStream.WriteUnit(desc.Medias[1], desc.Medias[1].Formats[0], &unit.Unit{
					PTS:     pts * int64(desc.Medias[1].Formats[0].ClockRate()) / 90000,
					NTP:     ntp,
					Payload: unit.PayloadMPEG4Audio{{1, 2, 3, 4}},
				})
			}

			// Wait for second segment to be created after restart
			select {
			case <-segCreated:
			case <-time.After(2 * time.Second):
				t.Fatal("timeout waiting for segment after restart")
			}

			time.Sleep(50 * time.Millisecond)

			w.Close()

			// Wait for final segment to complete
			select {
			case <-segDone:
			case <-time.After(2 * time.Second):
				// This is not fatal as the final segment may complete during Close()
			}

			// Verify that files were created
			entries, err := os.ReadDir(filepath.Join(dir, "mypath"))
			require.NoError(t, err)
			require.GreaterOrEqual(t, len(entries), 2, "expected at least 2 segments (before and after drift)")

			// Verify files have the expected extension
			for _, entry := range entries {
				require.Equal(t, "."+ext, filepath.Ext(entry.Name()))
			}
		})
	}
}

func TestRecorderSourceID(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{
		{
			Type: description.MediaTypeVideo,
			Formats: []rtspformat.Format{&rtspformat.H264{
				PayloadTyp:        96,
				PacketizationMode: 1,
			}},
		},
	}}

	for _, sourceID := range []string{"93a8f4c2-7e89-4c53-8d21-123456789abc", ""} {
		name := "with_source_id"
		if sourceID == "" {
			name = "empty_source_id"
		}
		t.Run(name, func(t *testing.T) {
			strm := &stream.Stream{
				OrigDesc:          desc,
				WriteQueueSize:    512,
				UDPMaxPayloadSize: 1462,
				Parent:            test.NilLogger,
			}
			require.NoError(t, strm.Initialize())
			defer strm.Close()

			subStream := &stream.SubStream{
				Stream:        strm,
				UseRTPPackets: false,
			}
			require.NoError(t, subStream.Initialize())

			dir := t.TempDir()
			recordPath := filepath.Join(dir, "%path/%sourceID/%Y-%m-%d_%H-%M-%S-%f")

			var mu sync.Mutex
			var created []string
			segCreated := make(chan struct{}, 10)
			segDone := make(chan struct{}, 10)

			w := &Recorder{
				location:        time.UTC,
				PathFormat:      recordPath,
				Format:          conf.RecordFormatFMP4,
				PartDuration:    100 * time.Millisecond,
				MaxPartSize:     50 * 1024 * 1024,
				SegmentDuration: 500 * time.Millisecond,
				PathName:        "live/room1",
				SourceID:        sourceID,
				Stream:          strm,
				OnSegmentCreate: func(segPath string) {
					mu.Lock()
					created = append(created, segPath)
					mu.Unlock()
					segCreated <- struct{}{}
				},
				OnSegmentComplete: func(_ string, _ time.Duration) {
					segDone <- struct{}{}
				},
				Parent:       test.NilLogger,
				restartPause: 10 * time.Millisecond,
			}
			w.Initialize()

			startDTS := int64(50 * 90000)
			startNTP := time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC)

			// Write across >500ms (0..700ms) to trigger segment rotation within the same session
			for i := range 8 {
				pts := startDTS + int64(i)*100*90000/1000
				ntp := startNTP.Add(time.Duration(i*100) * time.Millisecond)
				subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
					PTS: pts,
					NTP: ntp,
					Payload: unit.PayloadH264{
						test.FormatH264.SPS,
						test.FormatH264.PPS,
						{5},
					},
				})
			}

			// Wait for 2 rotated segments (and drain first segment's completion)
			for range 2 {
				select {
				case <-segCreated:
				case <-time.After(2 * time.Second):
					t.Fatal("timeout waiting for rotated segment")
				}
			}
			select {
			case <-segDone:
			case <-time.After(2 * time.Second):
				t.Fatal("timeout waiting for rotated segment completion")
			}

			// Trigger an internal recorder restart via >5s NTP drift inside segment 2
			// (fMP4 buffers one sample to compute sample duration, so write 2 samples)
			for i := 8; i < 10; i++ {
				subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
					PTS: startDTS + int64(i)*100*90000/1000,
					NTP: startNTP.Add(time.Duration(i*100)*time.Millisecond + 10*time.Second),
					Payload: unit.PayloadH264{
						test.FormatH264.SPS,
						test.FormatH264.PPS,
						{5},
					},
				})
			}

			select {
			case <-segDone:
			case <-time.After(2 * time.Second):
				t.Fatal("timeout waiting for segment completion on restart")
			}

			time.Sleep(100 * time.Millisecond)

			restartDTS := int64(70 * 90000)
			restartNTP := time.Date(2026, 12, 19, 8, 1, 0, 0, time.UTC)
			for i := range 5 {
				pts := restartDTS + int64(i)*100*90000/1000
				ntp := restartNTP.Add(time.Duration(i*100) * time.Millisecond)
				subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
					PTS: pts,
					NTP: ntp,
					Payload: unit.PayloadH264{
						test.FormatH264.SPS,
						test.FormatH264.PPS,
						{5},
					},
				})
			}

			select {
			case <-segCreated:
			case <-time.After(2 * time.Second):
				t.Fatal("timeout waiting for segment after internal restart")
			}

			w.Close()

			expectedDir := filepath.Join(dir, "live", "room1")
			if sourceID != "" {
				expectedDir = filepath.Join(expectedDir, sourceID)
			}

			mu.Lock()
			defer mu.Unlock()
			require.GreaterOrEqual(t, len(created), 3)
			for _, segPath := range created {
				require.Equal(t, expectedDir, filepath.Dir(segPath))
			}
		})
	}
}
