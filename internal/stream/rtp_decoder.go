package stream

import (
	"errors"

	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtpac3"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtpav1"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtpfragmented"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtph264"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtph265"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtpklv"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtplpcm"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtpmjpeg"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtpmpeg1audio"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtpmpeg1video"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtpmpeg4audio"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtpsimpleaudio"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtpvp8"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtpvp9"
	"github.com/pion/rtp"

	"github.com/bluenviron/mediamtx/internal/unit"
)

type rtpDecoder interface {
	decode(*rtp.Packet) (unit.Payload, uint32, error)
}

type rtpDecoderAV1 rtpav1.Decoder

func (d *rtpDecoderAV1) decode(pkt *rtp.Packet) (unit.Payload, uint32, error) {
	tu, err := (*rtpav1.Decoder)(d).Decode(pkt)
	if err != nil {
		if errors.Is(err, rtpav1.ErrNonStartingPacketAndNoPrevious) ||
			errors.Is(err, rtpav1.ErrMorePacketsNeeded) {
			return nil, pkt.Timestamp, nil
		}
		return nil, 0, err
	}

	return unit.PayloadAV1(tu), pkt.Timestamp, nil
}

type rtpDecoderVP9 rtpvp9.Decoder

func (d *rtpDecoderVP9) decode(pkt *rtp.Packet) (unit.Payload, uint32, error) {
	frame, err := (*rtpvp9.Decoder)(d).Decode(pkt)
	if err != nil {
		if errors.Is(err, rtpvp9.ErrNonStartingPacketAndNoPrevious) ||
			errors.Is(err, rtpvp9.ErrMorePacketsNeeded) {
			return nil, pkt.Timestamp, nil
		}
		return nil, 0, err
	}

	return unit.PayloadVP9(frame), pkt.Timestamp, nil
}

type rtpDecoderVP8 rtpvp8.Decoder

func (d *rtpDecoderVP8) decode(pkt *rtp.Packet) (unit.Payload, uint32, error) {
	frame, err := (*rtpvp8.Decoder)(d).Decode(pkt)
	if err != nil {
		if errors.Is(err, rtpvp8.ErrNonStartingPacketAndNoPrevious) ||
			errors.Is(err, rtpvp8.ErrMorePacketsNeeded) {
			return nil, pkt.Timestamp, nil
		}
		return nil, 0, err
	}

	return unit.PayloadVP8(frame), pkt.Timestamp, nil
}

type rtpDecoderH265 rtph265.Decoder

func (d *rtpDecoderH265) decode(pkt *rtp.Packet) (unit.Payload, uint32, error) {
	au, ts, err := (*rtph265.Decoder)(d).Decode2(pkt)
	if err != nil {
		if errors.Is(err, rtph265.ErrNonStartingPacketAndNoPrevious) ||
			errors.Is(err, rtph265.ErrMorePacketsNeeded) {
			return nil, pkt.Timestamp, nil
		}
		return nil, 0, err
	}

	return unit.PayloadH265(au), ts, nil
}

type rtpDecoderH264 rtph264.Decoder

func (d *rtpDecoderH264) decode(pkt *rtp.Packet) (unit.Payload, uint32, error) {
	au, ts, err := (*rtph264.Decoder)(d).Decode2(pkt)
	if err != nil {
		if errors.Is(err, rtph264.ErrNonStartingPacketAndNoPrevious) ||
			errors.Is(err, rtph264.ErrMorePacketsNeeded) {
			return nil, pkt.Timestamp, nil
		}
		return nil, 0, err
	}

	return unit.PayloadH264(au), ts, nil
}

type rtpDecoderMPEG4Video rtpfragmented.Decoder

func (d *rtpDecoderMPEG4Video) decode(pkt *rtp.Packet) (unit.Payload, uint32, error) {
	frame, err := (*rtpfragmented.Decoder)(d).Decode(pkt)
	if err != nil {
		if errors.Is(err, rtpfragmented.ErrMorePacketsNeeded) {
			return nil, pkt.Timestamp, nil
		}
		return nil, 0, err
	}

	return unit.PayloadMPEG4Video(frame), pkt.Timestamp, nil
}

type rtpDecoderMPEG1Video rtpmpeg1video.Decoder

