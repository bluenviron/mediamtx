package stream_test

import (
	"bytes"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtph265"
	"github.com/bluenviron/mediacommon/v2/pkg/bits"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/pmp4"
	"github.com/bluenviron/mediacommon/v2/pkg/seekablebuffer"
	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/test"
	"github.com/bluenviron/mediamtx/internal/unit"
)

func TestStream(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{
		{
			Type:    description.MediaTypeVideo,
			Formats: []format.Format{&format.H264{PacketizationMode: 1}},
		},
		{
			Type:    description.MediaTypeVideo,
			Formats: []format.Format{&format.VP8{}},
		},
	}}

	strm := &stream.Stream{
		OrigDesc:          desc,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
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

	r := &stream.Reader{}

	recv := make(chan struct{})

	r.OnData(desc.Medias[0], desc.Medias[0].Formats[0], func(_ *unit.Unit) error {
		close(recv)
		return nil
	})

	strm.AddReader(r)
	defer strm.RemoveReader(r)

	subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
		PTS: 30000 * 2,
		Payload: unit.PayloadH264{
			{5, 2}, // IDR
		},
	})

	<-recv

	require.Equal(t, uint64(14), strm.InboundBytes())
	require.Equal(t, uint64(14), strm.OutboundBytes())
}

func TestStreamOutDescMediaAttributes(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{
		{
			Type:     description.MediaTypeVideo,
			ID:       "video1",
			Language: "en",
			Formats:  []format.Format{&format.H264{PacketizationMode: 1}},
		},
		{
			Type:     description.MediaTypeAudio,
			ID:       "audio1",
			Language: "it",
			Formats:  []format.Format{&format.G711{MULaw: true}},
		},
		{
			Type:    description.MediaTypeAudio,
			ID:      "audio2",
			Formats: []format.Format{&format.G711{MULaw: false}},
		},
	}}

	strm := &stream.Stream{
		OrigDesc:          desc,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	outDesc := strm.OutDescCopy()
	require.Len(t, outDesc.Medias, 3)

	for i, expected := range desc.Medias {
		require.Equal(t, expected.Type, outDesc.Medias[i].Type)
		require.Equal(t, expected.ID, outDesc.Medias[i].ID)
		require.Equal(t, expected.Language, outDesc.Medias[i].Language)
	}
}

func TestStreamSkipOutboundBytes(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{
		{
			Type:    description.MediaTypeVideo,
			Formats: []format.Format{&format.H264{PacketizationMode: 1}},
		},
		{
			Type:    description.MediaTypeVideo,
			Formats: []format.Format{&format.VP8{}},
		},
	}}

	strm := &stream.Stream{
		OrigDesc:          desc,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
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

	r := &stream.Reader{
		SkipOutboundBytes: true,
	}

	recv := make(chan struct{})

	r.OnData(desc.Medias[0], desc.Medias[0].Formats[0], func(_ *unit.Unit) error {
		close(recv)
		return nil
	})

	strm.AddReader(r)
	defer strm.RemoveReader(r)

	subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
		PTS: 30000 * 2,
		Payload: unit.PayloadH264{
			{5, 2}, // IDR
		},
	})

	<-recv

	require.Equal(t, uint64(14), strm.InboundBytes())
	require.Equal(t, uint64(0), strm.OutboundBytes())
}

func TestStreamResizeOversizedRTPPackets(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{
		{
			Type: description.MediaTypeVideo,
			Formats: []format.Format{&format.H264{
				PacketizationMode: 1,
				SPS: []byte{ // 1920x1080 baseline
					0x67, 0x42, 0xc0, 0x28, 0xd9, 0x00, 0x78, 0x02,
					0x27, 0xe5, 0x84, 0x00, 0x00, 0x03, 0x00, 0x04,
					0x00, 0x00, 0x03, 0x00, 0xf0, 0x3c, 0x60, 0xc9, 0x20,
				},
				PPS: []byte{0x68, 0xce, 0x3c, 0x80},
			}},
		},
	}}

	strm := &stream.Stream{
		OrigDesc:          desc,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 412,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	subStream := &stream.SubStream{
		Stream:        strm,
		UseRTPPackets: true,
	}
	err = subStream.Initialize()
	require.NoError(t, err)

	r := &stream.Reader{}

	recv := make(chan *unit.Unit)
	n := 0

	r.OnData(desc.Medias[0], desc.Medias[0].Formats[0], func(u *unit.Unit) error {
		switch n {
		case 0:
		case 1:
			recv <- u
		default:
			t.Error("should not happen")
		}
		n++
		return nil
	})

	strm.AddReader(r)
	defer strm.RemoveReader(r)

	subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
		PTS: 90000,
		RTPPackets: []*rtp.Packet{
			{
				Version:        2,
				Marker:         true,
				PayloadType:    96,
				SequenceNumber: 122,
				Timestamp:      45343,
				SSRC:           563423,
				Payload:        []byte{1, 2, 3, 4},
			},
		},
	})

	oversizedPayload := make([]byte, 1000)
	for i := range oversizedPayload {
		oversizedPayload[i] = byte(i % 256)
	}

	subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
		PTS: 90000,
		RTPPackets: []*rtp.Packet{
			{
				Version:        2,
				Marker:         true,
				PayloadType:    96,
				SequenceNumber: 123,
				Timestamp:      45343,
				SSRC:           563423,
				Payload:        oversizedPayload,
			},
		},
	})

	received := <-recv

	require.Equal(t, 3, len(received.RTPPackets))

	for i, pkt := range received.RTPPackets {
		require.Equal(t, 123+uint16(i), pkt.SequenceNumber)
		require.Equal(t, uint32(45343), pkt.Timestamp)
	}

	totalPayloadSize := 0
	for _, pkt := range received.RTPPackets {
		require.LessOrEqual(t, len(pkt.Payload), 400)
		totalPayloadSize += len(pkt.Payload)
	}

	require.Equal(t, 1005, totalPayloadSize)
}

