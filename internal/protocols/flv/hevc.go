// Package flv contains helpers shared by HTTP-FLV and RTMP.
package flv

import (
	"bytes"
	"fmt"
	"math"

	"github.com/abema/go-mp4"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h265"
)

// HEVCParams holds VPS, SPS and PPS in stream order.
type HEVCParams [3][]byte

// Params extracts the parameter sets prepended by MediaMTX to random access units.
func Params(au [][]byte) (HEVCParams, bool) {
	if len(au) < 4 {
		return HEVCParams{}, false
	}
	var p HEVCParams
	for i, kind := range [...]h265.NALUType{h265.NALUType_VPS_NUT, h265.NALUType_SPS_NUT, h265.NALUType_PPS_NUT} {
		if len(au[i]) < 2 || h265.NALUType((au[i][0]>>1)&63) != kind {
			return HEVCParams{}, false
		}
		p[i] = au[i]
	}
	return p, true
}

// Equal reports whether another sequence header is unnecessary.
func (p HEVCParams) Equal(other HEVCParams) bool {
	return bytes.Equal(p[0], other[0]) && bytes.Equal(p[1], other[1]) && bytes.Equal(p[2], other[2])
}

// Config builds an HEVCDecoderConfigurationRecord using four-byte NALU lengths.
func (p HEVCParams) Config() (*mp4.HvcC, error) {
	var sps h265.SPS
	for _, nalu := range p {
		if len(nalu) < 2 || len(nalu) > math.MaxUint16 {
			return nil, fmt.Errorf("invalid HEVC parameter size: %d", len(nalu))
		}
	}
	if err := sps.Unmarshal(p[1]); err != nil {
		return nil, err
	}
	profile := sps.ProfileTierLevel
	config := &mp4.HvcC{
		ConfigurationVersion:        1,
		GeneralProfileSpace:         profile.GeneralProfileSpace,
		GeneralTierFlag:             profile.GeneralTierFlag != 0,
		GeneralProfileIdc:           profile.GeneralProfileIdc,
		GeneralProfileCompatibility: profile.GeneralProfileCompatibilityFlag,
		GeneralLevelIdc:             profile.GeneralLevelIdc,
		Reserved1:                   15,
		Reserved2:                   63,
		Reserved3:                   63,
		Reserved4:                   31,
		Reserved5:                   31,
		ChromaFormatIdc:             uint8(sps.ChromaFormatIdc),
		BitDepthLumaMinus8:          uint8(sps.BitDepthLumaMinus8),
		BitDepthChromaMinus8:        uint8(sps.BitDepthChromaMinus8),
		NumTemporalLayers:           sps.MaxSubLayersMinus1 + 1,
		LengthSizeMinusOne:          3,
		NumOfNaluArrays:             3,
	}
	// The 48 constraint bits follow the compatibility flags in profile_tier_level.
	copy(config.GeneralConstraintIndicator[:], h264.EmulationPreventionRemove(p[1])[8:14])
	if sps.TemporalIDNestingFlag {
		config.TemporalIdNested = 1
	}
	for _, nalu := range p {
		config.NaluArrays = append(config.NaluArrays, mp4.HEVCNaluArray{
			Completeness: true, NaluType: (nalu[0] >> 1) & 63, NumNalus: 1,
			Nalus: []mp4.HEVCNalu{{Length: uint16(len(nalu)), NALUnit: nalu}},
		})
	}
	return config, nil
}