func (d *rtpDecoderMPEG1Video) decode(pkt *rtp.Packet) (unit.Payload, uint32, error) {
	frame, err := (*rtpmpeg1video.Decoder)(d).Decode(pkt)
	if err != nil {
		if errors.Is(err, rtpmpeg1video.ErrNonStartingPacketAndNoPrevious) ||
			errors.Is(err, rtpmpeg1video.ErrMorePacketsNeeded) {
			return nil, pkt.Timestamp, nil
		}
		return nil, 0, err
	}

	return unit.PayloadMPEG1Video(frame), pkt.Timestamp, nil
}

type rtpDecoderMJPEG rtpmjpeg.Decoder

func (d *rtpDecoderMJPEG) decode(pkt *rtp.Packet) (unit.Payload, uint32, error) {
	frame, err := (*rtpmjpeg.Decoder)(d).Decode(pkt)
	if err != nil {
		if errors.Is(err, rtpmjpeg.ErrNonStartingPacketAndNoPrevious) ||
			errors.Is(err, rtpmjpeg.ErrMorePacketsNeeded) {
			return nil, pkt.Timestamp, nil
		}
		return nil, 0, err
	}

	return unit.PayloadMJPEG(frame), pkt.Timestamp, nil
}

type rtpDecoderOpus rtpsimpleaudio.Decoder

func (d *rtpDecoderOpus) decode(pkt *rtp.Packet) (unit.Payload, uint32, error) {
	packet, err := (*rtpsimpleaudio.Decoder)(d).Decode(pkt)
	if err != nil {
		return nil, 0, err
	}

	return unit.PayloadOpus{packet}, pkt.Timestamp, nil
}

type rtpDecoderMPEG4Audio rtpmpeg4audio.Decoder

func (d *rtpDecoderMPEG4Audio) decode(pkt *rtp.Packet) (unit.Payload, uint32, error) {
	aus, err := (*rtpmpeg4audio.Decoder)(d).Decode(pkt)
	if err != nil {
		if errors.Is(err, rtpmpeg4audio.ErrMorePacketsNeeded) {
			return nil, pkt.Timestamp, nil
		}
		return nil, 0, err
	}

	return unit.PayloadMPEG4Audio(aus), pkt.Timestamp, nil
}

type rtpDecoderMPEG4AudioLATM rtpfragmented.Decoder

func (d *rtpDecoderMPEG4AudioLATM) decode(pkt *rtp.Packet) (unit.Payload, uint32, error) {
	payload, err := (*rtpfragmented.Decoder)(d).Decode(pkt)
	if err != nil {
		if errors.Is(err, rtpfragmented.ErrMorePacketsNeeded) {
			return nil, pkt.Timestamp, nil
		}
		return nil, 0, err
	}

	return unit.PayloadMPEG4AudioLATM(payload), pkt.Timestamp, nil
}

type rtpDecoderMPEG1Audio rtpmpeg1audio.Decoder

func (d *rtpDecoderMPEG1Audio) decode(pkt *rtp.Packet) (unit.Payload, uint32, error) {
	frames, err := (*rtpmpeg1audio.Decoder)(d).Decode(pkt)
	if err != nil {
		if errors.Is(err, rtpmpeg1audio.ErrNonStartingPacketAndNoPrevious) ||
			errors.Is(err, rtpmpeg1audio.ErrMorePacketsNeeded) {
			return nil, pkt.Timestamp, nil
		}
		return nil, 0, err
	}

	return unit.PayloadMPEG1Audio(frames), pkt.Timestamp, nil
}

type rtpDecoderAC3 rtpac3.Decoder

func (d *rtpDecoderAC3) decode(pkt *rtp.Packet) (unit.Payload, uint32, error) {
	frames, err := (*rtpac3.Decoder)(d).Decode(pkt)
	if err != nil {
		if errors.Is(err, rtpac3.ErrMorePacketsNeeded) {
			return nil, pkt.Timestamp, nil
		}
		return nil, 0, err
	}

	return unit.PayloadAC3(frames), pkt.Timestamp, nil
}

type rtpDecoderG711 rtplpcm.Decoder

