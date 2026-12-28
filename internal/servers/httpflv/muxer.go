// Package httpflv serves live streams over HTTP-FLV.
package httpflv

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net/http"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/servers/httplive"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/unit"
)

// Format is the HTTP-FLV output format.
var Format = httplive.Format{
	Name:       "HTTP-FLV",
	Extension:  ".flv",
	Protocol:   auth.ProtocolHTTPFLV,
	ReaderType: defs.APIPathReaderTypeHTTPFLVConn,
	NewMuxer:   func(w http.ResponseWriter) httplive.Muxer { return &muxer{w: w} },
}

const (
	tagAudio = 8
	tagVideo = 9
)

// The stream reader serializes audio and video callbacks for each connection.
type muxer struct {
	w           http.ResponseWriter
	tagHeader   [16]byte // 11 bytes plus up to 5 bytes of codec-specific data
	video       *format.H264
	audio       *format.MPEG4Audio
	audioConfig []byte
	sps, pps    []byte
	extractor   h264.DTSExtractor
	started     bool
	startMS     int64
}

func (m *muxer) Initialize(desc *description.Session, r *stream.Reader) error {
	if media := desc.FindFormat(&m.video); media != nil {
		r.OnData(media, m.video, m.writeVideo)
		m.extractor.Initialize()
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
	if m.video == nil && m.audio == nil {
		return fmt.Errorf("HTTP-FLV requires H264 or AAC")
	}
	return nil
}

func (m *muxer) WriteHeader() error {
	m.w.Header().Set("Content-Type", "video/x-flv")
	var flags byte
	if m.video != nil {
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
	m.tagHeader = [16]byte{typ, byte(size >> 16), byte(size >> 8), byte(size),
		byte(ts >> 16), byte(ts >> 8), byte(ts), byte(ts >> 24), 0, 0, 0}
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

func (m *muxer) writeVideo(u *unit.Unit) error {
	if u.NilPayload() {
		return nil
	}
	au := u.Payload.(unit.PayloadH264)
	key := h264.IsRandomAccess(au)
	if !m.started && !key {
		return nil
	}

	// MediaMTX prepends the current SPS/PPS to random access units, including
	// when parameters are only available in-band or change during a stream.
	if key && (len(au) < 3 || h264.NALUType(au[0][0]&0x1f) != h264.NALUTypeSPS ||
		h264.NALUType(au[1][0]&0x1f) != h264.NALUTypePPS) {
		return nil
	}

	dts, err := m.extractor.Extract(au, u.PTS)
	if err != nil {
		return err
	}
	// H264 timestamps use a 90 kHz clock. Keep a single origin for both tracks.
	if !m.started {
		m.started = true
		m.startMS = dts / 90
	}
	ts := dts/90 - m.startMS
	frameType := byte(0x27) // AVC inter frame
	if key {
		frameType = 0x17
		if err = m.writeVideoConfig(ts, au[0], au[1]); err != nil {
			return err
		}
		au = au[2:]
	}

	data, err := h264.AVCC(au).Marshal()
	if err != nil {
		return err
	}
	cts := u.PTS/90 - dts/90
	prefix := []byte{frameType, 1, byte(cts >> 16), byte(cts >> 8), byte(cts)}
	if err = m.writeTag(tagVideo, ts, prefix, data); err != nil {
		return err
	}
	return http.NewResponseController(m.w).Flush()
}

func (m *muxer) writeAudio(u *unit.Unit) error {
	if u.NilPayload() || (m.video != nil && !m.started) {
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