func TestStreamResizeRTPWithExtensions(t *testing.T) {
	forma := &format.H265{PayloadTyp: 96}
	media := &description.Media{Type: description.MediaTypeVideo, Formats: []format.Format{forma}}
	strm := &stream.Stream{
		OrigDesc:          &description.Session{Medias: []*description.Media{media}},
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1452,
		Parent:            test.NilLogger,
	}
	require.NoError(t, strm.Initialize())
	defer strm.Close()
	subStream := &stream.SubStream{Stream: strm, UseRTPPackets: true}
	require.NoError(t, subStream.Initialize())

	r := &stream.Reader{Parent: test.NilLogger}
	recv := make(chan []*rtp.Packet, 1)
	r.OnData(media, forma, func(u *unit.Unit) error {
		recv <- u.RTPPackets
		return nil
	})
	strm.AddReader(r)
	defer strm.RemoveReader(r)

	for i, size := range []int{1424, 1440} {
		pkt := &rtp.Packet{
			Version: 2, Marker: true, PayloadType: 96, SequenceNumber: uint16(i),
			Timestamp: uint32(i * 3000), SSRC: 1, Extension: true, ExtensionProfile: 0xABAC,
			Payload: make([]byte, size),
		}
		pkt.Payload[0], pkt.Payload[1] = 0x02, 0x01 // H.265 TRAIL_R
		require.NoError(t, pkt.SetExtension(0, make([]byte, 12)))
		original := pkt.Clone()
		subStream.WriteUnit(media, forma, &unit.Unit{PTS: int64(pkt.Timestamp), RTPPackets: []*rtp.Packet{pkt}})
		pkts := <-recv
		if i == 0 {
			require.Equal(t, []*rtp.Packet{original}, pkts) // exactly fits, keep the extension
			continue
		}

		dec, err := forma.CreateDecoder()
		require.NoError(t, err)
		require.NotEmpty(t, pkts)
		for j, out := range pkts {
			require.LessOrEqual(t, out.MarshalSize(), 1452)
			require.Equal(t, original.Timestamp, out.Timestamp)
			require.Equal(t, original.SequenceNumber+uint16(j), out.SequenceNumber)
			au, _, decErr := dec.Decode2(out)
			if j < len(pkts)-1 {
				require.ErrorIs(t, decErr, rtph265.ErrMorePacketsNeeded)
			} else {
				require.NoError(t, decErr)
				require.Equal(t, [][]byte{original.Payload}, au)
			}
		}
	}
}

