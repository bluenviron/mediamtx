// Package moq contains Media-over-QUIC utilities.
package moq

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/webtransport-go"
	"golang.org/x/sync/errgroup"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/conn"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/controlmessage"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/parameter"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/property"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/rawconn"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/subgroup"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
	"github.com/bluenviron/mediamtx/internal/protocols/quicp"
)

func encodeAuthorization(user *url.Userinfo) *parameter.AuthorizationToken {
	if user == nil {
		return nil
	}

	username := user.Username()
	password, passwordOK := user.Password()

	if username == "" || !passwordOK {
		return nil
	}

	credentials := base64.StdEncoding.EncodeToString([]byte(username + ":" + password))

	return &parameter.AuthorizationToken{
		AliasType:  parameter.AuthorizationTokenAliasTypeUseValue,
		TokenType:  1,
		TokenValue: []byte("Basic " + credentials),
	}
}

func expectedSetupPath(transport conf.MoQTransport, u *url.URL) string {
	if transport == conf.MoQTransportWebTransport {
		return ""
	}

	path := u.RequestURI()
	if path == "" {
		return "/"
	}

	return path
}

func protocolListToString(protocols []version.Version) []string {
	result := make([]string, len(protocols))
	for i, v := range protocols {
		result[i] = v.String()
	}
	return result
}

func dialQUIC(
	ctx context.Context,
	u *url.URL,
	tlsConfig *tls.Config,
	protocols []version.Version,
	udpMaxPayloadSize uint64,
) (*quic.Conn, version.Version, error) {
	host := u.Host
	if !strings.Contains(host, ":") {
		host += ":443"
	}

	cfg := &tls.Config{}
	if tlsConfig != nil {
		cfg = tlsConfig.Clone()
	}
	cfg.NextProtos = protocolListToString(protocols)
	if cfg.ServerName == "" {
		hostname := u.Hostname()
		if hostname != "" && tlsConfig == nil {
			cfg.ServerName = hostname
		}
	}

	qconn, err := quic.DialAddr(ctx, host, cfg, &quic.Config{
		EnableDatagrams:   true,
		InitialPacketSize: quicp.InitialPacketSize(udpMaxPayloadSize),
	})
	if err != nil {
		return nil, 0, err
	}

	version, ok := version.Parse(qconn.ConnectionState().TLS.NegotiatedProtocol)
	if !ok {
		// client cannot reliably sent out close codes due to a race condition
		// in the underlying QUIC/WebTransport library. send always 0 out for the momemnt.
		qconn.CloseWithError(0, "") //nolint:errcheck
		return nil, 0, fmt.Errorf("unsupported MoQ version: %s", qconn.ConnectionState().TLS.NegotiatedProtocol)
	}

	return qconn, version, nil
}

func dialWebTransport(
	ctx context.Context,
	u *url.URL,
	tlsConfig *tls.Config,
	protocols []version.Version,
	udpMaxPayloadSize uint64,
) (*webtransport.Session, *webtransport.Transport, io.ReadCloser, version.Version, error) {
	httpsURL := &url.URL{
		Scheme:   "https",
		Host:     u.Host,
		Path:     u.Path,
		RawQuery: u.RawQuery,
	}

	cfg := &tls.Config{}
	if tlsConfig != nil {
		cfg = tlsConfig.Clone()
	}
	if cfg.ServerName == "" {
		hostname := u.Hostname()
		if hostname != "" && tlsConfig == nil {
			cfg.ServerName = hostname
		}
	}

	transport := &webtransport.Transport{
		TLSClientConfig: cfg,
		QUICConfig: &quic.Config{
			EnableDatagrams:                  true,
			EnableStreamResetPartialDelivery: true,
			InitialPacketSize:                quicp.InitialPacketSize(udpMaxPayloadSize),
		},
		ApplicationProtocols: protocolListToString(protocols),
	}

	res, session, err := transport.Dial(ctx, httpsURL.String(), nil)
	if err != nil {
		transport.Close() //nolint:errcheck
		return nil, nil, nil, 0, err
	}

	version, ok := version.Parse(strings.Trim(res.Header.Get("WT-Protocol"), `"`))
	if !ok {
		res.Body.Close()              //nolint:errcheck
		session.CloseWithError(0, "") //nolint:errcheck
		transport.Close()             //nolint:errcheck
		return nil, nil, nil, 0, fmt.Errorf("unsupported MoQ version: %s", res.Header.Get("WT-Protocol"))
	}

	return session, transport, res.Body, version, nil
}

