package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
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

func (p *platform) openMedia(ctx context.Context, c *call) (int, error) {
	bind, err := netip.ParseAddrPort(p.mediaAddr)
	if err != nil {
		return 0, err
	}
	body := map[string]any{"stream": c.Path, "ip": bind.Addr().String(), "port": bind.Port(),
		"ssrc": c.SSRC, "multiplex": true, "transport": c.Transport}
	var result struct {
		Data struct {
			ID, SSRC, Stream     string
			Port                 int
			Listening, Multiplex bool
		}
	}
	if _, err = p.media(ctx, http.MethodPost, "gb28181/open", body, &result); err != nil {
		return 0, err
	}
	item := result.Data
	if item.ID == "" || item.Stream != c.Path {
		return 0, fmt.Errorf("unexpected MediaMTX session")
	}
	c.sessionID = item.ID
	if !item.Listening || !item.Multiplex || item.Port == 0 || item.SSRC != c.SSRC {
		return 0, fmt.Errorf("unexpected MediaMTX listener")
	}
	return item.Port, nil
}

func (p *platform) closeMedia(ctx context.Context, c *call) error {
	body := map[string]string{"stream": c.Path, "id": c.sessionID}
	status, err := p.media(ctx, http.MethodPost, "gb28181/close", body, nil)
	// A stale BYE must never tear down a replacement session.
	if status == http.StatusNotFound || status == http.StatusConflict {
		return nil
	}
	return err
}
