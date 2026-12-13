package stream

import (
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
)

type subStreamMedia struct {
	inMedia          *description.Media
	streamMedia      *streamMedia
	useRTPPackets    bool
	skipInboundBytes bool

	formats map[format.Format]*subStreamFormat
}

func (ssm *subStreamMedia) initialize() error {
	ssm.formats = make(map[format.Format]*subStreamFormat)

	for i, inFormat := range ssm.inMedia.Formats {
		origFormat := ssm.streamMedia.origMedia.Formats[i]

		ssf := &subStreamFormat{
			inFormat:         inFormat,
			streamFormat:     ssm.streamMedia.formats[origFormat],
			useRTPPackets:    ssm.useRTPPackets,
			skipInboundBytes: ssm.skipInboundBytes,
		}
		err := ssf.initialize()
		if err != nil {
			return err
		}
		ssm.formats[inFormat] = ssf
	}

	return nil
}
