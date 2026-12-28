package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"
)

func (p *platform) media(ctx context.Context, method, path string, body any, result any) (int, error) {
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return 0, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, p.api+"/v3/"+path, &buf)
	if err != nil {
		return 0, err
	}
	if user := os.Getenv("MTX_API_USER"); user != "" {
		req.SetBasicAuth(user, os.Getenv("MTX_API_PASS"))
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return res.StatusCode, fmt.Errorf("MediaMTX %s: %s %s", path, res.Status, msg)
	}
	if result != nil {
		err = json.NewDecoder(res.Body).Decode(result)
	}
	return res.StatusCode, err
}

func (p *platform) removePath(ctx context.Context, c *call) error {
	// A config reload or another controller may have replaced this path.
	var current struct{ Source string }
	status, err := p.media(ctx, "GET", "config/paths/get/"+c.Path, nil, &current)
	if status == http.StatusNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	if current.Source != p.sourceURL(c) {
		log.Printf("leaving %s in place because its source changed", c.Path)
		return nil
	}
	status, err = p.media(ctx, "DELETE", "config/paths/delete/"+c.Path, nil, nil)
	if status == http.StatusNotFound {
		return nil
	}
	return err
}

func (p *platform) waitListener(ctx context.Context, c *call) (int, error) {
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for {
		var item struct {
			State, LastError string
			TypeSpecific     *struct {
				LocalAddr string
				Multiplex bool
				SSRC      uint32
			}
		}
		status, err := p.media(ctx, "GET", "paths/static-sources/get/"+c.Path, nil, &item)
		if err != nil && status != 404 {
			return 0, err
		}
		if item.State == "error" {
			return 0, fmt.Errorf("MediaMTX listener: %s", item.LastError)
		}
		if info := item.TypeSpecific; info != nil {
			if !info.Multiplex || fmt.Sprintf("%010d", info.SSRC) != c.SSRC {
				return 0, fmt.Errorf("unexpected MediaMTX source for %s", c.Path)
			}
			_, port, err := net.SplitHostPort(info.LocalAddr)
			if err != nil {
				return 0, err
			}
			return strconv.Atoi(port)
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-ticker.C:
		}
	}
}
