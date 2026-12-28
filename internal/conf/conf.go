// Package conf contains the struct that holds the configuration of the software.
package conf

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bluenviron/gohlslib/v2"
	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/auth"

	"github.com/bluenviron/mediamtx/internal/conf/decrypt"
	"github.com/bluenviron/mediamtx/internal/conf/env"
	"github.com/bluenviron/mediamtx/internal/conf/yamlwrapper"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/gb28181"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp"
)

// ErrPathNotFound is returned when a path is not found.
var ErrPathNotFound = errors.New("path not found")

// ErrAuthInternalUserNotFound is returned when an internal user is not found.
var ErrAuthInternalUserNotFound = errors.New("internal user not found")

// ErrAuthInternalUserDeprecatedCredentials is returned when internal users are
// modified while the configuration uses deprecated credentials.
var ErrAuthInternalUserDeprecatedCredentials = errors.New(
	"internal users cannot be modified when deprecated credentials " +
		"(publishUser, publishPass, publishIPs, readUser, readPass, readIPs) are in use")

func sortedKeys(paths map[string]*OptionalPath) []string {
	ret := make([]string, len(paths))
	i := 0
	for name := range paths {
		ret[i] = name
		i++
	}
	sort.Strings(ret)
	return ret
}

func firstThatExists(paths []string) string {
	for _, pa := range paths {
		_, err := os.Stat(pa)
		if err == nil {
			return pa
		}
	}
	return ""
}

func setAllNilSlicesToEmptyRecursive(rv reflect.Value) {
	if rv.Kind() == reflect.Pointer {
		rv = rv.Elem()
	}

	if rv.Kind() == reflect.Struct {
		for _, field := range rv.Fields() {
			switch field.Kind() {
			case reflect.Slice:
				if field.IsNil() {
					field.Set(reflect.MakeSlice(field.Type(), 0, 0))
				} else {
					for j := range field.Len() {
						elem := field.Index(j)
						if elem.Kind() == reflect.Pointer || elem.Kind() == reflect.Struct {
							setAllNilSlicesToEmptyRecursive(elem)
						}
					}
				}

			case reflect.Pointer:
				if !field.IsNil() {
					setAllNilSlicesToEmptyRecursive(field)
				}

			case reflect.Struct:
				setAllNilSlicesToEmptyRecursive(field.Addr())

			case reflect.Map:
				if !field.IsNil() {
					for _, key := range field.MapKeys() {
						mapValue := field.MapIndex(key)
						if mapValue.Kind() == reflect.Pointer {
							setAllNilSlicesToEmptyRecursive(mapValue)
						}
					}
				}
			}
		}
	}
}

func copyStructFields(dest any, source any) {
	rvsource := reflect.ValueOf(source).Elem()
	rvdest := reflect.ValueOf(dest)
	nf := rvsource.NumField()
	var zero reflect.Value

	for i := range nf {
		fnew := rvsource.Field(i)
		f := rvdest.Elem().FieldByName(rvsource.Type().Field(i).Name)
		if f == zero {
			continue
		}

		if fnew.Kind() == reflect.Pointer {
			if !fnew.IsNil() {
				if f.Kind() == reflect.Pointer {
					f.Set(fnew)
				} else {
					f.Set(fnew.Elem())
				}
			}
		} else {
			f.Set(fnew)
		}
	}
}

func mustParseCIDR(v string) IPNetwork {
	_, ne, err := net.ParseCIDR(v)
	if err != nil {
		panic(err)
	}
	if ipv4 := ne.IP.To4(); ipv4 != nil {
		return IPNetwork{IP: ipv4, Mask: ne.Mask[len(ne.Mask)-4 : len(ne.Mask)]}
	}
	return IPNetwork(*ne)
}

func anyPathHasDeprecatedCredentials(pathDefaults Path, paths map[string]*OptionalPath) bool {
	if pathDefaults.PublishUser != nil ||
		pathDefaults.PublishPass != nil ||
		pathDefaults.PublishIPs != nil ||
		pathDefaults.ReadUser != nil ||
		pathDefaults.ReadPass != nil ||
		pathDefaults.ReadIPs != nil {
		return true
	}

	for _, pa := range paths {
		if pa != nil {
			rva := reflect.ValueOf(pa.Values).Elem()
			if rva.FieldByName("PublishUser").Interface().(*HashableCredential) != nil ||
				rva.FieldByName("PublishPass").Interface().(*HashableCredential) != nil ||
				rva.FieldByName("PublishIPs").Interface().(*IPNetworks) != nil ||
				rva.FieldByName("ReadUser").Interface().(*HashableCredential) != nil ||
				rva.FieldByName("ReadPass").Interface().(*HashableCredential) != nil ||
				rva.FieldByName("ReadIPs").Interface().(*IPNetworks) != nil {
				return true
			}
		}
	}
	return false
}

func rtspDigestEnabled(conf *Conf) bool {
	return conf.RTSP && slices.Contains(conf.RTSPAuthMethods, RTSPAuthMethod(auth.MethodDigestMD5))
}

func validateInternalAuthCredentials(user HashableCredential, pass HashableCredential, digest bool) error {
	if user == "" {
		return fmt.Errorf("empty usernames are not supported")
	}

	if user == "any" && pass != "" {
		return fmt.Errorf("using a password with 'any' user is not supported")
	}

	if digest && (user.IsHashed() || pass.IsHashed()) {
		return fmt.Errorf("when RTSP digest is enabled, hashed credentials cannot be used")
	}

	return nil
}

func deepClone(rv reflect.Value) reflect.Value {
	switch rv.Kind() {
	case reflect.Pointer:
		if rv.IsNil() {
			return rv
		}
		newPtr := reflect.New(rv.Elem().Type())
		newPtr.Elem().Set(deepClone(rv.Elem()))
		return newPtr

	case reflect.Struct:
		newStruct := reflect.New(rv.Type()).Elem()
		for i := range rv.NumField() {
			field := rv.Field(i)
			newField := newStruct.Field(i)
			if newField.CanSet() {
				newField.Set(deepClone(field))
			}
		}
		return newStruct

	case reflect.Slice:
		if rv.IsNil() {
			return reflect.Zero(rv.Type())
		}
		newSlice := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Cap())
		for i := range rv.Len() {
			newSlice.Index(i).Set(deepClone(rv.Index(i)))
		}
		return newSlice

	case reflect.Map:
		if rv.IsNil() {
			return reflect.Zero(rv.Type())
		}
		newMap := reflect.MakeMap(rv.Type())
		for _, key := range rv.MapKeys() {
			newMap.SetMapIndex(key, deepClone(rv.MapIndex(key)))
		}
		return newMap

	default:
		return rv
	}
}

type nilLogger struct{}

func (nilLogger) Log(_ logger.Level, _ string, _ ...any) {
}

// defaultAuthInternalUsers is kept in the form produced by setAllNilSlicesToEmptyRecursive
// (empty slices, not nil), so that Validate() can compare a loaded configuration against it.
var defaultAuthInternalUsers = []AuthInternalUser{
	{
		User: "any",
		Pass: "",
		IPs:  IPNetworks{},
		Permissions: []AuthInternalUserPermission{
			{
				Action: AuthActionPublish,
			},
			{
				Action: AuthActionRead,
			},
			{
				Action: AuthActionPlayback,
			},
		},
	},
	{
		User: "any",
		Pass: "",
		IPs:  IPNetworks{mustParseCIDR("127.0.0.1/32"), mustParseCIDR("::1/128")},
		Permissions: []AuthInternalUserPermission{
			{
				Action: AuthActionAPI,
			},
			{
				Action: AuthActionMetrics,
			},
			{
				Action: AuthActionPprof,
			},
		},
	},
}

