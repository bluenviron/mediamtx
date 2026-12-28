// Package httpflv serves live streams over HTTP-FLV.
package httpflv

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net/http"

	"github.com/abema/go-mp4"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h265"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/protocols/flv"
	"github.com/bluenviron/mediamtx/internal/servers/httplive"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/unit"
)

// NewFormat selects the current HEVC framing mode when a reader connects.
func NewFormat(hevcMode func() string) httplive.Format {
	return httplive.Format{
		Name:       "HTTP-FLV",
		Extension:  ".flv",
		Protocol:   auth.ProtocolHTTPFLV,
		ReaderType: defs.APIPathReaderTypeHTTPFLVConn,
		NewMuxer: func(w http.ResponseWriter) httplive.Muxer {
			return &muxer{w: w, enhanced: hevcMode() == "enhanced"}
		},
	}
}

const (
	tagAudio = 8
	tagVideo = 9
)

// The stream reader serializes audio and video callbacks for each connection.
type muxer struct {
	w           http.ResponseWriter
	tagHeader   [19]byte // 11 bytes plus up to 8 bytes of codec-specific data
	enhanced    bool
	hevcParams  flv.HEVCParams
	audio       *format.MPEG4Audio
	audioConfig []byte
	sps, pps    []byte
	extract     func([][]byte, int64) (int64, error)
	started     bool
	startMS     int64
}

func (m *muxer) HEVCMode() string {
	if m.enhanced {
		return "enhanced"
	}
	return "legacy"
}

func (m *muxer) Initialize(desc *description.Session, r *stream.Reader) error {
	var avc *format.H264
	var hevc *format.H265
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
	if media := desc.FindFormat(&m.audio); media != nil {
		if m.audio.Config == nil || m.audio.ClockRate() <= 0 {
			return fmt.Errorf("invalid AAC configuration")
		}
		var err error
		m.audioConfig, err = m.audio.Config.Marshal()
		if err != nil {
			return err
		}
		r.OnData(media, m.audio, m.writeAudio)
	}
	if m.extract == nil && m.audio == nil {
		return fmt.Errorf("HTTP-FLV requires H264, H265 or AAC")
	}
	return nil
}

func (m *muxer) WriteHeader() error {
	m.w.Header().Set("Content-Type", "video/x-flv")
	var flags byte
	if m.extract != nil {
		flags |= 1
	}
	if m.audio != nil {
		flags |= 4
	}
	// FLV v1 header and PreviousTagSize0.
	_, err := m.w.Write([]byte{'F', 'L', 'V', 1, flags, 0, 0, 0, 9, 0, 0, 0, 0})
	if err != nil {
		return err
	}
	if m.audio != nil {
		err = m.writeTag(tagAudio, 0, []byte{0xaf, 0}, m.audioConfig)
		if err != nil {
			return err
		}
	}
	return http.NewResponseController(m.w).Flush()
}

func (m *muxer) writeTag(typ byte, ts int64, prefix, data []byte) error {
	size := len(prefix) + len(data)
	if size > 0xffffff {
		return fmt.Errorf("FLV tag too large: %d bytes", size)
	}

	// DataSize and the low part of Timestamp are 24-bit big-endian fields.
	m.tagHeader = [19]byte{
		typ, byte(size >> 16), byte(size >> 8), byte(size),
		byte(ts >> 16), byte(ts >> 8), byte(ts), byte(ts >> 24), 0, 0, 0,
	}
	if _, err := m.w.Write(append(m.tagHeader[:11], prefix...)); err != nil {
		return err
	}
	if _, err := m.w.Write(data); err != nil {
		return err
	}
	binary.BigEndian.PutUint32(m.tagHeader[:4], uint32(11+size))
	_, err := m.w.Write(m.tagHeader[:4])
	return err
}

func (m *muxer) writeVideoConfig(ts int64, sps, pps []byte) error {
	if bytes.Equal(m.sps, sps) && bytes.Equal(m.pps, pps) {
		return nil
	}
	if len(sps) < 4 || len(sps) > 0xffff || len(pps) > 0xffff {
		return fmt.Errorf("invalid H264 parameter size")
	}

	// AVCDecoderConfigurationRecord with four-byte NALU lengths.
	config := []byte{1, sps[1], sps[2], sps[3], 0xff, 0xe1}
	config = binary.BigEndian.AppendUint16(config, uint16(len(sps)))
	config = append(config, sps...)
	config = append(config, 1)
	config = binary.BigEndian.AppendUint16(config, uint16(len(pps)))
	config = append(config, pps...)
	m.sps, m.pps = sps, pps
	return m.writeTag(tagVideo, ts, []byte{0x17, 0, 0, 0, 0}, config)
}