// OnSubGroupFunc is called for each incoming subgroup.
type OnSubGroupFunc func(ctx context.Context, h subgroup.Header, objs subgroup.Objects) error

// OnSubscribeOkFunc is called after SubscribeOk is received.
type OnSubscribeOkFunc func(trackProps property.Properties) (OnSubGroupFunc, error)

// Client is a MoQ client.
type Client struct {
	URL               *url.URL
	Transport         conf.MoQTransport
	TLSConfig         *tls.Config
	ClientProtocols   []version.Version
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	UDPMaxPayloadSize uint64
	Log               logger.Writer

	conn          *conn.Conn
	nextRequestID uint64
	ctx           context.Context
	ctxCancel     context.CancelFunc
	errGroup      *errgroup.Group
	errGroupCtx   context.Context

	tracksMutex     sync.RWMutex
	onSubGroups     map[uint64]OnSubGroupFunc
	acceptorStarted bool
}

// RemoteAddr returns the remote address of the connection.
func (c *Client) RemoteAddr() net.Addr {
	return c.conn.RemoteAddr()
}

// Wait waits until a fatal error occurs.
func (c *Client) Wait() error {
	return c.errGroup.Wait()
}

// Initialize initializes the Client.
func (c *Client) Initialize(ctx context.Context) error {
	if c.ReadTimeout == 0 {
		c.ReadTimeout = 10 * time.Second
	}
	if c.WriteTimeout == 0 {
		c.WriteTimeout = 10 * time.Second
	}

	transport := c.Transport
	if transport == "" {
		transport = conf.MoQTransportQUIC
	}

	protocols := c.ClientProtocols
	if c.ClientProtocols == nil {
		protocols = version.List
	}

	if transport == conf.MoQTransportQUIC {
		quicConn, version, err := dialQUIC(ctx, c.URL, c.TLSConfig, protocols, c.UDPMaxPayloadSize)
		if err != nil {
			return err
		}
		c.conn = &conn.Conn{
			Raw:     &rawconn.QUIC{Conn: quicConn},
			Log:     c.Log,
			Version: version,
		}
	} else {
		session, transport, resBody, version, err := dialWebTransport(ctx, c.URL, c.TLSConfig, protocols, c.UDPMaxPayloadSize)
		if err != nil {
			return err
		}

		c.conn = &conn.Conn{
			Raw: &rawconn.WebTransport{
				Session:      session,
				Transport:    transport,
				ResponseBody: resBody,
			},
			Log:     c.Log,
			Version: version,
		}
	}

	c.ctx, c.ctxCancel = context.WithCancel(context.Background())
	c.errGroup, c.errGroupCtx = errgroup.WithContext(c.ctx)

	c.errGroup.Go(func() error {
		<-c.errGroupCtx.Done()
		c.conn.CloseWithError(0, "")
		return errors.New("terminated")
	})

	err := c.writeReadSetup(ctx, expectedSetupPath(transport, c.URL))
	if err != nil {
		c.ctxCancel()
		c.errGroup.Wait() //nolint:errcheck
		c.conn = nil
		return err
	}

	c.nextRequestID = 0
	c.onSubGroups = make(map[uint64]OnSubGroupFunc)

	return nil
}

// Close closes the Client and waits for it to return.
// This can be called only after Initialize() succeeds.
// Subscribe, Publish and Close can not not be called concurrently.
func (c *Client) Close() {
	c.ctxCancel()
	c.Wait() //nolint:errcheck
}

