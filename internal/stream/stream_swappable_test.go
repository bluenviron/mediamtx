package stream_test

import (
	"slices"
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/test"
	"github.com/bluenviron/mediamtx/internal/unit"
)

func swappableTestDesc(payloadType uint8) *description.Session {
	return &description.Session{Medias: []*description.Media{{
		Type: description.MediaTypeVideo,
		Formats: []format.Format{&format.H264{
			PayloadTyp:        payloadType,
			PacketizationMode: 1,
			SPS:               test.FormatH264.SPS,
			PPS:               test.FormatH264.PPS,
		}},
	}}}
}

// newSwappableTestStream returns a swappable stream and the units of a reader that keep accepts.
func newSwappableTestStream(
	t *testing.T,
	keep func(*unit.Unit) bool,
) (*stream.Stream, *description.Session, chan *unit.Unit) {
	t.Helper()

	desc := swappableTestDesc(96)

	strm := &stream.Stream{
		OrigDesc:          desc,
		Swappable:         true,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1472,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	t.Cleanup(strm.Close)

	recv := make(chan *unit.Unit, 16)

	r := &stream.Reader{}
	r.OnData(desc.Medias[0], desc.Medias[0].Formats[0], func(u *unit.Unit) error {
		if keep(u) {
			recv <- u
		}
		return nil
	})
	strm.AddReader(r)
	t.Cleanup(func() { strm.RemoveReader(r) })

	return strm, desc, recv
}

// newSwappableTestSubStream returns an active sub stream, or a standby one when inDesc is set.
func newSwappableTestSubStream(t *testing.T, strm *stream.Stream, inDesc *description.Session) *stream.SubStream {
	t.Helper()

	ss := &stream.SubStream{
		Stream:        strm,
		InDesc:        inDesc,
		UseRTPPackets: true,
	}
	if inDesc == nil {
		ss.InDesc = strm.OrigDesc
	}
	err := ss.Initialize()
	require.NoError(t, err)
	if inDesc == nil {
		ss.ScheduleActivation(0)
	}

	return ss
}

func writeTo(ss *stream.SubStream, desc *description.Session, u *unit.Unit) {
	ss.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], u)
}

func swappableTestUnit(pts int64, ntp time.Time, pt uint8, seq uint16, ts uint32, payload []byte) *unit.Unit {
	return &unit.Unit{
		PTS: pts,
		NTP: ntp,
		RTPPackets: []*rtp.Packet{{
			Version:        2,
			Marker:         true,
			PayloadType:    pt,
			SequenceNumber: seq,
			Timestamp:      ts,
			SSRC:           1234,
			Payload:        payload,
		}},
	}
}

func receiveUnit(t *testing.T, recv chan *unit.Unit) *unit.Unit {
	t.Helper()

	select {
	case u := <-recv:
		return u
	case <-time.After(5 * time.Second):
		t.Fatal("no unit received")
		return nil
	}
}

func withPayload(u *unit.Unit) bool {
	return !u.NilPayload()
}

func withRTPPackets(u *unit.Unit) bool {
	return len(u.RTPPackets) != 0
}

func TestStreamSwappableRTPContinuity(t *testing.T) {
	strm, desc, recv := newSwappableTestStream(t, func(u *unit.Unit) bool {
		// readers like WebRTC need the RTP packets of every unit with a payload.
		if len(u.RTPPackets) == 0 {
			t.Error("unit without RTP packets")
		}
		return true
	})

	primary := newSwappableTestSubStream(t, strm, nil)

	ntp1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	writeTo(primary, desc, swappableTestUnit(90000, ntp1, 96, 1000, 50000, []byte{0x65, 1}))

	u := receiveUnit(t, recv)
	for len(u.RTPPackets) != 1 || u.NilPayload() {
		u = receiveUnit(t, recv)
	}
	seq0, ts0 := u.RTPPackets[0].SequenceNumber, u.RTPPackets[0].Timestamp

	fallbackDesc := swappableTestDesc(97)
	fallback := newSwappableTestSubStream(t, strm, fallbackDesc)
	fallback.ScheduleActivation(time.Hour)

	primary.Close()

	// not a keyframe: the activation stays pending.
	writeTo(fallback, fallbackDesc, swappableTestUnit(5*90000, ntp1, 97, 40000, 9000000, []byte{0x41, 1}))

	// late packet of the closed primary.
	writeTo(primary, desc, swappableTestUnit(2*90000, ntp1, 96, 1001, 140000, []byte{0x41, 1}))

	ntp2 := ntp1.Add(time.Second)
	writeTo(fallback, fallbackDesc, swappableTestUnit(6*90000, ntp2, 97, 40001, 9090000, []byte{0x65, 2}))

	params := receiveUnit(t, recv)
	require.Equal(t, ntp2, params.NTP)

	idr := receiveUnit(t, recv)
	require.Equal(t, ntp2, idr.NTP)

	pkts := slices.Concat(params.RTPPackets, idr.RTPPackets)
	for i, pkt := range pkts {
		require.Equal(t, uint8(96), pkt.PayloadType)
		require.Equal(t, seq0+1+uint16(i), pkt.SequenceNumber)
		require.Equal(t, idr.RTPPackets[0].Timestamp, pkt.Timestamp)
	}

	// the new source continues the clock of the primary: its NTP is 1 s later.
	require.GreaterOrEqual(t, idr.RTPPackets[0].Timestamp-ts0, uint32(90000))
	require.Less(t, idr.RTPPackets[0].Timestamp-ts0, uint32(90000+90))
}

