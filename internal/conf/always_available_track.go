package conf

import (
	"fmt"
	"math"
)

// AlwaysAvailableTrack is an item of alwaysAvailableTracks.
type AlwaysAvailableTrack struct {
	Codec        AlwaysAvailableTrackCodec `json:"codec"`
	SampleRate   int                       `json:"sampleRate"`
	ChannelCount int                       `json:"channelCount"`
	MULaw        bool                      `json:"muLaw"`
}

func (t AlwaysAvailableTrack) validate() error {
	switch t.Codec {
	case CodecAV1, CodecVP9, CodecH265, CodecH264, CodecOpus:
		if t.SampleRate != 0 {
			return fmt.Errorf("sampleRate must not be specified for codec '%s'", t.Codec)
		}

		if t.ChannelCount != 0 {
			return fmt.Errorf("channelCount must not be specified for codec '%s'", t.Codec)
		}

	case CodecMPEG4Audio:
		if t.SampleRate == 0 {
			return fmt.Errorf("sampleRate is mandatory for codec '%s'", t.Codec)
		}

		if t.SampleRate < 22050 {
			return fmt.Errorf("sampleRate must be greater than or equal to 22050 for codec '%s'", t.Codec)
		}

		if t.ChannelCount == 0 {
			return fmt.Errorf("channelCount is mandatory for codec '%s'", t.Codec)
		}

	case CodecG711, CodecLPCM:
		if t.SampleRate == 0 {
			return fmt.Errorf("sampleRate is mandatory for codec '%s'", t.Codec)
		}

		if t.SampleRate < 8000 {
			return fmt.Errorf("sampleRate must be greater than or equal to 8000 for codec '%s'", t.Codec)
		}

		if t.SampleRate > math.MaxInt32 {
			return fmt.Errorf("sampleRate must not exceed %d for codec '%s'", math.MaxInt32, t.Codec)
		}

		if t.ChannelCount == 0 {
			return fmt.Errorf("channelCount is mandatory for codec '%s'", t.Codec)
		}

		if t.ChannelCount < 1 || t.ChannelCount > 8 {
			return fmt.Errorf("channelCount must be between 1 and 8 for codec '%s'", t.Codec)
		}

		// Cap the size of each 100 ms block of offline silence, including for negotiated rates and layouts.
		bytesPerChannel := int64(1)
		if t.Codec == CodecLPCM {
			bytesPerChannel = 2 // offline LPCM is 16-bit
		}
		const maxOfflinePayload = 1 << 20
		if (int64(t.SampleRate)/10)*int64(t.ChannelCount)*bytesPerChannel > maxOfflinePayload {
			return fmt.Errorf("sampleRate and channelCount produce an offline payload over %d bytes for codec '%s'",
				maxOfflinePayload, t.Codec)
		}

		if t.ChannelCount < 1 || t.ChannelCount > 8 {
			return fmt.Errorf("channelCount must be between 1 and 8 for codec '%s'", t.Codec)
		}

		// Cap the size of each 100 ms block of offline silence, including for negotiated rates and layouts.
		bytesPerChannel := int64(1)
		if t.Codec == CodecLPCM {
			bytesPerChannel = 2 // offline LPCM is 16-bit
		}
		const maxOfflinePayload = 1 << 20
		if (int64(t.SampleRate)/10)*int64(t.ChannelCount)*bytesPerChannel > maxOfflinePayload {
			return fmt.Errorf("sampleRate and channelCount produce an offline payload over %d bytes for codec '%s'",
				maxOfflinePayload, t.Codec)
		}

	default:
		return fmt.Errorf("unsupported codec '%s'", t.Codec)
	}

	return nil
}