func TestStreamUpgradeH264PacketizationMode(t *testing.T) {
	forma := &format.H264{
		PacketizationMode: 0,
		SPS:               []byte{0x67, 0x42, 0xc0, 0x28},
		PPS:               []byte{0x08, 0x06},
	}

	strm := &stream.Stream{
		OrigDesc:          &description.Session{Medias: []*description.Media{{Formats: []format.Format{forma}}}},
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	outDesc := strm.OutDescCopy()

	require.Equal(t, &format.H264{
		PacketizationMode: 1,
		SPS:               []byte{0x67, 0x42, 0xc0, 0x28},
		PPS:               []byte{0x08, 0x06},
	}, outDesc.Medias[0].Formats[0])
}

func TestStreamAlwaysAvailableErrors(t *testing.T) {
	for _, ca := range []struct {
		name   string
		tracks []conf.AlwaysAvailableTrack
		desc   *description.Session
		err    string
	}{
		{
			"wrong tracks",
			[]conf.AlwaysAvailableTrack{
				{Codec: "H264"},
				{Codec: "H265"},
			},
			&description.Session{
				Medias: []*description.Media{
					{
						Type:    description.MediaTypeVideo,
						Formats: []format.Format{&format.H264{}},
					},
				},
			},
			"wants to publish [H264], but stream expects [H264 H265]",
		},
		{
			"wrong mpeg-4 audio config",
			[]conf.AlwaysAvailableTrack{
				{Codec: "MPEG4Audio", SampleRate: 44100, ChannelCount: 2},
			},
			&description.Session{
				Medias: []*description.Media{
					{
						Type: description.MediaTypeAudio,
						Formats: []format.Format{&format.MPEG4Audio{
							Config: &mpeg4audio.AudioSpecificConfig{
								Type:          2,
								SampleRate:    48000,
								ChannelConfig: 1,
							},
						}},
					},
				},
			},
			"MPEG-4 audio configuration does not match, is type=2, sampleRate=48000, " +
				"channelCount=1, but stream expects type=2, sampleRate=44100, channelCount=2",
		},
		{
			"wrong mpeg-4 audio config with 8 channels",
			[]conf.AlwaysAvailableTrack{
				{Codec: "MPEG4Audio", SampleRate: 48000, ChannelCount: 8},
			},
			&description.Session{
				Medias: []*description.Media{
					{
						Type: description.MediaTypeAudio,
						Formats: []format.Format{&format.MPEG4Audio{
							Config: &mpeg4audio.AudioSpecificConfig{
								Type:          2,
								SampleRate:    44100,
								ChannelConfig: 7,
								ChannelCount:  8, //nolint:staticcheck
							},
						}},
					},
				},
			},
			"MPEG-4 audio configuration does not match, is type=2, sampleRate=44100, " +
				"channelCount=7, but stream expects type=2, sampleRate=48000, channelCount=7",
		},
		{
			"wrong g711 config",
			[]conf.AlwaysAvailableTrack{
				{Codec: "G711", MULaw: true, SampleRate: 8000, ChannelCount: 2},
			},
			&description.Session{
				Medias: []*description.Media{
					{
						Type: description.MediaTypeAudio,
						Formats: []format.Format{&format.G711{
							MULaw:        false,
							SampleRate:   8000,
							ChannelCount: 2,
						}},
					},
				},
			},
			"G711 configuration does not match, is MULaw=false, sampleRate=8000, " +
				"channelCount=2, but stream expects MULaw=true, sampleRate=8000, channelCount=2",
		},
		{
			"wrong lpcm config",
			[]conf.AlwaysAvailableTrack{
				{Codec: "LPCM", SampleRate: 44100, ChannelCount: 2},
			},
			&description.Session{
				Medias: []*description.Media{
					{
						Type: description.MediaTypeAudio,
						Formats: []format.Format{&format.LPCM{
							BitDepth:     16,
							SampleRate:   48000,
							ChannelCount: 2,
						}},
					},
				},
			},
			"LPCM configuration does not match, is bitDepth=16, sampleRate=48000, " +
				"channelCount=2, but stream expects bitDepth=16, sampleRate=44100, channelCount=2",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			strm := &stream.Stream{
				AlwaysAvailable:       true,
				AlwaysAvailableTracks: ca.tracks,
				WriteQueueSize:        512,
				UDPMaxPayloadSize:     1462,
				ReplaceNTP:            true,
				Parent:                test.NilLogger,
			}
			err := strm.Initialize()
			require.NoError(t, err)
			defer strm.Close()

			subStream := &stream.SubStream{
				Stream:        strm,
				InDesc:        ca.desc,
				UseRTPPackets: false,
			}
			err = subStream.Initialize()
			require.EqualError(t, err, ca.err)
		})
	}
}

func TestStreamAlwaysAvailableAbsoluteTimestamps(t *testing.T) {
	strm := &stream.Stream{
		AlwaysAvailable: true,
		AlwaysAvailableTracks: []conf.AlwaysAvailableTrack{
			{Codec: conf.CodecH264},
			{Codec: conf.CodecOpus},
		},
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		ReplaceNTP:        true,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	require.Eventually(t, func() bool {
		return strm.InboundBytes() > 0
	}, time.Second, 10*time.Millisecond)

	desc := &description.Session{
		Medias: []*description.Media{
			{
				Type:    description.MediaTypeVideo,
				Formats: []format.Format{&format.H264{PayloadTyp: 96, PacketizationMode: 1}},
			},
			{
				Type:    description.MediaTypeAudio,
				Formats: []format.Format{&format.Opus{PayloadTyp: 96, ChannelCount: 2}},
			},
		},
	}

	subStream := &stream.SubStream{
		Stream: strm,
		InDesc: desc,
	}
	err = subStream.Initialize()
	require.NoError(t, err)

	r := &stream.Reader{Parent: test.NilLogger}
	recv := make(chan time.Duration, len(strm.OrigDesc.Medias))
	for _, media := range strm.OrigDesc.Medias {
		forma := media.Formats[0]
		clockRate := time.Duration(forma.ClockRate())
		r.OnData(media, forma, func(u *unit.Unit) error {
			recv <- time.Duration(u.PTS) * time.Second / clockRate
			return nil
		})
	}
	strm.AddReader(r)
	defer strm.RemoveReader(r)

	// publisher whose timestamps do not start from zero (here: 7.5 hours,
	// like the uptime of a machine). Video starts first, audio 20ms later.
	subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
		PTS:     27000 * 90000,
		Payload: unit.PayloadH264{{5, 1}},
	})
	subStream.WriteUnit(desc.Medias[1], desc.Medias[1].Formats[0], &unit.Unit{
		PTS:     27000*48000 + 960,
		Payload: unit.PayloadOpus{{0xF8, 0xFF, 0xFE}},
	})

	for range strm.OrigDesc.Medias {
		pts := <-recv
		require.GreaterOrEqual(t, pts, time.Duration(0))
		require.Less(t, pts, time.Minute)
	}
}

