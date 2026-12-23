package conf

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/pmp4"

	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/httpp"
	"github.com/bluenviron/mediamtx/internal/protocols/srt"
)

var (
	rePathName              = regexp.MustCompile(`^[0-9a-zA-Z_\-/\.]+$`)
	reSourcePlaceholderPort = regexp.MustCompile(`:\$G[0-9]+`)
	reSourcePlaceholder     = regexp.MustCompile(`\$G[0-9]+`)
)

// IsValidPathName checks whether the path name is valid.
func IsValidPathName(name string) error {
	if name == "" {
		return fmt.Errorf("cannot be empty")
	}

	if name[0] == '/' {
		return fmt.Errorf("can't begin with a slash")
	}

	if name[len(name)-1] == '/' {
		return fmt.Errorf("can't end with a slash")
	}

	if !rePathName.MatchString(name) {
		return fmt.Errorf("can contain only alphanumeric characters, underscore, dot, minus, slash")
	}

	// prevent directory traversal attacks
	for segment := range strings.SplitSeq(name, "/") {
		if segment == "." || segment == ".." {
			return fmt.Errorf("can't contain dot path segments")
		}
	}

	// prevent aliasing, since the file system collapses repeated slashes
	if strings.Contains(name, "//") {
		return fmt.Errorf("can't contain consecutive slashes")
	}

	return nil
}

func checkSRTPassphrase(passphrase string) error {
	if passphrase != "" && (len(passphrase) < 10 || len(passphrase) > 79) {
		return fmt.Errorf("must be between 10 and 79 characters")
	}
	return nil
}

func checkRedirect(target string) error {
	if strings.HasPrefix(target, "/") {
		return IsValidPathName(target[1:])
	}

	u, err := rtspValidateURL(target, false)
	if err != nil {
		return fmt.Errorf("not a valid RTSP URL")
	}

	if u.User != nil {
		return fmt.Errorf("RTSP redirect URLs must not contain a username or password")
	}

	return nil
}

func replaceURLPlaceholders(source string) string {
	s := reSourcePlaceholderPort.ReplaceAllString(source, ":1935")
	return reSourcePlaceholder.ReplaceAllString(s, "abc")
}

func checkUserInfo(user *url.Userinfo) error {
	if user == nil {
		return nil
	}

	// An explicitly empty password ("user:@host") is valid and is required
	// by some legacy devices, whose password cannot be set (#395).
	// A missing password ("user@host") or a missing username (":pass@host")
	// is most probably a typo and is rejected.
	pass, passSet := user.Password()
	switch {
	case user.Username() != "" && !passSet:
		return fmt.Errorf("username was provided but password is missing; " +
			"if the password is intentionally empty, use 'user:@host'")
	case user.Username() == "" && pass != "":
		return fmt.Errorf("password was provided but username is missing")
	}

	return nil
}

func webrtcToHTTP(source string) (string, error) {
	for _, m := range [][2]string{
		{"whep://", "http://"},
		{"wheps://", "https://"},
		{"whip://", "http://"},
		{"whips://", "https://"},
	} {
		if rest, ok := strings.CutPrefix(source, m[0]); ok {
			return m[1] + rest, nil
		}
	}

	return "", fmt.Errorf("unsupported scheme")
}

func webrtcValidateURL(source string) (*url.URL, error) {
	httpSource, err := webrtcToHTTP(source)
	if err != nil {
		return nil, err
	}

	u, err := httpp.ParseURL(httpSource)
	if err != nil {
		return nil, err
	}

	err = checkUserInfo(u.User)
	if err != nil {
		return nil, err
	}

	return u, nil
}

func validateURL(source string) (*url.URL, error) {
	u, err := url.Parse(source)
	if err != nil {
		return nil, fmt.Errorf("not a valid URL")
	}

	if u.Hostname() == "" {
		return nil, fmt.Errorf("hostname is empty")
	}

	err = checkUserInfo(u.User)
	if err != nil {
		return nil, err
	}

	return u, nil
}

func srtValidateURL(source string) error {
	var u srt.URL
	return u.Parse(source)
}

func rtspValidateURL(source string, allowTunnels bool) (*base.URL, error) {
	if allowTunnels {
		switch {
		case strings.HasPrefix(source, "rtsp+http://"):
			source = "rtsp://" + strings.TrimPrefix(source, "rtsp+http://")
		case strings.HasPrefix(source, "rtsps+http://"):
			source = "rtsps://" + strings.TrimPrefix(source, "rtsps+http://")
		case strings.HasPrefix(source, "rtsp+ws://"):
			source = "rtsp://" + strings.TrimPrefix(source, "rtsp+ws://")
		case strings.HasPrefix(source, "rtsps+ws://"):
			source = "rtsps://" + strings.TrimPrefix(source, "rtsps+ws://")
		}
	}

	u, err := base.ParseURL(source)
	if err != nil {
		return nil, fmt.Errorf("not a valid URL")
	}

	err = checkUserInfo(u.User)
	if err != nil {
		return nil, err
	}

	return u, nil
}

func checkMP4MagicBytes(f io.ReadSeeker) error {
	magicBytes := make([]byte, 4)

	_, err := f.Seek(4, io.SeekStart)
	if err != nil {
		return err
	}

	_, err = io.ReadFull(f, magicBytes)
	if err != nil {
		return err
	}

	if !bytes.Equal(magicBytes, []byte("ftyp")) {
		return fmt.Errorf("file is not MP4, magic bytes are %v", magicBytes)
	}

	_, err = f.Seek(0, io.SeekStart)
	if err != nil {
		return err
	}

	return nil
}

func checkAlwaysAvailableFile(fpath string) error {
	f, err := os.Open(fpath)
	if err != nil {
		return err
	}
	defer f.Close()

	err = checkMP4MagicBytes(f)
	if err != nil {
		return err
	}

	var presentation pmp4.Presentation
	err = presentation.Unmarshal(f)
	if err == nil {
		return checkAlwaysAvailablePresentationTracks(presentation.Tracks)
	}

	_, err = f.Seek(0, io.SeekStart)
	if err != nil {
		return err
	}
	init, err := validateAlwaysAvailableFMP4(f)
	if err != nil {
		return err
	}
	return checkAlwaysAvailableFMP4Tracks(init)
}

