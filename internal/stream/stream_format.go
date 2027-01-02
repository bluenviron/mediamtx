package stream

import (
	"crypto/rand"
	"encoding/binary"
	"slices"
	"sync/atomic"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/pion/rtp"

	"github.com/bluenviron/mediamtx/internal/errordumper"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/ntpestimator"
	"github.com/bluenviron/mediamtx/internal/unit"
)

func multiplyAndDivide(v, m, d int64) int64 {
	secs := v / d
	dec := v % d
	return (secs*m + dec*m/d)
}

func unitSize(u *unit.Unit) uint64 {
	n := uint64(0)
	for _, pkt := range u.RTPPackets {
		n += uint64(pkt.MarshalSize())
	}
	return n
}

func randUint32() (uint32, error) {
	var b [4]byte
	_, err := rand.Read(b[:])
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(b[:]), nil
}

func cloneStreamMuxConfigWithoutDeprecatedParams(in *mpeg4audio.StreamMuxConfig) *mpeg4audio.StreamMuxConfig {
	out := *in
	out.Programs = slices.Clone(in.Programs)
	for i, program := range in.Programs {
		outProgram := *program
		outProgram.Layers = slices.Clone(program.Layers)
		for j, layer := range program.Layers {
			if layer.AudioSpecificConfig != nil {
				outLayer := *layer
				config := *layer.AudioSpecificConfig
				config.ChannelCount = 0 //nolint:staticcheck
				outLayer.AudioSpecificConfig = &config
				outProgram.Layers[j] = &outLayer
			}
		}
		out.Programs[i] = &outProgram
	}
	return &out
}

type streamFormat struct {
	origFormat                      format.Format
	alwaysAvailable                 bool
	rtspRTPMaxUnencryptedPacketSize int
	rtspRTPMaxPayloadSize           int
	replaceNTP                      bool
	inboundFramesInError            *errordumper.Dumper
	inboundBytes                    *atomic.Uint64
	outboundBytes                   *atomic.Uint64
	writeRTSP                       func([]*rtp.Packet, time.Time)
	updateOutDesc                   func(func())
	parent                          logger.Writer

	outFormat     format.Format
	forceRemux    bool
	ptsOffset     int64
	formatUpdater formatUpdater
	unitRemuxer   unitRemuxer
	rtpEncoder    rtpEncoder
	rtpTimeOffset uint32
	ntpEstimator  *ntpestimator.Estimator
	onDatas       map[*Reader]OnDataFunc

	timeInitialized bool
	lastPTS         time.Duration
	lastSystemTime  time.Time
}

func (sf *streamFormat) initialize() error {
	sf.outFormat = cloneFormatShallow(sf.origFormat)

	switch forma := sf.outFormat.(type) {
	case *format.H264:
		if forma.PacketizationMode == 0 {
			sf.parent.Log(logger.Info, "remuxing in order to change H264 packetization-mode from 0 to 1")
			forma.PacketizationMode = 1
			sf.forceRemux = true
		}

	case *format.MPEG4Audio:
		config := *forma.Config
		config.ChannelCount = 0 //nolint:staticcheck
		forma.Config = &config

	case *format.MPEG4AudioLATM:
		if forma.StreamMuxConfig != nil {
			forma.StreamMuxConfig = cloneStreamMuxConfigWithoutDeprecatedParams(forma.StreamMuxConfig)
		}
	}

	sf.formatUpdater = newFormatUpdater(sf.outFormat)
	sf.unitRemuxer = newUnitRemuxer(sf.outFormat)

	if sf.replaceNTP {
		sf.ntpEstimator = &ntpestimator.Estimator{
			ClockRate: sf.outFormat.ClockRate(),
		}
	}

	sf.onDatas = make(map[*Reader]OnDataFunc)

	return nil
}