// Conf is a configuration.
type Conf struct {
	// Groups are the ones of mediamtx.yml, in that order.

	// General
	LogLevel            LogLevel        `json:"logLevel"`
	LogDestinations     LogDestinations `json:"logDestinations"`
	LogStructured       bool            `json:"logStructured"`
	LogFile             string          `json:"logFile"`
	SysLogPrefix        string          `json:"sysLogPrefix"`
	DumpPackets         bool            `json:"dumpPackets"`
	ReadTimeout         Duration        `json:"readTimeout"`
	WriteTimeout        Duration        `json:"writeTimeout"`
	ReadBufferCount     *int            `json:"readBufferCount,omitempty" deprecated:"true"`
	WriteQueueSize      int             `json:"writeQueueSize"`
	UDPMaxPayloadSize   int             `json:"udpMaxPayloadSize"`
	UDPReadBufferSize   uint            `json:"udpReadBufferSize"`
	UDPWriteBufferSize  uint            `json:"udpWriteBufferSize"`
	RunOnConnect        string          `json:"runOnConnect"`
	RunOnConnectRestart bool            `json:"runOnConnectRestart"`
	RunOnDisconnect     string          `json:"runOnDisconnect"`

	// Authentication
	AuthMethod                AuthMethod                    `json:"authMethod"`
	AuthInternalUsers         []AuthInternalUser            `json:"authInternalUsers"`
	AuthHTTPAddress           string                        `json:"authHTTPAddress"`
	ExternalAuthenticationURL *string                       `json:"externalAuthenticationURL,omitempty" deprecated:"true"`
	AuthHTTPFingerprint       string                        `json:"authHTTPFingerprint"`
	AuthHTTPExclude           *[]AuthInternalUserPermission `json:"authHTTPExclude,omitempty" deprecated:"true"`
	AuthJWTJWKS               string                        `json:"authJWTJWKS"`
	AuthJWTJWKSFingerprint    string                        `json:"authJWTJWKSFingerprint"`
	AuthJWTClaimKey           string                        `json:"authJWTClaimKey"`
	AuthJWTExclude            *[]AuthInternalUserPermission `json:"authJWTExclude,omitempty" deprecated:"true"`
	AuthJWTInHTTPQuery        *bool                         `json:"authJWTInHTTPQuery,omitempty" deprecated:"true"`
	AuthJWTIssuer             string                        `json:"authJWTIssuer"`
	AuthJWTAudience           string                        `json:"authJWTAudience"`

	// Dashboard
	Dashboard             bool   `json:"dashboard"`
	DashboardAddress      string `json:"dashboardAddress"`
	DashboardEncryption   bool   `json:"dashboardEncryption"`
	DashboardServerKey    string `json:"dashboardServerKey"`
	DashboardServerCert   string `json:"dashboardServerCert"`
	DashboardConfigWrite  bool   `json:"dashboardConfigWrite"`
	DashboardConfigBackup bool   `json:"dashboardConfigBackup"`

	// Web UI
	UI               bool     `json:"ui"`
	UIAddress        string   `json:"uiAddress"`
	UIServerKey      string   `json:"uiServerKey"`
	UIServerCert     string   `json:"uiServerCert"`
	UILiveProtocol   string   `json:"uiLiveProtocol"`
	UIAllStreamsRows int      `json:"uiAllStreamsRows"`
	UIAllStreamsCols int      `json:"uiAllStreamsCols"`
	UIHost           string   `json:"uiHost"`
	UIViews          []UIView `json:"uiViews"`

	// Control API
	API               bool       `json:"api"`
	APIAddress        string     `json:"apiAddress"`
	APIEncryption     bool       `json:"apiEncryption"`
	APIServerKey      string     `json:"apiServerKey"`
	APIServerCert     string     `json:"apiServerCert"`
	APIAllowOrigin    *string    `json:"apiAllowOrigin,omitempty" deprecated:"true"`
	APIAllowOrigins   *[]string  `json:"apiAllowOrigins,omitempty" deprecated:"true"`
	APITrustedProxies IPNetworks `json:"apiTrustedProxies"`
	GB28181PortRange  string     `json:"gb28181PortRange"`

	// Metrics
	Metrics               bool       `json:"metrics"`
	MetricsAddress        string     `json:"metricsAddress"`
	MetricsEncryption     bool       `json:"metricsEncryption"`
	MetricsServerKey      string     `json:"metricsServerKey"`
	MetricsServerCert     string     `json:"metricsServerCert"`
	MetricsAllowOrigin    *string    `json:"metricsAllowOrigin,omitempty" deprecated:"true"`
	MetricsAllowOrigins   *[]string  `json:"metricsAllowOrigins,omitempty" deprecated:"true"`
	MetricsTrustedProxies IPNetworks `json:"metricsTrustedProxies"`

	// PPROF
	PPROF               bool       `json:"pprof"`
	PPROFAddress        string     `json:"pprofAddress"`
	PPROFEncryption     bool       `json:"pprofEncryption"`
	PPROFServerKey      string     `json:"pprofServerKey"`
	PPROFServerCert     string     `json:"pprofServerCert"`
	PPROFAllowOrigin    *string    `json:"pprofAllowOrigin,omitempty" deprecated:"true"`
	PPROFAllowOrigins   *[]string  `json:"pprofAllowOrigins,omitempty" deprecated:"true"`
	PPROFTrustedProxies IPNetworks `json:"pprofTrustedProxies"`

	// Playback
	Playback               bool       `json:"playback"`
	PlaybackAddress        string     `json:"playbackAddress"`
	PlaybackEncryption     bool       `json:"playbackEncryption"`
	PlaybackServerKey      string     `json:"playbackServerKey"`
	PlaybackServerCert     string     `json:"playbackServerCert"`
	PlaybackAllowOrigin    *string    `json:"playbackAllowOrigin,omitempty" deprecated:"true"`
	PlaybackAllowOrigins   []string   `json:"playbackAllowOrigins"`
	PlaybackTrustedProxies IPNetworks `json:"playbackTrustedProxies"`

	// RTSP server
	RTSP                  bool             `json:"rtsp"`
	RTSPDisable           *bool            `json:"rtspDisable,omitempty" deprecated:"true"`
	Protocols             *RTSPTransports  `json:"protocols,omitempty" deprecated:"true"`
	RTSPTransports        RTSPTransports   `json:"rtspTransports"`
	Encryption            *Encryption      `json:"encryption,omitempty" deprecated:"true"`
	RTSPEncryption        Encryption       `json:"rtspEncryption"`
	RTSPAddress           string           `json:"rtspAddress"`
	RTSPSAddress          string           `json:"rtspsAddress"`
	RTPAddress            string           `json:"rtpAddress"`
	RTCPAddress           string           `json:"rtcpAddress"`
	MulticastIPRange      string           `json:"multicastIPRange"`
	MulticastRTPPort      int              `json:"multicastRTPPort"`
	MulticastRTCPPort     int              `json:"multicastRTCPPort"`
	SRTPAddress           string           `json:"srtpAddress"`
	SRTCPAddress          string           `json:"srtcpAddress"`
	MulticastSRTPPort     int              `json:"multicastSRTPPort"`
	MulticastSRTCPPort    int              `json:"multicastSRTCPPort"`
	ServerKey             *string          `json:"serverKey,omitempty" deprecated:"true"`
	ServerCert            *string          `json:"serverCert,omitempty" deprecated:"true"`
	RTSPServerKey         string           `json:"rtspServerKey"`
	RTSPServerCert        string           `json:"rtspServerCert"`
	AuthMethods           *RTSPAuthMethods `json:"authMethods,omitempty" deprecated:"true"`
	RTSPAuthMethods       RTSPAuthMethods  `json:"rtspAuthMethods"`
	RTSPTrustedProxies    IPNetworks       `json:"rtspTrustedProxies"`
	RTSPUDPReadBufferSize *uint            `json:"rtspUDPReadBufferSize,omitempty" deprecated:"true"`

	// RTMP server
	RTMP               bool       `json:"rtmp"`
	RTMPDisable        *bool      `json:"rtmpDisable,omitempty" deprecated:"true"`
	RTMPEncryption     Encryption `json:"rtmpEncryption"`
	RTMPHEVCMode       string     `json:"rtmpHEVCMode"`
	RTMPAddress        string     `json:"rtmpAddress"`
	RTMPSAddress       string     `json:"rtmpsAddress"`
	RTMPServerKey      string     `json:"rtmpServerKey"`
	RTMPServerCert     string     `json:"rtmpServerCert"`
	RTMPTrustedProxies IPNetworks `json:"rtmpTrustedProxies"`

	// Unified HTTP live playback
	HTTPLive           bool   `json:"httpLive"`
	HTTPLiveAddress    string `json:"httpLiveAddress"`
	HTTPLiveEncryption bool   `json:"httpLiveEncryption"`
	HTTPLiveServerKey  string `json:"httpLiveServerKey"`
	HTTPLiveServerCert string `json:"httpLiveServerCert"`

	// HTTP-FLV server
	HTTPFLV               bool       `json:"httpFLV"`
	HTTPFLVHEVCMode       string     `json:"httpFLVHEVCMode"`
	HTTPFLVAddress        string     `json:"httpFLVAddress"`
	HTTPFLVEncryption     bool       `json:"httpFLVEncryption"`
	HTTPFLVServerKey      string     `json:"httpFLVServerKey"`
	HTTPFLVServerCert     string     `json:"httpFLVServerCert"`
	HTTPFLVAllowOrigins   []string   `json:"httpFLVAllowOrigins"`
	HTTPFLVTrustedProxies IPNetworks `json:"httpFLVTrustedProxies"`

	// HTTP-fMP4 server
	HTTPFMP4               bool       `json:"httpFMP4"`
	HTTPFMP4Address        string     `json:"httpFMP4Address"`
	HTTPFMP4Encryption     bool       `json:"httpFMP4Encryption"`
	HTTPFMP4ServerKey      string     `json:"httpFMP4ServerKey"`
	HTTPFMP4ServerCert     string     `json:"httpFMP4ServerCert"`
	HTTPFMP4AllowOrigins   []string   `json:"httpFMP4AllowOrigins"`
	HTTPFMP4TrustedProxies IPNetworks `json:"httpFMP4TrustedProxies"`

	// HLS server
	HLS                bool       `json:"hls"`
	HLSDisable         *bool      `json:"hlsDisable,omitempty" deprecated:"true"`
	HLSAddress         string     `json:"hlsAddress"`
	HLSEncryption      bool       `json:"hlsEncryption"`
	HLSServerKey       string     `json:"hlsServerKey"`
	HLSServerCert      string     `json:"hlsServerCert"`
	HLSAllowOrigin     *string    `json:"hlsAllowOrigin,omitempty" deprecated:"true"`
	HLSAllowOrigins    []string   `json:"hlsAllowOrigins"`
	HLSTrustedProxies  IPNetworks `json:"hlsTrustedProxies"`
	HLSAlwaysRemux     bool       `json:"hlsAlwaysRemux"`
	HLSVariant         HLSVariant `json:"hlsVariant"`
	HLSSegmentCount    int        `json:"hlsSegmentCount"`
	HLSSegmentDuration Duration   `json:"hlsSegmentDuration"`
	HLSPartDuration    Duration   `json:"hlsPartDuration"`
	HLSSegmentMaxSize  StringSize `json:"hlsSegmentMaxSize"`
	HLSDirectory       string     `json:"hlsDirectory"`
	HLSMuxerCloseAfter Duration   `json:"hlsMuxerCloseAfter"`
	HLSCDNSecret       string     `json:"hlsCDNSecret"`

	// WebRTC server
	WebRTC                             bool              `json:"webrtc"`
	WebRTCDisable                      *bool             `json:"webrtcDisable,omitempty" deprecated:"true"`
	WebRTCAddress                      string            `json:"webrtcAddress"`
	WebRTCEncryption                   bool              `json:"webrtcEncryption"`
	WebRTCServerKey                    string            `json:"webrtcServerKey"`
	WebRTCServerCert                   string            `json:"webrtcServerCert"`
	WebRTCAllowOrigin                  *string           `json:"webrtcAllowOrigin,omitempty" deprecated:"true"`
	WebRTCAllowOrigins                 []string          `json:"webrtcAllowOrigins"`
	WebRTCTrustedProxies               IPNetworks        `json:"webrtcTrustedProxies"`
	WebRTCLocalUDPAddress              string            `json:"webrtcLocalUDPAddress"`
	WebRTCLocalTCPAddress              string            `json:"webrtcLocalTCPAddress"`
	WebRTCIPsFromInterfaces            bool              `json:"webrtcIPsFromInterfaces"`
	WebRTCIPsFromInterfacesList        []string          `json:"webrtcIPsFromInterfacesList"`
	WebRTCIPsFromInterfacesExcludeList []string          `json:"webrtcIPsFromInterfacesExcludeList"`
	WebRTCAdditionalHosts              []string          `json:"webrtcAdditionalHosts"`
	WebRTCICEServers2                  []WebRTCICEServer `json:"webrtcICEServers2"`
	WebRTCSTUNGatherTimeout            Duration          `json:"webrtcSTUNGatherTimeout"`
	WebRTCHandshakeTimeout             Duration          `json:"webrtcHandshakeTimeout"`
	WebRTCTrackGatherTimeout           Duration          `json:"webrtcTrackGatherTimeout"`
	WebRTCICEUDPMuxAddress             *string           `json:"webrtcICEUDPMuxAddress,omitempty" deprecated:"true"`
	WebRTCICETCPMuxAddress             *string           `json:"webrtcICETCPMuxAddress,omitempty" deprecated:"true"`
	WebRTCICEHostNAT1To1IPs            *[]string         `json:"webrtcICEHostNAT1To1IPs,omitempty" deprecated:"true"`
	WebRTCICEServers                   *[]string         `json:"webrtcICEServers,omitempty" deprecated:"true"`
	WebRTCICEServers2Computed          []WebRTCICEServer `json:"-"` // filled by Validate()

	// SRT server
	SRT           bool     `json:"srt"`
	SRTAddress    string   `json:"srtAddress"`
	SRTMinLatency Duration `json:"srtMinLatency"`
	SRTLossMaxTTL uint     `json:"srtLossMaxTTL"`

	// MoQ server
	MoQ               bool       `json:"moq"`
	MoQHTTP2Address   string     `json:"moqHTTP2Address"`
	MoQHTTP3Address   string     `json:"moqHTTP3Address"`
	MoQQUICAddress    string     `json:"moqQUICAddress"`
	MoQServerKey      string     `json:"moqServerKey"`
	MoQServerCert     string     `json:"moqServerCert"`
	MoQAllowOrigins   []string   `json:"moqAllowOrigins"`
	MoQTrustedProxies IPNetworks `json:"moqTrustedProxies"`
	MoQHTTPS2Address  *string    `json:"moqHTTPS2Address,omitempty" deprecated:"true"`
	MoQHTTPS3Address  *string    `json:"moqHTTPS3Address,omitempty" deprecated:"true"`

	// Record (deprecated)
	Record                *bool         `json:"record,omitempty" deprecated:"true"`
	RecordPath            *string       `json:"recordPath,omitempty" deprecated:"true"`
	RecordFormat          *RecordFormat `json:"recordFormat,omitempty" deprecated:"true"`
	RecordPartDuration    *Duration     `json:"recordPartDuration,omitempty" deprecated:"true"`
	RecordSegmentDuration *Duration     `json:"recordSegmentDuration,omitempty" deprecated:"true"`
	RecordDeleteAfter     *Duration     `json:"recordDeleteAfter,omitempty" deprecated:"true"`

	// Path defaults
	PathDefaults Path `json:"pathDefaults"`

	// Paths
	OptionalPaths map[string]*OptionalPath `json:"paths"`
	Paths         map[string]*Path         `json:"-"` // filled by Validate()

	HasDeprecatedCredentials bool `json:"-"` // filled by Validate()
}

