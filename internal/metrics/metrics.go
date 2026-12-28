// Package metrics contains the metrics provider.
package metrics //nolint:revive

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp"
	"github.com/bluenviron/mediamtx/internal/protocolstats"
)

func interfaceIsEmpty(i any) bool {
	return reflect.ValueOf(i).Kind() != reflect.Pointer || reflect.ValueOf(i).IsNil()
}

func sortedKeys[T any](paths map[string]T) []string {
	ret := make([]string, len(paths))
	i := 0
	for name := range paths {
		ret[i] = name
		i++
	}
	sort.Strings(ret)
	return ret
}

func formatLabels(m map[string]string) string {
	var b strings.Builder
	b.WriteByte('{')
	first := true
	for _, k := range sortedKeys(m) {
		if !first {
			b.WriteByte(',')
		}
		first = false
		b.WriteString(k)
		b.WriteString("=\"")
		b.WriteString(m[k])
		b.WriteByte('"')
	}
	b.WriteByte('}')
	return b.String()
}

func metric(out *strings.Builder, key string, labels string, value int64) {
	out.WriteString(key)
	out.WriteString(labels)
	out.WriteByte(' ')
	out.WriteString(strconv.FormatInt(value, 10))
	out.WriteByte('\n')
}

func metricFloat(out *strings.Builder, key string, labels string, value float64) {
	out.WriteString(key)
	out.WriteString(labels)
	out.WriteByte(' ')
	out.WriteString(strconv.FormatFloat(value, 'f', -1, 64))
	out.WriteByte('\n')
}

const idLabelDeprecation = "# The id label is deprecated.\n"

type metricsType string

const (
	metricsTypeProtocols      metricsType = "protocols"
	metricsTypePaths          metricsType = "paths"
	metricsTypeForwardDests   metricsType = "forward_dests"
	metricsTypeHLSSessions    metricsType = "hls_sessions"
	metricsTypeHLSMuxers      metricsType = "hls_muxers"
	metricsTypeRTSPConns      metricsType = "rtsp_conns"
	metricsTypeRTSPSessions   metricsType = "rtsp_sessions"
	metricsTypeRTSPSConns     metricsType = "rtsps_conns"
	metricsTypeRTSPSSessions  metricsType = "rtsps_sessions"
	metricsTypeRTMPConns      metricsType = "rtmp_conns"
	metricsTypeRTMPSConns     metricsType = "rtmps_conns"
	metricsTypeSRTConns       metricsType = "srt_conns"
	metricsTypeWebRTCSessions metricsType = "webrtc_sessions"
	metricsTypeMoQSessions    metricsType = "moq_sessions"
)

type metricsAuthManager interface {
	Authenticate(req *auth.Request) (*auth.Result, *auth.Error)
}

type metricsParent interface {
	logger.Writer
	OnFatalError(context.Context, error)
}

// Metrics is a metrics provider.
type Metrics struct {
	Stats          *protocolstats.Registry
	Address        string
	DumpPackets    bool
	Encryption     bool
	ServerKey      string
	ServerCert     string
	AllowOrigins   []string
	TrustedProxies conf.IPNetworks
	ReadTimeout    conf.Duration
	WriteTimeout   conf.Duration
	AuthManager    metricsAuthManager
	Parent         metricsParent

	httpServer   *httpp.Server
	mutex        sync.RWMutex
	pathManager  defs.APIPathManager
	hlsServer    defs.APIHLSServer
	rtspServer   defs.APIRTSPServer
	rtspsServer  defs.APIRTSPServer
	rtmpServer   defs.APIRTMPServer
	rtmpsServer  defs.APIRTMPServer
	srtServer    defs.APISRTServer
	webRTCServer defs.APIWebRTCServer
	moqServer    defs.APIMoQServer
}

// Initialize initializes metrics.
func (m *Metrics) Initialize() error {
	router := gin.New()
	router.SetTrustedProxies(m.TrustedProxies.ToTrustedProxies()) //nolint:errcheck
	router.Use(m.middlewarePreflightRequests)
	router.Use(m.middlewareAuth)

	router.GET("/metrics", m.onMetrics)

	m.httpServer = &httpp.Server{
		Address:           m.Address,
		AllowOrigins:      m.AllowOrigins,
		DumpPackets:       m.DumpPackets,
		DumpPacketsPrefix: "metrics_server_conn",
		ReadTimeout:       time.Duration(m.ReadTimeout),
		WriteTimeout:      time.Duration(m.WriteTimeout),
		Encryption:        m.Encryption,
		ServerCert:        m.ServerCert,
		ServerKey:         m.ServerKey,
		Handler:           router,
		Parent:            m,
		OnListenError:     m.onListenError,
	}
	err := m.httpServer.Initialize()
	if err != nil {
		return err
	}

	str := "started with listener on " + m.Address
	if !m.Encryption {
		str += " (TCP/HTTP)"
	} else {
		str += " (TCP/HTTPS)"
	}
	m.Log(logger.Info, str)

	return nil
}

// Close closes Metrics.
func (m *Metrics) Close() {
	m.Log(logger.Info, "closing")

	m.httpServer.Close()

	m.Log(logger.Debug, "closed")
}

func (m *Metrics) onListenError(ctx context.Context, err error) {
	m.Log(logger.Error, "%s", err)
	m.Parent.OnFatalError(ctx, err)
}

// Log implements logger.Writer.
func (m *Metrics) Log(level logger.Level, format string, args ...any) {
	m.Parent.Log(level, "[metrics] "+format, args...)
}

func (m *Metrics) middlewarePreflightRequests(ctx *gin.Context) {
	if ctx.Request.Method == http.MethodOptions &&
		ctx.Request.Header.Get("Access-Control-Request-Method") != "" {
		ctx.Header("Access-Control-Allow-Methods", "OPTIONS, GET")
		ctx.Header("Access-Control-Allow-Headers", "Authorization")
		ctx.AbortWithStatus(http.StatusNoContent)
		return
	}
}

func (m *Metrics) writeErrorNoLog(ctx *gin.Context, status int, err error) {
	ctx.AbortWithStatusJSON(status, &defs.APIError{
		Status: defs.APIErrorStatusError,
		Error:  err.Error(),
	})
}

func (m *Metrics) middlewareAuth(ctx *gin.Context) {
	creds := &auth.Credentials{}
	creds.FromHTTP(ctx.Request)

	req := &auth.Request{
		Action:               conf.AuthActionMetrics,
		Query:                ctx.Request.URL.RawQuery,
		Credentials:          creds,
		IP:                   net.ParseIP(ctx.ClientIP()),
		EnableAskCredentials: true,
	}

	_, err := m.AuthManager.Authenticate(req)
	if err != nil {
		if err.AskCredentials {
			ctx.Header("WWW-Authenticate", `Basic realm="mediamtx"`)
			m.writeErrorNoLog(ctx, http.StatusUnauthorized, fmt.Errorf("authentication error"))
			return
		}

		auth.LogAndDelayError(&logger.InlineWriter{
			Parent: m,
			Prefix: fmt.Sprintf("[conn %v]", httpp.RemoteAddr(ctx)),
		}, err)

		m.writeErrorNoLog(ctx, http.StatusUnauthorized, fmt.Errorf("authentication error"))
		return
	}
}

