package hls

import (
	"testing"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"

	"github.com/bluenviron/mediamtx/internal/unit"
)

func TestH264HasVideoSlice(t *testing.T) {
	for _, ca := range []struct {
		name    string
		payload unit.PayloadH264
		want    bool
	}{
		{"nil payload", nil, false},
		{"empty payload", unit.PayloadH264{}, false},
		{"empty nalu", unit.PayloadH264{{}}, false},
		{"SEI", unit.PayloadH264{{byte(h264.NALUTypeSEI)}}, false},
		{"SPS and PPS", unit.PayloadH264{{byte(h264.NALUTypeSPS)}, {byte(h264.NALUTypePPS)}}, false},
		{"non-IDR slice", unit.PayloadH264{{byte(h264.NALUTypeNonIDR), 1}}, true},
		{"IDR slice after metadata", unit.PayloadH264{
			{byte(h264.NALUTypeSEI), 1},
			{byte(h264.NALUTypeIDR), 1},
		}, true},
	} {
		t.Run(ca.name, func(t *testing.T) {
			if got := h264HasVideoSlice(ca.payload); got != ca.want {
				t.Fatalf("h264HasVideoSlice() = %t, want %t", got, ca.want)
			}
		})
	}
}
