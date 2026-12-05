// Package main contains a utility to download the MediaMTX UI.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/bluenviron/mediacommon/v2/pkg/limitedreader"
)

const (
	maxInboundUISize   = 10 * 1024 * 1024
	maxExtractedUISize = 50 * 1024 * 1024
)

func extractFile(dst string, src io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}

	file, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}

	_, err = io.Copy(file, src)
	return errors.Join(err, file.Close())
}

func extractTar(dst string, src io.Reader) error {
	uncompressed, gzipErr := gzip.NewReader(src)
	if gzipErr != nil {
		return gzipErr
	}
	defer uncompressed.Close() //nolint:errcheck

	tr := tar.NewReader(&limitedreader.Reader{R: uncompressed, N: maxExtractedUISize})
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}

		name, err := filepath.Localize(path.Clean(header.Name))
		if err != nil {
			return fmt.Errorf("invalid archive entry %q: %w", header.Name, err)
		}

		target := filepath.Join(dst, name)
		switch header.Typeflag {
		case tar.TypeDir:
			err = os.MkdirAll(target, 0o755)
		case tar.TypeReg:
			err = extractFile(target, tr)
		default:
			return fmt.Errorf("unsupported archive entry: %s", header.Name)
		}
		if err != nil {
			return err
		}
	}
}

func do() error {
	buf, err := os.ReadFile("mtxuidownloader/VERSION")
	if err != nil {
		return err
	}
	version := strings.TrimSpace(string(buf))

	buf, err = os.ReadFile("mtxuidownloader/HASH_MEDIAMTX_UI_TAR_GZ")
	if err != nil {
		return err
	}

	hash, err := hex.DecodeString(strings.TrimSpace(string(buf)))
	if err != nil {
		return err
	}

	log.Printf("downloading mediamtx-ui %s...", version)
	url := "https://github.com/bluenviron/mediamtx-ui/releases/download/" + version + "/mediamtx-ui.tar.gz"
	client := &http.Client{Timeout: time.Minute}
	res, err := client.Get(url)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("bad status code: %v", res.StatusCode)
	}

	archive, err := io.ReadAll(&limitedreader.Reader{R: res.Body, N: maxInboundUISize})
	if err != nil {
		return err
	}

	if sum := sha256.Sum256(archive); !bytes.Equal(sum[:], hash) {
		return fmt.Errorf("hash mismatch")
	}

	dir, err := os.MkdirTemp(".", ".build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	if err = extractTar(dir, bytes.NewReader(archive)); err != nil {
		return err
	}

	if err = os.RemoveAll("build"); err != nil {
		return err
	}

	if err = os.Rename(dir, "build"); err != nil {
		return err
	}

	log.Println("ok")
	return nil
}

func main() {
	if err := do(); err != nil {
		log.Printf("ERR: %v", err)
		os.Exit(1)
	}
}
