package conf_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
)

func TestHEVCModes(t *testing.T) {
	c, err := conf.LoadBytes([]byte("paths: {}"), nil)
	require.NoError(t, err)
	require.Equal(t, "auto", c.RTMPHEVCMode)
	require.Equal(t, "legacy", c.HTTPFLVHEVCMode)
	for _, s := range []string{
		"rtmpHEVCMode: invalid",
		"httpFLVHEVCMode: auto",
		"paths: {cam: {forward: [{dest: 'rtmp://localhost/live', rtmpHEVCMode: auto}]}}",
		"paths: {cam: {forward: [{dest: 'rtsp://localhost/live', rtmpHEVCMode: legacy}]}}",
	} {
		_, err = conf.LoadBytes([]byte(s), nil)
		require.Error(t, err, s)
	}
	t.Setenv("MTX_RTMPHEVCMODE", "legacy")
	t.Setenv("MTX_HTTPFLVHEVCMODE", "enhanced")
	c, err = conf.LoadBytes([]byte("paths: {}"), nil)
	require.NoError(t, err)
	require.Equal(t, "legacy", c.RTMPHEVCMode)
	require.Equal(t, "enhanced", c.HTTPFLVHEVCMode)
}