func checkAlwaysAvailablePresentationTracks(tracks []*pmp4.Track) error {
	if len(tracks) == 0 {
		return fmt.Errorf("file does not contain any track")
	}
	for _, track := range tracks {
		switch track.Codec.(type) {
		case *codecs.AV1, *codecs.VP9, *codecs.H265, *codecs.H264, *codecs.Opus, *codecs.MPEG4Audio, *codecs.LPCM:
		default:
			return fmt.Errorf("unsupported codec %T", track.Codec)
		}
	}
	return nil
}

func checkAlwaysAvailableFMP4Tracks(init *fmp4.Init) error {
	if len(init.Tracks) == 0 {
		return fmt.Errorf("file does not contain any track")
	}
	for _, track := range init.Tracks {
		switch track.Codec.(type) {
		case *codecs.AV1, *codecs.VP9, *codecs.H265, *codecs.H264, *codecs.Opus, *codecs.MPEG4Audio, *codecs.LPCM:
		default:
			return fmt.Errorf("unsupported codec %T", track.Codec)
		}
	}
	return nil
}

func validateAlwaysAvailableFMP4(r interface {
	io.ReadSeeker
	io.ReaderAt
}) (*fmp4.Init, error) {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	header := make([]byte, 8)
	if _, err := io.ReadFull(r, header); err != nil {
		return nil, err
	}
	if !bytes.Equal(header[4:], []byte("ftyp")) {
		return nil, fmt.Errorf("ftyp box not found")
	}
	ftypSize := int64(binary.BigEndian.Uint32(header))
	if ftypSize < 8 {
		return nil, fmt.Errorf("invalid ftyp box size: %d", ftypSize)
	}

	if _, err := r.Seek(ftypSize, io.SeekStart); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(r, header); err != nil {
		return nil, err
	}
	if !bytes.Equal(header[4:], []byte("moov")) {
		return nil, fmt.Errorf("moov box not found")
	}
	moovSize := int64(binary.BigEndian.Uint32(header))
	if moovSize < 8 {
		return nil, fmt.Errorf("invalid moov box size: %d", moovSize)
	}
	pos := ftypSize + moovSize

	headerData := make([]byte, pos)
	if _, err := r.ReadAt(headerData, 0); err != nil {
		return nil, err
	}
	var init fmp4.Init
	if err := init.Unmarshal(bytes.NewReader(headerData)); err != nil {
		return nil, err
	}
	if len(init.Tracks) == 0 {
		return nil, fmt.Errorf("file does not contain any track")
	}

	fileEnd, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	samplesPerTrack := make(map[int]uint64)

	for pos < fileEnd {
		if _, err = r.Seek(pos, io.SeekStart); err != nil {
			return nil, err
		}
		if _, err = io.ReadFull(r, header); err != nil {
			return nil, err
		}
		if !bytes.Equal(header[4:], []byte("moof")) {
			return nil, fmt.Errorf("moof box not found")
		}
		moofSize := int64(binary.BigEndian.Uint32(header))
		if moofSize < 8 {
			return nil, fmt.Errorf("invalid moof box size: %d", moofSize)
		}
		moofEnd := pos + moofSize
		if moofEnd > fileEnd {
			return nil, fmt.Errorf("truncated moof box")
		}
		if _, err = r.ReadAt(header, moofEnd); err != nil {
			return nil, fmt.Errorf("truncated mdat box")
		}
		if !bytes.Equal(header[4:], []byte("mdat")) {
			return nil, fmt.Errorf("mdat box not found")
		}
		mdatSize := int64(binary.BigEndian.Uint32(header))
		if mdatSize < 8 {
			return nil, fmt.Errorf("invalid mdat box size: %d", mdatSize)
		}
		mdatEnd := moofEnd + mdatSize
		if mdatEnd > fileEnd {
			return nil, fmt.Errorf("truncated mdat box")
		}

		fragment := make([]byte, moofSize+mdatSize)
		if _, err = r.ReadAt(fragment, pos); err != nil {
			return nil, err
		}
		var parts fmp4.Parts
		if err = parts.Unmarshal(fragment); err != nil {
			return nil, err
		}
		for _, part := range parts {
			for _, track := range part.Tracks {
				samplesPerTrack[track.ID] += uint64(len(track.Samples))
			}
		}
		pos = mdatEnd
	}

	if pos == ftypSize+moovSize {
		return nil, fmt.Errorf("file does not contain any fragment")
	}
	for _, track := range init.Tracks {
		if samplesPerTrack[track.ID] == 0 {
			return nil, fmt.Errorf("track %d does not contain any sample", track.ID)
		}
	}
	return &init, nil
}

// FindPathConf returns the configuration corresponding to the given path name.
func FindPathConf(pathConfs map[string]*Path, name string) (*Path, []string, error) {
	// static path configuration
	if pathConf, ok := pathConfs[name]; ok {
		return pathConf, nil, nil
	}

	// regexp path configuration

	err := IsValidPathName(name)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid path name: %w (%s)", err, name)
	}

	// gather and sort all regexp path configs
	var regexpPathConfs []*Path
	for _, pathConf := range pathConfs {
		if pathConf.Regexp != nil {
			regexpPathConfs = append(regexpPathConfs, pathConf)
		}
	}
	sort.Slice(regexpPathConfs, func(i, j int) bool {
		// keep all and all_others at the end
		if regexpPathConfs[i].Name == "all" || regexpPathConfs[i].Name == "all_others" {
			return false
		}
		if regexpPathConfs[j].Name == "all" || regexpPathConfs[j].Name == "all_others" {
			return true
		}
		return regexpPathConfs[i].Name < regexpPathConfs[j].Name
	})

	// check path against regexp path configs
	for _, pathConf := range regexpPathConfs {
		m := pathConf.Regexp.FindStringSubmatch(name)
		if m != nil {
			return pathConf, m, nil
		}
	}

	return nil, nil, fmt.Errorf("path '%s' is not configured", name)
}

