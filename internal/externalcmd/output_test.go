package externalcmd_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/externalcmd"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/test"
)

func TestCmdOutput(t *testing.T) {
	for _, ca := range []struct {
		name      string
		logOutput bool
		cmd       string
		entries   []string
	}{
		{
			"lines",
			true,
			`printf "a\nb\n"`,
			[]string{
				"test command started",
				"test command output: a",
				"test command output: b",
			},
		},
		{
			"crlf and empty lines",
			true,
			`printf "a\r\n\r\n\nb\r"`,
			[]string{
				"test command started",
				"test command output: a",
				"test command output: b\r",
			},
		},
		{
			"stderr, last line and exit",
			true,
			`echo a; printf b >&2; exit 1`,
			[]string{
				"test command started",
				"test command output: a",
				"test command output: b",
				"test command exited with error: returned code 1",
			},
		},
		{
			"long line",
			true,
			"printf " + strings.Repeat("a", 4096) + "b",
			[]string{
				"test command started",
				"test command output: " + strings.Repeat("a", 4096),
				"test command output: b",
			},
		},
		{
			"percent",
			true,
			`printf "100%%s\n"`,
			[]string{
				"test command started",
				"test command output: 100%s",
			},
		},
		{
			"disabled",
			false,
			`printf "a\n"; exit 1`,
			[]string{
				"test command started",
				"test command exited with error: returned code 1",
			},
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			p := &externalcmd.Pool{LogOutput: ca.logOutput}
			p.Initialize()

			var entries []string

			cmd := &externalcmd.Cmd{
				Label: "test",
				Parent: test.Logger(func(_ logger.Level, format string, args ...any) {
					entries = append(entries, fmt.Sprintf(format, args...))
				}),
				Pool:   p,
				Cmdstr: "sh -c '" + ca.cmd + "'",
			}
			cmd.Start()

			poolClosed := make(chan struct{})
			go func() {
				p.Close()
				close(poolClosed)
			}()

			select {
			case <-poolClosed:
			case <-time.After(10 * time.Second):
				t.Fatal("timeout")
			}

			require.Equal(t, ca.entries, entries)
		})
	}
}
