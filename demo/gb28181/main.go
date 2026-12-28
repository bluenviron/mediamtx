// Command gb28181 is a small SIP platform for testing MediaMTX on a trusted network.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/emiago/sipgo"
	"github.com/emiago/sipgo/sip"
)

var validID = regexp.MustCompile(`^[0-9]{20}$`)

type config struct {
	id, realm, ip, mediaIP, mediaAddr, api, httpAddr, password string
	sipPort                                                    int
}

type platform struct {
	config
	client *sipgo.Client
	ua     *sipgo.DialogUA
	serial atomic.Uint32

	mu         sync.Mutex
	stats      statistics
	devices    map[string]*device
	challenges map[string]challenge
	calls      map[string]*call
}

func main() {
	var c config
	flag.StringVar(&c.id, "id", "34020000002000000001", "platform SIP ID")
	flag.StringVar(&c.realm, "realm", "3402000000", "SIP domain")
	flag.StringVar(&c.ip, "ip", "127.0.0.1", "local SIP IPv4 address reachable by devices")
	flag.IntVar(&c.sipPort, "sip-port", 5060, "SIP UDP port")
	flag.StringVar(&c.mediaIP, "media-ip", "", "MediaMTX IPv4 address in SDP (defaults to -ip)")
	flag.StringVar(&c.mediaAddr, "media-bind", "0.0.0.0:30000", "shared MediaMTX listener address")
	flag.StringVar(&c.api, "mtx", "http://127.0.0.1:9997", "MediaMTX Control API base URL")
	flag.StringVar(&c.httpAddr, "http", "127.0.0.1:18080", "local control HTTP address")
	flag.Parse()
	c.password = os.Getenv("GB28181_PASSWORD")
	if c.mediaIP == "" {
		c.mediaIP = c.ip
	}
	if !validID.MatchString(c.id) || !regexp.MustCompile(`^[0-9]{10}$`).MatchString(c.realm) {
		log.Fatal("expected a 20-digit platform ID and 10-digit realm")
	}
	for _, addr := range []string{c.ip, c.mediaIP} {
		if ip := net.ParseIP(addr); ip.To4() == nil || ip.IsUnspecified() {
			log.Fatal("use a reachable IPv4 address for -ip and -media-ip")
		}
	}
	if c.password == "" {
		log.Print("GB28181_PASSWORD unset: registration authentication disabled for testing")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, c); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, c config) error {
	pc, err := net.ListenPacket("udp4", fmt.Sprintf("%s:%d", c.ip, c.sipPort))
	if err != nil {
		return err
	}
	defer pc.Close()
	c.sipPort = pc.LocalAddr().(*net.UDPAddr).Port
	c.api = strings.TrimRight(c.api, "/")
	agent, err := sipgo.NewUA(sipgo.WithUserAgent(c.id), sipgo.WithUserAgentHostname(c.realm))
	if err != nil {
		return err
	}
	defer agent.Close()
	server, err := sipgo.NewServer(agent)
	if err != nil {
		return err
	}
	client, err := sipgo.NewClient(agent, sipgo.WithClientAddr(pc.LocalAddr().String()),
		sipgo.WithClientConnectionAddr(pc.LocalAddr().String()), sipgo.WithClientNAT())
	if err != nil {
		return err
	}
	p := &platform{config: c, client: client, devices: make(map[string]*device),
		challenges: make(map[string]challenge), calls: make(map[string]*call)}
	p.ua = &sipgo.DialogUA{Client: client, RewriteContact: true, ContactHDR: sip.ContactHeader{
		Address: sip.Uri{Scheme: "sip", User: c.id, Host: c.ip, Port: c.sipPort},
	}}
	server.OnRegister(p.register)
	server.OnMessage(p.message)
	server.OnBye(p.bye)
	server.OnOptions(func(req *sip.Request, tx sip.ServerTransaction) { reply(req, tx, 200, "OK") })

	ln, err := net.Listen("tcp", c.httpAddr)
	if err != nil {
		return err
	}
	defer ln.Close()
	control := &http.Server{Handler: p.routes(), ReadHeaderTimeout: 5 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	errs := make(chan error, 2)
	go func() { errs <- server.ServeUDP(pc) }()
	go func() { errs <- control.Serve(ln) }()
	log.Printf("SIP %s/udp, platform %s, HTTP http://%s, media %s", pc.LocalAddr(), c.id, ln.Addr(), c.mediaAddr)
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		control.Shutdown(shutdown)
		p.stopAll("")
	}()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err = <-errs:
			return err
		case now := <-ticker.C:
			p.expire(now)
		}
	}
}