// Path is a path configuration.
type Path struct {
	Regexp *regexp.Regexp `json:"-"`    // filled by Validate()
	Name   string         `json:"name"` // filled by Validate()

	// Groups are the ones of mediamtx.yml, in that order.

	// General
	Source                     string   `json:"source"`
	SourceFingerprint          string   `json:"sourceFingerprint"`
	SourceOnDemand             bool     `json:"sourceOnDemand"`
	SourceOnDemandStartTimeout Duration `json:"sourceOnDemandStartTimeout"`
	SourceOnDemandCloseAfter   Duration `json:"sourceOnDemandCloseAfter"`
	MaxReaders                 int      `json:"maxReaders"`
	SRTReadPassphrase          string   `json:"srtReadPassphrase"`
	Fallback                   *string  `json:"fallback,omitempty" deprecated:"true"`
	UseAbsoluteTimestamp       bool     `json:"useAbsoluteTimestamp"`

	// Always available
	AlwaysAvailable         bool                   `json:"alwaysAvailable"`
	AlwaysAvailableTracks   []AlwaysAvailableTrack `json:"alwaysAvailableTracks"`
	AlwaysAvailableFile     string                 `json:"alwaysAvailableFile"`
	AlwaysAvailableRecorded bool                   `json:"alwaysAvailableRecorded"`

	// Forward
	Forward Forward `json:"forward"`

	// Record
	Record                bool         `json:"record"`
	Playback              *bool        `json:"playback,omitempty" deprecated:"true"`
	RecordPath            string       `json:"recordPath"`
	RecordFormat          RecordFormat `json:"recordFormat"`
	RecordPartDuration    Duration     `json:"recordPartDuration"`
	RecordMaxPartSize     StringSize   `json:"recordMaxPartSize"`
	RecordSegmentDuration Duration     `json:"recordSegmentDuration"`
	RecordDeleteAfter     Duration     `json:"recordDeleteAfter"`

	// Authentication (deprecated)
	PublishUser *HashableCredential `json:"publishUser,omitempty" deprecated:"true"`
	PublishPass *HashableCredential `json:"publishPass,omitempty" deprecated:"true"`
	PublishIPs  *IPNetworks         `json:"publishIPs,omitempty" deprecated:"true"`
	ReadUser    *HashableCredential `json:"readUser,omitempty" deprecated:"true"`
	ReadPass    *HashableCredential `json:"readPass,omitempty" deprecated:"true"`
	ReadIPs     *IPNetworks         `json:"readIPs,omitempty" deprecated:"true"`

	// Publisher source
	OverridePublisher        bool   `json:"overridePublisher"`
	DisablePublisherOverride *bool  `json:"disablePublisherOverride,omitempty" deprecated:"true"`
	SRTPublishPassphrase     string `json:"srtPublishPassphrase"`
	RTSPDemuxMpegts          bool   `json:"rtspDemuxMpegts"`

	// RTSP source
	RTSPTransport          RTSPTransport  `json:"rtspTransport"`
	RTSPAnyPort            bool           `json:"rtspAnyPort"`
	SourceProtocol         *RTSPTransport `json:"sourceProtocol,omitempty" deprecated:"true"`
	SourceAnyPortEnable    *bool          `json:"sourceAnyPortEnable,omitempty" deprecated:"true"`
	RTSPRangeType          RTSPRangeType  `json:"rtspRangeType"`
	RTSPRangeStart         string         `json:"rtspRangeStart"`
	RTSPScale              string         `json:"rtspScale"`
	RTSPUDPReadBufferSize  *uint          `json:"rtspUDPReadBufferSize,omitempty" deprecated:"true"`
	RTSPUDPSourcePortRange []uint         `json:"rtspUDPSourcePortRange"`

	// MPEG-TS source
	MPEGTSUDPReadBufferSize *uint `json:"mpegtsUDPReadBufferSize,omitempty" deprecated:"true"`

	// RTP source
	RTPSDP               string `json:"rtpSDP"`
	RTPUDPReadBufferSize *uint  `json:"rtpUDPReadBufferSize,omitempty" deprecated:"true"`

	// MoQ source
	MoQTransport MoQTransport `json:"moqTransport"`

	// WHEP source
	WHEPBearerToken        string   `json:"whepBearerToken"`
	WHEPSTUNGatherTimeout  Duration `json:"whepSTUNGatherTimeout"`
	WHEPHandshakeTimeout   Duration `json:"whepHandshakeTimeout"`
	WHEPTrackGatherTimeout Duration `json:"whepTrackGatherTimeout"`

	// Redirect source
	SourceRedirect string `json:"sourceRedirect"`

	// Raspberry Pi Camera source
	RPICameraCamID                 uint      `json:"rpiCameraCamID"`
	RPICameraSecondary             bool      `json:"rpiCameraSecondary"`
	RPICameraWidth                 uint      `json:"rpiCameraWidth"`
	RPICameraHeight                uint      `json:"rpiCameraHeight"`
	RPICameraHFlip                 bool      `json:"rpiCameraHFlip"`
	RPICameraVFlip                 bool      `json:"rpiCameraVFlip"`
	RPICameraBrightness            float64   `json:"rpiCameraBrightness"`
	RPICameraContrast              float64   `json:"rpiCameraContrast"`
	RPICameraSaturation            float64   `json:"rpiCameraSaturation"`
	RPICameraSharpness             float64   `json:"rpiCameraSharpness"`
	RPICameraExposure              string    `json:"rpiCameraExposure"`
	RPICameraAWB                   string    `json:"rpiCameraAWB"`
	RPICameraAWBGains              []float64 `json:"rpiCameraAWBGains"`
	RPICameraDenoise               string    `json:"rpiCameraDenoise"`
	RPICameraShutter               uint      `json:"rpiCameraShutter"`
	RPICameraMetering              string    `json:"rpiCameraMetering"`
	RPICameraGain                  float64   `json:"rpiCameraGain"`
	RPICameraEV                    float64   `json:"rpiCameraEV"`
	RPICameraROI                   string    `json:"rpiCameraROI"`
	RPICameraHDR                   bool      `json:"rpiCameraHDR"`
	RPICameraTuningFile            string    `json:"rpiCameraTuningFile"`
	RPICameraMode                  string    `json:"rpiCameraMode"`
	RPICameraFPS                   float64   `json:"rpiCameraFPS"`
	RPICameraAfMode                string    `json:"rpiCameraAfMode"`
	RPICameraAfRange               string    `json:"rpiCameraAfRange"`
	RPICameraAfSpeed               string    `json:"rpiCameraAfSpeed"`
	RPICameraLensPosition          float64   `json:"rpiCameraLensPosition"`
	RPICameraAfWindow              string    `json:"rpiCameraAfWindow"`
	RPICameraFlickerPeriod         uint      `json:"rpiCameraFlickerPeriod"`
	RPICameraTextOverlayEnable     bool      `json:"rpiCameraTextOverlayEnable"`
	RPICameraTextOverlay           string    `json:"rpiCameraTextOverlay"`
	RPICameraCodec                 string    `json:"rpiCameraCodec"`
	RPICameraIDRPeriod             uint      `json:"rpiCameraIDRPeriod"`
	RPICameraBitrate               uint      `json:"rpiCameraBitrate"`
	RPICameraProfile               *string   `json:"rpiCameraProfile,omitempty" deprecated:"true"`
	RPICameraLevel                 *string   `json:"rpiCameraLevel,omitempty" deprecated:"true"`
	RPICameraHardwareH264Profile   *string   `json:"rpiCameraHardwareH264Profile,omitempty" deprecated:"true"`
	RPICameraHardwareH264Level     *string   `json:"rpiCameraHardwareH264Level,omitempty" deprecated:"true"`
	RPICameraSoftwareH264Profile   *string   `json:"rpiCameraSoftwareH264Profile,omitempty" deprecated:"true"`
	RPICameraSoftwareH264Level     *string   `json:"rpiCameraSoftwareH264Level,omitempty" deprecated:"true"`
	RPICameraH264Profile           string    `json:"rpiCameraH264Profile"`
	RPICameraH264Level             string    `json:"rpiCameraH264Level"`
	RPICameraJPEGQuality           *uint     `json:"rpiCameraJPEGQuality,omitempty" deprecated:"true"`
	RPICameraMJPEGQuality          uint      `json:"rpiCameraMJPEGQuality"`
	RPICameraPrimaryName           string    `json:"-"` // filled by Validate()
	RPICameraSecondaryCodec        string    `json:"-"` // filled by Validate()
	RPICameraSecondaryWidth        uint      `json:"-"` // filled by Validate()
	RPICameraSecondaryHeight       uint      `json:"-"` // filled by Validate()
	RPICameraSecondaryFPS          float64   `json:"-"` // filled by Validate()
	RPICameraSecondaryIDRPeriod    uint      `json:"-"` // filled by Validate()
	RPICameraSecondaryBitrate      uint      `json:"-"` // filled by Validate()
	RPICameraSecondaryH264Profile  string    `json:"-"` // filled by Validate()
	RPICameraSecondaryH264Level    string    `json:"-"` // filled by Validate()
	RPICameraSecondaryMJPEGQuality uint      `json:"-"` // filled by Validate()

	// Hooks
	RunOnInit                  string   `json:"runOnInit"`
	RunOnInitRestart           bool     `json:"runOnInitRestart"`
	RunOnDemand                string   `json:"runOnDemand"`
	RunOnDemandRestart         bool     `json:"runOnDemandRestart"`
	RunOnDemandStartTimeout    Duration `json:"runOnDemandStartTimeout"`
	RunOnDemandCloseAfter      Duration `json:"runOnDemandCloseAfter"`
	RunOnUnDemand              string   `json:"runOnUnDemand"`
	RunOnAvailable             string   `json:"runOnAvailable"`
	RunOnAvailableRestart      bool     `json:"runOnAvailableRestart"`
	RunOnUnavailable           string   `json:"runOnUnavailable"`
	RunOnReady                 *string  `json:"runOnReady,omitempty" deprecated:"true"`
	RunOnReadyRestart          *bool    `json:"runOnReadyRestart,omitempty" deprecated:"true"`
	RunOnNotReady              *string  `json:"runOnNotReady,omitempty" deprecated:"true"`
	RunOnOnline                string   `json:"runOnOnline"`
	RunOnOnlineRestart         bool     `json:"runOnOnlineRestart"`
	RunOnOffline               string   `json:"runOnOffline"`
	RunOnRead                  string   `json:"runOnRead"`
	RunOnReadRestart           bool     `json:"runOnReadRestart"`
	RunOnUnread                string   `json:"runOnUnread"`
	RunOnRecordSegmentCreate   string   `json:"runOnRecordSegmentCreate"`
	RunOnRecordSegmentComplete string   `json:"runOnRecordSegmentComplete"`
}

