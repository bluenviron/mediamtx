// Package auth contains the authentication system.
package auth

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MicahParks/jwkset"
	"github.com/MicahParks/keyfunc/v3"
	"github.com/bluenviron/mediacommon/v2/pkg/limitedreader"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp"
	"github.com/bluenviron/mediamtx/internal/protocols/tls"
)

const (
	maxInboundBodySize = 128 * 1024
	jwksRefreshPeriod  = 60 * 60 * time.Second
)

type effectiveAuthMethod conf.AuthMethod

const (
	effAuthMethodInternal effectiveAuthMethod = effectiveAuthMethod(conf.AuthMethodInternal)
	effAuthMethodHTTP     effectiveAuthMethod = effectiveAuthMethod(conf.AuthMethodHTTP)
	effAuthMethodJWT      effectiveAuthMethod = effectiveAuthMethod(conf.AuthMethodJWT)
	effAuthMethodLegacy   effectiveAuthMethod = "legacy" // only used internally
)

func getEffectiveAuthMethod(method conf.AuthMethod, hasLegacyAuth bool) effectiveAuthMethod {
	if hasLegacyAuth {
		return effAuthMethodLegacy
	}
	return effectiveAuthMethod(method)
}

func isHTTP(req *Request) bool {
	return req.Protocol == ProtocolHLS || req.Protocol == ProtocolHTTPFLV || req.Protocol == ProtocolHTTPFMP4 ||
		req.Protocol == ProtocolWebRTC ||
		req.Action == conf.AuthActionPlayback ||
		req.Action == conf.AuthActionAPI ||
		req.Action == conf.AuthActionDashboardConfig ||
		req.Action == conf.AuthActionMetrics ||
		req.Action == conf.AuthActionPprof ||
		req.Action == conf.AuthActionUI
}

func matchesPermission(perms []conf.AuthInternalUserPermission, req *Request) bool {
	for _, perm := range perms {
		if perm.Action == req.Action {
			if perm.Action == conf.AuthActionPublish ||
				perm.Action == conf.AuthActionRead ||
				perm.Action == conf.AuthActionPlayback {
				switch {
				case perm.Path == "":
					return true

				case strings.HasPrefix(perm.Path, "~"):
					regexp, err := regexp.Compile(perm.Path[1:])
					if err == nil && regexp.MatchString(req.Path) {
						return true
					}

				case perm.Path == req.Path:
					return true
				}
			} else {
				return true
			}
		}
	}

	return false
}

func getToken(tokenInHTTPQuery bool, req *Request) string {
	switch {
	case req.Credentials.Token != "":
		return req.Credentials.Token

	case req.Credentials.Pass != "":
		return req.Credentials.Pass

		// always allow passing tokens through query parameters with RTSP and RTMP since there's no alternative.
	case req.Protocol == ProtocolRTSP || req.Protocol == ProtocolRTMP ||
		(tokenInHTTPQuery && isHTTP(req)):
		v, err := url.ParseQuery(req.Query)
		if err == nil {
			if len(v["token"]) == 1 {
				return v["token"][0]
			}

			// legacy query key
			if len(v["jwt"]) == 1 {
				return v["jwt"][0]
			}
		}
	}

	return ""
}

func legacyCredentials(
	pconf *conf.Path,
	action conf.AuthAction,
) (conf.HashableCredential, conf.HashableCredential, conf.IPNetworks) {
	puser, ppass, pips := pconf.ReadUser, pconf.ReadPass, pconf.ReadIPs
	if action == conf.AuthActionPublish {
		puser, ppass, pips = pconf.PublishUser, pconf.PublishPass, pconf.PublishIPs
	}

	var user conf.HashableCredential = "any"
	if puser != nil && *puser != "" {
		user = *puser
	}
	var pass conf.HashableCredential
	if ppass != nil {
		pass = *ppass
	}
	var ips conf.IPNetworks
	if pips != nil {
		ips = *pips
	}
	return user, pass, ips
}

