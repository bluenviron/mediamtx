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

func swappableTestH264(payloadType uint8) *format.H264 {
	return &format.H264{
		PayloadTyp:        payloadType,
		PacketizationMode: 1,
		SPS: []byte{ // 1920x1080 baseline
			0x67, 0x42, 0xc0, 0x28, 0xd9, 0x00, 0x78, 0x02,
			0x27, 0xe5, 0x84, 0x00, 0x00, 0x03, 0x00, 0x04,
			0x00, 0x00, 0x03, 0x00, 0xf0, 0x3c, 0x60, 0xc9, 0x20,
		},
		PPS: []byte{0x08, 0x06, 0x07, 0x08},
	}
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

func TestStreamSwappableRTPContinuity(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{{
		Type:    description.MediaTypeVideo,
		Formats: []format.Format{swappableTestH264(96)},
	}}}

	strm := &stream.Stream{
		OrigDesc:          desc,
		Swappable:         true,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1472,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	recv := make(chan *unit.Unit, 16)

	r := &stream.Reader{}
	r.OnData(desc.Medias[0], desc.Medias[0].Formats[0], func(u *unit.Unit) error {
		// readers like WebRTC need the RTP packets of every unit with a payload.
		if len(u.RTPPackets) == 0 {
			t.Error("unit without RTP packets")
		}
		recv <- u
		return nil
	})
	strm.AddReader(r)
	defer strm.RemoveReader(r)

	primary := &stream.SubStream{
		Stream:        strm,
		UseRTPPackets: true,
	}
	err = primary.Initialize()
	require.NoError(t, err)

	ntp1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	primary.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0],
		swappableTestUnit(90000, ntp1, 96, 1000, 50000, []byte{0x65, 1}))

	u := receiveUnit(t, recv)
	require.Equal(t, uint16(1000), u.RTPPackets[0].SequenceNumber)
	require.Equal(t, uint32(50000), u.RTPPackets[0].Timestamp)

	fallbackDesc := &description.Session{Medias: []*description.Media{{
		Type:    description.MediaTypeVideo,
		Formats: []format.Format{swappableTestH264(97)},
	}}}

	fallback := &stream.SubStream{
		Stream:        strm,
		InDesc:        fallbackDesc,
		UseRTPPackets: true,
		Standby:       true,
	}
	err = fallback.Initialize()
	require.NoError(t, err)
	fallback.ScheduleActivation(time.Hour)

	primary.Close()

	// not a keyframe: the activation stays pending.
	fallback.WriteUnit(fallbackDesc.Medias[0], fallbackDesc.Medias[0].Formats[0],
		swappableTestUnit(5*90000, ntp1, 97, 40000, 9000000, []byte{0x41, 1}))

	// late packet of the closed primary.
	primary.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0],
		swappableTestUnit(2*90000, ntp1, 96, 1001, 140000, []byte{0x41, 1}))

	ntp2 := ntp1.Add(time.Second)
	fallback.WriteUnit(fallbackDesc.Medias[0], fallbackDesc.Medias[0].Formats[0],
		swappableTestUnit(6*90000, ntp2, 97, 40001, 9090000, []byte{0x65, 2}))

	params := receiveUnit(t, recv)
	require.Equal(t, ntp2, params.NTP)

	idr := receiveUnit(t, recv)
	require.Equal(t, ntp2, idr.NTP)

	pkts := slices.Concat(params.RTPPackets, idr.RTPPackets)
	for i, pkt := range pkts {
		require.Equal(t, uint8(96), pkt.PayloadType)
		require.Equal(t, uint16(1001+i), pkt.SequenceNumber)
		require.Equal(t, idr.RTPPackets[0].Timestamp, pkt.Timestamp)
	}

	// the new source continues the clock of the primary: its NTP is 1 s later.
	require.GreaterOrEqual(t, idr.RTPPackets[0].Timestamp, uint32(50000+90000))
	require.Less(t, idr.RTPPackets[0].Timestamp, uint32(50000+90000+90))

	select {
	case extra := <-recv:
		t.Errorf("unexpected unit: %v", extra)
	default:
	}
}