func (pconf *Path) setDefaults() {
	// General
	pconf.Source = "publisher"
	pconf.SourceOnDemandStartTimeout = 10 * Duration(time.Second)
	pconf.SourceOnDemandCloseAfter = 10 * Duration(time.Second)

	// Always available
	pconf.AlwaysAvailableRecorded = true

	// Record
	pconf.RecordPath = "./recordings/%path/%Y-%m-%d_%H-%M-%S-%f_%z"
	pconf.RecordFormat = RecordFormatFMP4
	pconf.RecordPartDuration = Duration(1 * time.Second)
	pconf.RecordMaxPartSize = 50 * 1024 * 1024
	pconf.RecordSegmentDuration = 3600 * Duration(time.Second)
	pconf.RecordDeleteAfter = 24 * 3600 * Duration(time.Second)

	// Publisher source
	pconf.OverridePublisher = true

	// RTSP source
	pconf.RTSPUDPSourcePortRange = []uint{32768, 60999}

	// MoQ source
	pconf.MoQTransport = MoQTransportQUIC

	// WHEP source
	pconf.WHEPSTUNGatherTimeout = Duration(5 * time.Second)
	pconf.WHEPHandshakeTimeout = Duration(10 * time.Second)
	pconf.WHEPTrackGatherTimeout = Duration(2 * time.Second)

	// Raspberry Pi Camera source
	pconf.RPICameraWidth = 1920
	pconf.RPICameraHeight = 1080
	pconf.RPICameraContrast = 1
	pconf.RPICameraSaturation = 1
	pconf.RPICameraSharpness = 1
	pconf.RPICameraExposure = "normal"
	pconf.RPICameraAWB = "auto"
	pconf.RPICameraAWBGains = []float64{0, 0}
	pconf.RPICameraDenoise = "off"
	pconf.RPICameraMetering = "centre"
	pconf.RPICameraFPS = 30
	pconf.RPICameraAfMode = "continuous"
	pconf.RPICameraAfRange = "normal"
	pconf.RPICameraAfSpeed = "normal"
	pconf.RPICameraTextOverlay = "%Y-%m-%d %H:%M:%S - MediaMTX"
	pconf.RPICameraCodec = "auto"
	pconf.RPICameraIDRPeriod = 60
	pconf.RPICameraBitrate = 5000000
	pconf.RPICameraH264Profile = "auto"
	pconf.RPICameraH264Level = "4.1"
	pconf.RPICameraMJPEGQuality = 60

	// Hooks
	pconf.RunOnDemandStartTimeout = 10 * Duration(time.Second)
	pconf.RunOnDemandCloseAfter = 10 * Duration(time.Second)
}

