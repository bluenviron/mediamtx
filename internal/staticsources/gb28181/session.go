package gb28181

import (
	"fmt"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"

	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/protocols/gb28181"
	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/unit"
)

type session struct {
	setReady func(defs.PathSourceStaticSetReadyReq) defs.PathSourceStaticSetReadyRes
	onError  func(error)

	stream               *stream.SubStream
	video, audio         *description.Media
	videoType, audioType byte

	pending     []*unit.Unit
	pendingSize int
}

func (s *session) start(aac *mpeg4audio.AudioSpecificConfig) error {
	desc := &description.Session{}
	var vf, af format.Format
	switch s.videoType {
	case gb28181.H264:
		vf = &format.H264{PayloadTyp: 96, PacketizationMode: 1}
	case gb28181.H265:
		vf = &format.H265{PayloadTyp: 96}
	}
	if vf != nil {
		s.video = &description.Media{Type: description.MediaTypeVideo, Formats: []format.Format{vf}}
		desc.Medias = append(desc.Medias, s.video)
	}
	switch s.audioType {
	case gb28181.PCMA:
		af = &format.G711{PayloadTyp: 8, SampleRate: 8000, ChannelCount: 1}
	case gb28181.PCMU:
		af = &format.G711{PayloadTyp: 0, MULaw: true, SampleRate: 8000, ChannelCount: 1}
	case gb28181.AAC:
		if aac != nil {
			af = &format.MPEG4Audio{
				PayloadTyp: 97, Config: aac, SizeLength: 13, IndexLength: 3, IndexDeltaLength: 3,
			}
		}
	}
	if af != nil {
		s.audio = &description.Media{Type: description.MediaTypeAudio, Formats: []format.Format{af}}
		desc.Medias = append(desc.Medias, s.audio)
	}
	res := s.setReady(defs.PathSourceStaticSetReadyReq{Desc: desc, ReplaceNTP: true})
	if res.Err != nil {
		return res.Err
	}
	s.stream = res.SubStream
	for _, u := range s.pending {
		s.stream.WriteUnit(s.video, vf, u)
	}
	s.pending = nil
	return nil
}

func videoUnit(typ byte, f gb28181.Frame) (*unit.Unit, error) {
	var au h264.AnnexB
	if err := au.Unmarshal(f.Data); err != nil {
		return nil, err
	}
	if typ == gb28181.H265 {
		for _, nalu := range au {
			if len(nalu) < 2 {
				return nil, fmt.Errorf("short H265 NALU")
			}
		}
		return &unit.Unit{PTS: f.PTS, Payload: unit.PayloadH265(au)}, nil
	}
	return &unit.Unit{PTS: f.PTS, Payload: unit.PayloadH264(au)}, nil
}

func audioUnit(typ byte, f gb28181.Frame) (*unit.Unit, *mpeg4audio.AudioSpecificConfig, error) {
	if typ != gb28181.AAC {
		return &unit.Unit{PTS: f.PTS * 8000 / 90000, Payload: unit.PayloadG711(f.Data)}, nil, nil
	}
	var packets mpeg4audio.ADTSPackets
	if err := packets.Unmarshal(f.Data); err != nil {
		return nil, nil, err
	}
	cfg := &mpeg4audio.AudioSpecificConfig{
		Type: packets[0].Type, SampleRate: packets[0].SampleRate, ChannelConfig: packets[0].ChannelConfig,
	}
	aus := make(unit.PayloadMPEG4Audio, len(packets))
	for i, p := range packets {
		if p.Type != cfg.Type || p.SampleRate != cfg.SampleRate || p.ChannelConfig != cfg.ChannelConfig {
			return nil, nil, fmt.Errorf("inconsistent AAC configuration")
		}
		aus[i] = p.AU
	}
	return &unit.Unit{PTS: f.PTS * int64(cfg.SampleRate) / 90000, Payload: aus}, cfg, nil
}

func (s *session) write(pack gb28181.Pack) error {
	if s.videoType != pack.VideoType || s.audioType != pack.AudioType {
		if s.stream != nil {
			return fmt.Errorf("GB28181 stream codecs changed")
		}
		if s.videoType != pack.VideoType {
			s.pending, s.pendingSize = nil, 0
		}
		s.videoType, s.audioType = pack.VideoType, pack.AudioType
	}

	var video *unit.Unit
	if len(pack.Video.Data) != 0 {
		var err error
		video, err = videoUnit(pack.VideoType, pack.Video)
		if err != nil {
			s.onError(err)
		}
	}

	var aac *mpeg4audio.AudioSpecificConfig
	audio := make([]*unit.Unit, 0, len(pack.Audio))
	for _, f := range pack.Audio {
		u, cfg, err := audioUnit(pack.AudioType, f)
		if err != nil {
			s.onError(err)
			continue
		}
		if cfg != nil {
			if s.audio != nil {
				aac = s.audio.Formats[0].(*format.MPEG4Audio).Config
			}
			if aac != nil && *aac != *cfg {
				return fmt.Errorf("AAC configuration changed")
			}
			aac = cfg
		}
		audio = append(audio, u)
	}
	if video == nil && len(audio) == 0 {
		return nil
	}

	if s.stream == nil {
		// Some cameras initially announce G.711 and switch to AAC on the first
		// audio PES. Keep the keyframe until audio arrives or the buffer fills.
		if s.audioType != 0 && len(audio) == 0 && len(s.pending) < 32 &&
			s.pendingSize+len(pack.Video.Data) <= h264.MaxAccessUnitSize {
			s.pending = append(s.pending, video)
			s.pendingSize += len(pack.Video.Data)
			return nil
		}
		if err := s.start(aac); err != nil {
			return err
		}
	}
	if video != nil {
		s.stream.WriteUnit(s.video, s.video.Formats[0], video)
	}
	if s.audio != nil {
		for _, u := range audio {
			s.stream.WriteUnit(s.audio, s.audio.Formats[0], u)
		}
	}
	return nil
}