func (m *muxer) writeHEVCConfig(ts int64, params flv.HEVCParams) error {
	if m.hevcParams.Equal(params) {
		return nil
	}
	config, err := params.Config()
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if _, err = mp4.Marshal(&buf, config, mp4.Context{}); err != nil {
		return err
	}
	m.hevcParams = params
	prefix := []byte{0x1c, 0, 0, 0, 0}
	if m.enhanced {
		prefix = []byte{0x90, 'h', 'v', 'c', '1'}
	}
	return m.writeTag(tagVideo, ts, prefix, buf.Bytes())
}

func videoPrefix(hevc, enhanced, key bool, cts int64) []byte {
	frame := byte(0x20)
	if key {
		frame = 0x10
	}
	if hevc && enhanced {
		// Enhanced CodedFramesX omits the offset when DTS and PTS match.
		if cts == 0 {
			return []byte{0x83 | frame, 'h', 'v', 'c', '1'}
		}
		return []byte{0x81 | frame, 'h', 'v', 'c', '1', byte(cts >> 16), byte(cts >> 8), byte(cts)}
	}
	codec := byte(7)
	if hevc {
		codec = 12
	}
	return []byte{frame | codec, 1, byte(cts >> 16), byte(cts >> 8), byte(cts)}
}

func (m *muxer) writeVideo(u *unit.Unit) error {
	if u.NilPayload() {
		return nil
	}
	var au [][]byte
	var key, hevc bool
	var params flv.HEVCParams
	switch v := u.Payload.(type) {
	case unit.PayloadH264:
		au, key = v, h264.IsRandomAccess(v)
		// The stream prepends the current parameter sets to random access units.
		if key && (len(v) < 3 || h264.NALUType(v[0][0]&0x1f) != h264.NALUTypeSPS ||
			h264.NALUType(v[1][0]&0x1f) != h264.NALUTypePPS) {
			return nil
		}
	case unit.PayloadH265:
		au, key, hevc = v, h265.IsRandomAccess(v), true
		if key {
			var ok bool
			params, ok = flv.Params(au)
			if !ok {
				return nil
			}
		}
	default:
		return nil
	}
	if !m.started && !key {
		return nil
	}
	dts, err := m.extract(au, u.PTS)
	if err != nil {
		return err
	}
	// Both video codecs use a 90 kHz clock. Keep a single origin for both tracks.
	if !m.started {
		m.started = true
		m.startMS = dts / 90
	}
	ts := dts/90 - m.startMS
	if key {
		if hevc {
			err = m.writeHEVCConfig(ts, params)
			au = au[3:]
		} else {
			err = m.writeVideoConfig(ts, au[0], au[1])
			au = au[2:]
		}
		if err != nil {
			return err
		}
	}
	data, err := h264.AVCC(au).Marshal()
	if err != nil {
		return err
	}
	cts := u.PTS/90 - dts/90
	if cts < -0x800000 || cts > 0x7fffff {
		return fmt.Errorf("FLV composition time out of range: %d", cts)
	}
	if err = m.writeTag(tagVideo, ts, videoPrefix(hevc, m.enhanced, key, cts), data); err != nil {
		return err
	}
	return http.NewResponseController(m.w).Flush()
}

func (m *muxer) writeAudio(u *unit.Unit) error {
	if u.NilPayload() || (m.extract != nil && !m.started) {
		return nil
	}
	for i, au := range u.Payload.(unit.PayloadMPEG4Audio) {
		pts := u.PTS + int64(i)*mpeg4audio.SamplesPerAccessUnit
		ms := pts * 1000 / int64(m.audio.ClockRate())
		if !m.started {
			m.started = true
			m.startMS = ms
		}
		if ms < m.startMS {
			continue
		}
		if err := m.writeTag(tagAudio, ms-m.startMS, []byte{0xaf, 1}, au); err != nil {
			return err
		}
	}
	return http.NewResponseController(m.w).Flush()
}
