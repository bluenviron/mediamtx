package dashboard

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
)

func TestConfigYAML(t *testing.T) {
	data, err := os.ReadFile("../../mediamtx.yml")
	require.NoError(t, err)
	for _, source := range []string{string(data),
		"# example\nusers: [{user: 管理员, pass: 'my''pw'}, {pass: \"my#pw\"}] # test\nsource: rtsp://a:secret@host\n",
		"pass: simple\r\nrunOnInit: echo hello # comment\r\n",
	} {
		masked, fields, err := transformYAML(source, nil)
		require.NoError(t, err)
		require.NotContains(t, masked, "my#pw")
		require.NotContains(t, masked, "a:secret")
		require.NotContains(t, masked, "echo hello")
		restored, _, err := transformYAML(masked, fields)
		require.NoError(t, err)
		require.Equal(t, source, restored)
		_, _, err = transformYAML("other: <redacted>", fields)
		require.Error(t, err)
	}
	c, err := conf.LoadBytes(data, nil)
	require.NoError(t, err)
	require.Contains(t, runtimeYAML(c), "dashboardConfigBackup: true")
	require.False(t, c.DashboardConfigWrite)
	require.True(t, c.DashboardConfigBackup)
}

func TestConfigYAMLUnsupported(t *testing.T) {
	for _, s := range []string{
		"pass: |\n  example\n", "pass: &a example\n", "pass: test\n---\npass: another", "pass: one\npass: two",
	} {
		_, _, err := transformYAML(s, nil)
		require.Error(t, err)
	}
}

func TestConfigStorage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "custom.yml")
	e := NewEditor(path)
	original := []byte("logLevel: debug\n")
	require.NoError(t, os.WriteFile(path, original, 0600))
	for i := 0; i < 12; i++ {
		next := []byte(fmt.Sprintf("logLevel: info # %d\n", i))
		tmp, err := e.stage(next)
		require.NoError(t, err)
		require.NoError(t, e.commit(tmp, original, next, true))
		original = next
	}
	require.Len(t, e.backups(), 10)
	require.True(t, e.OwnWrite())
	require.False(t, e.OwnWrite())
	next := []byte("logLevel: warn\n")
	tmp, err := e.stage(next)
	require.NoError(t, err)
	require.Error(t, e.commit(tmp, []byte("stale"), next, false))
	require.NoError(t, e.commit(tmp, original, next, false))
	require.Len(t, e.backups(), 10)
	require.NoError(t, os.WriteFile(path, original, 0600))
	require.False(t, e.OwnWrite())
}

func TestConfigEditorRestrictions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "custom.yml")
	data := []byte("dashboard: true\ndashboardConfigWrite: true\nlogLevel: info\n")
	require.NoError(t, os.WriteFile(path, data, 0600))
	t.Setenv("MTX_LOGLEVEL", "warn")
	c, err := conf.LoadBytes(data, nil)
	require.NoError(t, err)
	e := NewEditor(path)
	req := request{admin: true, reply: make(chan response, 1)}
	e.Handle(req, c, nil)
	snapshot := (<-req.reply).body.(map[string]any)
	require.Contains(t, snapshot["overrides"], "MTX_LOGLEVEL")
	require.Contains(t, snapshot["runtime"], "logLevel: warn")
	require.True(t, snapshot["writable"].(bool))
	t.Setenv("MTX_CONFKEY", "encrypted")
	e.Handle(req, c, nil)
	snapshot = (<-req.reply).body.(map[string]any)
	require.Empty(t, snapshot["yaml"])
	require.False(t, snapshot["writable"].(bool))
}