func (conf *Conf) setDefaults() {
	// General
	conf.LogLevel = LogLevel(logger.Info)
	conf.LogDestinations = LogDestinations{LogDestination(logger.DestinationStdout)}
	conf.LogStructured = false
	conf.LogFile = "mediamtx.log"
	conf.SysLogPrefix = "mediamtx"
	conf.ReadTimeout = 10 * Duration(time.Second)
	conf.WriteTimeout = 10 * Duration(time.Second)
	conf.WriteQueueSize = 512
	conf.UDPMaxPayloadSize = 1452

	// Authentication
	conf.AuthMethod = AuthMethodInternal
	conf.AuthInternalUsers = deepClone(reflect.ValueOf(defaultAuthInternalUsers)).Interface().([]AuthInternalUser)
	conf.AuthJWTClaimKey = "mediamtx_permissions"

	// Dashboard
	conf.DashboardAddress = "127.0.0.1:8088"
	conf.DashboardServerKey = "server.key"
	conf.DashboardServerCert = "server.crt"
	conf.DashboardConfigBackup = true

	// Web UI
	conf.UIAddress = ":8050"
	conf.UIServerKey = "auto.key"
	conf.UIServerCert = "auto.crt"
	conf.UILiveProtocol = "webrtc"
	conf.UIAllStreamsRows = 2
	conf.UIAllStreamsCols = 2

	// Control API
	conf.APIAddress = ":9997"
	conf.APIServerKey = "server.key"
	conf.APIServerCert = "server.crt"

	// Metrics
	conf.MetricsAddress = ":9998"
	conf.MetricsServerKey = "server.key"
	conf.MetricsServerCert = "server.crt"

	// PPROF
	conf.PPROFAddress = ":9999"
	conf.PPROFServerKey = "server.key"
	conf.PPROFServerCert = "server.crt"

	// Playback server
	conf.PlaybackAddress = ":9996"
	conf.PlaybackServerKey = "server.key"
	conf.PlaybackServerCert = "server.crt"
	conf.PlaybackAllowOrigins = []string{"*"}

	// RTSP server
	conf.RTSP = true
	conf.RTSPEncryption = EncryptionNo
	conf.RTSPTransports = RTSPTransports{
		gortsplib.ProtocolUDP:          {},
		gortsplib.ProtocolUDPMulticast: {},
		gortsplib.ProtocolTCP:          {},
	}
	conf.RTSPAddress = ":8554"
	conf.RTSPSAddress = ":8322"
	conf.RTPAddress = ":8000"
	conf.RTCPAddress = ":8001"
	conf.MulticastIPRange = "224.1.0.0/16"
	conf.MulticastRTPPort = 8002
	conf.MulticastRTCPPort = 8003
	conf.SRTPAddress = ":8004"
	conf.SRTCPAddress = ":8005"
	conf.MulticastSRTPPort = 8006
	conf.MulticastSRTCPPort = 8007
	conf.RTSPServerKey = "server.key"
	conf.RTSPServerCert = "server.crt"
	conf.RTSPAuthMethods = RTSPAuthMethods{RTSPAuthMethod(auth.MethodBasic)}

	// RTMP server
	conf.RTMP = true
	conf.RTMPEncryption = EncryptionNo
	conf.RTMPHEVCMode = "auto"
	conf.RTMPAddress = ":1935"
	conf.RTMPSAddress = ":1936"
	conf.RTMPServerKey = "server.key"
	conf.RTMPServerCert = "server.crt"

	// Unified HTTP live playback
	conf.HTTPLiveAddress = "127.0.0.1:8082"
	conf.HTTPLiveServerKey = "server.key"
	conf.HTTPLiveServerCert = "server.crt"

	// HTTP-FLV server
	conf.HTTPFLVHEVCMode = "legacy"
	conf.HTTPFLVAddress = ":8080"
	conf.HTTPFLVServerKey = "server.key"
	conf.HTTPFLVServerCert = "server.crt"
	conf.HTTPFLVAllowOrigins = []string{"*"}

	// HTTP-fMP4 server
	conf.HTTPFMP4Address = ":8081"
	conf.HTTPFMP4ServerKey = "server.key"
	conf.HTTPFMP4ServerCert = "server.crt"
	conf.HTTPFMP4AllowOrigins = []string{"*"}

	// HLS
	conf.HLS = true
	conf.HLSAddress = ":8888"
	conf.HLSServerKey = "server.key"
	conf.HLSServerCert = "server.crt"
	conf.HLSAllowOrigins = []string{"*"}
	conf.HLSVariant = HLSVariant(gohlslib.MuxerVariantLowLatency)
	conf.HLSSegmentCount = 7
	conf.HLSSegmentDuration = 1 * Duration(time.Second)
	conf.HLSPartDuration = 200 * Duration(time.Millisecond)
	conf.HLSSegmentMaxSize = 50 * 1024 * 1024
	conf.HLSMuxerCloseAfter = 60 * Duration(time.Second)

	// WebRTC server
	conf.WebRTC = true
	conf.WebRTCAddress = ":8889"
	conf.WebRTCServerKey = "server.key"
	conf.WebRTCServerCert = "server.crt"
	conf.WebRTCAllowOrigins = []string{"*"}
	conf.WebRTCLocalUDPAddress = ":8189"
	conf.WebRTCIPsFromInterfaces = true
	conf.WebRTCSTUNGatherTimeout = 5 * Duration(time.Second)
	conf.WebRTCHandshakeTimeout = 10 * Duration(time.Second)
	conf.WebRTCTrackGatherTimeout = 2 * Duration(time.Second)

	// SRT server
	conf.SRT = true
	conf.SRTAddress = ":8890"
	conf.SRTMinLatency = 120 * Duration(time.Millisecond)

	// MoQ server
	conf.MoQ = true
	conf.MoQHTTP2Address = ":8892"
	conf.MoQHTTP3Address = ":8892"
	conf.MoQQUICAddress = ":8893"
	conf.MoQServerKey = "auto.key"
	conf.MoQServerCert = "auto.crt"
	conf.MoQAllowOrigins = []string{"*"}

	conf.PathDefaults.setDefaults()
}

