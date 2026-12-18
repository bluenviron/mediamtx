package conf_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
)

var casesDuration = []struct {
	name string
	dec  conf.Duration
	enc  string
}{
	{
		"standard",
		conf.Duration(13456 * time.Second),
		`"3h44m16s"`,
	},
	{
		"days",
		conf.Duration(50 * 13456 * time.Second),
		`"7d18h53m20s"`,
	},
	{
		"days negative",
		conf.Duration(-50 * 13456 * time.Second),
		`"-7d18h53m20s"`,
	},
	{
		"days even",
		conf.Duration(7 * 24 * time.Hour),
		`"7d"`,
	},
	{
		"largest duration",
		conf.Duration(1<<63 - 1),
		`"106751d23h47m16.854775807s"`,
	},
	{
		"smallest duration",
		conf.Duration(-1 << 63),
		`"-106751d23h47m16.854775808s"`,
	},
}

func TestDurationUnmarshalOverflow(t *testing.T) {
	for _, input := range []string{
		`"106752d"`,
		`"106751d23h47m16.854775808s"`,
		`"-106752d"`,
		`"-106751d23h47m16.854775808s1ns"`,
		`"9223372036854775808d"`,
		`"9223372036854775807ns1ns"`,
		`"-9223372036854775808ns1ns"`,
		`"9223372036854775808ns9223372036854775808ns"`,
		`"-9223372036854775808ns9223372036854775808ns"`,
	} {
		t.Run(input, func(t *testing.T) {
			var duration conf.Duration
			require.Error(t, duration.UnmarshalJSON([]byte(input)))
		})
	}
}

func TestDurationUnmarshalDayComponents(t *testing.T) {
	var duration conf.Duration
	require.NoError(t, duration.UnmarshalJSON([]byte(`"+1d1.s.5s1µs1μs"`)))
	require.Equal(t, conf.Duration(24*time.Hour+1500*time.Millisecond+2*time.Microsecond), duration)
}

func TestDurationUnmarshalDayless(t *testing.T) {
	for _, ca := range []struct {
		input string
		want  conf.Duration
	}{
		{`""`, 0},
		{`"0"`, 0},
		{`"+0"`, 0},
		{`"-0"`, 0},
		{`"+1.s.5s1µs1μs"`, conf.Duration(1500*time.Millisecond + 2*time.Microsecond)},
		{`"+9223372036854775806ns1ns"`, 1<<63 - 1},
		{`"-9223372036854775807ns1ns"`, -1 << 63},
		{`"-9223372036854775808ns"`, -1 << 63},
	} {
		t.Run(ca.input, func(t *testing.T) {
			var duration conf.Duration
			require.NoError(t, duration.UnmarshalJSON([]byte(ca.input)))
			require.Equal(t, ca.want, duration)
		})
	}
}

func TestDurationUnmarshal(t *testing.T) {
	for _, ca := range casesDuration {
		t.Run(ca.name, func(t *testing.T) {
			var dec conf.Duration
			err := dec.UnmarshalJSON([]byte(ca.enc))
			require.NoError(t, err)
			require.Equal(t, ca.dec, dec)
		})
	}
}

func TestDurationMarshal(t *testing.T) {
	for _, ca := range casesDuration {
		t.Run(ca.name, func(t *testing.T) {
			enc, err := ca.dec.MarshalJSON()
			require.NoError(t, err)
			require.Equal(t, ca.enc, string(enc))
		})
	}
}