func TestStreamSwappableFrameGap(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{{
		Type:    description.MediaTypeVideo,
		Formats: []format.Format{swappableTestH264(96)},
	}}}

	strm := &stream.Stream{
		OrigDesc:          desc,
		Swappable:         true,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1472,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	recv := make(chan *unit.Unit, 16)

	r := &stream.Reader{}
	r.OnData(desc.Medias[0], desc.Medias[0].Formats[0], func(u *unit.Unit) error {
		if !u.NilPayload() {
			recv <- u
		}
		return nil
	})
	strm.AddReader(r)
	defer strm.RemoveReader(r)

	primary := &stream.SubStream{
		Stream:        strm,
		UseRTPPackets: true,
	}
	err = primary.Initialize()
	require.NoError(t, err)

	// two frames, 200 ms apart.
	primary.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0],
		swappableTestUnit(90000, time.Time{}, 96, 1000, 50000, []byte{0x65, 1}))
	primary.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0],
		swappableTestUnit(90000+18000, time.Time{}, 96, 1001, 50000+18000, []byte{0x41, 1}))

	// a stall of 3 s does not count as a frame.
	primary.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0],
		swappableTestUnit(90000+18000+270000, time.Time{}, 96, 1002, 50000+18000+270000, []byte{0x41, 1}))
	receiveUnit(t, recv)
	receiveUnit(t, recv)
	last := receiveUnit(t, recv)

	fallback := &stream.SubStream{
		Stream:        strm,
		InDesc:        desc,
		UseRTPPackets: true,
		Standby:       true,
	}
	err = fallback.Initialize()
	require.NoError(t, err)
	fallback.ScheduleActivation(0)

	fallback.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0],
		swappableTestUnit(5*90000, time.Time{}, 96, 40000, 9000000, []byte{0x65, 2}))
	first := receiveUnit(t, recv)

	// the first frame of the fallback comes at least one frame duration after the last one.
	require.GreaterOrEqual(t, first.RTPPackets[0].Timestamp-last.RTPPackets[0].Timestamp, uint32(18000))
	require.GreaterOrEqual(t, first.PTS-last.PTS, int64(18000))
	require.Less(t, first.PTS-last.PTS, int64(90000))
}

func TestStreamSwappableOneClock(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{{
		Type:    description.MediaTypeVideo,
		Formats: []format.Format{swappableTestH264(96)},
	}}}

	strm := &stream.Stream{
		OrigDesc:          desc,
		Swappable:         true,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1472,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	recv := make(chan *unit.Unit, 16)

	r := &stream.Reader{}
	r.OnData(desc.Medias[0], desc.Medias[0].Formats[0], func(u *unit.Unit) error {
		if !u.NilPayload() {
			recv <- u
		}
		return nil
	})
	strm.AddReader(r)
	defer strm.RemoveReader(r)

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

	primary := &stream.SubStream{
		Stream:        strm,
		UseRTPPackets: true,
	}
	err = primary.Initialize()
	require.NoError(t, err)

	primary.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0],
		swappableTestUnit(90000, capture, 96, 1000, 50000, []byte{0x65, 1}))
	primary.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0],
		swappableTestUnit(90000+4500, capture.Add(50*time.Millisecond), 96, 1001, 54500, []byte{0x41, 1}))
	check(receiveUnit(t, recv))
	check(receiveUnit(t, recv))

	// a fallback without absolute time.
	fallback := &stream.SubStream{
		Stream:        strm,
		InDesc:        desc,
		UseRTPPackets: true,
		Standby:       true,
	}
	err = fallback.Initialize()
	require.NoError(t, err)
	fallback.ScheduleActivation(0)
	primary.Close()

	fallback.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0],
		swappableTestUnit(5*90000, time.Time{}, 96, 7000, 900000, []byte{0x65, 2}))
	fallback.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0],
		swappableTestUnit(5*90000+4500, time.Time{}, 96, 7001, 904500, []byte{0x41, 2}))
	check(receiveUnit(t, recv))
	check(receiveUnit(t, recv))

	// the primary returns, 1 s later on its own clock.
	primary2 := &stream.SubStream{
		Stream:        strm,
		InDesc:        desc,
		UseRTPPackets: true,
		Standby:       true,
	}
	err = primary2.Initialize()
	require.NoError(t, err)
	primary2.ScheduleActivation(0)

	primary2.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0],
		swappableTestUnit(9*90000, capture.Add(time.Second), 96, 3000, 300000, []byte{0x65, 3}))
	check(receiveUnit(t, recv))
}