// Load loads a Conf.
func Load(fpath string, defaultConfPaths []string, l logger.Writer) (*Conf, string, error) {
	conf := &Conf{}

	conf.setDefaults()

	fpath, err := conf.loadFromFile(fpath, defaultConfPaths)
	if err != nil {
		return nil, "", err
	}

	if err := conf.finalize(l); err != nil {
		return nil, "", err
	}
	return conf, fpath, nil
}

// LoadBytes validates a plaintext draft with the same defaults and overrides as Load.
func LoadBytes(data []byte, l logger.Writer) (*Conf, error) {
	c := &Conf{}
	c.setDefaults()
	if err := yamlwrapper.Unmarshal(data, c); err != nil {
		return nil, err
	}
	if err := c.finalize(l); err != nil {
		return nil, err
	}
	return c, nil
}

func (conf *Conf) finalize(l logger.Writer) error {
	err := env.Load("RTSP", conf) // legacy prefix
	if err != nil {
		return err
	}

	err = env.Load("MTX", conf)
	if err != nil {
		return err
	}

	// disallow nil slices for ease of use and compatibility
	setAllNilSlicesToEmptyRecursive(reflect.ValueOf(conf))

	return conf.validate(l)
}

func (conf *Conf) loadFromFile(fpath string, defaultConfPaths []string) (string, error) {
	if fpath == "" {
		fpath = firstThatExists(defaultConfPaths)

		// when the configuration file is not explicitly set,
		// it is optional.
		if fpath == "" {
			return "", nil
		}
	}

	byts, err := os.ReadFile(fpath)
	if err != nil {
		return "", err
	}

	if key, ok := os.LookupEnv("RTSP_CONFKEY"); ok { // legacy format
		byts, err = decrypt.Decrypt(key, byts)
		if err != nil {
			return "", err
		}
	}

	if key, ok := os.LookupEnv("MTX_CONFKEY"); ok {
		byts, err = decrypt.Decrypt(key, byts)
		if err != nil {
			return "", err
		}
	}

	err = yamlwrapper.Unmarshal(byts, conf)
	if err != nil {
		return "", err
	}

	return fpath, nil
}

// Clone clones the configuration.
func (conf Conf) Clone() *Conf {
	cloned := deepClone(reflect.ValueOf(conf)).Interface().(Conf)
	return &cloned
}