func TestStreamSwappableFrameGap(t *testing.T) {
	strm, desc, recv := newSwappableTestStream(t, withPayload)

	primary := newSwappableTestSubStream(t, strm, nil)

	// two frames, 200 ms apart.
	writeTo(primary, desc, swappableTestUnit(90000, time.Time{}, 96, 1000, 50000, []byte{0x65, 1}))
	writeTo(primary, desc, swappableTestUnit(90000+18000, time.Time{}, 96, 1001, 50000+18000, []byte{0x41, 1}))

	// a stall of 3 s does not count as a frame.
	writeTo(primary, desc, swappableTestUnit(90000+18000+270000, time.Time{}, 96, 1002,
		50000+18000+270000, []byte{0x41, 1}))
	receiveUnit(t, recv)
	receiveUnit(t, recv)
	last := receiveUnit(t, recv)

	fallback := newSwappableTestSubStream(t, strm, desc)
	fallback.ScheduleActivation(0)

	writeTo(fallback, desc, swappableTestUnit(5*90000, time.Time{}, 96, 40000, 9000000, []byte{0x65, 2}))
	first := receiveUnit(t, recv)

	// the first frame of the fallback comes at least one frame duration after the last one.
	require.GreaterOrEqual(t, first.RTPPackets[0].Timestamp-last.RTPPackets[0].Timestamp, uint32(18000))
	require.GreaterOrEqual(t, first.PTS-last.PTS, int64(18000))
	require.Less(t, first.PTS-last.PTS, int64(90000))
}

func TestStreamSwappableOneClock(t *testing.T) {
	strm, desc, recv := newSwappableTestStream(t, withPayload)

	// NTP minus RTP time must not change when sources swap.
	var mapping time.Duration
	check := func(u *unit.Unit) {
		m := u.NTP.Sub(time.Unix(0, 0)) - time.Duration(u.RTPPackets[0].Timestamp)*time.Second/90000
		if mapping == 0 {
			mapping = m
		} else {
			require.InDelta(t, mapping, m, float64(time.Millisecond))
		}
	}

	// a primary whose capture time is 200 ms behind arrival.
	capture := time.Now().Add(-200 * time.Millisecond)

	primary := newSwappableTestSubStream(t, strm, nil)

	writeTo(primary, desc, swappableTestUnit(90000, capture, 96, 1000, 50000, []byte{0x65, 1}))
	writeTo(primary, desc, swappableTestUnit(90000+4500, capture.Add(50*time.Millisecond), 96, 1001,
		54500, []byte{0x41, 1}))
	check(receiveUnit(t, recv))
	check(receiveUnit(t, recv))

	// a fallback without absolute time.
	fallback := newSwappableTestSubStream(t, strm, desc)
	fallback.ScheduleActivation(0)
	primary.Close()

	writeTo(fallback, desc, swappableTestUnit(5*90000, time.Time{}, 96, 7000, 900000, []byte{0x65, 2}))
	writeTo(fallback, desc, swappableTestUnit(5*90000+4500, time.Time{}, 96, 7001, 904500, []byte{0x41, 2}))
	check(receiveUnit(t, recv))
	check(receiveUnit(t, recv))

	// the primary returns, 1 s later on its own clock.
	primary2 := newSwappableTestSubStream(t, strm, desc)
	primary2.ScheduleActivation(0)

	writeTo(primary2, desc, swappableTestUnit(9*90000, capture.Add(time.Second), 96, 3000, 300000, []byte{0x65, 3}))
	check(receiveUnit(t, recv))
}

func TestStreamSwappableActivationDeadline(t *testing.T) {
	strm, desc, recv := newSwappableTestStream(t, withRTPPackets)

	sub := newSwappableTestSubStream(t, strm, desc)
	sub.ScheduleActivation(0)

	writeTo(sub, desc, swappableTestUnit(90000, time.Time{}, 96, 1000, 50000, []byte{0x41, 1}))

	receiveUnit(t, recv)
	receiveUnit(t, recv)
}