func newPath(defaults *Path, partial *OptionalPath, l logger.Writer) *Path {
	var overrides Path
	copyStructFields(&overrides, partial.Values)
	overrides.logDeprecations(l)

	pconf := *defaults
	copyStructFields(&pconf, partial.Values)
	return &pconf
}

// Clone clones the configuration.
func (pconf Path) Clone() *Path {
	cloned := deepClone(reflect.ValueOf(pconf)).Interface().(Path)
	return &cloned
}

func (pconf *Path) logDeprecations(l logger.Writer) {
	switch {
	case strings.HasPrefix(pconf.Source, "http://"):
		l.Log(logger.Warn, "source 'http' is deprecated, use 'hls' instead")

	case strings.HasPrefix(pconf.Source, "https://"):
		l.Log(logger.Warn, "source 'https' is deprecated, use 'hlss' instead")

	case strings.HasPrefix(pconf.Source, "unix+rtp://"):
		l.Log(logger.Warn, "source 'unix+rtp' is deprecated due to intrinsic instability, use 'udp+rtp' instead")
	}

	if pconf.Fallback != nil {
		l.Log(logger.Warn, "the 'fallback' feature is deprecated, use 'alwaysAvailable' instead")
	}

	if pconf.Playback != nil {
		l.Log(logger.Warn, "parameter 'playback' is deprecated and has no effect")
	}

	if pconf.DisablePublisherOverride != nil {
		l.Log(logger.Warn, "parameter 'disablePublisherOverride' is deprecated "+
			"and has been replaced with 'overridePublisher'")
	}

	if pconf.SourceProtocol != nil {
		l.Log(logger.Warn, "parameter 'sourceProtocol' is deprecated and has been replaced with 'rtspTransport'")
	}

	if pconf.SourceAnyPortEnable != nil {
		l.Log(logger.Warn, "parameter 'sourceAnyPortEnable' is deprecated and has been replaced with 'rtspAnyPort'")
	}

	if pconf.RPICameraProfile != nil {
		l.Log(logger.Warn, "parameter 'rpiCameraProfile' is deprecated"+
			" and has been replaced with 'rpiCameraHardwareH264Profile'")
	}

	if pconf.RPICameraLevel != nil {
		l.Log(logger.Warn, "parameter 'rpiCameraLevel' is deprecated"+
			" and has been replaced with 'rpiCameraHardwareH264Level'")
	}

	if pconf.RPICameraHardwareH264Profile != nil {
		l.Log(logger.Warn, "parameter 'rpiCameraHardwareH264Profile' is deprecated"+
			" and has been replaced with 'rpiCameraH264Profile'")
	}

	if pconf.RPICameraHardwareH264Level != nil {
		l.Log(logger.Warn, "parameter 'rpiCameraHardwareH264Level' is deprecated"+
			" and has been replaced with 'rpiCameraH264Level'")
	}

	if pconf.RPICameraSoftwareH264Profile != nil {
		l.Log(logger.Warn, "parameter 'rpiCameraSoftwareH264Profile' is deprecated"+
			" and has been replaced with 'rpiCameraH264Profile'")
	}

	if pconf.RPICameraSoftwareH264Level != nil {
		l.Log(logger.Warn, "parameter 'rpiCameraSoftwareH264Level' is deprecated"+
			" and has been replaced with 'rpiCameraH264Level'")
	}

	if pconf.RPICameraJPEGQuality != nil {
		l.Log(logger.Warn, "parameter 'rpiCameraJPEGQuality' is deprecated"+
			" and has been replaced with 'rpiCameraMJPEGQuality'")
	}

	if pconf.RunOnReady != nil {
		l.Log(logger.Warn, "parameter 'runOnReady' is deprecated and has been replaced with 'runOnAvailable'")
	}

	if pconf.RunOnReadyRestart != nil {
		l.Log(logger.Warn, "parameter 'runOnReadyRestart' is deprecated and has been replaced with 'runOnAvailableRestart'")
	}

	if pconf.RunOnNotReady != nil {
		l.Log(logger.Warn, "parameter 'runOnNotReady' is deprecated and has been replaced with 'runOnUnavailable'")
	}
}

