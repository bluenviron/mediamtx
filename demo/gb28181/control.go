package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/emiago/sipgo"
	"github.com/emiago/sipgo/sip"
)

type callInfo struct {
	Device    string `json:"device"`
	Channel   string `json:"channel"`
	Path      string `json:"path"`
	SSRC      string `json:"ssrc"`
	Transport string `json:"transport"`
	Port      int    `json:"port"`
}

type call struct {
	callInfo
	mu       sync.Mutex // serialize setup and teardown for this channel only
	addr     string
	created  bool
	dialog   *sipgo.DialogClientSession
	dialogID string
}

func (p *platform) routes() http.Handler {
	mux := http.NewServeMux()
	p.statsRoutes(mux)
	mux.HandleFunc("GET /devices", func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		data, _ := json.Marshal(p.devices)
		p.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Write(data)
	})
	mux.HandleFunc("GET /sessions", func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		out := make([]callInfo, 0, len(p.calls))
		for _, c := range p.calls {
			out = append(out, c.callInfo)
		}
		p.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("POST /devices/{device}/catalog", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("device")
		p.mu.Lock()
		var addr string
		if d := p.devices[id]; d != nil && time.Now().Before(d.Expires) {
			addr = d.Addr
		}
		p.mu.Unlock()
		if addr == "" {
			http.Error(w, "device not registered", 404)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if err := p.catalog(ctx, id, addr); err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	mux.HandleFunc("POST /devices/{device}/play/{channel}", p.play)
	mux.HandleFunc("DELETE /devices/{device}/play/{channel}", func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		c := p.calls["gb/"+r.PathValue("device")+"/"+r.PathValue("channel")]
		p.mu.Unlock()
		if c == nil {
			http.NotFound(w, r)
			return
		}
		if err := p.stop(c, true); err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

func (p *platform) play(w http.ResponseWriter, r *http.Request) {
	deviceID, channelID := r.PathValue("device"), r.PathValue("channel")
	transport := r.URL.Query().Get("transport")
	if transport == "" {
		transport = "udp"
	}
	if !validID.MatchString(deviceID) || !validID.MatchString(channelID) || (transport != "tcp" && transport != "udp") {
		http.Error(w, "expected 20-digit device and channel IDs and transport=udp or tcp", 400)
		return
	}
	path := "gb/" + deviceID + "/" + channelID
	p.mu.Lock()
	d := p.devices[deviceID]
	if d == nil || time.Now().After(d.Expires) {
		p.mu.Unlock()
		http.Error(w, "device not registered", 404)
		return
	}
	if p.calls[path] != nil {
		p.mu.Unlock()
		http.Error(w, "channel already in use", 409)
		return
	}
	used := make(map[string]bool, len(p.calls))
	for _, active := range p.calls {
		used[active.SSRC] = true
	}
	var ssrc string
	for range 10000 {
		next := fmt.Sprintf("0%s%04d", p.realm[3:8], p.serial.Add(1)%10000)
		if !used[next] {
			ssrc = next
			break
		}
	}
	if ssrc == "" {
		p.mu.Unlock()
		http.Error(w, "no SSRC available", 503)
		return
	}
	c := &call{callInfo: callInfo{Device: deviceID, Channel: channelID, Transport: transport, Path: path, SSRC: ssrc}, addr: d.Addr}
	c.mu.Lock()
	p.calls[path] = c
	p.mu.Unlock()
	ctx, cancel := context.WithTimeoutCause(r.Context(), 10*time.Second, sipgo.WaitAnswerForceCancelErr)
	defer cancel()
	err := p.start(ctx, c)
	p.mu.Lock()
	if err != nil {
		p.stats.PlayFailure++
	} else {
		p.stats.PlaySuccess++
	}
	p.mu.Unlock()
	c.mu.Unlock()
	if err != nil {
		err = errors.Join(err, p.stop(c, true))
		http.Error(w, err.Error(), 502)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(c.callInfo)
}

func (p *platform) sourceURL(c *call) string {
	return fmt.Sprintf("%s+gb28181://%s?ssrc=%s", c.Transport, p.mediaAddr, c.SSRC)
}

func (p *platform) start(ctx context.Context, c *call) error {
	body := map[string]any{"source": p.sourceURL(c),
		"gb28181Multiplex": true, "sourceOnDemand": false}
	if _, err := p.media(ctx, "POST", "config/paths/add/"+c.Path, body, nil); err != nil {
		return err
	}
	c.created = true
	port, err := p.waitListener(ctx, c)
	if err != nil {
		return err
	}
	proto, extra := "RTP/AVP", ""
	if c.Transport == "tcp" {
		proto = "TCP/RTP/AVP"
		extra = "a=setup:passive\r\na=connection:new\r\n"
	}
	sdp := fmt.Sprintf("v=0\r\no=%s 0 0 IN IP4 %s\r\ns=Play\r\nc=IN IP4 %s\r\nt=0 0\r\n"+
		"m=video %d %s 96\r\na=recvonly\r\na=rtpmap:96 PS/90000\r\n%sy=%s\r\n",
		p.id, p.mediaIP, p.mediaIP, port, proto, extra, c.SSRC)
	req := p.request(sip.INVITE, c.Channel, c.addr, "application/sdp", sdp)
	req.AppendHeader(sip.NewHeader("Subject", fmt.Sprintf("%s:%s,%s:0", c.Channel, c.SSRC, p.id)))
	dlg, err := p.ua.WriteInvite(ctx, req)
	if err != nil {
		return err
	}
	if err = dlg.WaitAnswer(ctx, sipgo.AnswerOptions{}); err != nil {
		dlg.Close()
		return err
	}
	if err = dlg.Ack(ctx); err != nil {
		dlg.Close()
		return err
	}
	p.mu.Lock()
	c.Port, c.dialog, c.dialogID = port, dlg, dlg.ID
	p.mu.Unlock()
	for line := range strings.SplitSeq(string(dlg.InviteResponse.Body()), "\n") {
		if y, ok := strings.CutPrefix(strings.TrimSpace(line), "y="); ok && strings.TrimLeft(y, "0") != strings.TrimLeft(c.SSRC, "0") {
			return fmt.Errorf("device answered with SSRC %s, expected %s", y, c.SSRC)
		}
	}
	log.Printf("playing %s via %s:%d SSRC %s", c.Path, c.Transport, port, c.SSRC)
	return nil
}

func (p *platform) stop(c *call, sendBye bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	p.mu.Lock()
	if p.calls[c.Path] != c {
		p.mu.Unlock()
		return nil
	}
	dlg := c.dialog
	c.dialog = nil
	c.dialogID = ""
	p.mu.Unlock()
	var byeErr error
	if dlg != nil && sendBye {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		byeErr = dlg.Bye(ctx)
		cancel()
	}
	if c.created {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := p.removePath(ctx, c)
		cancel()
		if err != nil {
			return errors.Join(byeErr, err)
		}
	}
	p.mu.Lock()
	delete(p.calls, c.Path)
	p.mu.Unlock()
	return byeErr
}

func (p *platform) stopAll(deviceID string) {
	p.mu.Lock()
	var calls []*call
	for _, c := range p.calls {
		if deviceID == "" || c.Device == deviceID {
			calls = append(calls, c)
		}
	}
	p.mu.Unlock()
	var wg sync.WaitGroup
	for _, c := range calls {
		wg.Go(func() {
			if err := p.stop(c, true); err != nil {
				log.Print(err)
			}
		})
	}
	wg.Wait()
}