func TestStreamSwappableActivationDeadline(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{{
		Type:    description.MediaTypeVideo,
		Formats: []format.Format{swappableTestH264(96)},
	}}}

	strm := &stream.Stream{
		OrigDesc:          desc,
		Swappable:         true,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1472,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	recv := make(chan *unit.Unit, 16)

	r := &stream.Reader{}
	r.OnData(desc.Medias[0], desc.Medias[0].Formats[0], func(u *unit.Unit) error {
		if len(u.RTPPackets) != 0 {
			recv <- u
		}
		return nil
	})
	strm.AddReader(r)
	defer strm.RemoveReader(r)

	sub := &stream.SubStream{
		Stream:        strm,
		InDesc:        desc,
		UseRTPPackets: true,
		Standby:       true,
	}
	err = sub.Initialize()
	require.NoError(t, err)
	sub.ScheduleActivation(0)

	sub.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0],
		swappableTestUnit(90000, time.Time{}, 96, 1000, 50000, []byte{0x41, 1}))

	u := receiveUnit(t, recv)
	require.Equal(t, uint16(1000), u.RTPPackets[0].SequenceNumber)

	sub.Close()
	sub.ScheduleActivation(0)

	sub.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0],
		swappableTestUnit(2*90000, time.Time{}, 96, 1001, 140000, []byte{0x41, 1}))

	select {
	case extra := <-recv:
		t.Errorf("unexpected unit: %v", extra)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestStreamSwappableRemuxedSourceThenRTP(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{{
		Type:    description.MediaTypeVideo,
		Formats: []format.Format{swappableTestH264(96)},
	}}}

	strm := &stream.Stream{
		OrigDesc:          desc,
		Swappable:         true,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1472,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	recv := make(chan *unit.Unit, 16)

	r := &stream.Reader{}
	r.OnData(desc.Medias[0], desc.Medias[0].Formats[0], func(u *unit.Unit) error {
		recv <- u
		return nil
	})
	strm.AddReader(r)
	defer strm.RemoveReader(r)

	// a source without RTP packets and without absolute timestamps.
	remuxed := &stream.SubStream{
		Stream:        strm,
		UseRTPPackets: false,
	}
	err = remuxed.Initialize()
	require.NoError(t, err)

	remuxed.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
		PTS:     90000,
		Payload: unit.PayloadH264{{0x65, 1}},
	})

	var lastSeq uint16
	for {
		u := receiveUnit(t, recv)
		require.False(t, u.NTP.IsZero())
		if !u.NilPayload() {
			lastSeq = u.RTPPackets[len(u.RTPPackets)-1].SequenceNumber
			break
		}
	}

	rtpSource := &stream.SubStream{
		Stream:        strm,
		InDesc:        desc,
		UseRTPPackets: true,
		Standby:       true,
	}
	err = rtpSource.Initialize()
	require.NoError(t, err)
	rtpSource.ScheduleActivation(0)

	ntp := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	in := swappableTestUnit(2*90000, ntp, 96, 7000, 900000, []byte{0x65, 2})
	require.NoError(t, in.RTPPackets[0].SetExtension(3, []byte{1, 2, 3, 4, 5, 6, 7, 8}))
	rtpSource.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], in)

	for {
		u := receiveUnit(t, recv)
		for _, pkt := range u.RTPPackets {
			require.Equal(t, lastSeq+1, pkt.SequenceNumber)
			lastSeq = pkt.SequenceNumber
		}

		if !u.NilPayload() {
			// the packet is passed through again instead of being remuxed.
			require.Equal(t, ntp, u.NTP)
			require.Equal(t, []uint8{3}, u.RTPPackets[0].GetExtensionIDs())
			break
		}
	}
}