func (pconf *Path) validateShared(conf *Conf) error {
	// Groups are the ones of mediamtx.yml, in that order,
	// except for groups that depend on other ones.

	// General

	if err := checkURLNotRedacted(pconf.Source); err != nil {
		return fmt.Errorf("'source' %w", err)
	}

	if err := checkNotRedacted(pconf.SRTReadPassphrase); err != nil {
		return fmt.Errorf("'srtReadPassphrase' %w", err)
	}

	if err := checkSRTPassphrase(pconf.SRTReadPassphrase); err != nil {
		return fmt.Errorf("invalid 'srtReadPassphrase': %w", err)
	}

	if pconf.Fallback != nil {
		if err := checkRedirect(*pconf.Fallback); err != nil {
			return fmt.Errorf("'fallback': %w", err)
		}
	}

	// Always available

	for _, track := range pconf.AlwaysAvailableTracks {
		if err := track.validate(); err != nil {
			return err
		}
	}

	// Forward

	if err := pconf.Forward.validate(); err != nil {
		return fmt.Errorf("invalid 'forward': %w", err)
	}

	// Record

	if !strings.Contains(pconf.RecordPath, "%path") {
		return fmt.Errorf("'recordPath' must contain %%path")
	}

	if !strings.Contains(pconf.RecordPath, "%s") &&
		(!strings.Contains(pconf.RecordPath, "%Y") ||
			!strings.Contains(pconf.RecordPath, "%m") ||
			!strings.Contains(pconf.RecordPath, "%d") ||
			!strings.Contains(pconf.RecordPath, "%H") ||
			!strings.Contains(pconf.RecordPath, "%M") ||
			!strings.Contains(pconf.RecordPath, "%S")) {
		return fmt.Errorf("'recordPath' must contain either %%s or %%Y %%m %%d %%H %%M %%S")
	}

	if conf.Playback && !strings.Contains(pconf.RecordPath, "%f") {
		return fmt.Errorf("'recordPath' must contain %%f")
	}

	if pconf.RecordSegmentDuration > Duration(24*time.Hour) { // avoid overflowing DurationV0 of mvhd
		return fmt.Errorf("maximum segment duration is 1 day")
	}

	// Publisher source

	if err := checkNotRedacted(pconf.SRTPublishPassphrase); err != nil {
		return fmt.Errorf("'srtPublishPassphrase' %w", err)
	}

	if err := checkSRTPassphrase(pconf.SRTPublishPassphrase); err != nil {
		return fmt.Errorf("invalid 'srtPublishPassphrase': %w", err)
	}

	// RTSP source

	ports := pconf.RTSPUDPSourcePortRange
	if len(ports) != 2 {
		return fmt.Errorf("'rtspUDPSourcePortRange' must contain exactly two ports")
	}
	if ports[0] == 0 || ports[0] > 65535 || ports[1] == 0 || ports[1] > 65535 {
		return fmt.Errorf("'rtspUDPSourcePortRange' ports must be between 1 and 65535")
	}
	if ports[0] >= ports[1] {
		return fmt.Errorf("'rtspUDPSourcePortRange' start port must be less than end port")
	}

	// WebRTC / WHEP source

	if err := checkNotRedacted(pconf.WHEPBearerToken); err != nil {
		return fmt.Errorf("'whepBearerToken' %w", err)
	}

	// Redirect source

	if pconf.SourceRedirect != "" {
		if err := checkRedirect(pconf.SourceRedirect); err != nil {
			return fmt.Errorf("'sourceRedirect': %w", err)
		}
	}

	// Raspberry Pi Camera source

	if pconf.RPICameraWidth == 0 {
		return fmt.Errorf("invalid 'rpiCameraWidth' value")
	}

	if pconf.RPICameraHeight == 0 {
		return fmt.Errorf("invalid 'rpiCameraHeight' value")
	}

	switch pconf.RPICameraExposure {
	case "normal", "short", "long", "custom":
	default:
		return fmt.Errorf("invalid 'rpiCameraExposure' value")
	}

	switch pconf.RPICameraAWB {
	case "auto", "incandescent", "tungsten", "fluorescent", "indoor", "daylight", "cloudy", "custom":
	default:
		return fmt.Errorf("invalid 'rpiCameraAWB' value")
	}

	if len(pconf.RPICameraAWBGains) != 2 {
		return fmt.Errorf("invalid 'rpiCameraAWBGains' value")
	}

	switch pconf.RPICameraDenoise {
	case "off", "cdn_off", "cdn_fast", "cdn_hq":
	default:
		return fmt.Errorf("invalid 'rpiCameraDenoise' value")
	}

	switch pconf.RPICameraMetering {
	case "centre", "spot", "matrix", "custom":
	default:
		return fmt.Errorf("invalid 'rpiCameraMetering' value")
	}

	switch pconf.RPICameraAfMode {
	case "auto", "manual", "continuous":
	default:
		return fmt.Errorf("invalid 'rpiCameraAfMode' value")
	}

	switch pconf.RPICameraAfRange {
	case "normal", "macro", "full":
	default:
		return fmt.Errorf("invalid 'rpiCameraAfRange' value")
	}

	switch pconf.RPICameraAfSpeed {
	case "normal", "fast":
	default:
		return fmt.Errorf("invalid 'rpiCameraAfSpeed' value")
	}

	switch pconf.RPICameraCodec {
	case "auto", "hardwareH264", "softwareH264", "mjpeg":
	default:
		return fmt.Errorf("supported codecs for a RPI Camera stream are auto, hardwareH264, softwareH264, mjpeg")
	}

	switch pconf.RPICameraH264Profile {
	case "auto", "baseline", "main", "high":
	default:
		return fmt.Errorf("invalid 'rpiCameraH264Profile' value")
	}

	switch pconf.RPICameraH264Level {
	case "4.0", "4.1", "4.2":
	default:
		return fmt.Errorf("invalid 'rpiCameraH264Level' value")
	}

	profile := pconf.RPICameraProfile
	if profile == nil {
		profile = pconf.RPICameraHardwareH264Profile
	}
	if profile != nil {
		switch *profile {
		case "baseline", "main", "high":
		default:
			return fmt.Errorf("invalid 'rpiCameraHardwareH264Profile' value")
		}
	}

	level := pconf.RPICameraLevel
	if level == nil {
		level = pconf.RPICameraHardwareH264Level
	}
	if level != nil {
		switch *level {
		case "4.0", "4.1", "4.2":
		default:
			return fmt.Errorf("invalid 'rpiCameraHardwareH264Level' value")
		}
	}

	if pconf.RPICameraSoftwareH264Profile != nil {
		switch *pconf.RPICameraSoftwareH264Profile {
		case "baseline", "main", "high":
		default:
			return fmt.Errorf("invalid 'rpiCameraSoftwareH264Profile' value")
		}
	}

	if pconf.RPICameraSoftwareH264Level != nil {
		switch *pconf.RPICameraSoftwareH264Level {
		case "4.0", "4.1", "4.2":
		default:
			return fmt.Errorf("invalid 'rpiCameraSoftwareH264Level' value")
		}
	}

	// Source-dependent checks

	source := replaceURLPlaceholders(pconf.Source)

	switch {
	case pconf.Source == "publisher":

	case strings.HasPrefix(pconf.Source, "rtsp://"),
		strings.HasPrefix(pconf.Source, "rtsps://"),
		strings.HasPrefix(pconf.Source, "rtsp+http://"),
		strings.HasPrefix(pconf.Source, "rtsps+http://"),
		strings.HasPrefix(pconf.Source, "rtsp+ws://"),
		strings.HasPrefix(pconf.Source, "rtsps+ws://"):
		if _, err := rtspValidateURL(source, true); err != nil {
			return fmt.Errorf("'source': %w", err)
		}

	case strings.HasPrefix(pconf.Source, "rtmp://"), strings.HasPrefix(pconf.Source, "rtmps://"):
		if _, err := validateURL(source); err != nil {
			return fmt.Errorf("'source': %w", err)
		}

	case strings.HasPrefix(pconf.Source, "hls://"), strings.HasPrefix(pconf.Source, "hlss://"),
		strings.HasPrefix(pconf.Source, "http://"), strings.HasPrefix(pconf.Source, "https://"):
		if _, err := validateURL(source); err != nil {
			return fmt.Errorf("'source': %w", err)
		}

	case strings.HasPrefix(pconf.Source, "udp://"), strings.HasPrefix(pconf.Source, "udp+mpegts://"):
		u, err := validateURL(source)
		if err != nil {
			return fmt.Errorf("'source': %w", err)
		}
		if _, _, err = net.SplitHostPort(u.Host); err != nil {
			return fmt.Errorf("'source': missing port")
		}

	case strings.HasPrefix(pconf.Source, "unix+mpegts://"):

	case strings.HasPrefix(pconf.Source, "udp+rtp://"):
		u, err := validateURL(source)
		if err != nil {
			return fmt.Errorf("'source': %w", err)
		}
		if _, _, err = net.SplitHostPort(u.Host); err != nil {
			return fmt.Errorf("'source': missing port")
		}

	case strings.HasPrefix(pconf.Source, "unix+rtp://"):

	case strings.HasPrefix(pconf.Source, "srt://"):
		if err := srtValidateURL(source); err != nil {
			return fmt.Errorf("'source': %w", err)
		}

	case strings.HasPrefix(pconf.Source, "moqt://"):
		if _, err := validateURL(source); err != nil {
			return fmt.Errorf("'source': %w", err)
		}

	case strings.HasPrefix(pconf.Source, "whep://"), strings.HasPrefix(pconf.Source, "wheps://"):
		if _, err := webrtcValidateURL(source); err != nil {
			return fmt.Errorf("'source': %w", err)
		}

	case pconf.Source == "redirect":

	case pconf.Source == "rpiCamera":

	default:
		return fmt.Errorf("'source': unsupported source type")
	}

	return nil
}