func TestStreamSwappableClockRateMismatch(t *testing.T) {
	descs := make([]*description.Session, 2)
	for i, rate := range []int{48000, 44100} {
		descs[i] = &description.Session{Medias: []*description.Media{{
			Type:    description.MediaTypeAudio,
			Formats: []format.Format{&format.AC3{PayloadTyp: 96, SampleRate: rate, ChannelCount: 2}},
		}}}
	}

	strm := &stream.Stream{
		OrigDesc:          descs[0],
		Swappable:         true,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1472,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	ss := &stream.SubStream{Stream: strm, InDesc: descs[1], UseRTPPackets: true}
	err = ss.Initialize()
	require.EqualError(t, err, "clock rate does not match, is 44100, but stream expects 48000")
}

func TestStreamSwappableRTPAndRemuxedSources(t *testing.T) {
	strm, desc, recv := newSwappableTestStream(t, func(*unit.Unit) bool { return true })

	// packets continue across sources.
	var last *rtp.Packet
	receiveFrame := func() *unit.Unit {
		for {
			u := receiveUnit(t, recv)
			require.False(t, u.NTP.IsZero())
			for _, pkt := range u.RTPPackets {
				if last != nil {
					require.Equal(t, last.SequenceNumber+1, pkt.SequenceNumber)
					require.Less(t, pkt.Timestamp-last.Timestamp, uint32(90000))
				}
				last = pkt
			}
			if !u.NilPayload() {
				return u
			}
		}
	}

	rtpSource := newSwappableTestSubStream(t, strm, nil)

	remuxed := &stream.SubStream{Stream: strm, InDesc: desc, UseRTPPackets: false}
	err := remuxed.Initialize()
	require.NoError(t, err)

	// the first source is activated twice.
	for i, ntp := range []time.Time{time.Now(), time.Now().Add(50 * time.Millisecond)} {
		rtpSource.ScheduleActivation(0)
		in := swappableTestUnit(int64(9*i+1)*90000, ntp, 96, uint16(1000+2000*i),
			uint32(50000+9*90000*i), []byte{0x65, 1})
		require.NoError(t, in.RTPPackets[0].SetExtension(3, []byte{1, 2, 3, 4, 5, 6, 7, 8}))
		writeTo(rtpSource, desc, in)

		// the packet is passed through, not remuxed.
		u := receiveFrame()
		require.Equal(t, []uint8{3}, u.RTPPackets[0].GetExtensionIDs())

		remuxed.ScheduleActivation(0)
		writeTo(remuxed, desc, &unit.Unit{PTS: int64(5*i+7) * 90000, Payload: unit.PayloadH264{{0x65, 2}}})
		receiveFrame()
	}
}

func TestStreamSwappableOversizePacketAfterSwap(t *testing.T) {
	strm, desc, recv := newSwappableTestStream(t, withPayload)

	primary := newSwappableTestSubStream(t, strm, nil)
	writeTo(primary, desc, swappableTestUnit(90000, time.Time{}, 96, 1000, 50000, []byte{0x65, 1}))
	receiveUnit(t, recv)

	fallback := newSwappableTestSubStream(t, strm, desc)
	fallback.ScheduleActivation(0)

	writeTo(fallback, desc, swappableTestUnit(5*90000, time.Time{}, 96, 40000, 9000000, []byte{0x65, 2}))
	idr := receiveUnit(t, recv)

	// a packet above the size limit makes the stream remux the source.
	writeTo(fallback, desc, swappableTestUnit(5*90000+18000, time.Time{}, 96, 40001, 9018000,
		append([]byte{0x41}, make([]byte, 3000)...)))
	big := receiveUnit(t, recv)

	// the remuxed packets continue the clock of the stream, not the one of the source.
	require.Greater(t, len(big.RTPPackets), 1)
	for _, pkt := range big.RTPPackets {
		require.Equal(t, idr.RTPPackets[0].Timestamp+18000, pkt.Timestamp)
	}
}

func TestStreamSwappableMarkerlessSource(t *testing.T) {
	strm, desc, recv := newSwappableTestStream(t, withRTPPackets)

	primary := newSwappableTestSubStream(t, strm, nil)

	// a source that splits frames by timestamp and sets no marker, 200 ms per frame.
	// its packets are passed through one frame ahead of the decoded frames.
	var lastTS uint32
	for i, nalu := range []byte{0x65, 0x41, 0x41} {
		in := swappableTestUnit(90000+int64(i)*18000, time.Time{}, 96, uint16(1000+i),
			uint32(50000+i*18000), []byte{nalu, 1})
		in.RTPPackets[0].Marker = false
		writeTo(primary, desc, in)
		lastTS = receiveUnit(t, recv).RTPPackets[0].Timestamp
	}

	fallback := newSwappableTestSubStream(t, strm, desc)
	fallback.ScheduleActivation(0)

	writeTo(fallback, desc, swappableTestUnit(5*90000, time.Time{}, 96, 40000, 9000000, []byte{0x65, 2}))
	first := receiveUnit(t, recv)

	// the fallback starts one frame after the last packet, not after the last decoded frame.
	require.GreaterOrEqual(t, first.RTPPackets[0].Timestamp-lastTS, uint32(18000))
	require.Less(t, first.RTPPackets[0].Timestamp-lastTS, uint32(90000))
}