func verifyCredentials(req *Request, user conf.HashableCredential, pass conf.HashableCredential) bool {
	if user == "any" {
		return true
	}
	if req.CustomVerifyFunc != nil {
		return req.CustomVerifyFunc(string(user), string(pass))
	}
	return user.Check(req.Credentials.User) && pass.Check(req.Credentials.Pass)
}

func parseVerificationKeys(r io.Reader) (keyfunc.Keyfunc, error) {
	var document struct {
		Keys []struct {
			jwkset.JWKMarshal
			Use    json.RawMessage `json:"use"`
			KeyOps json.RawMessage `json:"key_ops"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(r).Decode(&document); err != nil {
		return nil, err
	}

	var eligible jwkset.JWKSMarshal
	for _, key := range document.Keys {
		if key.Use != nil {
			if err := json.Unmarshal(key.Use, &key.USE); err != nil {
				return nil, fmt.Errorf("invalid JWK use: %w", err)
			}
			if key.USE != jwkset.UseSig {
				continue
			}
		}
		if key.KeyOps != nil {
			if err := json.Unmarshal(key.KeyOps, &key.KEYOPS); err != nil {
				return nil, fmt.Errorf("invalid JWK key_ops: %w", err)
			}
			if !slices.Contains(key.KEYOPS, jwkset.KeyOpsVerify) {
				continue
			}
		}
		eligible.Keys = append(eligible.Keys, key.JWKMarshal)
	}

	store, err := eligible.ToStorage()
	if err != nil {
		return nil, err
	}
	return keyfunc.New(keyfunc.Options{Storage: store})
}

// Manager is the authentication manager.
type Manager struct {
	Method              conf.AuthMethod
	HasLegacyAuth       atomic.Bool
	LegacyAuthPathConfs map[string]*conf.Path
	InternalUsers       []conf.AuthInternalUser
	HTTPAddress         string
	HTTPFingerprint     string
	HTTPExclude         []conf.AuthInternalUserPermission
	JWTJWKS             string
	JWTJWKSFingerprint  string
	JWTClaimKey         string
	JWTExclude          []conf.AuthInternalUserPermission
	JWTInHTTPQuery      *bool
	JWTIssuer           string
	JWTAudience         string
	ReadTimeout         time.Duration
	Parent              logger.Writer

	wrapTransport   func(http.RoundTripper) http.RoundTripper
	mutex           sync.RWMutex
	jwksLastRefresh time.Time
	jwtKeyFunc      keyfunc.Keyfunc
}

// Initialize initializes the manager.
func (m *Manager) Initialize() {
	m.wrapTransport = func(tr http.RoundTripper) http.RoundTripper {
		return &httpp.LoggerTransport{Transport: tr, Log: m.Parent}
	}
}

// ReloadInternalUsers reloads InternalUsers.
func (m *Manager) ReloadInternalUsers(u []conf.AuthInternalUser) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	m.InternalUsers = u
}

// ReloadLegacyAuthPathConfs replaces the path configuration used for legacy authentication.
func (m *Manager) ReloadLegacyAuthPathConfs(pathConfs map[string]*conf.Path) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	m.LegacyAuthPathConfs = pathConfs
}

// ReloadHasLegacyAuth switches legacy authentication on or off.
func (m *Manager) ReloadHasLegacyAuth(v bool) {
	m.HasLegacyAuth.Store(v)
}

// Authenticate authenticates a request.
func (m *Manager) Authenticate(req *Request) (*Result, *Error) {
	method := getEffectiveAuthMethod(m.Method, m.HasLegacyAuth.Load())

	var token string
	if method == effAuthMethodHTTP || method == effAuthMethodJWT {
		token = getToken(method == effAuthMethodJWT && m.JWTInHTTPQuery != nil && *m.JWTInHTTPQuery, req)
	}

	var res *Result
	var err error

	switch method {
	case effAuthMethodLegacy:
		res, err = m.authenticateLegacy(req)

	case effAuthMethodInternal:
		res, err = m.authenticateInternal(req)

	case effAuthMethodHTTP:
		res, err = m.authenticateHTTP(req, token)

	default:
		res, err = m.authenticateJWT(req, token)
	}

	if err != nil {
		return nil, &Error{
			Wrapped:        err,
			AskCredentials: req.EnableAskCredentials && req.Credentials.User == "" && req.Credentials.Pass == "" && token == "",
		}
	}

	return res, nil
}

func (m *Manager) authenticateInternal(req *Request) (*Result, error) {
	m.mutex.RLock()
	defer m.mutex.RUnlock()

	for _, u := range m.InternalUsers {
		if req.Action == conf.AuthActionDashboardConfig && (u.User == "any" || u.Pass == "") {
			continue
		}
		if (len(u.IPs) == 0 || u.IPs.Contains(req.IP)) &&
			matchesPermission(u.Permissions, req) && verifyCredentials(req, u.User, u.Pass) {
			return &Result{User: req.Credentials.User}, nil
		}
	}

	return nil, fmt.Errorf("authentication failed")
}

func (m *Manager) authenticateLegacy(req *Request) (*Result, error) {
	switch req.Action {
	case conf.AuthActionRead, conf.AuthActionPublish, conf.AuthActionPlayback:
		m.mutex.RLock()
		pathConfs := m.LegacyAuthPathConfs
		m.mutex.RUnlock()

		pathConf, _, err := conf.FindPathConf(pathConfs, req.Path)
		if err == nil {
			user, pass, ips := legacyCredentials(pathConf, req.Action)
			allowedIP := (len(ips) == 0 && req.IP.To4() != nil) || ips.Contains(req.IP)
			if allowedIP && verifyCredentials(req, user, pass) {
				return &Result{User: req.Credentials.User}, nil
			}
		}

	case conf.AuthActionAPI, conf.AuthActionMetrics, conf.AuthActionPprof:
		if req.IP.Equal(net.IPv4(127, 0, 0, 1)) || req.IP.Equal(net.IPv6loopback) {
			return &Result{User: req.Credentials.User}, nil
		}
	}

	return nil, fmt.Errorf("authentication failed")
}

func (m *Manager) authenticateHTTP(req *Request, token string) (*Result, error) {
	if req.Action != conf.AuthActionDashboardConfig && matchesPermission(m.HTTPExclude, req) {
		return &Result{User: req.Credentials.User}, nil
	}

	enc, _ := json.Marshal(struct {
		IP        string     `json:"ip"`
		User      string     `json:"user"`
		Password  string     `json:"password"`
		Token     string     `json:"token"`
		Action    string     `json:"action"`
		Path      string     `json:"path"`
		Protocol  string     `json:"protocol"`
		ID        *uuid.UUID `json:"id"`
		Query     string     `json:"query"`
		UserAgent string     `json:"userAgent"`
	}{
		IP:        req.IP.String(),
		User:      req.Credentials.User,
		Password:  req.Credentials.Pass,
		Token:     token,
		Action:    string(req.Action),
		Path:      req.Path,
		Protocol:  string(req.Protocol),
		ID:        req.ID,
		Query:     req.Query,
		UserAgent: req.UserAgent,
	})

	tr := &http.Transport{
		TLSClientConfig: tls.MakeConfig(m.HTTPFingerprint),
	}
	defer tr.CloseIdleConnections()

	httpClient := &http.Client{
		Timeout:       m.ReadTimeout,
		Transport:     m.wrapTransport(tr),
		CheckRedirect: httpp.CheckRedirect,
	}

	httpRes, err := httpClient.Post(m.HTTPAddress, "application/json", bytes.NewReader(enc))
	if err != nil {
		return nil, fmt.Errorf("HTTP request failed: %w", err)
	}
	defer httpRes.Body.Close()

	if httpRes.StatusCode < 200 || httpRes.StatusCode > 299 {
		resBody, err2 := io.ReadAll(&limitedreader.Reader{R: httpRes.Body, N: maxInboundBodySize})
		if err2 == nil && len(resBody) != 0 {
			return nil, fmt.Errorf("server replied with code %d: %s", httpRes.StatusCode, string(resBody))
		}

		return nil, fmt.Errorf("server replied with code %d", httpRes.StatusCode)
	}

	resBody, err := io.ReadAll(&limitedreader.Reader{R: httpRes.Body, N: maxInboundBodySize})
	if err != nil {
		return nil, fmt.Errorf("invalid HTTP response: %w", err)
	}

	var expireAt *time.Time

	if len(bytes.TrimSpace(resBody)) != 0 {
		var out struct {
			ExpireAt *time.Time `json:"expireAt"`
		}

		err = json.Unmarshal(resBody, &out)
		if err == nil {
			if out.ExpireAt != nil && !time.Now().Before(*out.ExpireAt) {
				return nil, fmt.Errorf("HTTP authentication expired")
			}
			expireAt = out.ExpireAt
		}
	}

	return &Result{User: req.Credentials.User, ExpiresAt: expireAt}, nil
}

func (m *Manager) authenticateJWT(req *Request, token string) (*Result, error) {
	if req.Action != conf.AuthActionDashboardConfig && matchesPermission(m.JWTExclude, req) {
		return &Result{User: req.Credentials.User}, nil
	}

	if token == "" {
		return nil, fmt.Errorf("JWT not provided")
	}

	keyfunc, err := m.pullJWTJWKS()
	if err != nil {
		return nil, err
	}

	var opts []jwt.ParserOption
	if m.JWTIssuer != "" {
		opts = append(opts, jwt.WithIssuer(m.JWTIssuer))
	}
	if m.JWTAudience != "" {
		opts = append(opts, jwt.WithAudience(m.JWTAudience))
	}

	var cc jwtClaims
	cc.permissionsKey = m.JWTClaimKey
	_, err = jwt.ParseWithClaims(token, &cc, keyfunc, opts...)
	if err != nil {
		return nil, err
	}

	if !matchesPermission(cc.permissions, req) {
		return nil, fmt.Errorf("user doesn't have permission to perform action")
	}

	res := &Result{User: cc.Subject}
	if cc.ExpiresAt != nil {
		res.ExpiresAt = &cc.ExpiresAt.Time
	}

	return res, nil
}

func (m *Manager) pullJWTJWKS() (jwt.Keyfunc, error) {
	now := time.Now()

	m.mutex.Lock()
	defer m.mutex.Unlock()

	if now.Sub(m.jwksLastRefresh) >= jwksRefreshPeriod {
		tr := &http.Transport{
			TLSClientConfig: tls.MakeConfig(m.JWTJWKSFingerprint),
		}
		defer tr.CloseIdleConnections()

		httpClient := &http.Client{
			Timeout:       m.ReadTimeout,
			Transport:     m.wrapTransport(tr),
			CheckRedirect: httpp.CheckRedirect,
		}

		res, err := httpClient.Get(m.JWTJWKS)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()

		if res.StatusCode < 200 || res.StatusCode > 299 {
			return nil, fmt.Errorf("JWKS server replied with code %d", res.StatusCode)
		}

		tmp, err := parseVerificationKeys(&limitedreader.Reader{R: res.Body, N: maxInboundBodySize})
		if err != nil {
			return nil, err
		}

		m.jwtKeyFunc = tmp
		m.jwksLastRefresh = now
	}

	return m.jwtKeyFunc.Keyfunc, nil
}

// RefreshJWTJWKS refreshes the JWT JWKS.
func (m *Manager) RefreshJWTJWKS() {
	m.mutex.Lock()
	defer m.mutex.Unlock()

	m.jwksLastRefresh = time.Time{}
}
