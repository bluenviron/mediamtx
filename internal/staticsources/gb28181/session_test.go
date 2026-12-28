package gb28181

import (
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/protocols/gb28181"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/test"
	"github.com/bluenviron/mediamtx/internal/unit"
)

type testParent struct {
	t     *testing.T
	units chan *unit.Unit
}

func (p *testParent) SetReady(req defs.PathSourceStaticSetReadyReq) defs.PathSourceStaticSetReadyRes {
	s := &stream.Stream{
		OrigDesc: req.Desc, WriteQueueSize: 64, UDPMaxPayloadSize: 1460,
		ReplaceNTP: req.ReplaceNTP, Parent: test.NilLogger,
	}
	require.NoError(p.t, s.Initialize())
	p.t.Cleanup(s.Close)
	ss := &stream.SubStream{Stream: s, UseRTPPackets: req.UseRTPPackets}
	require.NoError(p.t, ss.Initialize())
	reader := &stream.Reader{Parent: test.NilLogger}
	for _, media := range req.Desc.Medias {
		reader.OnData(media, media.Formats[0], func(u *unit.Unit) error {
			p.units <- u
			return nil
		})
	}
	s.AddReader(reader)
	p.t.Cleanup(func() { s.RemoveReader(reader) })
	return defs.PathSourceStaticSetReadyRes{SubStream: ss}
}

func (p *testParent) next() *unit.Unit {
	p.t.Helper()
	select {
	case u := <-p.units:
		require.NotEmpty(p.t, u.RTPPackets)
		require.False(p.t, u.NTP.IsZero())
		return u
	case <-time.After(2 * time.Second):
		p.t.Fatal("timed out waiting for media")
		return nil
	}
}

func TestSessionAAC(t *testing.T) {
	p := &testParent{t: t, units: make(chan *unit.Unit, 2)}
	s := &session{setReady: p.SetReady, onError: func(err error) { t.Fatal(err) }}
	pack := gb28181.Pack{VideoType: gb28181.H265, AudioType: gb28181.AAC}
	pack.Video = gb28181.Frame{PTS: 90000, Data: []byte{0, 0, 1, 0x26, 1, 2}}
	require.NoError(t, s.write(pack))
	require.Nil(t, s.stream)

	adts, err := (mpeg4audio.ADTSPackets{
		{Type: 2, SampleRate: 16000, ChannelConfig: 1, AU: []byte{1, 2, 3}},
		{Type: 2, SampleRate: 16000, ChannelConfig: 1, AU: []byte{4, 5, 6}},
	}).Marshal()
	require.NoError(t, err)
	pack.Video = gb28181.Frame{}
	pack.Audio = []gb28181.Frame{{PTS: 180000, Data: adts}}
	require.NoError(t, s.write(pack))
	video := p.next()
	require.Equal(t, unit.PayloadH265{{0x26, 1, 2}}, video.Payload)
	require.Equal(t, int64(90000), video.PTS)
	audio := p.next()
	require.Equal(t, unit.PayloadMPEG4Audio{{1, 2, 3}, {4, 5, 6}}, audio.Payload)
	require.Equal(t, int64(32000), audio.PTS)
}

func TestSessionInitialAudioMapChange(t *testing.T) {
	p := &testParent{t: t, units: make(chan *unit.Unit, 2)}
	s := &session{setReady: p.SetReady, onError: func(err error) { t.Fatal(err) }}
	require.NoError(t, s.write(gb28181.Pack{
		VideoType: gb28181.H264, AudioType: gb28181.PCMA,
		Video: gb28181.Frame{Data: []byte{0, 0, 1, 0x65, 1}},
	}))
	require.Nil(t, s.stream)

	adts, err := (mpeg4audio.ADTSPackets{
		{Type: 2, SampleRate: 8000, ChannelConfig: 1, AU: []byte{2, 3}},
	}).Marshal()
	require.NoError(t, err)
	require.NoError(t, s.write(gb28181.Pack{
		VideoType: gb28181.H264, AudioType: gb28181.AAC,
		Audio: []gb28181.Frame{{Data: adts}},
	}))
	require.Equal(t, unit.PayloadH264{{0x65, 1}}, p.next().Payload)
	require.Equal(t, unit.PayloadMPEG4Audio{{2, 3}}, p.next().Payload)
}

func TestSessionG711(t *testing.T) {
	for _, typ := range []byte{gb28181.PCMA, gb28181.PCMU} {
		p := &testParent{t: t, units: make(chan *unit.Unit, 1)}
		s := &session{setReady: p.SetReady, onError: func(err error) { t.Fatal(err) }}
		require.NoError(t, s.write(gb28181.Pack{
			AudioType: typ, Audio: []gb28181.Frame{{PTS: 90000, Data: []byte{1, 2, 3}}},
		}))
		audio := p.next()
		require.Equal(t, unit.PayloadG711{1, 2, 3}, audio.Payload)
		require.Equal(t, int64(8000), audio.PTS)
		require.Equal(t, typ == gb28181.PCMU, s.audio.Formats[0].(*format.G711).MULaw)
	}
}