func TestStreamAlwaysAvailableFirstUnitDelay(t *testing.T) {
	strm := &stream.Stream{
		AlwaysAvailable:       true,
		AlwaysAvailableTracks: []conf.AlwaysAvailableTrack{{Codec: conf.CodecOpus}},
		WriteQueueSize:        512,
		UDPMaxPayloadSize:     1462,
		ReplaceNTP:            true,
		Parent:                test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	media := strm.OrigDesc.Medias[0]
	forma := media.Formats[0]
	clockRate := time.Duration(forma.ClockRate())
	liveFrame := []byte{0xF0, 0xFF, 0xFE}
	ready := make(chan struct{})
	signalReady := sync.OnceFunc(func() { close(ready) })
	gap := make(chan time.Duration, 1)

	r := &stream.Reader{Parent: test.NilLogger}
	var prevPTS int64
	r.OnData(media, forma, func(u *unit.Unit) error {
		opus := u.Payload.(unit.PayloadOpus)
		if len(opus) == 1 && bytes.Equal(opus[0], liveFrame) {
			gap <- time.Duration(u.PTS-prevPTS) * time.Second / clockRate
		} else {
			prevPTS = u.PTS
			signalReady()
		}
		return nil
	})
	strm.AddReader(r)
	defer strm.RemoveReader(r)

	<-ready

	desc := &description.Session{
		Medias: []*description.Media{{
			Type:    description.MediaTypeAudio,
			Formats: []format.Format{&format.Opus{PayloadTyp: 96, ChannelCount: 2}},
		}},
	}

	subStream := &stream.SubStream{
		Stream: strm,
		InDesc: desc,
	}
	err = subStream.Initialize()
	require.NoError(t, err)

	const delay = 500 * time.Millisecond
	time.Sleep(delay)

	subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
		PTS:     12345,
		Payload: unit.PayloadOpus{liveFrame},
	})

	ptsGap := <-gap
	require.GreaterOrEqual(t, ptsGap, delay)
	require.Less(t, ptsGap, delay+200*time.Millisecond)
}

