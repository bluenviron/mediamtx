package srt

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStreamIDUnmarshal(t *testing.T) {
	for _, ca := range []struct {
		name string
		raw  string
		dec  streamID
	}{
		{
			"mediamtx syntax 1",
			"read:mypath",
			streamID{
				mode: streamIDModeRead,
				path: "mypath",
			},
		},
		{
			"mediamtx syntax 2",
			"publish:mypath:myquery",
			streamID{
				mode:  streamIDModePublish,
				path:  "mypath",
				query: "myquery",
			},
		},
		{
			"mediamtx syntax 3",
			"read:mypath:myuser:mypass:myquery",
			streamID{
				mode:  streamIDModeRead,
				path:  "mypath",
				user:  "myuser",
				pass:  "mypass",
				query: "myquery",
			},
		},
		{
			"standard syntax",
			"#!::u=johnny,t=file,m=publish,r=results.csv,s=mypass,h=myhost.com",
			streamID{
				mode: streamIDModePublish,
				path: "results.csv",
				user: "johnny",
				pass: "mypass",
			},
		},
		{
			"issue 3701",
			"#!::bmd_uuid=0e1df79f-77e6-465c-b099-29a616e964f7,bmd_name=rdt-wp-003,r=test3,m=publish",
			streamID{
				mode: streamIDModePublish,
				path: "test3",
			},
		},
		{
			"blackmagic uuid defaults to publish and uses the stream key as path",
			"#!::bmd_uuid=abc,u=test",
			streamID{
				mode: streamIDModePublish,
				path: "test",
			},
		},
		{
			"blackmagic explicit request wins",
			"#!::m=request,bmd_uuid=abc,u=test",
			streamID{
				mode: streamIDModeRead,
				path: "test",
			},
		},
		{
			"blackmagic explicit path preserves the username",
			"#!::bmd_uuid=abc,m=publish,r=stream,u=test",
			streamID{
				mode: streamIDModePublish,
				path: "stream",
				user: "test",
			},
		},
		{
			"blackmagic uuid is not a fallback path",
			"#!::bmd_uuid=abc,bmd_name=live",
			streamID{
				mode: streamIDModePublish,
			},
		},
		{
			"blackmagic name without uuid leaves mode and username unchanged",
			"#!::bmd_name=live,u=test",
			streamID{
				mode: streamIDModeRead,
				user: "test",
			},
		},
		{
			"issue 5414",
			"publish:my_path:myuser:mypass#feedbackplay",
			streamID{
				mode: streamIDModePublish,
				path: "my_path",
				user: "myuser",
				pass: "mypass",
			},
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			var sid streamID
			err := sid.unmarshal(ca.raw)
			require.NoError(t, err)
			require.Equal(t, ca.dec, sid)
		})
	}
}
