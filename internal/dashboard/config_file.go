package dashboard

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"
)

const configLimit = 2 << 20

var backupName = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}\.[0-9]{9}Z\.yml$`)

func readConfig(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > configLimit {
		return nil, errors.New("configuration file unavailable")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, configLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > configLimit {
		return nil, errors.New("configuration file too large")
	}
	return data, nil
}

func writeFile(f *os.File, data []byte) error {
	_, err := f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

func (e *Editor) backups() []string {
	dir := e.path + ".backups"
	stat, err := os.Lstat(dir)
	if err != nil || !stat.IsDir() {
		return nil
	}
	items, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, item := range items {
		if item.Type().IsRegular() && backupName.MatchString(item.Name()) {
			names = append(names, item.Name())
		}
	}
	slices.Reverse(names)
	return names
}

func (e *Editor) backup(data []byte) error {
	dir := e.path + ".backups"
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return errors.New("invalid backup directory")
	}
	name := filepath.Join(dir, time.Now().UTC().Format("20060102T150405.000000000Z")+".yml")
	f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err = writeFile(f, data); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// Stage in the same directory to make the final rename atomic.
func (e *Editor) stage(data []byte) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(e.path), ".mediamtx-*.tmp")
	if err != nil {
		return "", err
	}
	if err = writeFile(f, data); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func (e *Editor) commit(tmp string, old, data []byte, backup bool) error {
	current, err := readConfig(e.path)
	if err != nil || !bytes.Equal(current, old) {
		return errors.New("file changed during reload")
	}
	if backup {
		err = e.backup(old)
		e.Stats.Record("backup", err == nil)
		if err != nil {
			return err
		}
	}
	if err = os.Rename(tmp, e.path); err != nil {
		return err
	}
	e.written = data
	if backup {
		names := e.backups()
		for i := 10; i < len(names); i++ {
			_ = os.Remove(filepath.Join(e.path+".backups", names[i]))
		}
	}
	return nil
}

// OwnWrite consumes the watcher notification for a version already applied by the dashboard.
func (e *Editor) OwnWrite() bool {
	if e.written == nil {
		return false
	}
	current, err := readConfig(e.path)
	match := err == nil && bytes.Equal(current, e.written)
	e.written = nil
	return match
}