func (m *Metrics) onMetrics(ctx *gin.Context) {
	m.mutex.RLock()
	pathManager := m.pathManager
	hlsServer := m.hlsServer
	rtspServer := m.rtspServer
	rtspsServer := m.rtspsServer
	rtmpServer := m.rtmpServer
	rtmpsServer := m.rtmpsServer
	srtServer := m.srtServer
	webRTCServer := m.webRTCServer
	moqServer := m.moqServer
	m.mutex.RUnlock()

	typ := metricsType(ctx.Query("type"))
	pathFilter := ctx.Query("path")
	forwardFilter := ctx.Query("forward_dest")
	hlsMuxerFilter := ctx.Query("hls_muxer")
	hlsSessionFilter := ctx.Query("hls_session")
	rtspConnFilter := ctx.Query("rtsp_conn")
	rtspSessionFilter := ctx.Query("rtsp_session")
	rtspsConnFilter := ctx.Query("rtsps_conn")
	rtspsSessionFilter := ctx.Query("rtsps_session")
	rtmpConnFilter := ctx.Query("rtmp_conn")
	rtmpsConnFilter := ctx.Query("rtmps_conn")
	srtConnFilter := ctx.Query("srt_conn")
	webrtcSessionFilter := ctx.Query("webrtc_session")
	moqSessionFilter := ctx.Query("moq_session")

	anyFilterActive := pathFilter != "" ||
		forwardFilter != "" ||
		hlsMuxerFilter != "" ||
		hlsSessionFilter != "" ||
		rtspConnFilter != "" ||
		rtspSessionFilter != "" ||
		rtspsConnFilter != "" ||
		rtspsSessionFilter != "" ||
		rtmpConnFilter != "" ||
		rtmpsConnFilter != "" ||
		srtConnFilter != "" ||
		webrtcSessionFilter != "" ||
		moqSessionFilter != ""

	var out strings.Builder
	if (typ == "" || typ == metricsTypeProtocols) && (!anyFilterActive || pathFilter != "") {
		writeHTTPStats(&out, m.Stats.Snapshot(), pathFilter)
		if typ == metricsTypeProtocols && pathManager != nil {
			if data, err := pathManager.APIPathsList(); err == nil {
				writePathStats(&out, data.Items, pathFilter)
			}
		}
	}
	if pathManager != nil && (typ == "" || typ == metricsTypePaths) && (!anyFilterActive || pathFilter != "") {
		data, err := pathManager.APIPathsList()
		if err == nil && len(data.Items) != 0 {
			if typ == "" {
				writePathStats(&out, data.Items, pathFilter)
			}
			out.WriteString("# Paths\n")
			for _, i := range data.Items {
				if pathFilter == "" || pathFilter == i.Name {
					var state string
					if i.Ready {
						state = "ready"
					} else {
						state = "notReady"
					}

					labels := formatLabels(map[string]string{
						"name":  i.Name,
						"state": state,
					})

					metric(&out, "paths", labels, 1)

					if len(i.Readers) != 0 {
						readersByType := make(map[string]int)
						for _, r := range i.Readers {
							readersByType[string(r.Type)]++
						}

						for _, rt := range sortedKeys(readersByType) {
							readerLabels := formatLabels(map[string]string{
								"name":       i.Name,
								"state":      state,
								"readerType": rt,
							})
							metric(&out, "paths_readers", readerLabels, int64(readersByType[rt]))
						}
					} else {
						readerLabels := formatLabels(map[string]string{
							"name":       i.Name,
							"state":      state,
							"readerType": "",
						})
						metric(&out, "paths_readers", readerLabels, 0)
					}

					metric(&out, "paths_inbound_bytes", labels, int64(i.InboundBytes))
					metric(&out, "paths_outbound_bytes", labels, int64(i.OutboundBytes))
					metric(&out, "paths_inbound_frames_in_error", labels, int64(i.InboundFramesInError))
				}
			}
			out.WriteString("\n")

			out.WriteString("# Paths (deprecated)\n")
			for _, i := range data.Items {
				if pathFilter == "" || pathFilter == i.Name {
					var state string
					if i.Ready {
						state = "ready"
					} else {
						state = "notReady"
					}

					labels := formatLabels(map[string]string{
						"name":  i.Name,
						"state": state,
					})

					metric(&out, "paths_bytes_received", labels, int64(i.BytesReceived))
					metric(&out, "paths_bytes_sent", labels, int64(i.BytesSent))
				}
			}
			out.WriteString("\n")
		} else if pathFilter == "" {
			out.WriteString("# Paths\n")
			metric(&out, "paths", "", 0)
			metric(&out, "paths_inbound_bytes", "", 0)
			metric(&out, "paths_outbound_bytes", "", 0)
			metric(&out, "paths_inbound_frames_in_error", "", 0)
			out.WriteString("\n")

			out.WriteString("# Paths (deprecated)\n")
			metric(&out, "paths_bytes_received", "", 0)
			metric(&out, "paths_bytes_sent", "", 0)
			metric(&out, "paths_readers", "", 0)
			out.WriteString("\n")
		}
	}

	if pathManager != nil && (typ == "" || typ == metricsTypeForwardDests) &&
		(!anyFilterActive || pathFilter != "" || forwardFilter != "") {
		data, err := pathManager.APIPathsList()
		if err == nil {
			type forwardWithPath struct {
				path string
				item defs.APIForwardDest
			}

			var items []forwardWithPath
			for _, pa := range data.Items {
				if pathFilter != "" && pathFilter != pa.Name {
					continue
				}

				forwards, forwardsErr := pathManager.APIForwardDestsList(pa.Name)
				if forwardsErr != nil {
					continue
				}

				for _, item := range forwards.Items {
					if forwardFilter == "" || forwardFilter == item.ID.String() {
						items = append(items, forwardWithPath{
							path: pa.Name,
							item: item,
						})
					}
				}
			}

			if len(items) != 0 {
				out.WriteString("# Forward destinations\n" + idLabelDeprecation)
				out.WriteString("# The forward_dests protocol label is deprecated and superseded by type.\n")
				for _, i := range items {
					labels := formatLabels(map[string]string{
						"pos":   strconv.Itoa(i.item.Pos),
						"id":    i.item.ID.String(),
						"path":  i.path,
						"state": string(i.item.State),
						"type":  string(i.item.Type),

						// deprecated
						"protocol": string(i.item.Protocol),
					})

					metric(&out, "forward_dests", labels, 1)
					if r, ok := i.item.TypeSpecific.(*defs.APIForwardDestTypeSpecificRTMP); ok && r.HEVCMode != "" {
						metric(&out, "forward_dests_hevc", formatLabels(map[string]string{
							"path": i.path, "pos": strconv.Itoa(i.item.Pos), "mode": r.HEVCMode,
						}), 1)
					}
					metric(&out, "forward_dests_outbound_bytes", labels, int64(i.item.OutboundBytes))
				}
				out.WriteString("\n")
			} else if typ == metricsTypeForwardDests && pathFilter == "" && forwardFilter == "" {
				out.WriteString("# Forward destinations\n" + idLabelDeprecation)
				metric(&out, "forward_dests", "", 0)
				metric(&out, "forward_dests_outbound_bytes", "", 0)
				out.WriteString("\n")
			}
		}
	}

	if !interfaceIsEmpty(hlsServer) {
		if (typ == "" || typ == metricsTypeHLSSessions) && (!anyFilterActive || hlsSessionFilter != "") {
			var data *defs.APIHLSSessionList
			data, err := hlsServer.APISessionsList()
			if err == nil && len(data.Items) != 0 {
				out.WriteString("# HLS sessions\n" + idLabelDeprecation)
				out.WriteString("# The remoteAddr label is deprecated.\n")
				for _, i := range data.Items {
					if hlsSessionFilter == "" || hlsSessionFilter == i.ID.String() {
						labels := formatLabels(map[string]string{
							"id":   i.ID.String(),
							"path": i.Path,

							// deprecated
							"remoteAddr": i.RemoteAddr,
						})

						metric(&out, "hls_sessions", labels, 1)
						if i.Entry != "" {
							metric(&out, "hls_session_entry", formatLabels(map[string]string{"id": i.ID.String(), "entry": i.Entry}), 1)
						}
						metric(&out, "hls_sessions_outbound_bytes", labels, int64(i.OutboundBytes))
					}
				}
				out.WriteString("\n")
			} else if hlsSessionFilter == "" {
				out.WriteString("# HLS sessions\n" + idLabelDeprecation)
				out.WriteString("# The remoteAddr label is deprecated.\n")
				metric(&out, "hls_sessions", "", 0)
				metric(&out, "hls_sessions_outbound_bytes", "", 0)
				out.WriteString("\n")
			}
		}

		if (typ == "" || typ == metricsTypeHLSMuxers) && (!anyFilterActive || hlsMuxerFilter != "") {
			var data *defs.APIHLSMuxerList
			data, err := hlsServer.APIMuxersList()
			if err == nil && len(data.Items) != 0 {
				out.WriteString("# HLS muxers\n")
				for _, i := range data.Items {
					if hlsMuxerFilter == "" || hlsMuxerFilter == i.Path {
						labels := formatLabels(map[string]string{
							"name": i.Path,
						})

						metric(&out, "hls_muxers", labels, 1)
						metric(&out, "hls_muxers_outbound_bytes", labels, int64(i.OutboundBytes))
						metric(&out, "hls_muxers_outbound_frames_discarded", labels, int64(i.OutboundFramesDiscarded))
					}
				}
				out.WriteString("\n")

				out.WriteString("# HLS muxers (deprecated)\n")
				for _, i := range data.Items {
					if hlsMuxerFilter == "" || hlsMuxerFilter == i.Path {
						labels := formatLabels(map[string]string{
							"name": i.Path,
						})

						metric(&out, "hls_muxers_bytes_sent", labels, int64(i.BytesSent))
					}
				}
				out.WriteString("\n")
			} else if hlsMuxerFilter == "" {
				out.WriteString("# HLS muxers\n")
				metric(&out, "hls_muxers", "", 0)
				metric(&out, "hls_muxers_outbound_bytes", "", 0)
				metric(&out, "hls_muxers_outbound_frames_discarded", "", 0)
				out.WriteString("\n")

				out.WriteString("# HLS muxers (deprecated)\n")
				metric(&out, "hls_muxers_bytes_sent", "", 0)
				out.WriteString("\n")
			}
		}
	}

	if !interfaceIsEmpty(rtspServer) { //nolint:dupl
		if (typ == "" || typ == metricsTypeRTSPConns) && (!anyFilterActive || rtspConnFilter != "") {
			var data *defs.APIRTSPConnsList
			data, err := rtspServer.APIConnsList()
			if err == nil && len(data.Items) != 0 {
				out.WriteString("# RTSP connections\n" + idLabelDeprecation)
				for _, i := range data.Items {
					if rtspConnFilter == "" || rtspConnFilter == i.ID.String() {
						labels := formatLabels(map[string]string{
							"id": i.ID.String(),
						})

						metric(&out, "rtsp_conns", labels, 1)
						metric(&out, "rtsp_conns_inbound_bytes", labels, int64(i.InboundBytes))
						metric(&out, "rtsp_conns_outbound_bytes", labels, int64(i.OutboundBytes))
					}
				}
				out.WriteString("\n")

				out.WriteString("# RTSP connections (deprecated)\n")
				for _, i := range data.Items {
					if rtspConnFilter == "" || rtspConnFilter == i.ID.String() {
						labels := formatLabels(map[string]string{
							"id": i.ID.String(),
						})

						metric(&out, "rtsp_conns_bytes_received", labels, int64(i.BytesReceived))
						metric(&out, "rtsp_conns_bytes_sent", labels, int64(i.BytesSent))
					}
				}
				out.WriteString("\n")
			} else if rtspConnFilter == "" {
				out.WriteString("# RTSP connections\n" + idLabelDeprecation)
				metric(&out, "rtsp_conns", "", 0)
				metric(&out, "rtsp_conns_inbound_bytes", "", 0)
				metric(&out, "rtsp_conns_outbound_bytes", "", 0)
				out.WriteString("\n")

				out.WriteString("# RTSP connections (deprecated)\n")
				metric(&out, "rtsp_conns_bytes_received", "", 0)
				metric(&out, "rtsp_conns_bytes_sent", "", 0)
				out.WriteString("\n")
			}
		}

		if (typ == "" || typ == metricsTypeRTSPSessions) && (!anyFilterActive || rtspSessionFilter != "") {
			var data *defs.APIRTSPSessionList
			data, err := rtspServer.APISessionsList()
			if err == nil && len(data.Items) != 0 {
				out.WriteString("# RTSP sessions\n" + idLabelDeprecation)
				out.WriteString("# The remoteAddr label is deprecated.\n")
				for _, i := range data.Items {
					if rtspSessionFilter == "" || rtspSessionFilter == i.ID.String() {
						labels := formatLabels(map[string]string{
							"id":    i.ID.String(),
							"state": string(i.State),
							"path":  i.Path,

							// deprecated
							"remoteAddr": i.RemoteAddr,
						})

						metric(&out, "rtsp_sessions", labels, 1)
						metric(&out, "rtsp_sessions_inbound_bytes", labels, int64(i.InboundBytes))
						metric(&out, "rtsp_sessions_inbound_rtp_packets", labels, int64(i.InboundRTPPackets))
						metric(&out, "rtsp_sessions_inbound_rtp_packets_lost", labels, int64(i.InboundRTPPacketsLost))
						metric(&out, "rtsp_sessions_inbound_rtp_packets_in_error", labels, int64(i.InboundRTPPacketsInError))
						metricFloat(&out, "rtsp_sessions_inbound_rtp_packets_jitter", labels, i.InboundRTPPacketsJitter)
						metric(&out, "rtsp_sessions_inbound_rtcp_packets", labels, int64(i.InboundRTCPPackets))
						metric(&out, "rtsp_sessions_inbound_rtcp_packets_in_error", labels, int64(i.InboundRTCPPacketsInError))
						metric(&out, "rtsp_sessions_outbound_bytes", labels, int64(i.OutboundBytes))
						metric(&out, "rtsp_sessions_outbound_rtp_packets", labels, int64(i.OutboundRTPPackets))
						metric(&out, "rtsp_sessions_outbound_rtp_packets_reported_lost", labels, int64(i.OutboundRTPPacketsReportedLost))
						metric(&out, "rtsp_sessions_outbound_rtp_packets_discarded", labels, int64(i.OutboundRTPPacketsDiscarded))
						metric(&out, "rtsp_sessions_outbound_rtcp_packets", labels, int64(i.OutboundRTCPPackets))
					}
				}
				out.WriteString("\n")

				out.WriteString("# RTSP sessions (deprecated)\n")
				for _, i := range data.Items {
					if rtspSessionFilter == "" || rtspSessionFilter == i.ID.String() {
						labels := formatLabels(map[string]string{
							"id":         i.ID.String(),
							"state":      string(i.State),
							"path":       i.Path,
							"remoteAddr": i.RemoteAddr,
						})

						metric(&out, "rtsp_sessions_bytes_received", labels, int64(i.BytesReceived))
						metric(&out, "rtsp_sessions_bytes_sent", labels, int64(i.BytesSent))
						metric(&out, "rtsp_sessions_rtp_packets_received", labels, int64(i.RTPPacketsReceived))
						metric(&out, "rtsp_sessions_rtp_packets_sent", labels, int64(i.RTPPacketsSent))
						metric(&out, "rtsp_sessions_rtp_packets_lost", labels, int64(i.RTPPacketsLost))
						metric(&out, "rtsp_sessions_rtp_packets_in_error", labels, int64(i.RTPPacketsInError))
						metricFloat(&out, "rtsp_sessions_rtp_packets_jitter", labels, i.RTPPacketsJitter)
						metric(&out, "rtsp_sessions_rtcp_packets_received", labels, int64(i.RTCPPacketsReceived))
						metric(&out, "rtsp_sessions_rtcp_packets_sent", labels, int64(i.RTCPPacketsSent))
						metric(&out, "rtsp_sessions_rtcp_packets_in_error", labels, int64(i.RTCPPacketsInError))
					}
				}
				out.WriteString("\n")
			} else if rtspSessionFilter == "" {
				out.WriteString("# RTSP sessions\n" + idLabelDeprecation)
				out.WriteString("# The remoteAddr label is deprecated.\n")
				metric(&out, "rtsp_sessions", "", 0)
				metric(&out, "rtsp_sessions_inbound_bytes", "", 0)
				metric(&out, "rtsp_sessions_inbound_rtp_packets", "", 0)
				metric(&out, "rtsp_sessions_inbound_rtp_packets_lost", "", 0)
				metric(&out, "rtsp_sessions_inbound_rtp_packets_in_error", "", 0)
				metricFloat(&out, "rtsp_sessions_inbound_rtp_packets_jitter", "", 0)
				metric(&out, "rtsp_sessions_inbound_rtcp_packets", "", 0)
				metric(&out, "rtsp_sessions_inbound_rtcp_packets_in_error", "", 0)
				metric(&out, "rtsp_sessions_outbound_bytes", "", 0)
				metric(&out, "rtsp_sessions_outbound_rtp_packets", "", 0)
				metric(&out, "rtsp_sessions_outbound_rtp_packets_reported_lost", "", 0)
				metric(&out, "rtsp_sessions_outbound_rtp_packets_discarded", "", 0)
				metric(&out, "rtsp_sessions_outbound_rtcp_packets", "", 0)
				out.WriteString("\n")

				out.WriteString("# RTSP sessions (deprecated)\n")
				metric(&out, "rtsp_sessions_bytes_received", "", 0)
				metric(&out, "rtsp_sessions_bytes_sent", "", 0)
				metric(&out, "rtsp_sessions_rtp_packets_received", "", 0)
				metric(&out, "rtsp_sessions_rtp_packets_sent", "", 0)
				metric(&out, "rtsp_sessions_rtp_packets_lost", "", 0)
				metric(&out, "rtsp_sessions_rtp_packets_in_error", "", 0)
				metricFloat(&out, "rtsp_sessions_rtp_packets_jitter", "", 0)
				metric(&out, "rtsp_sessions_rtcp_packets_received", "", 0)
				metric(&out, "rtsp_sessions_rtcp_packets_sent", "", 0)
				metric(&out, "rtsp_sessions_rtcp_packets_in_error", "", 0)
				out.WriteString("\n")
			}
		}
	}

	if !interfaceIsEmpty(rtspsServer) { //nolint:dupl
		if (typ == "" || typ == metricsTypeRTSPSConns) && (!anyFilterActive || rtspsConnFilter != "") {
			var data *defs.APIRTSPConnsList
			data, err := rtspsServer.APIConnsList()
			if err == nil && len(data.Items) != 0 {
				out.WriteString("# RTSPS connections\n" + idLabelDeprecation)
				for _, i := range data.Items {
					if rtspsConnFilter == "" || rtspsConnFilter == i.ID.String() {
						labels := formatLabels(map[string]string{
							"id": i.ID.String(),
						})

						metric(&out, "rtsps_conns", labels, 1)
						metric(&out, "rtsps_conns_inbound_bytes", labels, int64(i.InboundBytes))
						metric(&out, "rtsps_conns_outbound_bytes", labels, int64(i.OutboundBytes))
					}
				}
				out.WriteString("\n")

				out.WriteString("# RTSPS connections (deprecated)\n")
				for _, i := range data.Items {
					if rtspsConnFilter == "" || rtspsConnFilter == i.ID.String() {
						labels := formatLabels(map[string]string{
							"id": i.ID.String(),
						})

						metric(&out, "rtsps_conns_bytes_received", labels, int64(i.BytesReceived))
						metric(&out, "rtsps_conns_bytes_sent", labels, int64(i.BytesSent))
					}
				}
				out.WriteString("\n")
			} else if rtspsConnFilter == "" {
				out.WriteString("# RTSPS connections\n" + idLabelDeprecation)
				metric(&out, "rtsps_conns", "", 0)
				metric(&out, "rtsps_conns_inbound_bytes", "", 0)
				metric(&out, "rtsps_conns_outbound_bytes", "", 0)
				out.WriteString("\n")

				out.WriteString("# RTSPS connections (deprecated)\n")
				metric(&out, "rtsps_conns_bytes_received", "", 0)
				metric(&out, "rtsps_conns_bytes_sent", "", 0)
				out.WriteString("\n")
			}
		}

		if (typ == "" || typ == metricsTypeRTSPSSessions) && (!anyFilterActive || rtspsSessionFilter != "") {
			var data *defs.APIRTSPSessionList
			data, err := rtspsServer.APISessionsList()
			if err == nil && len(data.Items) != 0 {
				out.WriteString("# RTSPS sessions\n" + idLabelDeprecation)
				out.WriteString("# The remoteAddr label is deprecated.\n")
				for _, i := range data.Items {
					if rtspsSessionFilter == "" || rtspsSessionFilter == i.ID.String() {
						labels := formatLabels(map[string]string{
							"id":    i.ID.String(),
							"state": string(i.State),
							"path":  i.Path,

							// deprecated
							"remoteAddr": i.RemoteAddr,
						})

						metric(&out, "rtsps_sessions", labels, 1)
						metric(&out, "rtsps_sessions_inbound_bytes", labels, int64(i.InboundBytes))
						metric(&out, "rtsps_sessions_inbound_rtp_packets", labels, int64(i.InboundRTPPackets))
						metric(&out, "rtsps_sessions_inbound_rtp_packets_lost", labels, int64(i.InboundRTPPacketsLost))
						metric(&out, "rtsps_sessions_inbound_rtp_packets_in_error", labels, int64(i.InboundRTPPacketsInError))
						metricFloat(&out, "rtsps_sessions_inbound_rtp_packets_jitter", labels, i.InboundRTPPacketsJitter)
						metric(&out, "rtsps_sessions_inbound_rtcp_packets", labels, int64(i.InboundRTCPPackets))
						metric(&out, "rtsps_sessions_inbound_rtcp_packets_in_error", labels, int64(i.InboundRTCPPacketsInError))
						metric(&out, "rtsps_sessions_outbound_bytes", labels, int64(i.OutboundBytes))
						metric(&out, "rtsps_sessions_outbound_rtp_packets", labels, int64(i.OutboundRTPPackets))
						metric(&out, "rtsps_sessions_outbound_rtp_packets_reported_lost", labels, int64(i.OutboundRTPPacketsReportedLost))
						metric(&out, "rtsps_sessions_outbound_rtp_packets_discarded", labels, int64(i.OutboundRTPPacketsDiscarded))
						metric(&out, "rtsps_sessions_outbound_rtcp_packets", labels, int64(i.OutboundRTCPPackets))
					}
				}
				out.WriteString("\n")

				out.WriteString("# RTSPS sessions (deprecated)\n")
				for _, i := range data.Items {
					if rtspsSessionFilter == "" || rtspsSessionFilter == i.ID.String() {
						labels := formatLabels(map[string]string{
							"id":         i.ID.String(),
							"state":      string(i.State),
							"path":       i.Path,
							"remoteAddr": i.RemoteAddr,
						})

						metric(&out, "rtsps_sessions_bytes_received", labels, int64(i.BytesReceived))
						metric(&out, "rtsps_sessions_bytes_sent", labels, int64(i.BytesSent))
						metric(&out, "rtsps_sessions_rtp_packets_received", labels, int64(i.RTPPacketsReceived))
						metric(&out, "rtsps_sessions_rtp_packets_sent", labels, int64(i.RTPPacketsSent))
						metric(&out, "rtsps_sessions_rtp_packets_lost", labels, int64(i.RTPPacketsLost))
						metric(&out, "rtsps_sessions_rtp_packets_in_error", labels, int64(i.RTPPacketsInError))
						metricFloat(&out, "rtsps_sessions_rtp_packets_jitter", labels, i.RTPPacketsJitter)
						metric(&out, "rtsps_sessions_rtcp_packets_received", labels, int64(i.RTCPPacketsReceived))
						metric(&out, "rtsps_sessions_rtcp_packets_sent", labels, int64(i.RTCPPacketsSent))
						metric(&out, "rtsps_sessions_rtcp_packets_in_error", labels, int64(i.RTCPPacketsInError))
					}
				}
				out.WriteString("\n")
			} else if rtspsSessionFilter == "" {
				out.WriteString("# RTSPS sessions\n" + idLabelDeprecation)
				out.WriteString("# The remoteAddr label is deprecated.\n")
				metric(&out, "rtsps_sessions", "", 0)
				metric(&out, "rtsps_sessions_inbound_bytes", "", 0)
				metric(&out, "rtsps_sessions_inbound_rtp_packets", "", 0)
				metric(&out, "rtsps_sessions_inbound_rtp_packets_lost", "", 0)
				metric(&out, "rtsps_sessions_inbound_rtp_packets_in_error", "", 0)
				metricFloat(&out, "rtsps_sessions_inbound_rtp_packets_jitter", "", 0)
				metric(&out, "rtsps_sessions_inbound_rtcp_packets", "", 0)
				metric(&out, "rtsps_sessions_inbound_rtcp_packets_in_error", "", 0)
				metric(&out, "rtsps_sessions_outbound_bytes", "", 0)
				metric(&out, "rtsps_sessions_outbound_rtp_packets", "", 0)
				metric(&out, "rtsps_sessions_outbound_rtp_packets_reported_lost", "", 0)
				metric(&out, "rtsps_sessions_outbound_rtp_packets_discarded", "", 0)
				metric(&out, "rtsps_sessions_outbound_rtcp_packets", "", 0)
				out.WriteString("\n")

				out.WriteString("# RTSPS sessions (deprecated)\n")
				metric(&out, "rtsps_sessions_bytes_received", "", 0)
				metric(&out, "rtsps_sessions_bytes_sent", "", 0)
				metric(&out, "rtsps_sessions_rtp_packets_received", "", 0)
				metric(&out, "rtsps_sessions_rtp_packets_sent", "", 0)
				metric(&out, "rtsps_sessions_rtp_packets_lost", "", 0)
				metric(&out, "rtsps_sessions_rtp_packets_in_error", "", 0)
				metricFloat(&out, "rtsps_sessions_rtp_packets_jitter", "", 0)
				metric(&out, "rtsps_sessions_rtcp_packets_received", "", 0)
				metric(&out, "rtsps_sessions_rtcp_packets_sent", "", 0)
				metric(&out, "rtsps_sessions_rtcp_packets_in_error", "", 0)
				out.WriteString("\n")
			}
		}
	}

	if !interfaceIsEmpty(rtmpServer) && //nolint:dupl
		(typ == "" || typ == metricsTypeRTMPConns) &&
		(!anyFilterActive || rtmpConnFilter != "") {
		var data *defs.APIRTMPConnList
		data, err := rtmpServer.APIConnsList()
		if err == nil && len(data.Items) != 0 {
			out.WriteString("# RTMP connections\n" + idLabelDeprecation)
			out.WriteString("# The remoteAddr label is deprecated.\n")
			for _, i := range data.Items {
				if rtmpConnFilter == "" || rtmpConnFilter == i.ID.String() {
					labels := formatLabels(map[string]string{
						"id":    i.ID.String(),
						"state": string(i.State),
						"path":  i.Path,

						// deprecated
						"remoteAddr": i.RemoteAddr,
					})

					metric(&out, "rtmp_conns", labels, 1)
					metric(&out, "rtmp_conns_inbound_bytes", labels, int64(i.InboundBytes))
					metric(&out, "rtmp_conns_outbound_bytes", labels, int64(i.OutboundBytes))
					metric(&out, "rtmp_conns_outbound_frames_discarded", labels, int64(i.OutboundFramesDiscarded))
					if i.HEVCMode != "" {
						metric(&out, "rtmp_conns_hevc", formatLabels(map[string]string{
							"id": i.ID.String(), "path": i.Path, "mode": i.HEVCMode,
						}), 1)
					}
				}
			}
			out.WriteString("\n")

			out.WriteString("# RTMP connections (deprecated)\n")
			for _, i := range data.Items {
				if rtmpConnFilter == "" || rtmpConnFilter == i.ID.String() {
					labels := formatLabels(map[string]string{
						"id":         i.ID.String(),
						"state":      string(i.State),
						"path":       i.Path,
						"remoteAddr": i.RemoteAddr,
					})

					metric(&out, "rtmp_conns_bytes_received", labels, int64(i.BytesReceived))
					metric(&out, "rtmp_conns_bytes_sent", labels, int64(i.BytesSent))
				}
			}
			out.WriteString("\n")
		} else if rtmpConnFilter == "" {
			out.WriteString("# RTMP connections\n" + idLabelDeprecation)
			out.WriteString("# The remoteAddr label is deprecated.\n")
			metric(&out, "rtmp_conns", "", 0)
			metric(&out, "rtmp_conns_inbound_bytes", "", 0)
			metric(&out, "rtmp_conns_outbound_bytes", "", 0)
			metric(&out, "rtmp_conns_outbound_frames_discarded", "", 0)
			out.WriteString("\n")

			out.WriteString("# RTMP connections (deprecated)\n")
			metric(&out, "rtmp_conns_bytes_received", "", 0)
			metric(&out, "rtmp_conns_bytes_sent", "", 0)
			out.WriteString("\n")
		}
	}

	if !interfaceIsEmpty(rtmpsServer) && //nolint:dupl
		(typ == "" || typ == metricsTypeRTMPSConns) &&
		(!anyFilterActive || rtmpsConnFilter != "") {
		var data *defs.APIRTMPConnList
		data, err := rtmpsServer.APIConnsList()
		if err == nil && len(data.Items) != 0 {
			out.WriteString("# RTMPS connections\n" + idLabelDeprecation)
			out.WriteString("# The remoteAddr label is deprecated.\n")
			for _, i := range data.Items {
				if rtmpsConnFilter == "" || rtmpsConnFilter == i.ID.String() {
					labels := formatLabels(map[string]string{
						"id":    i.ID.String(),
						"state": string(i.State),
						"path":  i.Path,

						// deprecated
						"remoteAddr": i.RemoteAddr,
					})

					metric(&out, "rtmps_conns", labels, 1)
					metric(&out, "rtmps_conns_inbound_bytes", labels, int64(i.InboundBytes))
					metric(&out, "rtmps_conns_outbound_bytes", labels, int64(i.OutboundBytes))
					metric(&out, "rtmps_conns_outbound_frames_discarded", labels, int64(i.OutboundFramesDiscarded))
					if i.HEVCMode != "" {
						metric(&out, "rtmps_conns_hevc", formatLabels(map[string]string{
							"id": i.ID.String(), "path": i.Path, "mode": i.HEVCMode,
						}), 1)
					}
				}
			}
			out.WriteString("\n")

			out.WriteString("# RTMPS connections (deprecated)\n")
			for _, i := range data.Items {
				if rtmpsConnFilter == "" || rtmpsConnFilter == i.ID.String() {
					labels := formatLabels(map[string]string{
						"id":         i.ID.String(),
						"state":      string(i.State),
						"path":       i.Path,
						"remoteAddr": i.RemoteAddr,
					})

					metric(&out, "rtmps_conns_bytes_received", labels, int64(i.BytesReceived))
					metric(&out, "rtmps_conns_bytes_sent", labels, int64(i.BytesSent))
				}
			}
			out.WriteString("\n")
		} else if rtmpsConnFilter == "" {
			out.WriteString("# RTMPS connections\n" + idLabelDeprecation)
			out.WriteString("# The remoteAddr label is deprecated.\n")
			metric(&out, "rtmps_conns", "", 0)
			metric(&out, "rtmps_conns_inbound_bytes", "", 0)
			metric(&out, "rtmps_conns_outbound_bytes", "", 0)
			metric(&out, "rtmps_conns_outbound_frames_discarded", "", 0)
			out.WriteString("\n")

			out.WriteString("# RTMPS connections (deprecated)\n")
			metric(&out, "rtmps_conns_bytes_received", "", 0)
			metric(&out, "rtmps_conns_bytes_sent", "", 0)
			out.WriteString("\n")
		}
	}

	if !interfaceIsEmpty(srtServer) &&
		(typ == "" || typ == metricsTypeSRTConns) &&
		(!anyFilterActive || srtConnFilter != "") {
		var data *defs.APISRTConnList
		data, err := srtServer.APIConnsList()
		if err == nil && len(data.Items) != 0 {
			out.WriteString("# SRT connections\n" + idLabelDeprecation)
			out.WriteString("# The remoteAddr label is deprecated.\n")
			for _, i := range data.Items {
				if srtConnFilter == "" || srtConnFilter == i.ID.String() {
					labels := formatLabels(map[string]string{
						"id":    i.ID.String(),
						"state": string(i.State),
						"path":  i.Path,

						// deprecated
						"remoteAddr": i.RemoteAddr,
					})

					metric(&out, "srt_conns", labels, 1)
					metric(&out, "srt_conns_packets_sent", labels, int64(i.PacketsSent))
					metric(&out, "srt_conns_packets_received", labels, int64(i.PacketsReceived))
					metric(&out, "srt_conns_packets_sent_unique", labels, int64(i.PacketsSentUnique))
					metric(&out, "srt_conns_packets_received_unique", labels, int64(i.PacketsReceivedUnique))
					metric(&out, "srt_conns_packets_send_loss", labels, int64(i.PacketsSendLoss))
					metric(&out, "srt_conns_packets_received_loss", labels, int64(i.PacketsReceivedLoss))
					metric(&out, "srt_conns_packets_retrans", labels, int64(i.PacketsRetrans))
					metric(&out, "srt_conns_packets_received_retrans", labels, int64(i.PacketsReceivedRetrans))
					metric(&out, "srt_conns_packets_sent_ack", labels, int64(i.PacketsSentACK))
					metric(&out, "srt_conns_packets_received_ack", labels, int64(i.PacketsReceivedACK))
					metric(&out, "srt_conns_packets_sent_nak", labels, int64(i.PacketsSentNAK))
					metric(&out, "srt_conns_packets_received_nak", labels, int64(i.PacketsReceivedNAK))
					metric(&out, "srt_conns_packets_sent_km", labels, int64(i.PacketsSentKM))
					metric(&out, "srt_conns_packets_received_km", labels, int64(i.PacketsReceivedKM))
					metric(&out, "srt_conns_us_snd_duration", labels, int64(i.UsSndDuration))
					metric(&out, "srt_conns_packets_received_belated", labels, int64(i.PacketsReceivedBelated))
					metric(&out, "srt_conns_packets_send_drop", labels, int64(i.PacketsSendDrop))
					metric(&out, "srt_conns_packets_received_drop", labels, int64(i.PacketsReceivedDrop))
					metric(&out, "srt_conns_packets_received_undecrypt", labels, int64(i.PacketsReceivedUndecrypt))
					metric(&out, "srt_conns_bytes_sent", labels, int64(i.BytesSent))
					metric(&out, "srt_conns_bytes_received", labels, int64(i.BytesReceived))
					metric(&out, "srt_conns_bytes_sent_unique", labels, int64(i.BytesSentUnique))
					metric(&out, "srt_conns_bytes_received_unique", labels, int64(i.BytesReceivedUnique))
					metric(&out, "srt_conns_bytes_received_loss", labels, int64(i.BytesReceivedLoss))
					metric(&out, "srt_conns_bytes_retrans", labels, int64(i.BytesRetrans))
					metric(&out, "srt_conns_bytes_received_retrans", labels, int64(i.BytesReceivedRetrans))
					metric(&out, "srt_conns_bytes_received_belated", labels, int64(i.BytesReceivedBelated))
					metric(&out, "srt_conns_bytes_send_drop", labels, int64(i.BytesSendDrop))
					metric(&out, "srt_conns_bytes_received_drop", labels, int64(i.BytesReceivedDrop))
					metric(&out, "srt_conns_bytes_received_undecrypt", labels, int64(i.BytesReceivedUndecrypt))
					metricFloat(&out, "srt_conns_us_packets_send_period", labels, i.UsPacketsSendPeriod)
					metric(&out, "srt_conns_packets_flow_window", labels, int64(i.PacketsFlowWindow))
					metric(&out, "srt_conns_packets_flight_size", labels, int64(i.PacketsFlightSize))
					metricFloat(&out, "srt_conns_ms_rtt", labels, i.MsRTT)
					metricFloat(&out, "srt_conns_mbps_send_rate", labels, i.MbpsSendRate)
					metricFloat(&out, "srt_conns_mbps_receive_rate", labels, i.MbpsReceiveRate)
					metricFloat(&out, "srt_conns_mbps_link_capacity", labels, i.MbpsLinkCapacity)
					metric(&out, "srt_conns_bytes_avail_send_buf", labels, int64(i.BytesAvailSendBuf))
					metric(&out, "srt_conns_bytes_avail_receive_buf", labels, int64(i.BytesAvailReceiveBuf))
					metricFloat(&out, "srt_conns_mbps_max_bw", labels, i.MbpsMaxBW)
					metric(&out, "srt_conns_bytes_mss", labels, int64(i.ByteMSS))
					metric(&out, "srt_conns_packets_send_buf", labels, int64(i.PacketsSendBuf))
					metric(&out, "srt_conns_bytes_send_buf", labels, int64(i.BytesSendBuf))
					metric(&out, "srt_conns_ms_send_buf", labels, int64(i.MsSendBuf))
					metric(&out, "srt_conns_ms_send_tsb_pd_delay", labels, int64(i.MsSendTsbPdDelay))
					metric(&out, "srt_conns_packets_receive_buf", labels, int64(i.PacketsReceiveBuf))
					metric(&out, "srt_conns_bytes_receive_buf", labels, int64(i.BytesReceiveBuf))
					metric(&out, "srt_conns_ms_receive_buf", labels, int64(i.MsReceiveBuf))
					metric(&out, "srt_conns_ms_receive_tsb_pd_delay", labels, int64(i.MsReceiveTsbPdDelay))
					metric(&out, "srt_conns_packets_reorder_tolerance", labels, int64(i.PacketsReorderTolerance))
					metric(&out, "srt_conns_packets_received_avg_belated_time", labels, int64(i.PacketsReceivedAvgBelatedTime))
					metricFloat(&out, "srt_conns_packets_send_loss_rate", labels, i.PacketsSendLossRate)
					metricFloat(&out, "srt_conns_packets_received_loss_rate", labels, i.PacketsReceivedLossRate)
					metric(&out, "srt_conns_outbound_frames_discarded", labels, int64(i.OutboundFramesDiscarded))
				}
			}
			out.WriteString("\n")
		} else if srtConnFilter == "" {
			out.WriteString("# SRT connections\n" + idLabelDeprecation)
			out.WriteString("# The remoteAddr label is deprecated.\n")
			metric(&out, "srt_conns", "", 0)
			metric(&out, "srt_conns_packets_sent", "", 0)
			metric(&out, "srt_conns_packets_received", "", 0)
			metric(&out, "srt_conns_packets_sent_unique", "", 0)
			metric(&out, "srt_conns_packets_received_unique", "", 0)
			metric(&out, "srt_conns_packets_send_loss", "", 0)
			metric(&out, "srt_conns_packets_received_loss", "", 0)
			metric(&out, "srt_conns_packets_retrans", "", 0)
			metric(&out, "srt_conns_packets_received_retrans", "", 0)
			metric(&out, "srt_conns_packets_sent_ack", "", 0)
			metric(&out, "srt_conns_packets_received_ack", "", 0)
			metric(&out, "srt_conns_packets_sent_nak", "", 0)
			metric(&out, "srt_conns_packets_received_nak", "", 0)
			metric(&out, "srt_conns_packets_sent_km", "", 0)
			metric(&out, "srt_conns_packets_received_km", "", 0)
			metric(&out, "srt_conns_us_snd_duration", "", 0)
			metric(&out, "srt_conns_packets_received_belated", "", 0)
			metric(&out, "srt_conns_packets_send_drop", "", 0)
			metric(&out, "srt_conns_packets_received_drop", "", 0)
			metric(&out, "srt_conns_packets_received_undecrypt", "", 0)
			metric(&out, "srt_conns_bytes_sent", "", 0)
			metric(&out, "srt_conns_bytes_received", "", 0)
			metric(&out, "srt_conns_bytes_sent_unique", "", 0)
			metric(&out, "srt_conns_bytes_received_unique", "", 0)
			metric(&out, "srt_conns_bytes_received_loss", "", 0)
			metric(&out, "srt_conns_bytes_retrans", "", 0)
			metric(&out, "srt_conns_bytes_received_retrans", "", 0)
			metric(&out, "srt_conns_bytes_received_belated", "", 0)
			metric(&out, "srt_conns_bytes_send_drop", "", 0)
			metric(&out, "srt_conns_bytes_received_drop", "", 0)
			metric(&out, "srt_conns_bytes_received_undecrypt", "", 0)
			metricFloat(&out, "srt_conns_us_packets_send_period", "", 0)
			metric(&out, "srt_conns_packets_flow_window", "", 0)
			metric(&out, "srt_conns_packets_flight_size", "", 0)
			metricFloat(&out, "srt_conns_ms_rtt", "", 0)
			metricFloat(&out, "srt_conns_mbps_send_rate", "", 0)
			metricFloat(&out, "srt_conns_mbps_receive_rate", "", 0)
			metricFloat(&out, "srt_conns_mbps_link_capacity", "", 0)
			metric(&out, "srt_conns_bytes_avail_send_buf", "", 0)
			metric(&out, "srt_conns_bytes_avail_receive_buf", "", 0)
			metricFloat(&out, "srt_conns_mbps_max_bw", "", 0)
			metric(&out, "srt_conns_bytes_mss", "", 0)
			metric(&out, "srt_conns_packets_send_buf", "", 0)
			metric(&out, "srt_conns_bytes_send_buf", "", 0)
			metric(&out, "srt_conns_ms_send_buf", "", 0)
			metric(&out, "srt_conns_ms_send_tsb_pd_delay", "", 0)
			metric(&out, "srt_conns_packets_receive_buf", "", 0)
			metric(&out, "srt_conns_bytes_receive_buf", "", 0)
			metric(&out, "srt_conns_ms_receive_buf", "", 0)
			metric(&out, "srt_conns_ms_receive_tsb_pd_delay", "", 0)
			metric(&out, "srt_conns_packets_reorder_tolerance", "", 0)
			metric(&out, "srt_conns_packets_received_avg_belated_time", "", 0)
			metricFloat(&out, "srt_conns_packets_send_loss_rate", "", 0)
			metricFloat(&out, "srt_conns_packets_received_loss_rate", "", 0)
			metric(&out, "srt_conns_outbound_frames_discarded", "", 0)
			out.WriteString("\n")
		}
	}

	if !interfaceIsEmpty(webRTCServer) &&
		(typ == "" || typ == metricsTypeWebRTCSessions) &&
		(!anyFilterActive || webrtcSessionFilter != "") {
		var data *defs.APIWebRTCSessionList
		data, err := webRTCServer.APISessionsList()
		if err == nil && len(data.Items) != 0 {
			out.WriteString("# WebRTC sessions\n" + idLabelDeprecation)
			out.WriteString("# The remoteAddr label is deprecated.\n")
			for _, i := range data.Items {
				if webrtcSessionFilter == "" || webrtcSessionFilter == i.ID.String() {
					labels := formatLabels(map[string]string{
						"id":    i.ID.String(),
						"state": string(i.State),
						"path":  i.Path,

						// deprecated
						"remoteAddr": i.RemoteAddr,
					})

					metric(&out, "webrtc_sessions", labels, 1)
					if i.Entry != "" {
						metric(&out, "webrtc_session_entry", formatLabels(map[string]string{"id": i.ID.String(), "entry": i.Entry}), 1)
					}
					metric(&out, "webrtc_sessions_inbound_bytes", labels, int64(i.InboundBytes))
					metric(&out, "webrtc_sessions_inbound_rtp_packets", labels, int64(i.InboundRTPPackets))
					metric(&out, "webrtc_sessions_inbound_rtp_packets_lost", labels, int64(i.InboundRTPPacketsLost))
					metricFloat(&out, "webrtc_sessions_inbound_rtp_packets_jitter", labels, i.InboundRTPPacketsJitter)
					metric(&out, "webrtc_sessions_inbound_rtcp_packets", labels, int64(i.InboundRTCPPackets))
					metric(&out, "webrtc_sessions_outbound_bytes", labels, int64(i.OutboundBytes))
					metric(&out, "webrtc_sessions_outbound_rtp_packets", labels, int64(i.OutboundRTPPackets))
					metric(&out, "webrtc_sessions_outbound_rtcp_packets", labels, int64(i.OutboundRTCPPackets))
					metric(&out, "webrtc_sessions_outbound_frames_discarded", labels, int64(i.OutboundFramesDiscarded))
				}
			}
			out.WriteString("\n")

			out.WriteString("# WebRTC sessions (deprecated)\n")
			for _, i := range data.Items {
				if webrtcSessionFilter == "" || webrtcSessionFilter == i.ID.String() {
					labels := formatLabels(map[string]string{
						"id":         i.ID.String(),
						"state":      string(i.State),
						"path":       i.Path,
						"remoteAddr": i.RemoteAddr,
					})

					metric(&out, "webrtc_sessions_bytes_received", labels, int64(i.BytesReceived))
					metric(&out, "webrtc_sessions_bytes_sent", labels, int64(i.BytesSent))
					metric(&out, "webrtc_sessions_rtp_packets_received", labels, int64(i.RTPPacketsReceived))
					metric(&out, "webrtc_sessions_rtp_packets_sent", labels, int64(i.RTPPacketsSent))
					metric(&out, "webrtc_sessions_rtp_packets_lost", labels, int64(i.RTPPacketsLost))
					metricFloat(&out, "webrtc_sessions_rtp_packets_jitter", labels, i.RTPPacketsJitter)
					metric(&out, "webrtc_sessions_rtcp_packets_received", labels, int64(i.RTCPPacketsReceived))
					metric(&out, "webrtc_sessions_rtcp_packets_sent", labels, int64(i.RTCPPacketsSent))
				}
			}
			out.WriteString("\n")
		} else if webrtcSessionFilter == "" {
			out.WriteString("# WebRTC sessions\n" + idLabelDeprecation)
			out.WriteString("# The remoteAddr label is deprecated.\n")
			metric(&out, "webrtc_sessions", "", 0)
			metric(&out, "webrtc_sessions_inbound_bytes", "", 0)
			metric(&out, "webrtc_sessions_inbound_rtp_packets", "", 0)
			metric(&out, "webrtc_sessions_inbound_rtp_packets_lost", "", 0)
			metricFloat(&out, "webrtc_sessions_inbound_rtp_packets_jitter", "", 0)
			metric(&out, "webrtc_sessions_inbound_rtcp_packets", "", 0)
			metric(&out, "webrtc_sessions_outbound_bytes", "", 0)
			metric(&out, "webrtc_sessions_outbound_rtp_packets", "", 0)
			metric(&out, "webrtc_sessions_outbound_rtcp_packets", "", 0)
			metric(&out, "webrtc_sessions_outbound_frames_discarded", "", 0)
			out.WriteString("\n")

			out.WriteString("# WebRTC sessions (deprecated)\n")
			metric(&out, "webrtc_sessions_bytes_received", "", 0)
			metric(&out, "webrtc_sessions_bytes_sent", "", 0)
			metric(&out, "webrtc_sessions_rtp_packets_received", "", 0)
			metric(&out, "webrtc_sessions_rtp_packets_sent", "", 0)
			metric(&out, "webrtc_sessions_rtp_packets_lost", "", 0)
			metricFloat(&out, "webrtc_sessions_rtp_packets_jitter", "", 0)
			metric(&out, "webrtc_sessions_rtcp_packets_received", "", 0)
			metric(&out, "webrtc_sessions_rtcp_packets_sent", "", 0)
			out.WriteString("\n")
		}
	}

	if !interfaceIsEmpty(moqServer) &&
		(typ == "" || typ == metricsTypeMoQSessions) &&
		(!anyFilterActive || moqSessionFilter != "") {
		var data *defs.APIMoQSessionList
		data, err := moqServer.APISessionsList()
		if err == nil && len(data.Items) != 0 {
			out.WriteString("# MoQ sessions\n" + idLabelDeprecation)
			out.WriteString("# The remoteAddr label is deprecated.\n")
			for _, i := range data.Items {
				if moqSessionFilter == "" || moqSessionFilter == i.ID.String() {
					labels := formatLabels(map[string]string{
						"id":    i.ID.String(),
						"state": string(i.State),
						"path":  i.Path,

						// deprecated
						"remoteAddr": i.RemoteAddr,
					})

					metric(&out, "moq_sessions", labels, 1)
					metric(&out, "moq_sessions_inbound_bytes", labels, int64(i.InboundBytes))
					metric(&out, "moq_sessions_outbound_bytes", labels, int64(i.OutboundBytes))
				}
			}
			out.WriteString("\n")
		} else if moqSessionFilter == "" {
			out.WriteString("# MoQ sessions\n" + idLabelDeprecation)
			out.WriteString("# The remoteAddr label is deprecated.\n")
			metric(&out, "moq_sessions", "", 0)
			metric(&out, "moq_sessions_inbound_bytes", "", 0)
			metric(&out, "moq_sessions_outbound_bytes", "", 0)
			out.WriteString("\n")
		}
	}

	ctx.Writer.WriteHeader(http.StatusOK)
	ctx.Writer.WriteString(out.String()) //nolint:errcheck
}