func (d *rtpDecoderG711) decode(pkt *rtp.Packet) (unit.Payload, uint32, error) {
	samples, err := (*rtplpcm.Decoder)(d).Decode(pkt)
	if err != nil {
		return nil, 0, err
	}

	return unit.PayloadG711(samples), pkt.Timestamp, nil
}

type rtpDecoderLPCM rtplpcm.Decoder

func (d *rtpDecoderLPCM) decode(pkt *rtp.Packet) (unit.Payload, uint32, error) {
	samples, err := (*rtplpcm.Decoder)(d).Decode(pkt)
	if err != nil {
		return nil, 0, err
	}

	return unit.PayloadLPCM(samples), pkt.Timestamp, nil
}

type rtpDecoderKLV rtpklv.Decoder

func (d *rtpDecoderKLV) decode(pkt *rtp.Packet) (unit.Payload, uint32, error) {
	payload, err := (*rtpklv.Decoder)(d).Decode(pkt)
	if err != nil {
		return nil, 0, err
	}

	return unit.PayloadKLV(payload), pkt.Timestamp, nil
}

func newRTPDecoder(forma format.Format) (rtpDecoder, error) {
	switch forma := forma.(type) {
	case *format.AV1:
		wrapped, err := forma.CreateDecoder()
		if err != nil {
			return nil, err
		}
		return (*rtpDecoderAV1)(wrapped), nil

	case *format.VP9:
		wrapped, err := forma.CreateDecoder()
		if err != nil {
			return nil, err
		}
		return (*rtpDecoderVP9)(wrapped), nil

	case *format.VP8:
		wrapped, err := forma.CreateDecoder()
		if err != nil {
			return nil, err
		}
		return (*rtpDecoderVP8)(wrapped), nil

	case *format.H265:
		wrapped, err := forma.CreateDecoder()
		if err != nil {
			return nil, err
		}
		return (*rtpDecoderH265)(wrapped), nil

	case *format.H264:
		wrapped, err := forma.CreateDecoder()
		if err != nil {
			return nil, err
		}
		return (*rtpDecoderH264)(wrapped), nil

	case *format.MPEG4Video:
		wrapped, err := forma.CreateDecoder()
		if err != nil {
			return nil, err
		}
		return (*rtpDecoderMPEG4Video)(wrapped), nil

	case *format.MPEG1Video:
		wrapped, err := forma.CreateDecoder()
		if err != nil {
			return nil, err
		}
		return (*rtpDecoderMPEG1Video)(wrapped), nil

	case *format.MJPEG:
		wrapped, err := forma.CreateDecoder()
		if err != nil {
			return nil, err
		}
		return (*rtpDecoderMJPEG)(wrapped), nil

	case *format.Opus:
		wrapped, err := forma.CreateDecoder()
		if err != nil {
			return nil, err
		}
		return (*rtpDecoderOpus)(wrapped), nil

	case *format.MPEG4Audio:
		wrapped, err := forma.CreateDecoder()
		if err != nil {
			return nil, err
		}
		return (*rtpDecoderMPEG4Audio)(wrapped), nil

	case *format.MPEG4AudioLATM:
		wrapped, err := forma.CreateDecoder()
		if err != nil {
			return nil, err
		}
		return (*rtpDecoderMPEG4AudioLATM)(wrapped), nil

	case *format.MPEG1Audio:
		wrapped, err := forma.CreateDecoder()
		if err != nil {
			return nil, err
		}
		return (*rtpDecoderMPEG1Audio)(wrapped), nil

	case *format.AC3:
		wrapped, err := forma.CreateDecoder()
		if err != nil {
			return nil, err
		}
		return (*rtpDecoderAC3)(wrapped), nil

	case *format.G711:
		wrapped, err := forma.CreateDecoder()
		if err != nil {
			return nil, err
		}
		return (*rtpDecoderG711)(wrapped), nil

	case *format.LPCM:
		wrapped, err := forma.CreateDecoder()
		if err != nil {
			return nil, err
		}
		return (*rtpDecoderLPCM)(wrapped), nil

	case *format.KLV:
		wrapped, err := forma.CreateDecoder()
		if err != nil {
			return nil, err
		}
		return (*rtpDecoderKLV)(wrapped), nil
	}

	return nil, nil
}