// validate checks the configuration for errors, converts deprecated fields into new ones, fills computed fields.
func (conf *Conf) validate(l logger.Writer) error {
	// Groups are the ones of mediamtx.yml, in that order,
	// except for groups that depend on other ones.

	if l == nil {
		l = &nilLogger{}
	}

	// General (deprecated params)

	if conf.ReadBufferCount != nil {
		l.Log(logger.Warn, "parameter 'readBufferCount' is deprecated and has been replaced with 'writeQueueSize'")
		conf.WriteQueueSize = *conf.ReadBufferCount
	}

	// General

	if conf.ReadTimeout <= 0 {
		return fmt.Errorf("'readTimeout' must be greater than zero")
	}

	if conf.WriteTimeout <= 0 {
		return fmt.Errorf("'writeTimeout' must be greater than zero")
	}

	if conf.WriteQueueSize <= 0 {
		return fmt.Errorf("'writeQueueSize' must be greater than zero")
	}

	if (conf.WriteQueueSize & (conf.WriteQueueSize - 1)) != 0 {
		return fmt.Errorf("'writeQueueSize' must be a power of two")
	}

	if conf.UDPMaxPayloadSize > 1472 {
		return fmt.Errorf("'udpMaxPayloadSize' must be less than 1472")
	}

	// Authentication (deprecated params)

	if conf.ExternalAuthenticationURL != nil {
		l.Log(logger.Warn, "parameter 'externalAuthenticationURL' is deprecated "+
			"and has been replaced with 'authMethod' and 'authHTTPAddress'")
		conf.AuthMethod = AuthMethodHTTP
		conf.AuthHTTPAddress = *conf.ExternalAuthenticationURL
	}

	if anyPathHasDeprecatedCredentials(conf.PathDefaults, conf.OptionalPaths) {
		if !reflect.DeepEqual(conf.AuthInternalUsers, defaultAuthInternalUsers) {
			return fmt.Errorf("authInternalUsers and legacy credentials " +
				"(publishUser, publishPass, publishIPs, readUser, readPass, readIPs) cannot be used together")
		}

		notice := "These have been replaced by 'authInternalUsers'"
		if conf.AuthMethod != AuthMethodInternal {
			notice = "These are ignored with 'authMethod: " + string(conf.AuthMethod) + "'"
		}
		l.Log(logger.Warn, "you are using one or more authentication-related deprecated parameters "+
			"(publishUser, publishPass, publishIPs, readUser, readPass, readIPs). %s", notice)

		conf.HasDeprecatedCredentials = true
	} else {
		conf.HasDeprecatedCredentials = false
	}

	if conf.Dashboard && conf.DashboardAddress == "" {
		return fmt.Errorf("'dashboardAddress' must be set when dashboard is enabled")
	}

	// Web UI

	if conf.UI {
		if !conf.API || !conf.PPROF || !conf.Playback {
			return fmt.Errorf("'ui' requires 'api', 'pprof' and 'playback' to be enabled")
		}
		if conf.UIAddress == "" {
			return fmt.Errorf("'uiAddress' must be set when UI is enabled")
		}
		_, rawPort, err := net.SplitHostPort(conf.UIAddress)
		port, portErr := strconv.ParseUint(rawPort, 10, 16)
		if err != nil || portErr != nil || port == 0 {
			return fmt.Errorf("'uiAddress' must contain a fixed port")
		}
	}

	if conf.UIAllStreamsRows < 1 || conf.UIAllStreamsRows > uiMaxGridDimension {
		return fmt.Errorf("uiAllStreamsRows must be between 1 and %d", uiMaxGridDimension)
	}
	if conf.UIAllStreamsCols < 1 || conf.UIAllStreamsCols > uiMaxGridDimension {
		return fmt.Errorf("uiAllStreamsCols must be between 1 and %d", uiMaxGridDimension)
	}

	uiViewNames := make(map[string]struct{}, len(conf.UIViews))
	for _, view := range conf.UIViews {
		if strings.TrimSpace(view.Name) == "" {
			return fmt.Errorf("uiViews: view name is empty")
		}
		if !reUIViewName.MatchString(view.Name) {
			return fmt.Errorf("uiViews: invalid view name %q: only letters, combining marks, numbers, "+
				"spaces, hyphens and underscores are allowed", view.Name)
		}
		if view.Name == "all" {
			return fmt.Errorf("uiViews: view name 'all' is reserved")
		}
		if _, ok := uiViewNames[view.Name]; ok {
			return fmt.Errorf("uiViews: duplicate view name '%s'", view.Name)
		}
		rows := *cmp.Or(view.Rows, new(2))
		cols := *cmp.Or(view.Cols, new(2))
		if rows < 1 || rows > uiMaxGridDimension {
			return fmt.Errorf("uiViews: rows for view '%s' must be between 1 and %d", view.Name, uiMaxGridDimension)
		}
		if cols < 1 || cols > uiMaxGridDimension {
			return fmt.Errorf("uiViews: cols for view '%s' must be between 1 and %d", view.Name, uiMaxGridDimension)
		}
		for _, path := range view.Paths {
			if path.Name == "" {
				return fmt.Errorf("uiViews: path name is empty in view '%s'", view.Name)
			}
			tileRows := *cmp.Or(path.Rows, new(1))
			tileCols := *cmp.Or(path.Cols, new(1))
			if tileRows < 1 || tileRows > rows {
				return fmt.Errorf("uiViews: rows for path '%s' in view '%s' must be between 1 and %d",
					path.Name, view.Name, rows)
			}
			if tileCols < 1 || tileCols > cols {
				return fmt.Errorf("uiViews: cols for path '%s' in view '%s' must be between 1 and %d",
					path.Name, view.Name, cols)
			}
		}
		uiViewNames[view.Name] = struct{}{}
	}

	// Control API (deprecated params)

	if conf.APIAllowOrigins != nil && len(*conf.APIAllowOrigins) != 0 {
		l.Log(logger.Warn, "parameter 'apiAllowOrigins' is deprecated and will be removed in a future release")
	}

	if conf.APIAllowOrigin != nil {
		l.Log(logger.Warn, "parameter 'apiAllowOrigin' is deprecated and will be removed in a future release")
		conf.APIAllowOrigins = &[]string{*conf.APIAllowOrigin}
	}

	// Control API

	if _, _, err := conf.GB28181Ports(); err != nil {
		return err
	}
	if conf.API {
		if conf.APIAddress == "" {
			return fmt.Errorf("'apiAddress' must be set when API is enabled")
		}
	}

	// Metrics server (deprecated params)

	if conf.MetricsAllowOrigins != nil && len(*conf.MetricsAllowOrigins) != 0 {
		l.Log(logger.Warn, "parameter 'metricsAllowOrigins' is deprecated and will be removed in a future release")
	}

	if conf.MetricsAllowOrigin != nil {
		l.Log(logger.Warn, "parameter 'metricsAllowOrigin' is deprecated and will be removed in a future release")
		conf.MetricsAllowOrigins = &[]string{*conf.MetricsAllowOrigin}
	}

	// Metrics server

	if conf.Metrics {
		if conf.MetricsAddress == "" {
			return fmt.Errorf("'metricsAddress' must be set when metrics are enabled")
		}
	}

	// PPROF server (deprecated params)

	if conf.PPROFAllowOrigins != nil && len(*conf.PPROFAllowOrigins) != 0 {
		l.Log(logger.Warn, "parameter 'pprofAllowOrigins' is deprecated and will be removed in a future release")
	}

	if conf.PPROFAllowOrigin != nil {
		l.Log(logger.Warn, "parameter 'pprofAllowOrigin' is deprecated and will be removed in a future release")
		conf.PPROFAllowOrigins = &[]string{*conf.PPROFAllowOrigin}
	}

	// PPROF server

	if conf.PPROF {
		if conf.PPROFAddress == "" {
			return fmt.Errorf("'pprofAddress' must be set when pprof is enabled")
		}
	}

	// Playback server (deprecated params)

	if conf.PlaybackAllowOrigin != nil {
		l.Log(logger.Warn, "parameter 'playbackAllowOrigin' is deprecated and has been replaced with 'playbackAllowOrigins'")
		conf.PlaybackAllowOrigins = []string{*conf.PlaybackAllowOrigin}
	}

	// Playback server

	if conf.Playback {
		if conf.PlaybackAddress == "" {
			return fmt.Errorf("'playbackAddress' must be set when playback is enabled")
		}
	}

	// RTSP server (deprecated params)

	if conf.RTSPDisable != nil {
		l.Log(logger.Warn, "parameter 'rtspDisabled' is deprecated and has been replaced with 'rtsp'")
		conf.RTSP = !*conf.RTSPDisable
	}

	if conf.Protocols != nil {
		l.Log(logger.Warn, "parameter 'protocols' is deprecated and has been replaced with 'rtspTransports'")
		conf.RTSPTransports = *conf.Protocols
	}

	if conf.Encryption != nil {
		l.Log(logger.Warn, "parameter 'encryption' is deprecated and has been replaced with 'rtspEncryption'")
		conf.RTSPEncryption = *conf.Encryption
	}

	if conf.AuthMethods != nil {
		l.Log(logger.Warn, "parameter 'authMethods' is deprecated and has been replaced with 'rtspAuthMethods'")
		conf.RTSPAuthMethods = *conf.AuthMethods
	}

	if conf.ServerCert != nil {
		l.Log(logger.Warn, "parameter 'serverCert' is deprecated and has been replaced with 'rtspServerCert'")
		conf.RTSPServerCert = *conf.ServerCert
	}

	if conf.ServerKey != nil {
		l.Log(logger.Warn, "parameter 'serverKey' is deprecated and has been replaced with 'rtspServerKey'")
		conf.RTSPServerKey = *conf.ServerKey
	}

	// RTMP server (deprecated params)

	if conf.RTMPDisable != nil {
		l.Log(logger.Warn, "parameter 'rtmpDisabled' is deprecated and has been replaced with 'rtmp'")
		conf.RTMP = !*conf.RTMPDisable
	}

	// RTMP server

	if conf.RTMPHEVCMode != "auto" && conf.RTMPHEVCMode != "legacy" && conf.RTMPHEVCMode != "enhanced" {
		return fmt.Errorf("'rtmpHEVCMode' must be auto, legacy or enhanced")
	}
	if conf.RTMP {
		if conf.RTMPAddress == "" {
			return fmt.Errorf("'rtmpAddress' must be set when RTMP is enabled")
		}
	}

	// Unified HTTP live playback
	if conf.HTTPLive && conf.HTTPLiveAddress == "" {
		return fmt.Errorf("'httpLiveAddress' must be set when httpLive is enabled")
	}

	// HTTP-FLV server
	if conf.HTTPFLVHEVCMode != "legacy" && conf.HTTPFLVHEVCMode != "enhanced" {
		return fmt.Errorf("'httpFLVHEVCMode' must be legacy or enhanced")
	}
	if conf.HTTPFLV && conf.HTTPFLVAddress == "" {
		return fmt.Errorf("'httpFLVAddress' must be set when HTTP-FLV is enabled")
	}

	// HTTP-fMP4 server
	if conf.HTTPFMP4 && conf.HTTPFMP4Address == "" {
		return fmt.Errorf("'httpFMP4Address' must be set when HTTP-fMP4 is enabled")
	}

	// HLS server (deprecated params)

	if conf.HLSDisable != nil {
		l.Log(logger.Warn, "parameter 'hlsDisable' is deprecated and has been replaced with 'hls'")
		conf.HLS = !*conf.HLSDisable
	}

	if conf.HLSAllowOrigin != nil {
		l.Log(logger.Warn, "parameter 'hlsAllowOrigin' is deprecated and has been replaced with 'hlsAllowOrigins'")
		conf.HLSAllowOrigins = []string{*conf.HLSAllowOrigin}
	}

	// HLS server

	if conf.HLS {
		if conf.HLSAddress == "" {
			return fmt.Errorf("'hlsAddress' must be set when HLS is enabled")
		}

		// gohlslib enforces these minimums when the muxer is started:
		// https://github.com/bluenviron/gohlslib/blob/0df41de8f33f2e1f2231e4c4bec9a9331bc6449b/muxer.go#L316-L326
		switch conf.HLSVariant {
		case HLSVariant(gohlslib.MuxerVariantLowLatency):
			if conf.HLSSegmentCount < 7 {
				return fmt.Errorf("'hlsSegmentCount' must be at least 7 when 'hlsVariant' is 'lowLatency'")
			}

		default:
			if conf.HLSSegmentCount < 3 {
				return fmt.Errorf("'hlsSegmentCount' must be at least 3")
			}
		}
	}

	if err := checkNotRedacted(conf.HLSCDNSecret); err != nil {
		return fmt.Errorf("'hlsCDNSecret' %w", err)
	}

	if conf.HLSCDNSecret != "" {
		if !rePlainCredential.MatchString(conf.HLSCDNSecret) {
			return fmt.Errorf("'hlsCDNSecret' contains unsupported characters. Supported are: %s", plainCredentialSupportedChars)
		}
	}

	// WebRTC server (deprecated params)

	if conf.WebRTCDisable != nil {
		l.Log(logger.Warn, "parameter 'webrtcDisable' is deprecated and has been replaced with 'webrtc'")
		conf.WebRTC = !*conf.WebRTCDisable
	}

	if conf.WebRTCICEUDPMuxAddress != nil {
		l.Log(logger.Warn, "parameter 'webrtcICEUDPMuxAdderss' is deprecated "+
			"and has been replaced with 'webrtcLocalUDPAddress'")
		conf.WebRTCLocalUDPAddress = *conf.WebRTCICEUDPMuxAddress
	}

	if conf.WebRTCICETCPMuxAddress != nil {
		l.Log(logger.Warn, "parameter 'webrtcICETCPMuxAddress' is deprecated "+
			"and has been replaced with 'webrtcLocalTCPAddress'")
		conf.WebRTCLocalTCPAddress = *conf.WebRTCICETCPMuxAddress
	}

	if conf.WebRTCICEHostNAT1To1IPs != nil {
		l.Log(logger.Warn, "parameter 'webrtcICEHostNAT1To1IPs' is deprecated "+
			"and has been replaced with 'webrtcAdditionalHosts'")
		conf.WebRTCAdditionalHosts = *conf.WebRTCICEHostNAT1To1IPs
	}

	if conf.WebRTCICEServers != nil {
		if len(conf.WebRTCICEServers2) != 0 {
			return fmt.Errorf("'webrtcICEServers' cannot be used together with 'webrtcICEServers2'")
		}

		l.Log(logger.Warn, "parameter 'webrtcICEServers' is deprecated "+
			"and has been replaced with 'webrtcICEServers2'")

		conf.WebRTCICEServers2Computed = make([]WebRTCICEServer, 0)

		for _, server := range *conf.WebRTCICEServers {
			// old format: scheme:username:password:hostport; SplitN avoids splitting IPv6 colons
			parts := strings.SplitN(server, ":", 4)
			if len(parts) == 4 {
				conf.WebRTCICEServers2Computed = append(conf.WebRTCICEServers2Computed, WebRTCICEServer{
					URL:      parts[0] + ":" + parts[3],
					Username: parts[1],
					Password: parts[2],
				})
			} else {
				conf.WebRTCICEServers2Computed = append(conf.WebRTCICEServers2Computed, WebRTCICEServer{
					URL: server,
				})
			}
		}
	} else {
		conf.WebRTCICEServers2Computed = conf.WebRTCICEServers2
	}

	if conf.WebRTCAllowOrigin != nil {
		l.Log(logger.Warn, "parameter 'webrtcAllowOrigin' is deprecated and has been replaced with 'webrtcAllowOrigins'")
		conf.WebRTCAllowOrigins = []string{*conf.WebRTCAllowOrigin}
	}

	// WebRTC server

	for _, server := range conf.WebRTCICEServers2Computed {
		if err := checkNotRedacted(server.Username); err != nil {
			return fmt.Errorf("'webrtcICEServers2 username' %w", err)
		}

		if err := checkNotRedacted(server.Password); err != nil {
			return fmt.Errorf("'webrtcICEServers2 password' %w", err)
		}
	}

	if conf.WebRTC {
		if conf.WebRTCAddress == "" {
			return fmt.Errorf("'webrtcAddress' must be set when WebRTC is enabled")
		}

		for _, server := range conf.WebRTCICEServers2Computed {
			if !strings.HasPrefix(server.URL, "stun:") &&
				!strings.HasPrefix(server.URL, "turn:") &&
				!strings.HasPrefix(server.URL, "turns:") {
				return fmt.Errorf("invalid ICE server: '%s'", server.URL)
			}
		}

		if conf.WebRTCLocalUDPAddress == "" &&
			conf.WebRTCLocalTCPAddress == "" &&
			len(conf.WebRTCICEServers2Computed) == 0 {
			return fmt.Errorf("at least one between 'webrtcLocalUDPAddress'," +
				" 'webrtcLocalTCPAddress' or 'webrtcICEServers2' must be filled")
		}

		if conf.WebRTCLocalUDPAddress != "" || conf.WebRTCLocalTCPAddress != "" {
			if !conf.WebRTCIPsFromInterfaces && len(conf.WebRTCAdditionalHosts) == 0 {
				return fmt.Errorf("at least one between 'webrtcIPsFromInterfaces' or 'webrtcAdditionalHosts' must be filled")
			}
		}
	}

	// SRT server

	if conf.SRTMinLatency < 0 || conf.SRTMinLatency > Duration(65535*time.Millisecond) {
		return fmt.Errorf("'srtMinLatency' must be between 0 and 65535ms")
	}

	if uint64(conf.SRTLossMaxTTL) > math.MaxUint32 {
		return fmt.Errorf("'srtLossMaxTTL' must be between 0 and 4294967295")
	}

	// MoQ server (deprecated params)

	if conf.MoQHTTPS2Address != nil {
		l.Log(logger.Warn, "parameter 'moqHTTPS2Address' is deprecated "+
			"and has been replaced with 'moqHTTP2Address'")
		conf.MoQHTTP2Address = *conf.MoQHTTPS2Address
	}

	if conf.MoQHTTPS3Address != nil {
		l.Log(logger.Warn, "parameter 'moqHTTPS3Address' is deprecated "+
			"and has been replaced with 'moqHTTP3Address'")
		conf.MoQHTTP3Address = *conf.MoQHTTPS3Address
	}

	// MoQ server

	if conf.MoQ && conf.MoQQUICAddress == "" {
		return fmt.Errorf("'moqQUICAddress' must be set when MoQ is enabled")
	}

	// Web UI live protocol

	var uiLiveProtocolEnabled bool
	switch conf.UILiveProtocol {
	case "moq":
		uiLiveProtocolEnabled = conf.MoQ
	case "hls":
		uiLiveProtocolEnabled = conf.HLS
	case "webrtc":
		uiLiveProtocolEnabled = conf.WebRTC
	default:
		return fmt.Errorf("invalid uiLiveProtocol: '%s'", conf.UILiveProtocol)
	}
	if conf.UI && !uiLiveProtocolEnabled {
		return fmt.Errorf("'uiLiveProtocol' requires '%s' to be enabled", conf.UILiveProtocol)
	}

	// Record (deprecated)

	if conf.Record != nil {
		l.Log(logger.Warn, "parameter 'record' is deprecated "+
			"and has been replaced with 'pathDefaults.record'")
		conf.PathDefaults.Record = *conf.Record
	}

	if conf.RecordPath != nil {
		l.Log(logger.Warn, "parameter 'recordPath' is deprecated "+
			"and has been replaced with 'pathDefaults.recordPath'")
		conf.PathDefaults.RecordPath = *conf.RecordPath
	}

	if conf.RecordFormat != nil {
		l.Log(logger.Warn, "parameter 'recordFormat' is deprecated "+
			"and has been replaced with 'pathDefaults.recordFormat'")
		conf.PathDefaults.RecordFormat = *conf.RecordFormat
	}

	if conf.RecordPartDuration != nil {
		l.Log(logger.Warn, "parameter 'recordPartDuration' is deprecated "+
			"and has been replaced with 'pathDefaults.recordPartDuration'")
		conf.PathDefaults.RecordPartDuration = *conf.RecordPartDuration
	}

	if conf.RecordSegmentDuration != nil {
		l.Log(logger.Warn, "parameter 'recordSegmentDuration' is deprecated "+
			"and has been replaced with 'pathDefaults.recordSegmentDuration'")
		conf.PathDefaults.RecordSegmentDuration = *conf.RecordSegmentDuration
	}

	if conf.RecordDeleteAfter != nil {
		l.Log(logger.Warn, "parameter 'recordDeleteAfter' is deprecated "+
			"and has been replaced with 'pathDefaults.recordDeleteAfter'")
		conf.PathDefaults.RecordDeleteAfter = *conf.RecordDeleteAfter
	}

	// paths

	conf.PathDefaults.logDeprecations(l)
	if err := conf.PathDefaults.validateDefaults(conf); err != nil {
		return fmt.Errorf("pathDefaults: %w", err)
	}

	hasAllOthers := false
	for name := range conf.OptionalPaths {
		if name == "all" || name == "all_others" || name == "~^.*$" {
			if hasAllOthers {
				return fmt.Errorf("all_others, all and '~^.*$' are aliases")
			}
			hasAllOthers = true
		}
	}

	conf.Paths = make(map[string]*Path)
	pathNames := sortedKeys(conf.OptionalPaths)

	for _, name := range pathNames {
		optional := conf.OptionalPaths[name]
		if optional == nil {
			optional = &OptionalPath{
				Values: newOptionalPathValues(),
			}
			conf.OptionalPaths[name] = optional
		}

		pconf := newPath(&conf.PathDefaults, optional, l)
		conf.Paths[name] = pconf
	}

	digest := rtspDigestEnabled(conf)
	gbRoutes := make(map[gb28181.ListenerKey]map[uint32]string)

	for _, name := range pathNames {
		path := conf.Paths[name]
		if err := path.validate(conf, name, digest, l); err != nil {
			return err
		}
		if path.GB28181Multiplex && path.Regexp == nil &&
			(strings.HasPrefix(path.Source, "udp+gb28181://") || strings.HasPrefix(path.Source, "tcp+gb28181://")) {
			u, err := gb28181.ParseURL(path.Source)
			if err != nil {
				return err
			}
			key := u.ListenerKey()
			if gbRoutes[key] == nil {
				gbRoutes[key] = make(map[uint32]string)
			}
			if prev, exists := gbRoutes[key][*u.SSRC]; exists {
				return fmt.Errorf("duplicate GB28181 SSRC %d on %s in paths '%s' and '%s'", *u.SSRC, u.Address, prev, name)
			}
			gbRoutes[key][*u.SSRC] = name
		}
	}

	// Authentication

	for _, u := range conf.AuthInternalUsers {
		if err := checkNotRedacted(string(u.Pass)); err != nil {
			return fmt.Errorf("'pass' %w", err)
		}
	}

	if conf.AuthMethod == AuthMethodInternal && !conf.HasDeprecatedCredentials {
		for _, u := range conf.AuthInternalUsers {
			if err := validateInternalAuthCredentials(u.User, u.Pass, digest); err != nil {
				return err
			}
		}
	}

	if err := checkURLNotRedacted(conf.AuthHTTPAddress); err != nil {
		return fmt.Errorf("'authHTTPAddress' %w", err)
	}

	if err := checkURLNotRedacted(conf.AuthJWTJWKS); err != nil {
		return fmt.Errorf("'authJWTJWKS' %w", err)
	}

	switch conf.AuthMethod {
	case AuthMethodHTTP:
		if conf.AuthHTTPAddress == "" {
			return fmt.Errorf("'authHTTPAddress' is empty")
		}

		if _, err := httpp.ParseURL(conf.AuthHTTPAddress); err != nil {
			return fmt.Errorf("'externalAuthenticationURL' must be a HTTP URL")
		}

	case AuthMethodJWT:
		if conf.AuthJWTJWKS == "" {
			return fmt.Errorf("'authJWTJWKS' is empty")
		}

		if _, err := httpp.ParseURL(conf.AuthJWTJWKS); err != nil {
			return fmt.Errorf("'authJWTJWKS' must be a HTTP URL")
		}

		if conf.AuthJWTClaimKey == "" {
			return fmt.Errorf("'authJWTClaimKey' is empty")
		}
	}

	if conf.AuthHTTPExclude != nil {
		l.Log(logger.Warn, "parameter 'authHTTPExclude' is deprecated and will be removed in a future release")
	}

	if conf.AuthJWTExclude != nil {
		l.Log(logger.Warn, "parameter 'authJWTExclude' is deprecated and will be removed in a future release")
	}

	if conf.AuthJWTInHTTPQuery != nil {
		l.Log(logger.Warn, "parameter 'authJWTInHTTPQuery' is deprecated and will be removed in a future release")
	}

	// RTSP server

	if conf.RTSP {
		if conf.RTSPEncryption == EncryptionNo || conf.RTSPEncryption == EncryptionOptional {
			if conf.RTSPAddress == "" {
				return fmt.Errorf("'rtspAddress' must be set when RTSP is enabled and RTSP encryption is 'no' or 'optional'")
			}

			if _, ok := conf.RTSPTransports[gortsplib.ProtocolUDP]; ok {
				if conf.RTPAddress == "" {
					return fmt.Errorf("'rtpAddress' must be set when UDP is enabled and RTSP encryption is 'no' or 'optional'")
				}
				if conf.RTCPAddress == "" {
					return fmt.Errorf("'rtcpAddress' must be set when UDP is enabled and RTSP encryption is 'no' or 'optional'")
				}
			}

			if _, ok := conf.RTSPTransports[gortsplib.ProtocolUDPMulticast]; ok {
				if conf.MulticastIPRange == "" {
					return fmt.Errorf("'multicastIPRange' must be set when UDP multicast is enabled" +
						" and RTSP encryption is 'no' or 'optional'")
				}
				if conf.MulticastRTPPort == 0 {
					return fmt.Errorf("'multicastRTPPort' must be set when UDP multicast is enabled" +
						" and RTSP encryption is 'no' or 'optional'")
				}
				if conf.MulticastRTCPPort == 0 {
					return fmt.Errorf("'multicastRTCPPort' must be set when UDP multicast is enabled" +
						" and RTSP encryption is 'no' or 'optional'")
				}
			}
		}

		if conf.RTSPEncryption == EncryptionOptional || conf.RTSPEncryption == EncryptionStrict {
			if conf.RTSPSAddress == "" {
				return fmt.Errorf("'rtspsAddress' must be set when RTSP is enabled and RTSP encryption is 'optional' or 'strict'")
			}

			if _, ok := conf.RTSPTransports[gortsplib.ProtocolUDP]; ok {
				if conf.SRTPAddress == "" {
					return fmt.Errorf("'srtpAddress' must be set when UDP is enabled" +
						" and RTSP encryption is 'optional' or 'strict'")
				}
				if conf.SRTCPAddress == "" {
					return fmt.Errorf("'srtcpAddress' must be set when UDP is enabled" +
						" and RTSP encryption is 'optional' or 'strict'")
				}
			}

			if _, ok := conf.RTSPTransports[gortsplib.ProtocolUDPMulticast]; ok {
				if conf.MulticastIPRange == "" {
					return fmt.Errorf("'multicastIPRange' must be set when UDP multicast is enabled" +
						" and RTSP encryption is 'optional' or 'strict'")
				}
				if conf.MulticastSRTPPort == 0 {
					return fmt.Errorf("'multicastSRTPPort' must be set when UDP multicast is enabled" +
						" and RTSP encryption is 'optional' or 'strict'")
				}
				if conf.MulticastSRTCPPort == 0 {
					return fmt.Errorf("'multicastSRTCPPort' must be set when UDP multicast is enabled" +
						" and RTSP encryption is 'optional' or 'strict'")
				}
			}
		}

		if len(conf.RTSPAuthMethods) == 0 {
			return fmt.Errorf("at least one 'rtspAuthMethods' must be provided")
		}

		if digest && conf.AuthMethod != AuthMethodInternal {
			return fmt.Errorf("when RTSP digest is enabled, the only supported auth method is 'internal'")
		}
	}

	return nil
}

