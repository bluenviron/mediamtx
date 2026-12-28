// Package httpfmp4 serves live fragmented MP4 over a single HTTP response.
package httpfmp4

import (
	"bytes"
	"fmt"
	"math"
	"net/http"
	"strings"

	"github.com/bluenviron/gohlslib/v2/pkg/codecparams"
	hlscodecs "github.com/bluenviron/gohlslib/v2/pkg/codecs"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h265"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"
	"github.com/bluenviron/mediacommon/v2/pkg/seekablebuffer"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/servers/httplive"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/unit"
)

// Format is the HTTP-fMP4 output format.
var Format = httplive.Format{
	Name:       "HTTP-fMP4",
	Extension:  ".mp4",
	Protocol:   auth.ProtocolHTTPFMP4,
	ReaderType: defs.APIPathReaderTypeHTTPFMP4Conn,
	NewMuxer:   func(w http.ResponseWriter) httplive.Muxer { return &muxer{w: w} },
}

type track struct {
	init    *fmp4.InitTrack
	origin  int64
	lastDTS int64
	pending *fmp4.Sample
	part    *fmp4.PartTrack
}

type muxer struct {
	w            http.ResponseWriter
	video, audio *track
	extract      func([][]byte, int64) (int64, error)
	started      bool
	sequence     uint32
	size         int
	buf          seekablebuffer.Buffer
}

func (m *muxer) Initialize(desc *description.Session, r *stream.Reader) error {
	var avc *format.H264
	var hevc *format.H265
	var aac *format.MPEG4Audio
	if media := desc.FindFormat(&avc); media != nil {
		d := &h264.DTSExtractor{}
		d.Initialize()
		m.extract = d.Extract
		r.OnData(media, avc, m.writeVideo)
	} else if media = desc.FindFormat(&hevc); media != nil {
		d := &h265.DTSExtractor{}
		d.Initialize()
		m.extract = d.Extract
		r.OnData(media, hevc, m.writeVideo)
	}
	if m.extract != nil {
		m.video = &track{init: &fmp4.InitTrack{ID: 1, TimeScale: 90000}}
	}
	if media := desc.FindFormat(&aac); media != nil {
		if aac.Config == nil || aac.ClockRate() <= 0 {
			return fmt.Errorf("invalid AAC configuration")
		}
		m.audio = &track{init: &fmp4.InitTrack{
			ID: 2, TimeScale: uint32(aac.ClockRate()), Codec: &codecs.MPEG4Audio{Config: *aac.Config},
		}}
		r.OnData(media, aac, m.writeAudio)
	}
	if m.audio == nil && m.video == nil {
		return fmt.Errorf("HTTP-fMP4 requires H264, H265 or AAC")
	}
	return nil
}

func (m *muxer) WriteHeader() error {
	// Video parameter sets can arrive in-band. Wait for the first random access unit.
	if m.video != nil {
		return nil
	}
	return m.writeInit()
}

func (m *muxer) writeInit() error {
	var init fmp4.Init
	var params []string
	mime := "audio/mp4"
	if m.video != nil {
		mime = "video/mp4"
		init.Tracks = append(init.Tracks, m.video.init)
		switch c := m.video.init.Codec.(type) {
		case *codecs.H264:
			params = append(params, codecparams.Marshal(&hlscodecs.H264{SPS: c.SPS}))
		case *codecs.H265:
			params = append(params, codecparams.Marshal(&hlscodecs.H265{SPS: c.SPS}))
		}
	}
	if m.audio != nil {
		init.Tracks = append(init.Tracks, m.audio.init)
		c := m.audio.init.Codec.(*codecs.MPEG4Audio)
		params = append(params, codecparams.Marshal(&hlscodecs.MPEG4Audio{Config: c.Config}))
	}
	m.buf.Reset()
	if err := init.Marshal(&m.buf); err != nil {
		return err
	}
	if !m.started {
		m.w.Header().Set("Content-Type", mime+`; codecs="`+strings.Join(params, ",")+`"`)
	}
	return m.send()
}

func (m *muxer) send() error {
	if _, err := m.w.Write(m.buf.Bytes()); err != nil {
		return err
	}
	return http.NewResponseController(m.w).Flush()
}

func (m *muxer) flush() error {
	part := fmp4.Part{SequenceNumber: m.sequence + 1}
	for _, t := range []*track{m.video, m.audio} {
		if t != nil && t.part != nil {
			part.Tracks = append(part.Tracks, t.part)
			t.part = nil
		}
	}
	if len(part.Tracks) == 0 {
		return nil
	}
	m.sequence++
	m.size = 0
	m.buf.Reset()
	if err := part.Marshal(&m.buf); err != nil {
		return err
	}
	return m.send()
}

