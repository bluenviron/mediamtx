package rtsp_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	mcmpegts "github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts/codecs"
	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/errordumper"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/rtsp"
	"github.com/bluenviron/mediamtx/internal/stream"
)

type testLogger struct{}

func (testLogger) Log(logger.Level, []string, string, ...any) {}

type testSource struct {
	cb gortsplib.OnPacketRTPFunc
}

func (s *testSource) OnPacketRTP(_ *description.Media, _ format.Format, cb gortsplib.OnPacketRTPFunc) {
	s.cb = cb
}

func generateTables(t *testing.T) []byte {
	t.Helper()

	var buf bytes.Buffer
	track := &mcmpegts.Track{Codec: &codecs.H264{}}
	w := &mcmpegts.Writer{W: &buf, Tracks: []*mcmpegts.Track{track}}
	require.NoError(t, w.Initialize())
	require.NoError(t, w.WriteH264(track, 90000, 90000, [][]byte{
		{byte(h264.NALUTypeIDR), 1, 2, 3},
	}))
	return buf.Bytes()
}

func TestMPEGTSDemuxerPacketsAfterFailure(t *testing.T) {
	forma := &format.MPEGTS{}
	media := &description.Media{Type: description.MediaTypeVideo, Formats: []format.Format{forma}}
	src := &testSource{}

	d := &rtsp.MPEGTSDemuxer{
		Source:       src,
		Log:          testLogger{},
		Media:        media,
		Format:       forma,
		DecodeErrors: &errordumper.Dumper{},
		OnTracks: func(*description.Session) (*stream.SubStream, error) {
			return nil, errors.New("on tracks error")
		},
	}
	err := d.Initialize()
	require.NoError(t, err)
	defer d.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ts := generateTables(t)
	src.cb(&rtp.Packet{
		Version: 2, PayloadType: 33,
		Payload: ts,
	})

	err = d.Wait(ctx)
	require.Error(t, err)

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 20000 {
			src.cb(&rtp.Packet{
				Version: 2, PayloadType: 33,
				Payload: ts,
			})
		}
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("callback blocked after demuxer failure")
	}
}