// Global returns the global part of Conf.
func (conf *Conf) Global() *Global {
	g := &Global{
		Values: newGlobalValues(),
	}
	copyStructFields(g.Values, conf)
	return g
}

// PatchGlobal patches the global configuration.
func (conf *Conf) PatchGlobal(optional *OptionalGlobal) error {
	copyStructFields(conf, optional.Values)

	return conf.validate(nil)
}

// PatchPathDefaults patches path default settings.
func (conf *Conf) PatchPathDefaults(optional *OptionalPath) error {
	copyStructFields(&conf.PathDefaults, optional.Values)

	return conf.validate(nil)
}

// AddInternalUser adds an internal user.
func (conf *Conf) AddInternalUser(user *AuthInternalUser) error {
	if conf.HasDeprecatedCredentials {
		return ErrAuthInternalUserDeprecatedCredentials
	}

	conf.AuthInternalUsers = append(conf.AuthInternalUsers, *user)

	return conf.validate(nil)
}

// PatchInternalUser patches an internal user at the given index.
func (conf *Conf) PatchInternalUser(index int, optUser *OptionalAuthInternalUser) error {
	if conf.HasDeprecatedCredentials {
		return ErrAuthInternalUserDeprecatedCredentials
	}

	current := conf.AuthInternalUsers[index]

	if optUser.User != nil {
		current.User = *optUser.User
	}
	if optUser.Pass != nil {
		current.Pass = *optUser.Pass
	}
	if optUser.IPs != nil {
		current.IPs = *optUser.IPs
	}
	if optUser.Permissions != nil {
		current.Permissions = *optUser.Permissions
	}

	conf.AuthInternalUsers[index] = current

	return conf.validate(nil)
}