// Hold one sample per track to derive its duration from the next decode timestamp.
// Flush at about 150 ms or earlier for high bitrates.
func (m *muxer) push(t *track, dts int64, sample *fmp4.Sample) error {
	dts -= t.origin
	if dts < 0 {
		return nil
	}
	if t.pending != nil {
		delta := dts - t.lastDTS
		if delta <= 0 || delta > math.MaxUint32 {
			return fmt.Errorf("invalid track %d sample duration: %d", t.init.ID, delta)
		}
		t.pending.Duration = uint32(delta)
		if t.part == nil {
			t.part = &fmp4.PartTrack{ID: t.init.ID, BaseTime: uint64(t.lastDTS)}
		}
		t.part.Samples = append(t.part.Samples, t.pending)
		m.size += len(t.pending.Payload)
		if (uint64(dts)-t.part.BaseTime)*1000 >= uint64(t.init.TimeScale)*150 || m.size >= 4<<20 {
			if err := m.flush(); err != nil {
				return err
			}
		}
	}
	t.lastDTS, t.pending = dts, sample
	return nil
}

func (m *muxer) writeVideo(u *unit.Unit) error {
	if u.NilPayload() {
		return nil
	}
	var au [][]byte
	var key bool
	var config codecs.Codec
	var skip int
	// The stream remuxer prepends parameter sets to each random access unit.
	switch v := u.Payload.(type) {
	case unit.PayloadH264:
		au, key = v, h264.IsRandomAccess(v)
		if key {
			if len(v) < 3 || h264.NALUType(v[0][0]&31) != h264.NALUTypeSPS || h264.NALUType(v[1][0]&31) != h264.NALUTypePPS {
				return nil
			}
			skip = 2
			c, _ := m.video.init.Codec.(*codecs.H264)
			if c == nil || !bytes.Equal(c.SPS, v[0]) || !bytes.Equal(c.PPS, v[1]) {
				config = &codecs.H264{SPS: v[0], PPS: v[1]}
			}
		}
	case unit.PayloadH265:
		au, key = v, h265.IsRandomAccess(v)
		if key {
			if len(v) < 4 || h265.NALUType((v[0][0]>>1)&63) != h265.NALUType_VPS_NUT ||
				h265.NALUType((v[1][0]>>1)&63) != h265.NALUType_SPS_NUT ||
				h265.NALUType((v[2][0]>>1)&63) != h265.NALUType_PPS_NUT {
				return nil
			}
			skip = 3
			c, _ := m.video.init.Codec.(*codecs.H265)
			if c == nil || !bytes.Equal(c.VPS, v[0]) || !bytes.Equal(c.SPS, v[1]) || !bytes.Equal(c.PPS, v[2]) {
				config = &codecs.H265{VPS: v[0], SPS: v[1], PPS: v[2]}
			}
		}
	}
	if !m.started && !key {
		return nil
	}
	dts, err := m.extract(au, u.PTS)
	if err != nil {
		return err
	}
	payload, err := h264.AVCC(au[skip:]).Marshal()
	if err != nil {
		return err
	}
	if !m.started {
		m.video.origin = dts
		if m.audio != nil {
			rate := int64(m.audio.init.TimeScale)
			m.audio.origin = dts/90000*rate + dts%90000*rate/90000
		}
	}
	err = m.push(m.video, dts, &fmp4.Sample{Payload: payload, IsNonSyncSample: !key, PTSOffset: int32(u.PTS - dts)})
	if err != nil {
		return err
	}
	if config != nil {
		// Finish samples using the previous configuration before replacing the init segment.
		if err = m.flush(); err != nil {
			return err
		}
		m.video.init.Codec = config
		if err = m.writeInit(); err != nil {
			return err
		}
		m.started = true
	}
	return nil
}

func (m *muxer) writeAudio(u *unit.Unit) error {
	if u.NilPayload() || (m.video != nil && !m.started) {
		return nil
	}
	if !m.started {
		m.audio.origin = u.PTS
		m.started = true
	}
	for i, au := range u.Payload.(unit.PayloadMPEG4Audio) {
		pts := u.PTS + int64(i)*mpeg4audio.SamplesPerAccessUnit
		if err := m.push(m.audio, pts, &fmp4.Sample{Payload: au}); err != nil {
			return err
		}
	}
	return nil
}