func TestStreamAlwaysAvailableFMP4(t *testing.T) {
	fpath := t.TempDir() + "/segment.mp4"
	var buf seekablebuffer.Buffer
	init := fmp4.Init{Tracks: []*fmp4.InitTrack{{
		ID:        1,
		TimeScale: 90000,
		Codec: &codecs.H264{
			SPS: test.FormatH264.SPS,
			PPS: test.FormatH264.PPS,
		},
	}}}
	require.NoError(t, init.Marshal(&buf))
	parts := fmp4.Parts{
		{Tracks: []*fmp4.PartTrack{{
			ID:       1,
			BaseTime: 90000,
			Samples: []*fmp4.Sample{
				{Duration: 9000, Payload: []byte{0, 0, 0, 1, 0x65}},
				{Duration: 9000, PTSOffset: 4500, Payload: []byte{0, 0, 0, 1, 0x65}},
			},
		}}},
		{SequenceNumber: 1, Tracks: []*fmp4.PartTrack{{
			ID:       1,
			BaseTime: 108000,
			Samples: []*fmp4.Sample{
				{Duration: 9000, Payload: []byte{0, 0, 0, 1, 0x65}},
			},
		}}},
	}
	require.NoError(t, parts.Marshal(&buf))
	require.NoError(t, os.WriteFile(fpath, buf.Bytes(), 0o644))

	strm := &stream.Stream{
		AlwaysAvailable:     true,
		AlwaysAvailableFile: fpath,
		WriteQueueSize:      512,
		UDPMaxPayloadSize:   1462,
		ReplaceNTP:          true,
		Parent:              test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	require.Len(t, strm.OrigDesc.Medias, 1)
	require.IsType(t, &format.H264{}, strm.OrigDesc.Medias[0].Formats[0])

	r := &stream.Reader{Parent: test.NilLogger}
	received := make(chan int64, 3)
	r.OnData(strm.OrigDesc.Medias[0], strm.OrigDesc.Medias[0].Formats[0], func(u *unit.Unit) error {
		if !u.NilPayload() {
			received <- u.PTS
		}
		return nil
	})
	strm.AddReader(r)
	defer strm.RemoveReader(r)
	var pts []int64
	for len(pts) < 5 {
		select {
		case v := <-received:
			pts = append(pts, v)
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for fMP4 samples, received PTSs: %v", pts)
		}
	}
	for i := 1; i < len(pts); i++ {
		require.Greater(t, pts[i], pts[i-1])
	}
}

func TestStreamAlwaysAvailable(t *testing.T) {
	for _, ca := range []string{"default", "file"} {
		t.Run(ca, func(t *testing.T) {
			strm := &stream.Stream{
				AlwaysAvailable:   true,
				WriteQueueSize:    512,
				UDPMaxPayloadSize: 1462,
				ReplaceNTP:        true,
				Parent:            test.NilLogger,
			}

			if ca == "default" {
				strm.AlwaysAvailableTracks = []conf.AlwaysAvailableTrack{
					{Codec: conf.CodecAV1},
					{Codec: conf.CodecVP9},
					{Codec: conf.CodecH265},
					{Codec: conf.CodecH264},
					{Codec: conf.CodecOpus},
					{Codec: conf.CodecMPEG4Audio, SampleRate: 44100, ChannelCount: 2},
					{Codec: conf.CodecLPCM, SampleRate: 48000, ChannelCount: 2},
				}
			} else {
				tmpf, err := os.CreateTemp(t.TempDir(), "rtsp-")
				require.NoError(t, err)

				pmp4 := &pmp4.Presentation{
					Tracks: []*pmp4.Track{
						{
							ID:        1,
							TimeScale: 90000,
							Codec: &codecs.AV1{
								SequenceHeader: []byte{8, 0, 0, 0, 66, 167, 191, 228, 96, 13, 0, 64},
							},
							Samples: []*pmp4.Sample{
								{
									Duration:    90000,
									PayloadSize: 13,
									GetPayload: func() ([]byte, error) {
										return []byte{0xa, 0xb, 0x0, 0x0, 0x0, 0x42, 0xa7, 0xbf, 0xe4, 0x60, 0xd, 0x0, 0x40}, nil
									},
								},
							},
						},
						{
							ID:        2,
							TimeScale: 90000,
							Codec: &codecs.VP9{
								Width:             1280,
								Height:            720,
								Profile:           1,
								BitDepth:          8,
								ChromaSubsampling: 1,
								ColorRange:        false,
							},
							Samples: []*pmp4.Sample{
								{
									Duration:    90000,
									PayloadSize: 4,
									GetPayload: func() ([]byte, error) {
										return []byte{1, 2, 3, 4}, nil
									},
								},
							},
						},
						{
							ID:        3,
							TimeScale: 90000,
							Codec: &codecs.H265{
								VPS: []byte{
									0x40, 0x01, 0x0c, 0x01, 0xff, 0xff, 0x02, 0x20,
									0x00, 0x00, 0x03, 0x00, 0xb0, 0x00, 0x00, 0x03,
									0x00, 0x00, 0x03, 0x00, 0x7b, 0x18, 0xb0, 0x24,
								},
								SPS: []byte{
									0x42, 0x01, 0x01, 0x02, 0x20, 0x00, 0x00, 0x03,
									0x00, 0xb0, 0x00, 0x00, 0x03, 0x00, 0x00, 0x03,
									0x00, 0x7b, 0xa0, 0x07, 0x82, 0x00, 0x88, 0x7d,
									0xb6, 0x71, 0x8b, 0x92, 0x44, 0x80, 0x53, 0x88,
									0x88, 0x92, 0xcf, 0x24, 0xa6, 0x92, 0x72, 0xc9,
									0x12, 0x49, 0x22, 0xdc, 0x91, 0xaa, 0x48, 0xfc,
									0xa2, 0x23, 0xff, 0x00, 0x01, 0x00, 0x01, 0x6a,
									0x02, 0x02, 0x02, 0x01,
								},
								PPS: []byte{
									0x44, 0x01, 0xc0, 0x25, 0x2f, 0x05, 0x32, 0x40,
								},
							},
							Samples: []*pmp4.Sample{
								{
									Duration:    90000,
									PayloadSize: 8,
									GetPayload: func() ([]byte, error) {
										return []byte{0x0, 0x0, 0x0, 0x4, 0x1, 0x2, 0x3, 0x4}, nil
									},
								},
							},
						},
						{
							ID:        4,
							TimeScale: 90000,
							Codec: &codecs.H264{
								SPS: []byte{ // 1920x1080 baseline
									0x67, 0x42, 0xc0, 0x28, 0xd9, 0x00, 0x78, 0x02,
									0x27, 0xe5, 0x84, 0x00, 0x00, 0x03, 0x00, 0x04,
									0x00, 0x00, 0x03, 0x00, 0xf0, 0x3c, 0x60, 0xc9, 0x20,
								},
								PPS: []byte{0x68, 0xce, 0x3c, 0x80},
							},
							Samples: []*pmp4.Sample{
								{
									Duration:    90000,
									PayloadSize: 8,
									GetPayload: func() ([]byte, error) {
										return []byte{0x0, 0x0, 0x0, 0x4, 0x1, 0x2, 0x3, 0x4}, nil
									},
								},
							},
						},
						{
							ID:        5,
							TimeScale: 48000,
							Codec: &codecs.Opus{
								ChannelCount: 2,
							},
							Samples: []*pmp4.Sample{
								{
									Duration:    48000,
									PayloadSize: 2,
									GetPayload: func() ([]byte, error) {
										return []byte{0x1, 0x2}, nil
									},
								},
							},
						},
						{
							ID:        6,
							TimeScale: 44100,
							Codec: &codecs.MPEG4Audio{
								Config: mpeg4audio.AudioSpecificConfig{
									Type:          2,
									SampleRate:    44100,
									ChannelConfig: 2,
									ChannelCount:  2, //nolint:staticcheck
								},
							},
							Samples: []*pmp4.Sample{
								{
									Duration:    44100,
									PayloadSize: 4,
									GetPayload: func() ([]byte, error) {
										return []byte{0x12, 0x10, 0x0, 0x0}, nil
									},
								},
							},
						},
						{
							ID:        7,
							TimeScale: 48000,
							Codec: &codecs.LPCM{
								BitDepth:     16,
								SampleRate:   48000,
								ChannelCount: 2,
							},
							Samples: []*pmp4.Sample{
								{
									Duration:    48000,
									PayloadSize: 4,
									GetPayload: func() ([]byte, error) {
										return []byte{0x12, 0x10, 0x0, 0x0}, nil
									},
								},
							},
						},
					},
				}

				err = pmp4.Marshal(tmpf)
				require.NoError(t, err)
				tmpf.Close()

				strm.AlwaysAvailableFile = tmpf.Name()
			}

			err := strm.Initialize()
			require.NoError(t, err)
			defer strm.Close()

			r := &stream.Reader{
				Parent: test.NilLogger,
			}

			var wg sync.WaitGroup
			n := 0
			var phase2 atomic.Bool

			wg.Add(1)
			var lastPTSAV1 int64
			var soAV1a sync.Once
			var soAV1b sync.Once
			r.OnData(strm.OrigDesc.Medias[n], strm.OrigDesc.Medias[n].Formats[0], func(u *unit.Unit) error {
				// skip units that only transfer parameters
				if u.NilPayload() {
					return nil
				}

				require.GreaterOrEqual(t, u.PTS, lastPTSAV1)
				lastPTSAV1 = u.PTS

				if !phase2.Load() {
					soAV1a.Do(func() {
						require.NotEmpty(t, u.Payload)
						wg.Done()
					})
				} else {
					soAV1b.Do(func() {
						require.Equal(t, unit.PayloadAV1{{1, 2, 3, 4}}, u.Payload)
						wg.Done()
					})
				}
				return nil
			})
			n++

			wg.Add(1)
			var lastPTSVP9 int64
			var soVP9a sync.Once
			var soVP9b sync.Once
			r.OnData(strm.OrigDesc.Medias[n], strm.OrigDesc.Medias[n].Formats[0], func(u *unit.Unit) error {
				// skip units that only transfer parameters
				if u.NilPayload() {
					return nil
				}

				require.GreaterOrEqual(t, u.PTS, lastPTSVP9)
				lastPTSVP9 = u.PTS

				if !phase2.Load() {
					soVP9a.Do(func() {
						require.NotEmpty(t, u.Payload)
						wg.Done()
					})
				} else {
					soVP9b.Do(func() {
						require.Equal(t, unit.PayloadVP9{1, 2, 3, 4}, u.Payload)
						wg.Done()
					})
				}
				return nil
			})
			n++

			wg.Add(1)
			var lastPTSH265 int64
			var soH265a sync.Once
			var soH265b sync.Once
			r.OnData(strm.OrigDesc.Medias[n], strm.OrigDesc.Medias[n].Formats[0], func(u *unit.Unit) error {
				// skip units that only transfer parameters
				if u.NilPayload() {
					return nil
				}

				require.GreaterOrEqual(t, u.PTS, lastPTSH265)
				lastPTSH265 = u.PTS

				if !phase2.Load() {
					soH265a.Do(func() {
						require.NotEmpty(t, u.Payload)
						wg.Done()
					})
				} else {
					soH265b.Do(func() {
						require.Equal(t, unit.PayloadH265{{1, 2, 3, 4}}, u.Payload)
						wg.Done()
					})
				}
				return nil
			})
			n++

			wg.Add(1)
			var lastPTSH264 int64
			var soH264a sync.Once
			var soH264b sync.Once
			r.OnData(strm.OrigDesc.Medias[n], strm.OrigDesc.Medias[n].Formats[0], func(u *unit.Unit) error {
				// skip units that only transfer parameters
				if u.NilPayload() {
					return nil
				}

				require.GreaterOrEqual(t, u.PTS, lastPTSH264)
				lastPTSH264 = u.PTS

				if !phase2.Load() {
					soH264a.Do(func() {
						require.NotEmpty(t, u.Payload)
						wg.Done()
					})
				} else {
					soH264b.Do(func() {
						require.Equal(t, unit.PayloadH264{{1, 2, 3, 4}}, u.Payload)
						wg.Done()
					})
				}
				return nil
			})
			n++

			wg.Add(1)
			var lastPTSOpus int64
			var soOpusa sync.Once
			var soOpusb sync.Once
			r.OnData(strm.OrigDesc.Medias[n], strm.OrigDesc.Medias[n].Formats[0], func(u *unit.Unit) error {
				// skip units that only transfer parameters
				if u.NilPayload() {
					return nil
				}

				require.GreaterOrEqual(t, u.PTS, lastPTSOpus)
				lastPTSOpus = u.PTS

				if !phase2.Load() {
					soOpusa.Do(func() {
						require.NotEmpty(t, u.Payload)
						wg.Done()
					})
				} else {
					soOpusb.Do(func() {
						require.Equal(t, unit.PayloadOpus{{1, 2}}, u.Payload)
						wg.Done()
					})
				}
				return nil
			})
			n++

			wg.Add(1)
			var lastPTSMPEG4Audio int64
			var soMPEG4Audioa sync.Once
			var soMPEG4Audiob sync.Once
			r.OnData(strm.OrigDesc.Medias[n], strm.OrigDesc.Medias[n].Formats[0], func(u *unit.Unit) error {
				// skip units that only transfer parameters
				if u.NilPayload() {
					return nil
				}

				require.GreaterOrEqual(t, u.PTS, lastPTSMPEG4Audio)
				lastPTSMPEG4Audio = u.PTS

				if !phase2.Load() {
					soMPEG4Audioa.Do(func() {
						require.NotEmpty(t, u.Payload)
						wg.Done()
					})
				} else {
					soMPEG4Audiob.Do(func() {
						require.Equal(t, unit.PayloadMPEG4Audio{{1, 2, 3, 4}}, u.Payload)
						wg.Done()
					})
				}
				return nil
			})
			n++

			wg.Add(1)
			var lastPTSLPCM int64
			var soLPCMa sync.Once
			var soLPCMb sync.Once
			r.OnData(strm.OrigDesc.Medias[n], strm.OrigDesc.Medias[n].Formats[0], func(u *unit.Unit) error {
				// skip units that only transfer parameters
				if u.NilPayload() {
					return nil
				}

				require.GreaterOrEqual(t, u.PTS, lastPTSLPCM)
				lastPTSLPCM = u.PTS

				if !phase2.Load() {
					soLPCMa.Do(func() {
						require.NotEmpty(t, u.Payload)
						wg.Done()
					})
				} else {
					soLPCMb.Do(func() {
						require.Equal(t, unit.PayloadLPCM{1, 2, 3, 4}, u.Payload)
						wg.Done()
					})
				}
				return nil
			})

			strm.AddReader(r)
			defer strm.RemoveReader(r)

			wg.Wait()

			subStream := &stream.SubStream{
				Stream: strm,
				InDesc: &description.Session{Medias: []*description.Media{
					{
						Type:    description.MediaTypeVideo,
						Formats: []format.Format{&format.AV1{}},
					},
					{
						Type:    description.MediaTypeVideo,
						Formats: []format.Format{&format.VP9{}},
					},
					{
						Type:    description.MediaTypeVideo,
						Formats: []format.Format{&format.H265{}},
					},
					{
						Type:    description.MediaTypeVideo,
						Formats: []format.Format{&format.H264{}},
					},
					{
						Type:    description.MediaTypeAudio,
						Formats: []format.Format{&format.Opus{}},
					},
					{
						Type: description.MediaTypeAudio,
						Formats: []format.Format{&format.MPEG4Audio{
							Config: &mpeg4audio.AudioSpecificConfig{
								Type:          2,
								SampleRate:    44100,
								ChannelConfig: 2,
								ChannelCount:  2, //nolint:staticcheck
							},
						}},
					},
					{
						Type: description.MediaTypeAudio,
						Formats: []format.Format{&format.LPCM{
							BitDepth:     16,
							SampleRate:   48000,
							ChannelCount: 2,
						}},
					},
				}},
				UseRTPPackets: false,
			}
			err = subStream.Initialize()
			require.NoError(t, err)

			wg.Add(7)
			phase2.Store(true)

			subStream.WriteUnit(subStream.InDesc.Medias[0], subStream.InDesc.Medias[0].Formats[0], &unit.Unit{
				PTS:     0,
				Payload: unit.PayloadAV1{{1, 2, 3, 4}},
			})

			subStream.WriteUnit(subStream.InDesc.Medias[1], subStream.InDesc.Medias[1].Formats[0], &unit.Unit{
				PTS:     0,
				Payload: unit.PayloadVP9{1, 2, 3, 4},
			})

			subStream.WriteUnit(subStream.InDesc.Medias[2], subStream.InDesc.Medias[2].Formats[0], &unit.Unit{
				PTS:     0,
				Payload: unit.PayloadH265{{1, 2, 3, 4}},
			})

			subStream.WriteUnit(subStream.InDesc.Medias[3], subStream.InDesc.Medias[3].Formats[0], &unit.Unit{
				PTS:     0,
				Payload: unit.PayloadH264{{1, 2, 3, 4}},
			})

			subStream.WriteUnit(subStream.InDesc.Medias[4], subStream.InDesc.Medias[4].Formats[0], &unit.Unit{
				PTS:     0,
				Payload: unit.PayloadOpus{{1, 2}},
			})

			subStream.WriteUnit(subStream.InDesc.Medias[5], subStream.InDesc.Medias[5].Formats[0], &unit.Unit{
				PTS:     0,
				Payload: unit.PayloadMPEG4Audio{{1, 2, 3, 4}},
			})

			subStream.WriteUnit(subStream.InDesc.Medias[6], subStream.InDesc.Medias[6].Formats[0], &unit.Unit{
				PTS:     0,
				Payload: unit.PayloadLPCM{1, 2, 3, 4},
			})

			wg.Wait()
		})
	}
}

func TestStreamAlwaysAvailableMPEG4AudioElements(t *testing.T) {
	// elements that ISO 14496-3 expects in each channel configuration
	for _, ca := range []struct {
		name         string
		channelCount int
		elements     []string
	}{
		{"1 channel", 1, []string{"SCE"}},
		{"2 channels", 2, []string{"CPE"}},
		{"3 channels", 3, []string{"SCE", "CPE"}},
		{"4 channels", 4, []string{"SCE", "CPE", "SCE"}},
		{"5 channels", 5, []string{"SCE", "CPE", "CPE"}},
		{"6 channels", 6, []string{"SCE", "CPE", "CPE", "LFE"}},
		{"8 channels", 8, []string{"SCE", "CPE", "CPE", "CPE", "LFE"}},
	} {
		t.Run(ca.name, func(t *testing.T) {
			strm := &stream.Stream{
				AlwaysAvailable: true,
				AlwaysAvailableTracks: []conf.AlwaysAvailableTrack{
					{Codec: conf.CodecMPEG4Audio, SampleRate: 48000, ChannelCount: ca.channelCount},
				},
				WriteQueueSize:    512,
				UDPMaxPayloadSize: 1462,
				ReplaceNTP:        true,
				Parent:            test.NilLogger,
			}
			err := strm.Initialize()
			require.NoError(t, err)
			defer strm.Close()

			r := &stream.Reader{
				Parent: test.NilLogger,
			}

			aus := make(chan []byte, 1)
			var so sync.Once
			r.OnData(strm.OrigDesc.Medias[0], strm.OrigDesc.Medias[0].Formats[0], func(u *unit.Unit) error {
				so.Do(func() {
					aus <- u.Payload.(unit.PayloadMPEG4Audio)[0]
				})
				return nil
			})

			strm.AddReader(r)
			defer strm.RemoveReader(r)

			au := <-aus

			// walk the raw_data_block: id_syn_ele, element_instance_tag, then the body of a silent element
			names := map[uint64]string{0: "SCE", 1: "CPE", 3: "LFE"}
			tags := map[uint64]uint64{}
			var elements []string
			pos := 0

			for {
				id, err2 := bits.ReadBits(au, &pos, 3)
				require.NoError(t, err2)

				if id == 7 { // END
					break
				}

				tag, err2 := bits.ReadBits(au, &pos, 4)
				require.NoError(t, err2)
				require.Equal(t, tags[id], tag)
				tags[id]++

				elements = append(elements, names[id])

				if id == 1 {
					pos += 36 // common_window, shared ics_info, ms_mask_present, two channel streams without spectral data
				} else {
					pos += 22 // ics_info and a channel stream without spectral data
				}
			}

			require.Equal(t, ca.elements, elements)
		})
	}
}

func TestStreamAlwaysAvailableConcurrentReaders(t *testing.T) {
	strm := &stream.Stream{
		AlwaysAvailable: true,
		AlwaysAvailableTracks: []conf.AlwaysAvailableTrack{
			{Codec: conf.CodecH264},
		},
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1462,
		ReplaceNTP:        true,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	origMedia := strm.OrigDesc.Medias[0]
	origFormat := origMedia.Formats[0]

	start := make(chan struct{})
	ready := make(chan struct{}, 1)
	done := make(chan struct{})

	var readersWG sync.WaitGroup
	for range 4 {
		readersWG.Go(func() {
			<-start

			for {
				select {
				case <-done:
					return
				default:
				}

				r := &stream.Reader{Parent: test.NilLogger}
				r.OnData(origMedia, origFormat, func(_ *unit.Unit) error {
					return nil
				})

				strm.AddReader(r)
				select {
				case ready <- struct{}{}:
				default:
				}
				strm.RemoveReader(r)
			}
		})
	}

	close(start)
	<-ready

	for range 256 {
		subStream := &stream.SubStream{
			Stream:        strm,
			InDesc:        strm.OutDescCopy(),
			UseRTPPackets: false,
		}

		err = subStream.Initialize()
		require.NoError(t, err)
	}

	close(done)
	readersWG.Wait()
}
