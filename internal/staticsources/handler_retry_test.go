package staticsources

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/logger"
)

type failingSource struct {
	staticSource
	attempts chan time.Time
}

func (*failingSource) Log(logger.Level, string, ...any) {}

func (s *failingSource) Run(params defs.StaticSourceRunParams) error {
	select {
	case s.attempts <- time.Now():
		return errors.New("connection failed")
	case <-params.Context.Done():
		return params.Context.Err()
	}
}

func TestHandlerSourceRetryPause(t *testing.T) {
	for _, ca := range []struct {
		name  string
		extra string
		pause time.Duration
	}{
		{"default", "", 5 * time.Second},
		{"custom", "    sourceRetryPause: 250ms\n", 250 * time.Millisecond},
	} {
		t.Run(ca.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "mediamtx.yml")
			err := os.WriteFile(file, []byte("paths:\n  cam:\n    source: rtsp://localhost/cam\n"+ca.extra), 0o600)
			require.NoError(t, err)
			cfg, _, err := conf.Load(file, nil, nil)
			require.NoError(t, err)

			synctest.Test(t, func(t *testing.T) {
				h := &Handler{Conf: cfg.Paths["cam"]}
				h.Initialize()
				attempts := make(chan time.Time, 1)
				h.instance = &failingSource{staticSource: h.instance, attempts: attempts}

				start := time.Now()
				h.Start(false, "")
				defer func() {
					if h.running {
						h.Stop("terminated")
					}
				}()
				synctest.Wait()
				require.Len(t, attempts, 1)
				require.Equal(t, start, <-attempts)

				for i := 1; i <= 2; i++ {
					time.Sleep(ca.pause - time.Nanosecond)
					synctest.Wait()
					require.Empty(t, attempts)

					time.Sleep(time.Nanosecond)
					synctest.Wait()
					require.Len(t, attempts, 1, "expected retry after %v", ca.pause)
					require.Equal(t, start.Add(time.Duration(i)*ca.pause), <-attempts)
				}

				h.Stop("terminated")
				time.Sleep(2 * ca.pause)
				synctest.Wait()
				require.Empty(t, attempts)
				require.Equal(t, defs.APIStaticSourceStateIdle, h.APIItem().State)
			})
		})
	}
}
