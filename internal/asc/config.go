// Package asc contains the Automatic Stream Configuration (ASC) server and store.
package asc

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/bluenviron/mediamtx/internal/conf"
)

type ascMeta struct {
	ConfigID string `json:"config_id"`
}

type ascStatus struct {
	Result   string `json:"result"`
	HTMLEnUS string `json:"html_en_us"`
}

type ascIngestEndpoint struct {
	Protocol       string `json:"protocol"`
	URLTemplate    string `json:"url_template"`
	Authentication string `json:"authentication,omitempty"`
}

type ascFramerate struct {
	Numerator   int `json:"numerator"`
	Denominator int `json:"denominator"`
}

type ascEncoderConfig struct {
	Type        string         `json:"type"`
	Width       int            `json:"width"`
	Height      int            `json:"height"`
	CanvasIndex int            `json:"canvas_index"`
	Framerate   ascFramerate   `json:"framerate"`
	Settings    map[string]any `json:"settings"`
}

type ascAudioConfig struct {
	Codec    string         `json:"codec"`
	Channels int            `json:"channels"`
	TrackID  int            `json:"track_id"`
	Settings map[string]any `json:"settings"`
}

type ascAudioConfigurations struct {
	Live []ascAudioConfig `json:"live"`
	Vod  []ascAudioConfig `json:"vod"`
}

type ascResponse struct {
	Meta                  ascMeta                `json:"meta"`
	Status                *ascStatus             `json:"status"`
	IngestEndpoints       []ascIngestEndpoint    `json:"ingest_endpoints"`
	EncoderConfigurations []ascEncoderConfig     `json:"encoder_configurations"`
	AudioConfigurations   ascAudioConfigurations `json:"audio_configurations"`
}

func resolveURLPlaceholders(raw string, pathName string, matches []string) string {
	out := strings.ReplaceAll(raw, "$MTX_PATH", pathName)
	for i := len(matches) - 1; i >= 1; i-- {
		out = strings.ReplaceAll(out, "$G"+strconv.FormatInt(int64(i), 10), matches[i])
	}
	return out
}

func extractQueryString(raw string) (string, url.Values) {
	base, rawQuery, found := strings.Cut(raw, "?")
	if !found {
		return base, url.Values{}
	}
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return base, url.Values{}
	}
	return base, q
}

func mergeAuthQuery(baseAuth string, incomingAuth string) string {
	baseKey, baseQuery := extractQueryString(baseAuth)
	_, incomingQuery := extractQueryString(incomingAuth)
	if len(baseQuery) == 0 && len(incomingQuery) == 0 {
		return baseKey
	}

	merged := url.Values{}
	for k, vals := range baseQuery {
		for _, v := range vals {
			merged.Set(k, v)
		}
	}
	for k, vals := range incomingQuery {
		for _, v := range vals {
			merged.Set(k, v)
		}
	}

	return baseKey + "?" + merged.Encode()
}