func (pconf *Path) validateDefaults(conf *Conf) error {
	if err := pconf.validateShared(conf); err != nil {
		return err
	}

	// Authentication (deprecated)

	if pconf.PublishPass != nil {
		if err := checkNotRedacted(string(*pconf.PublishPass)); err != nil {
			return fmt.Errorf("'pass' %w", err)
		}
	}

	if pconf.ReadPass != nil {
		if err := checkNotRedacted(string(*pconf.ReadPass)); err != nil {
			return fmt.Errorf("'pass' %w", err)
		}
	}

	return nil
}

func (pconf *Path) validate(
	conf *Conf,
	name string,
	digest bool,
	l logger.Writer,
) error {
	pconf.Name = name

	switch {
	case name == "all_others", name == "all":
		pconf.Regexp = regexp.MustCompile("^.*$")

	case name == "" || name[0] != '~': // normal path
		if err := IsValidPathName(name); err != nil {
			return fmt.Errorf("invalid path name '%s': %w", name, err)
		}

	default: // regular expression-based path
		pattern, err := regexp.Compile(name[1:])
		if err != nil {
			return fmt.Errorf("invalid regular expression: %s", name[1:])
		}
		pconf.Regexp = pattern
	}

	if err := pconf.validateShared(conf); err != nil {
		return err
	}

	// Groups are the ones of mediamtx.yml, in that order,
	// except for groups that depend on other ones.

	// Always available

	if pconf.AlwaysAvailable {
		if pconf.Regexp != nil {
			return fmt.Errorf("'alwaysAvailable' cannot be used in a path with a regular expression (or path 'all_others')")
		}

		if pconf.SourceOnDemand {
			return fmt.Errorf("'sourceOnDemand' is not compatible with 'alwaysAvailable'")
		}

		if pconf.RunOnDemand != "" || pconf.RunOnUnDemand != "" {
			return fmt.Errorf("'runOnDemand' and 'runOnUnDemand' cannot be used with 'alwaysAvailable'")
		}

		if pconf.AlwaysAvailableFile != "" {
			if len(pconf.AlwaysAvailableTracks) != 0 {
				return fmt.Errorf("'alwaysAvailableFile' and 'alwaysAvailableTracks' cannot be used together")
			}

			if err := checkAlwaysAvailableFile(pconf.AlwaysAvailableFile); err != nil {
				return fmt.Errorf("invalid 'alwaysAvailableFile': %w", err)
			}
		} else if len(pconf.AlwaysAvailableTracks) == 0 {
			return fmt.Errorf("'alwaysAvailableTracks' must contain at least one track")
		}

		if pconf.UseAbsoluteTimestamp {
			return fmt.Errorf("'useAbsoluteTimestamp' cannot be used with 'alwaysAvailable'")
		}
	}

	// Record

	if pconf.Record &&
		!strings.Contains(pconf.RecordPath, "%z") &&
		!strings.Contains(pconf.RecordPath, "%s") {
		l.Log(logger.Warn, "path '%s': recordPath without '%%z' causes segments to be overwritten "+
			"or placed at wrong time during daylight saving time switches", name)
	}

	if pconf.RecordDeleteAfter != 0 && pconf.RecordDeleteAfter < pconf.RecordSegmentDuration {
		return fmt.Errorf("'recordDeleteAfter' cannot be lower than 'recordSegmentDuration'")
	}

	// Publisher source

	if pconf.DisablePublisherOverride != nil {
		pconf.OverridePublisher = !*pconf.DisablePublisherOverride
	}

	// RTSP source

	if pconf.SourceProtocol != nil {
		pconf.RTSPTransport = *pconf.SourceProtocol
	}

	if pconf.SourceAnyPortEnable != nil {
		pconf.RTSPAnyPort = *pconf.SourceAnyPortEnable
	}

	// Raspberry Pi Camera source

	if pconf.RPICameraProfile != nil {
		pconf.RPICameraHardwareH264Profile = pconf.RPICameraProfile
	}

	if pconf.RPICameraLevel != nil {
		pconf.RPICameraHardwareH264Level = pconf.RPICameraLevel
	}

	if pconf.RPICameraJPEGQuality != nil {
		pconf.RPICameraMJPEGQuality = *pconf.RPICameraJPEGQuality
	}

	// Authentication (deprecated)

	internalAuth := conf.AuthMethod == AuthMethodInternal

	var publishPass HashableCredential
	if pconf.PublishPass != nil {
		publishPass = *pconf.PublishPass
		if err := checkNotRedacted(string(publishPass)); err != nil {
			return fmt.Errorf("'pass' %w", err)
		}
	}

	if internalAuth && (pconf.PublishUser != nil || pconf.PublishPass != nil) {
		var publishUser HashableCredential = "any"
		if pconf.PublishUser != nil && *pconf.PublishUser != "" {
			publishUser = *pconf.PublishUser
		}
		if err := validateInternalAuthCredentials(publishUser, publishPass, digest); err != nil {
			return err
		}
	}

	var readPass HashableCredential
	if pconf.ReadPass != nil {
		readPass = *pconf.ReadPass
		if err := checkNotRedacted(string(readPass)); err != nil {
			return fmt.Errorf("'pass' %w", err)
		}
	}

	if internalAuth && (pconf.ReadUser != nil || pconf.ReadPass != nil) {
		var readUser HashableCredential = "any"
		if pconf.ReadUser != nil && *pconf.ReadUser != "" {
			readUser = *pconf.ReadUser
		}
		if err := validateInternalAuthCredentials(readUser, readPass, digest); err != nil {
			return err
		}
	}

	// Hooks

	if pconf.RunOnInit != "" && pconf.Regexp != nil {
		return fmt.Errorf("a path with a regular expression (or path 'all_others')" +
			" does not support option 'runOnInit'; use another path")
	}

	if pconf.RunOnReady != nil {
		pconf.RunOnAvailable = *pconf.RunOnReady
	}

	if pconf.RunOnReadyRestart != nil {
		pconf.RunOnAvailableRestart = *pconf.RunOnReadyRestart
	}

	if pconf.RunOnNotReady != nil {
		pconf.RunOnUnavailable = *pconf.RunOnNotReady
	}

	if (pconf.RunOnDemand != "" || pconf.RunOnUnDemand != "") && pconf.Source != "publisher" {
		return fmt.Errorf("'runOnDemand' and 'runOnUnDemand' can be used only when source is 'publisher'")
	}

	// Source-dependent checks

	switch {
	case strings.HasPrefix(pconf.Source, "udp+rtp://"), strings.HasPrefix(pconf.Source, "unix+rtp://"):
		if pconf.RTPSDP == "" {
			return fmt.Errorf("`rtpSDP` was not provided")
		}

	case pconf.Source == "redirect":
		if pconf.SourceRedirect == "" {
			return fmt.Errorf("source redirect must be filled")
		}

	case pconf.Source == "rpiCamera":
		if pconf.RPICameraCodec == "mjpeg" ||
			(pconf.RPICameraSecondary && pconf.RPICameraCodec == "auto") {
			if pconf.RPICameraWidth >= 2048 || (pconf.RPICameraWidth%8) != 0 {
				return fmt.Errorf("'rpiCameraWidth' must be a multiple of 8 and less than 2048 when using MJPEG")
			}

			if pconf.RPICameraHeight >= 2048 || (pconf.RPICameraHeight%8) != 0 {
				return fmt.Errorf("'rpiCameraHeight' must be a multiple of 8 and less than 2048 when using MJPEG")
			}
		}

		if !pconf.RPICameraSecondary {
			for otherName, otherPath := range conf.Paths {
				if otherPath != pconf &&
					otherPath != nil &&
					otherPath.Source == "rpiCamera" &&
					otherPath.RPICameraCamID == pconf.RPICameraCamID &&
					!otherPath.RPICameraSecondary {
					return fmt.Errorf("'rpiCamera' with same camera ID %d is used as source in two paths, '%s' and '%s'",
						pconf.RPICameraCamID, name, otherName)
				}
			}
		} else {
			var primaryName string
			var primary *Path

			for otherPathName, otherPath := range conf.Paths {
				if otherPath != pconf &&
					otherPath != nil &&
					otherPath.Source == "rpiCamera" &&
					otherPath.RPICameraCamID == pconf.RPICameraCamID &&
					!otherPath.RPICameraSecondary {
					primaryName = otherPathName
					primary = otherPath
					break
				}
			}

			if primary == nil {
				return fmt.Errorf("cannot find a primary RPI Camera stream to associate with the secondary stream")
			}

			if primary.RPICameraSecondaryWidth != 0 {
				return fmt.Errorf("a primary RPI Camera stream is associated with multiple secondary streams")
			}

			pconf.RPICameraPrimaryName = primaryName
			primary.RPICameraSecondaryWidth = pconf.RPICameraWidth
			primary.RPICameraSecondaryHeight = pconf.RPICameraHeight
			primary.RPICameraSecondaryFPS = pconf.RPICameraFPS
			primary.RPICameraSecondaryMJPEGQuality = pconf.RPICameraMJPEGQuality
			primary.RPICameraSecondaryCodec = pconf.RPICameraCodec
			primary.RPICameraSecondaryIDRPeriod = pconf.RPICameraIDRPeriod
			primary.RPICameraSecondaryBitrate = pconf.RPICameraBitrate
			primary.RPICameraSecondaryH264Profile = pconf.RPICameraH264Profile
			primary.RPICameraSecondaryH264Level = pconf.RPICameraH264Level
		}
	}

	// Common configuration errors

	if pconf.SRTPublishPassphrase != "" && pconf.Source != "publisher" {
		return fmt.Errorf("'srtPublishPassphrase' can only be used when source is 'publisher'")
	}

	if pconf.Source != "redirect" && pconf.SourceRedirect != "" {
		return fmt.Errorf("'sourceRedirect' is useless when source is not 'redirect'")
	}

	if pconf.SourceOnDemand {
		if pconf.Source == "publisher" {
			return fmt.Errorf("'sourceOnDemand' is useless when source is 'publisher'")
		}
	} else {
		if pconf.Source != "publisher" && pconf.Source != "redirect" && pconf.Regexp != nil {
			return fmt.Errorf("a path with a regular expression (or path 'all_others') and a static source" +
				" must have 'sourceOnDemand' set to true")
		}
	}

	return nil
}

// Equal checks whether two Paths are equal.
func (pconf *Path) Equal(other *Path) bool {
	return reflect.DeepEqual(pconf, other)
}

// HasStaticSource checks whether the path has a static source.
func (pconf Path) HasStaticSource() bool {
	return pconf.Source != "publisher" && pconf.Source != "redirect"
}

// HasOnDemandStaticSource checks whether the path has a on demand static source.
func (pconf Path) HasOnDemandStaticSource() bool {
	return pconf.HasStaticSource() && pconf.SourceOnDemand
}

// HasOnDemandPublisher checks whether the path has a on-demand publisher.
func (pconf Path) HasOnDemandPublisher() bool {
	return pconf.RunOnDemand != ""
}
