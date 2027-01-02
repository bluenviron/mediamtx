package recordstore_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/recordstore"
)

var pathCases = []struct {
	name   string
	format string
	dec    recordstore.Path
	enc    string
}{
	{
		"standard",
		"%path/%Y-%m-%d_%H-%M-%S-%f.mp4",
		recordstore.Path{
			Start: time.Date(2008, 11, 7, 11, 22, 4, 123456000, time.Local),
			Path:  "mypath",
		},
		"mypath/2008-11-07_11-22-04-123456.mp4",
	},
	{
		"unix seconds",
		"%path/%s.mp4",
		recordstore.Path{
			Start: time.Date(2021, 12, 2, 12, 15, 23, 0, time.UTC).Local(),
			Path:  "mypath",
		},
		"mypath/1638447323.mp4",
	},
	{
		"unix microseconds",
		"%path/%s.%f.mp4",
		recordstore.Path{
			Start: time.Date(2021, 12, 2, 12, 15, 23, 567324000, time.UTC).Local(),
			Path:  "mypath",
		},
		"mypath/1638447323.567324.mp4",
	},
	{
		"timezone utc",
		"%path/%Y-%m-%d_%H-%M-%S-%f_%z.mp4",
		recordstore.Path{
			Start: time.Date(2021, 12, 2, 12, 15, 23, 567324000, time.UTC),
			Path:  "mypath",
		},
		"mypath/2021-12-02_12-15-23-567324_Z.mp4",
	},
	{
		"timezone plus",
		"%path/%Y-%m-%d_%H-%M-%S-%f_%z.mp4",
		recordstore.Path{
			Start: time.Date(2021, 12, 2, 12, 15, 23, 567324000, time.FixedZone("myzone", 7200)),
			Path:  "mypath",
		},
		"mypath/2021-12-02_12-15-23-567324_+0200.mp4",
	},
	{
		"timezone minus",
		"%path/%Y-%m-%d_%H-%M-%S-%f_%z.mp4",
		recordstore.Path{
			Start: time.Date(2021, 12, 2, 12, 15, 23, 567324000, time.FixedZone("myzone", -7200)),
			Path:  "mypath",
		},
		"mypath/2021-12-02_12-15-23-567324_-0200.mp4",
	},
	{
		"timezone plus fractional hour",
		"%path/%Y-%m-%d_%H-%M-%S-%f_%z.mp4",
		recordstore.Path{
			Start: time.Date(2021, 12, 2, 12, 15, 23, 567324000, time.FixedZone("myzone", 19800)),
			Path:  "mypath",
		},
		"mypath/2021-12-02_12-15-23-567324_+0530.mp4",
	},
	{
		"timezone plus fractional hour 45",
		"%path/%Y-%m-%d_%H-%M-%S-%f_%z.mp4",
		recordstore.Path{
			Start: time.Date(2021, 12, 2, 12, 15, 23, 567324000, time.FixedZone("myzone", 20700)),
			Path:  "mypath",
		},
		"mypath/2021-12-02_12-15-23-567324_+0545.mp4",
	},
	{
		"timezone minus fractional hour",
		"%path/%Y-%m-%d_%H-%M-%S-%f_%z.mp4",
		recordstore.Path{
			Start: time.Date(2021, 12, 2, 12, 15, 23, 567324000, time.FixedZone("myzone", -12600)),
			Path:  "mypath",
		},
		"mypath/2021-12-02_12-15-23-567324_-0330.mp4",
	},
	{
		"sourceID directory",
		"%path/%sourceID/%Y-%m-%d_%H-%M-%S-%f_%z.mp4",
		recordstore.Path{
			Start:    time.Date(2021, 12, 2, 12, 15, 23, 567324000, time.UTC),
			Path:     "live/room1",
			SourceID: "93a8f4c2-7e89-4c53-8d21-123456789abc",
		},
		"live/room1/93a8f4c2-7e89-4c53-8d21-123456789abc/2021-12-02_12-15-23-567324_Z.mp4",
	},
	{
		"sourceID directory empty",
		"%path/%sourceID/%Y-%m-%d_%H-%M-%S-%f_%z.mp4",
		recordstore.Path{
			Start:    time.Date(2021, 12, 2, 12, 15, 23, 567324000, time.UTC),
			Path:     "live/room1",
			SourceID: "",
		},
		"live/room1/2021-12-02_12-15-23-567324_Z.mp4",
	},
	{
		"sourceID filename prefix",
		"%path/%sourceID_%Y-%m-%d_%H-%M-%S-%f_%z.mp4",
		recordstore.Path{
			Start:    time.Date(2021, 12, 2, 12, 15, 23, 567324000, time.UTC),
			Path:     "mypath",
			SourceID: "93a8f4c2-7e89-4c53-8d21-123456789abc",
		},
		"mypath/93a8f4c2-7e89-4c53-8d21-123456789abc_2021-12-02_12-15-23-567324_Z.mp4",
	},
}

func TestPathDecode(t *testing.T) {
	for _, ca := range pathCases {
		t.Run(ca.name, func(t *testing.T) {
			var dec recordstore.Path
			ok := dec.Decode(ca.format, ca.enc)
			require.Equal(t, true, ok)
			require.Equal(t, ca.dec, dec)
		})
	}
}

func TestPathEncode(t *testing.T) {
	for _, ca := range pathCases {
		t.Run(ca.name, func(t *testing.T) {
			require.Equal(t, ca.enc, ca.dec.EncodeWithLocation(ca.format, ca.dec.Start.Location()))
		})
	}
}

func TestPathEncodeConvertsTimeZone(t *testing.T) {
	p := recordstore.Path{
		Start: time.Date(2021, 12, 2, 12, 15, 23, 567324000, time.UTC),
		Path:  "mypath",
	}

	require.Equal(t,
		"mypath/2021-12-02_07-15-23-567324.mp4",
		p.EncodeWithLocation("%path/%Y-%m-%d_%H-%M-%S-%f.mp4", time.FixedZone("myzone", -5*3600)))

	require.Equal(t,
		"mypath/2021-12-02_07-15-23-567324_-0500.mp4",
		p.EncodeWithLocation("%path/%Y-%m-%d_%H-%M-%S-%f_%z.mp4", time.FixedZone("myzone", -5*3600)))
}

func TestPathEncodeDecodeLocal(t *testing.T) {
	for _, format := range []string{
		"%path/%Y-%m-%d_%H-%M-%S-%f.mp4",
		"%path/%Y-%m-%d_%H-%M-%S-%f_%z.mp4",
	} {
		t.Run(format, func(t *testing.T) {
			p := recordstore.Path{
				Start: time.Date(2021, 12, 2, 12, 15, 23, 567324000, time.UTC),
				Path:  "mypath",
			}

			var dec recordstore.Path
			ok := dec.Decode(format, p.Encode(format))
			require.Equal(t, true, ok)
			require.True(t, p.Start.Equal(dec.Start))
		})
	}
}