func sanitizeURLForLog(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "<invalid URL>"
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func hasBandwidthTest(rawAuth string) bool {
	_, q := extractQueryString(rawAuth)
	return strings.EqualFold(q.Get("bandwidthtest"), "true")
}

func summarizeASCConfig(resp *ascResponse, bandwidthTest bool) string {
	var parts []string
	if resp.Meta.ConfigID != "" {
		parts = append(parts, "config_id="+resp.Meta.ConfigID)
	}

	var videoCodecs []string
	for _, enc := range resp.EncoderConfigurations {
		c := normalizeVideoCodec(enc.Type)
		if c != "" && !slices.Contains(videoCodecs, c) {
			videoCodecs = append(videoCodecs, c)
		}
	}
	if len(resp.EncoderConfigurations) > 0 {
		if len(videoCodecs) > 0 {
			parts = append(parts, fmt.Sprintf("%d video [%s]",
				len(resp.EncoderConfigurations), strings.Join(videoCodecs, ", ")))
		} else {
			parts = append(parts, fmt.Sprintf("%d video", len(resp.EncoderConfigurations)))
		}
	}

	var liveAudioCodecs []string
	for _, aud := range resp.AudioConfigurations.Live {
		c := strings.ToLower(aud.Codec)
		if c != "" && !slices.Contains(liveAudioCodecs, c) {
			liveAudioCodecs = append(liveAudioCodecs, c)
		}
	}
	if len(resp.AudioConfigurations.Live) > 0 {
		if len(liveAudioCodecs) > 0 {
			parts = append(parts, fmt.Sprintf("%d audio [%s]",
				len(resp.AudioConfigurations.Live), strings.Join(liveAudioCodecs, ", ")))
		} else {
			parts = append(parts, fmt.Sprintf("%d audio", len(resp.AudioConfigurations.Live)))
		}
	}

	if len(resp.AudioConfigurations.Vod) > 0 {
		parts = append(parts, fmt.Sprintf("%d vod audio", len(resp.AudioConfigurations.Vod)))
	}

	if bandwidthTest {
		parts = append(parts, "bandwidthtest")
	}

	return strings.Join(parts, ", ")
}

func formatASCTrackDetails(resp *ascResponse) string {
	videoParts := make([]string, 0, len(resp.EncoderConfigurations))
	for _, enc := range resp.EncoderConfigurations {
		fps := ""
		if enc.Framerate.Numerator > 0 {
			den := enc.Framerate.Denominator
			if den <= 0 {
				den = 1
			}
			if enc.Framerate.Numerator%den == 0 {
				fps = fmt.Sprintf("@%d", enc.Framerate.Numerator/den)
			} else {
				fps = fmt.Sprintf("@%d/%d", enc.Framerate.Numerator, den)
			}
		}
		br := ""
		if b := extractBitrate(enc.Settings); b > 0 {
			br = fmt.Sprintf(" %.0fkbps", b)
		}
		videoParts = append(videoParts, fmt.Sprintf("%dx%d%s %s%s",
			enc.Width, enc.Height, fps, normalizeVideoCodec(enc.Type), br))
	}

	audioParts := make([]string, 0, len(resp.AudioConfigurations.Live))
	for _, aud := range resp.AudioConfigurations.Live {
		br := ""
		if b := extractBitrate(aud.Settings); b > 0 {
			br = fmt.Sprintf(" %.0fkbps", b)
		}
		audioParts = append(audioParts, fmt.Sprintf("%s %dch%s",
			strings.ToLower(aud.Codec), aud.Channels, br))
	}

	return fmt.Sprintf("video=[%s], audio=[%s]",
		strings.Join(videoParts, ", "), strings.Join(audioParts, ", "))
}

func selectIngestEndpoint(endpoints []ascIngestEndpoint) (ascIngestEndpoint, bool) {
	for _, ep := range endpoints {
		if strings.EqualFold(ep.Protocol, "RTMPS") {
			return ep, true
		}
	}
	for _, ep := range endpoints {
		if strings.EqualFold(ep.Protocol, "RTMP") {
			return ep, true
		}
	}
	return ascIngestEndpoint{}, false
}

func buildForwardRTMPURL(endpoint ascIngestEndpoint, incomingAuth string, configID string) (string, error) {
	templateBase, templateQuery := extractQueryString(endpoint.URLTemplate)
	baseURL := strings.TrimSuffix(templateBase, "/{stream_key}")
	baseURL = strings.TrimSuffix(baseURL, "/{stream_key}/")
	baseURL = strings.TrimRight(baseURL, "/")

	if !strings.HasPrefix(baseURL, "rtmp://") && !strings.HasPrefix(baseURL, "rtmps://") {
		return "", fmt.Errorf("unsupported ingest URL scheme in %q", endpoint.URLTemplate)
	}

	_, incomingQuery := extractQueryString(incomingAuth)

	rawAuth := endpoint.Authentication
	if rawAuth == "" {
		rawAuth = incomingAuth
	}
	cleanKey, authQuery := extractQueryString(rawAuth)

	merged := url.Values{}
	for k, vals := range templateQuery {
		for _, v := range vals {
			merged.Set(k, v)
		}
	}
	for k, vals := range authQuery {
		for _, v := range vals {
			merged.Set(k, v)
		}
	}
	for k, vals := range incomingQuery {
		for _, v := range vals {
			merged.Set(k, v)
		}
	}
	if configID != "" {
		merged.Set("clientConfigId", configID)
	}

	fragment := cleanKey
	if encoded := merged.Encode(); encoded != "" {
		fragment += "?" + encoded
	}

	return baseURL + "#" + fragment, nil
}

func normalizeVideoCodec(encoderType string) string {
	lower := strings.ToLower(encoderType)
	switch {
	case strings.Contains(lower, "hevc"), strings.Contains(lower, "h265"):
		return "h265"
	case strings.Contains(lower, "av1"):
		return "av1"
	case strings.Contains(lower, "vp9"):
		return "vp9"
	case strings.Contains(lower, "h264"), strings.Contains(lower, "x264"), strings.Contains(lower, "avc"):
		return "h264"
	default:
		return lower
	}
}

func extractBitrate(settings map[string]any) float64 {
	if settings == nil {
		return 0
	}
	raw, ok := settings["bitrate"]
	if !ok {
		return 0
	}
	switch v := raw.(type) {
	case float64:
		return v
	case json.Number:
		f, _ := v.Float64()
		return f
	default:
		return 0
	}
}

func sameFramerate(a ascFramerate, b ascFramerate) bool {
	da := a.Denominator
	if da == 0 {
		da = 1
	}
	db := b.Denominator
	if db == 0 {
		db = 1
	}
	return a.Numerator*db == b.Numerator*da
}

func compareAudioTracks(kind string, primary []ascAudioConfig, secondary []ascAudioConfig) error {
	if len(primary) != len(secondary) {
		return fmt.Errorf("%s audio track count mismatch (%d vs %d)", kind, len(primary), len(secondary))
	}
	for i := range primary {
		p := primary[i]
		s := secondary[i]
		if !strings.EqualFold(p.Codec, s.Codec) {
			return fmt.Errorf("%s audio track %d codec mismatch (%s vs %s)", kind, i, p.Codec, s.Codec)
		}
		if p.Channels != s.Channels {
			return fmt.Errorf("%s audio track %d channels mismatch (%d vs %d)", kind, i, p.Channels, s.Channels)
		}
		pb := extractBitrate(p.Settings)
		sb := extractBitrate(s.Settings)
		if pb > 0 && sb > 0 && pb > sb {
			return fmt.Errorf("%s audio track %d bitrate exceeds secondary limit (%.0f > %.0f)", kind, i, pb, sb)
		}
	}
	return nil
}

func tracksCompatible(primary *ascResponse, secondary *ascResponse) error {
	if len(primary.EncoderConfigurations) == 0 {
		return fmt.Errorf("primary response has no video encoder configurations")
	}
	if len(primary.EncoderConfigurations) != len(secondary.EncoderConfigurations) {
		return fmt.Errorf("video track count mismatch (%d vs %d)",
			len(primary.EncoderConfigurations), len(secondary.EncoderConfigurations))
	}

	for i := range primary.EncoderConfigurations {
		p := primary.EncoderConfigurations[i]
		s := secondary.EncoderConfigurations[i]

		pCodec := normalizeVideoCodec(p.Type)
		sCodec := normalizeVideoCodec(s.Type)
		if pCodec != sCodec {
			return fmt.Errorf("video track %d codec mismatch (%s vs %s)", i, pCodec, sCodec)
		}
		if p.Width != s.Width || p.Height != s.Height {
			return fmt.Errorf("video track %d resolution mismatch (%dx%d vs %dx%d)",
				i, p.Width, p.Height, s.Width, s.Height)
		}
		if p.CanvasIndex != s.CanvasIndex {
			return fmt.Errorf("video track %d canvas mismatch (%d vs %d)", i, p.CanvasIndex, s.CanvasIndex)
		}
		if !sameFramerate(p.Framerate, s.Framerate) {
			return fmt.Errorf("video track %d framerate mismatch (%d/%d vs %d/%d)",
				i, p.Framerate.Numerator, p.Framerate.Denominator,
				s.Framerate.Numerator, s.Framerate.Denominator)
		}
		pb := extractBitrate(p.Settings)
		sb := extractBitrate(s.Settings)
		if pb > 0 && sb > 0 && pb > sb {
			return fmt.Errorf("video track %d bitrate exceeds secondary limit (%.0f > %.0f)", i, pb, sb)
		}
	}

	err := compareAudioTracks("live", primary.AudioConfigurations.Live, secondary.AudioConfigurations.Live)
	if err != nil {
		return err
	}
	err = compareAudioTracks("vod", primary.AudioConfigurations.Vod, secondary.AudioConfigurations.Vod)
	if err != nil {
		return err
	}

	return nil
}

func extractHostname(reqHost string) string {
	if reqHost == "" {
		return "127.0.0.1"
	}
	host, _, err := net.SplitHostPort(reqHost)
	if err == nil {
		if host == "" {
			return "127.0.0.1"
		}
		return host
	}
	return strings.Trim(reqHost, "[]")
}

func extractPort(addr string, defaultPort string) string {
	_, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		return defaultPort
	}
	return port
}

