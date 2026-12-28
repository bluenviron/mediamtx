package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/xml"
	"fmt"
	"io"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/emiago/sipgo/sip"
	"github.com/icholy/digest"
	"golang.org/x/text/encoding/simplifiedchinese"
)

type channel struct {
	ID     string `xml:"DeviceID" json:"id"`
	Name   string `xml:"Name" json:"name"`
	Status string `xml:"Status" json:"status"`
}

type device struct {
	Addr     string             `json:"address"`
	Expires  time.Time          `json:"expires"`
	LastSeen time.Time          `json:"lastSeen"`
	Channels map[string]channel `json:"channels"`
}

type challenge struct {
	digest.Challenge
	expires time.Time
}

func reply(req *sip.Request, tx sip.ServerTransaction, code int, reason string, headers ...sip.Header) {
	res := sip.NewResponseFromRequest(req, code, reason, nil)
	for _, h := range headers {
		res.AppendHeader(h)
	}
	if err := tx.Respond(res); err != nil {
		log.Printf("SIP response: %v", err)
	}
}

func (p *platform) authorize(req *sip.Request, tx sip.ServerTransaction, id string) bool {
	if p.password == "" {
		return true
	}
	key := id + "@" + req.Source()
	p.mu.Lock()
	ch := p.challenges[key]
	delete(p.challenges, key)
	p.mu.Unlock()
	if h := req.GetHeader("Authorization"); h != nil && time.Now().Before(ch.expires) {
		cred, err := digest.ParseCredentials(h.Value())
		if err == nil && cred.Realm == p.realm && cred.Username == id && cred.Nonce == ch.Nonce &&
			cred.URI == req.Recipient.String() {
			expected, err := digest.Digest(&ch.Challenge, digest.Options{
				Method: "REGISTER", URI: cred.URI, Username: id, Password: p.password,
			})
			if err == nil && subtle.ConstantTimeCompare([]byte(expected.Response), []byte(cred.Response)) == 1 {
				return true
			}
		}
	}
	ch = challenge{digest.Challenge{Realm: p.realm, Algorithm: "MD5", Nonce: rand.Text()}, time.Now().Add(time.Minute)}
	p.mu.Lock()
	p.challenges[key] = ch
	p.mu.Unlock()
	reply(req, tx, 401, "Unauthorized", sip.NewHeader("WWW-Authenticate", ch.String()))
	return false
}

func (p *platform) register(req *sip.Request, tx sip.ServerTransaction) {
	if req.From() == nil || !validID.MatchString(req.From().Address.User) {
		reply(req, tx, 400, "Invalid device ID")
		return
	}
	id := req.From().Address.User
	if !p.authorize(req, tx, id) {
		return
	}
	expires := "3600"
	if h := req.GetHeader("Expires"); h != nil {
		expires = h.Value()
	} else if h := req.Contact(); h != nil {
		expires = h.Params.GetOr("expires", expires)
	}
	seconds, err := strconv.ParseUint(expires, 10, 32)
	if err != nil {
		reply(req, tx, 400, "Invalid Expires")
		return
	}
	now := time.Now()
	p.mu.Lock()
	if seconds == 0 {
		p.stats.Unregistrations++
		delete(p.devices, id)
	} else {
		p.stats.Registrations++
		d := p.devices[id]
		if d == nil {
			d = &device{Channels: make(map[string]channel)}
			p.devices[id] = d
		}
		d.Addr, d.LastSeen, d.Expires = req.Source(), now, now.Add(time.Duration(seconds)*time.Second)
	}
	p.mu.Unlock()
	headers := []sip.Header{sip.NewHeader("Expires", expires), sip.NewHeader("Date", now.Format("2006-01-02T15:04:05.000"))}
	if h := req.Contact(); h != nil {
		headers = append(headers, sip.HeaderClone(h))
	}
	reply(req, tx, 200, "OK", headers...)
	log.Printf("REGISTER %s from %s, expires %ds", id, req.Source(), seconds)
	if seconds == 0 {
		p.stopAll(id)
	}
}

func (p *platform) expire(now time.Time) {
	p.mu.Lock()
	var expired []string
	for id, d := range p.devices {
		if now.After(d.Expires) {
			delete(p.devices, id)
			expired = append(expired, id)
			p.stats.Expirations++
		}
	}
	for key, ch := range p.challenges {
		if now.After(ch.expires) {
			delete(p.challenges, key)
		}
	}
	p.mu.Unlock()
	for _, id := range expired {
		p.stopAll(id)
	}
}

func (p *platform) message(req *sip.Request, tx sip.ServerTransaction) {
	var msg struct {
		CmdType  string
		DeviceID string
		Items    []channel `xml:"DeviceList>Item"`
	}
	decoder := xml.NewDecoder(bytes.NewReader(req.Body()))
	decoder.CharsetReader = func(label string, r io.Reader) (io.Reader, error) {
		switch strings.ToLower(label) {
		case "gb2312", "gbk", "gb18030":
			return simplifiedchinese.GB18030.NewDecoder().Reader(r), nil
		default:
			return nil, fmt.Errorf("unsupported charset %s", label)
		}
	}
	if err := decoder.Decode(&msg); err != nil {
		reply(req, tx, 400, "Invalid XML")
		return
	}
	p.mu.Lock()
	d := p.devices[msg.DeviceID]
	if d == nil || d.Addr != req.Source() || time.Now().After(d.Expires) {
		p.mu.Unlock()
		reply(req, tx, 403, "Registration required")
		return
	}
	d.LastSeen = time.Now()
	if msg.CmdType == "Keepalive" {
		p.stats.Heartbeats++
	}
	if msg.CmdType == "Catalog" {
		p.stats.Catalogs++
		for _, item := range msg.Items {
			if validID.MatchString(item.ID) {
				d.Channels[item.ID] = item
			}
		}
	}
	p.mu.Unlock()
	reply(req, tx, 200, "OK")
}

func (p *platform) request(method sip.RequestMethod, id, addr, typ, body string) *sip.Request {
	req := sip.NewRequest(method, sip.Uri{Scheme: "sip", User: id, Host: p.realm})
	req.SetDestination(addr)
	req.SetTransport("UDP")
	req.AppendHeader(sip.NewHeader("Content-Type", typ))
	req.SetBody([]byte(body))
	return req
}

func (p *platform) catalog(ctx context.Context, id, addr string) error {
	body := fmt.Sprintf("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\r\n"+
		"<Query><CmdType>Catalog</CmdType><SN>%d</SN><DeviceID>%s</DeviceID></Query>\r\n", p.serial.Add(1), id)
	req := p.request(sip.MESSAGE, id, addr, "Application/MANSCDP+xml", body)
	res, err := p.client.Do(ctx, req)
	if err != nil {
		return err
	}
	if !res.IsSuccess() {
		return fmt.Errorf("catalog: SIP %d", res.StatusCode)
	}
	return nil
}

func (p *platform) bye(req *sip.Request, tx sip.ServerTransaction) {
	id, err := sip.DialogIDFromRequestUAC(req)
	if err == nil {
		p.mu.Lock()
		for _, c := range p.calls {
			if c.dialogID == id && c.addr == req.Source() {
				dlg := c.dialog
				c.dialog, c.dialogID = nil, ""
				p.mu.Unlock()
				if err = dlg.ReadBye(req, tx); err != nil {
					log.Print(err)
				}
				if err = p.stop(c, false); err != nil {
					log.Print(err)
				}
				return
			}
		}
		p.mu.Unlock()
	}
	reply(req, tx, 481, "Call Does Not Exist")
}