// ReplaceInternalUser replaces an internal user at the given index.
func (conf *Conf) ReplaceInternalUser(index int, user *AuthInternalUser) error {
	if conf.HasDeprecatedCredentials {
		return ErrAuthInternalUserDeprecatedCredentials
	}

	conf.AuthInternalUsers[index] = *user

	return conf.validate(nil)
}

// DeleteInternalUser deletes an internal user at the given index.
func (conf *Conf) DeleteInternalUser(index int) error {
	if conf.HasDeprecatedCredentials {
		return ErrAuthInternalUserDeprecatedCredentials
	}

	conf.AuthInternalUsers = append(conf.AuthInternalUsers[:index], conf.AuthInternalUsers[index+1:]...)

	return conf.validate(nil)
}

// AddPath adds a path.
func (conf *Conf) AddPath(name string, p *OptionalPath) error {
	if _, ok := conf.OptionalPaths[name]; ok {
		return fmt.Errorf("path already exists")
	}

	if conf.OptionalPaths == nil {
		conf.OptionalPaths = make(map[string]*OptionalPath)
	}

	conf.OptionalPaths[name] = p

	return conf.validate(nil)
}

// PatchPath patches a path.
func (conf *Conf) PatchPath(name string, optional2 *OptionalPath) error {
	optional, ok := conf.OptionalPaths[name]
	if !ok {
		return ErrPathNotFound
	}

	copyStructFields(optional.Values, optional2.Values)

	return conf.validate(nil)
}

// ReplacePath replaces a path.
func (conf *Conf) ReplacePath(name string, optional2 *OptionalPath) error {
	if conf.OptionalPaths == nil {
		conf.OptionalPaths = make(map[string]*OptionalPath)
	}

	conf.OptionalPaths[name] = optional2

	return conf.validate(nil)
}

// RemovePath removes a path.
func (conf *Conf) RemovePath(name string) error {
	if _, ok := conf.OptionalPaths[name]; !ok {
		return ErrPathNotFound
	}

	delete(conf.OptionalPaths, name)

	return conf.validate(nil)
}