func splitPathForRTMP(pathName string) (string, string) {
	before, after, found := strings.CutLast(pathName, "/")
	if !found {
		return "", pathName
	}
	return "/" + before, after
}

func buildClientIngestEndpoints(
	reqHost string,
	pathName string,
	rtmpAddr string,
	rtmpsAddr string,
	rtmpEnc conf.Encryption,
	authUser string,
	authPass string,
) []ascIngestEndpoint {
	host := extractHostname(reqHost)
	appPrefix, streamAuth := splitPathForRTMP(pathName)

	query := url.Values{}
	if authUser != "" {
		query.Set("user", authUser)
	}
	if authPass != "" {
		query.Set("pass", authPass)
	}
	querySuffix := ""
	if encoded := query.Encode(); encoded != "" {
		querySuffix = "?" + encoded
	}

	plainPort := extractPort(rtmpAddr, "1935")
	securePort := extractPort(rtmpsAddr, "1936")

	plainURL := fmt.Sprintf("rtmp://%s%s/{stream_key}%s", net.JoinHostPort(host, plainPort), appPrefix, querySuffix)
	secureURL := fmt.Sprintf("rtmps://%s%s/{stream_key}%s", net.JoinHostPort(host, securePort), appPrefix, querySuffix)

	switch rtmpEnc {
	case conf.EncryptionStrict:
		return []ascIngestEndpoint{
			{
				Protocol:       "RTMPS",
				URLTemplate:    secureURL,
				Authentication: streamAuth,
			},
			{
				Protocol:       "RTMP",
				URLTemplate:    secureURL,
				Authentication: streamAuth,
			},
		}

	case conf.EncryptionOptional:
		return []ascIngestEndpoint{
			{
				Protocol:       "RTMPS",
				URLTemplate:    secureURL,
				Authentication: streamAuth,
			},
			{
				Protocol:       "RTMP",
				URLTemplate:    plainURL,
				Authentication: streamAuth,
			},
		}

	default:
		return []ascIngestEndpoint{
			{
				Protocol:       "RTMP",
				URLTemplate:    plainURL,
				Authentication: streamAuth,
			},
			{
				Protocol:       "RTMPS",
				URLTemplate:    plainURL,
				Authentication: streamAuth,
			},
		}
	}
}