func TestStreamSwappableOversizePacketAfterSwap(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{{
		Type:    description.MediaTypeVideo,
		Formats: []format.Format{swappableTestH264(96)},
	}}}

	strm := &stream.Stream{
		OrigDesc:          desc,
		Swappable:         true,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1472,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	recv := make(chan *unit.Unit, 16)

	r := &stream.Reader{}
	r.OnData(desc.Medias[0], desc.Medias[0].Formats[0], func(u *unit.Unit) error {
		if !u.NilPayload() {
			recv <- u
		}
		return nil
	})
	strm.AddReader(r)
	defer strm.RemoveReader(r)

	primary := &stream.SubStream{
		Stream:        strm,
		UseRTPPackets: true,
	}
	err = primary.Initialize()
	require.NoError(t, err)

	primary.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0],
		swappableTestUnit(90000, time.Time{}, 96, 1000, 50000, []byte{0x65, 1}))
	receiveUnit(t, recv)

	fallback := &stream.SubStream{
		Stream:        strm,
		InDesc:        desc,
		UseRTPPackets: true,
		Standby:       true,
	}
	err = fallback.Initialize()
	require.NoError(t, err)
	fallback.ScheduleActivation(0)

	fallback.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0],
		swappableTestUnit(5*90000, time.Time{}, 96, 40000, 9000000, []byte{0x65, 2}))
	idr := receiveUnit(t, recv)

	// a packet above the size limit makes the stream remux the source.
	fallback.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0],
		swappableTestUnit(5*90000+18000, time.Time{}, 96, 40001, 9018000,
			append([]byte{0x41}, make([]byte, 3000)...)))
	big := receiveUnit(t, recv)

	// the remuxed packets continue the clock of the stream, not the one of the source.
	require.Greater(t, len(big.RTPPackets), 1)
	for _, pkt := range big.RTPPackets {
		require.Equal(t, idr.RTPPackets[0].Timestamp+18000, pkt.Timestamp)
	}
}

func TestStreamSwappableMarkerlessSource(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{{
		Type:    description.MediaTypeVideo,
		Formats: []format.Format{swappableTestH264(96)},
	}}}

	strm := &stream.Stream{
		OrigDesc:          desc,
		Swappable:         true,
		WriteQueueSize:    512,
		UDPMaxPayloadSize: 1472,
		Parent:            test.NilLogger,
	}
	err := strm.Initialize()
	require.NoError(t, err)
	defer strm.Close()

	recv := make(chan *unit.Unit, 16)

	r := &stream.Reader{}
	r.OnData(desc.Medias[0], desc.Medias[0].Formats[0], func(u *unit.Unit) error {
		if len(u.RTPPackets) != 0 {
			recv <- u
		}
		return nil
	})
	strm.AddReader(r)
	defer strm.RemoveReader(r)

	primary := &stream.SubStream{
		Stream:        strm,
		UseRTPPackets: true,
	}
	err = primary.Initialize()
	require.NoError(t, err)

	// a source that splits frames by timestamp and sets no marker, 200 ms per frame.
	// its packets are passed through one frame ahead of the decoded frames.
	var lastTS uint32
	for i, nalu := range []byte{0x65, 0x41, 0x41} {
		in := swappableTestUnit(90000+int64(i)*18000, time.Time{}, 96, uint16(1000+i),
			uint32(50000+i*18000), []byte{nalu, 1})
		in.RTPPackets[0].Marker = false
		primary.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], in)
		lastTS = receiveUnit(t, recv).RTPPackets[0].Timestamp
	}

	fallback := &stream.SubStream{
		Stream:        strm,
		InDesc:        desc,
		UseRTPPackets: true,
		Standby:       true,
	}
	err = fallback.Initialize()
	require.NoError(t, err)
	fallback.ScheduleActivation(0)

	fallback.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0],
		swappableTestUnit(5*90000, time.Time{}, 96, 40000, 9000000, []byte{0x65, 2}))
	first := receiveUnit(t, recv)

	// the fallback starts one frame after the last packet, not after the last decoded frame.
	require.GreaterOrEqual(t, first.RTPPackets[0].Timestamp-lastTS, uint32(18000))
	require.Less(t, first.RTPPackets[0].Timestamp-lastTS, uint32(90000))
}