// SetPathManager is called by core.
func (m *Metrics) SetPathManager(s defs.APIPathManager) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	m.pathManager = s
}

// SetHLSServer is called by core.
func (m *Metrics) SetHLSServer(s defs.APIHLSServer) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	m.hlsServer = s
}

// SetRTSPServer is called by core.
func (m *Metrics) SetRTSPServer(s defs.APIRTSPServer) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	m.rtspServer = s
}

// SetRTSPSServer is called by core.
func (m *Metrics) SetRTSPSServer(s defs.APIRTSPServer) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	m.rtspsServer = s
}

// SetRTMPServer is called by core.
func (m *Metrics) SetRTMPServer(s defs.APIRTMPServer) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	m.rtmpServer = s
}

// SetRTMPSServer is called by core.
func (m *Metrics) SetRTMPSServer(s defs.APIRTMPServer) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	m.rtmpsServer = s
}

// SetSRTServer is called by core.
func (m *Metrics) SetSRTServer(s defs.APISRTServer) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	m.srtServer = s
}

// SetWebRTCServer is called by core.
func (m *Metrics) SetWebRTCServer(s defs.APIWebRTCServer) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	m.webRTCServer = s
}

// SetMoQServer is called by core.
func (m *Metrics) SetMoQServer(s defs.APIMoQServer) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	m.moqServer = s
}