func (c *Client) writeReadSetup(ctx context.Context, path string) error {
	openCtx, cancel := context.WithTimeout(ctx, c.WriteTimeout)
	outboundStream, err := c.conn.OpenUniStreamSync(openCtx)
	cancel()
	if err != nil {
		return err
	}

	payload := controlmessage.Setup{Path: path}
	if c.conn.IsQUIC() {
		payload.Authority = c.URL.Host
	}

	outboundStream.SetWriteDeadline(time.Now().Add(c.WriteTimeout)) //nolint:errcheck
	err = outboundStream.WriteMessage(&payload)
	if err != nil {
		return err
	}

	c.errGroup.Go(func() error {
		select {
		case <-outboundStream.Context().Done():
			return fmt.Errorf("outbound SETUP stream closed")
		case <-c.errGroupCtx.Done():
			return fmt.Errorf("terminated")
		}
	})

	inboundStream, err := c.conn.AcceptUniStream(ctx)
	if err != nil {
		return err
	}

	inboundStream.SetReadDeadline(time.Now().Add(c.ReadTimeout)) //nolint:errcheck
	msg, err := inboundStream.ReadMessage()
	if err != nil {
		return err
	}

	setup, ok := msg.(*controlmessage.Setup)
	if !ok {
		return fmt.Errorf("unexpected setup response: %T", msg)
	}

	if setup.Path != "" || setup.Authority != "" {
		return fmt.Errorf("server sent PATH or AUTHORITY in SETUP")
	}

	c.errGroup.Go(func() error {
		inboundStream.SetReadDeadline(time.Time{}) //nolint:errcheck
		inboundStream.Drain()                      //nolint:errcheck
		return fmt.Errorf("inbound SETUP stream closed")
	})

	return nil
}

// Version returns the negotiated MoQ version.
func (c *Client) Version() version.Version {
	return c.conn.Version
}

func (c *Client) runUniStreamAcceptor() error {
	for {
		uni, err := c.conn.AcceptUniStream(context.Background())
		if err != nil {
			return err
		}

		c.errGroup.Go(func() error {
			return c.handleUniStream(uni)
		})
	}
}

func (c *Client) handleUniStream(uni *conn.IncomingUniStream) error {
	uni.SetReadDeadline(time.Now().Add(c.ReadTimeout)) //nolint:errcheck
	h, err := uni.ReadSubGroupHeader()
	if err != nil {
		return err
	}

	c.tracksMutex.RLock()
	onSubGroup := c.onSubGroups[h.TrackAlias]
	c.tracksMutex.RUnlock()

	if onSubGroup == nil {
		return fmt.Errorf("received subgroup with unknown track alias: %d", h.TrackAlias)
	}

	objs, err := uni.ReadSubGroupObjects(h)
	if err != nil {
		return err
	}

	err = onSubGroup(c.errGroupCtx, h, objs)
	if err != nil {
		return err
	}

	return nil
}

// Subscribe sends a SUBSCRIBE request.
// Subscribe, Publish and Close can not not be called concurrently.
func (c *Client) Subscribe(
	ctx context.Context,
	trackName string,
	onSubscribeOk OnSubscribeOkFunc,
) error {
	requestID := c.nextRequestID
	c.nextRequestID += 2

	c.tracksMutex.Lock()
	defer c.tracksMutex.Unlock()

	bidi, err := c.conn.OpenStreamSync(ctx)
	if err != nil {
		return err
	}

	var params []parameter.Parameter
	auth := encodeAuthorization(c.URL.User)
	if auth != nil {
		params = []parameter.Parameter{auth}
	}

	bidi.SetWriteDeadline(time.Now().Add(c.WriteTimeout)) //nolint:errcheck
	err = bidi.WriteMessage(&controlmessage.Subscribe{
		RequestID:  requestID,
		TrackName:  trackName,
		Parameters: params,
	})
	if err != nil {
		bidi.Close() //nolint:errcheck
		return err
	}

	bidi.SetReadDeadline(time.Now().Add(c.ReadTimeout)) //nolint:errcheck
	msg, err := bidi.ReadMessage()
	if err != nil {
		bidi.Close() //nolint:errcheck
		return err
	}

	switch msg := msg.(type) {
	case *controlmessage.SubscribeOk:
		onSubGroup, err2 := onSubscribeOk(msg.TrackProperties)
		if err2 != nil {
			bidi.Close() //nolint:errcheck
			return err2
		}

		c.onSubGroups[msg.TrackAlias] = onSubGroup

		if !c.acceptorStarted {
			c.acceptorStarted = true

			c.errGroup.Go(func() error {
				return c.runUniStreamAcceptor()
			})
		}

		// Keep the control stream open
		c.errGroup.Go(func() error {
			bidi.SetReadDeadline(time.Time{}) //nolint:errcheck
			bidi.Drain()                      //nolint:errcheck
			return nil
		})

		return nil

	case *controlmessage.RequestError:
		bidi.Close() //nolint:errcheck
		if msg.Code == controlmessage.RequestErrorCodeUnsupportedExtension {
			if msg.Reason == "" {
				return errors.New("subscribe failed: unsupported track properties")
			}
			return fmt.Errorf("subscribe failed: unsupported track properties: %s", msg.Reason)
		}
		return fmt.Errorf("subscribe failed: %s", msg.Reason)

	default:
		bidi.Close() //nolint:errcheck
		return fmt.Errorf("unexpected subscribe response: %T", msg)
	}
}

