package conf_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
)

func TestStringSizeRoundTrip(t *testing.T) {
	for _, ca := range []struct {
		value conf.StringSize
		enc   string
	}{
		{0, `"0B"`},
		{50 * 1024 * 1024, `"50M"`},
		{1536, `"1.5K"`},
		{1310720, `"1310720B"`},
		{1048575, `"1048575B"`},
		{1<<53 + 1, `"9007199254740993B"`},
	} {
		t.Run(ca.enc, func(t *testing.T) {
			enc, err := ca.value.MarshalJSON()
			require.NoError(t, err)
			require.Equal(t, ca.enc, string(enc))

			var dec conf.StringSize
			require.NoError(t, dec.UnmarshalJSON(enc))
			require.Equal(t, ca.value, dec)
		})
	}
}