// Publish sends a PUBLISH request.
// Subscribe, Publish and Close can not not be called concurrently.
func (c *Client) Publish(
	ctx context.Context,
	trackName string,
	trackAlias uint64,
	timescale *int,
) error {
	bidi, err := c.conn.OpenStreamSync(ctx)
	if err != nil {
		return err
	}

	var params []parameter.Parameter
	auth := encodeAuthorization(c.URL.User)
	if auth != nil {
		params = []parameter.Parameter{auth}
	}

	requestID := c.nextRequestID
	c.nextRequestID += 2

	publish := &controlmessage.Publish{
		RequestID:  requestID,
		TrackName:  trackName,
		TrackAlias: trackAlias,
		Parameters: params,
	}

	if timescale != nil {
		publish.TrackProperties = property.Properties{new(property.Timescale(*timescale))}
	}

	bidi.SetWriteDeadline(time.Now().Add(c.WriteTimeout)) //nolint:errcheck
	err = bidi.WriteMessage(publish)
	if err != nil {
		bidi.Close() //nolint:errcheck
		return err
	}

	bidi.SetReadDeadline(time.Now().Add(c.ReadTimeout)) //nolint:errcheck
	msg, err := bidi.ReadMessage()
	if err != nil {
		bidi.Close() //nolint:errcheck
		return err
	}

	switch msg := msg.(type) {
	case *controlmessage.PublishOk, *controlmessage.RequestOk:
		// Keep the control stream open
		c.errGroup.Go(func() error {
			bidi.SetReadDeadline(time.Time{}) //nolint:errcheck
			bidi.Drain()                      //nolint:errcheck
			return nil
		})

		return nil

	case *controlmessage.RequestError:
		bidi.Close() //nolint:errcheck
		if msg.Code == controlmessage.RequestErrorCodeUnsupportedExtension {
			if msg.Reason == "" {
				return errors.New("publish failed: unsupported track properties")
			}
			return fmt.Errorf("publish failed: unsupported track properties: %s", msg.Reason)
		}
		return fmt.Errorf("publish failed: %s", msg.Reason)

	default:
		bidi.Close() //nolint:errcheck
		return fmt.Errorf("unexpected publish response: %T", msg)
	}
}

// WriteSubGroup sends a subgroup.
func (c *Client) WriteSubGroup(
	ctx context.Context,
	trackAlias uint64,
	groupID uint64,
	props property.Properties,
	payload []byte,
) error {
	uni, err := c.conn.OpenUniStreamSync(ctx)
	if err != nil {
		return err
	}
	defer uni.Close() //nolint:errcheck

	h := subgroup.Header{
		HasProperties: len(props) != 0,
		IsFirstObject: true,
		TrackAlias:    trackAlias,
		GroupID:       groupID,
	}

	objs := subgroup.Objects{{
		Properties: props,
		Payload:    payload,
	}}

	uni.SetWriteDeadline(time.Now().Add(c.WriteTimeout)) //nolint:errcheck
	return uni.WriteSubGroup(h, objs)
}
