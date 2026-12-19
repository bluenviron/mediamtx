package catalog

// Track is a track in a media catalog.
// spec: draft-ietf-moq-msf-02, section 5.2
type Track struct {
	Name          string  `json:"name"`
	Packaging     string  `json:"packaging"`
	IsLive        bool    `json:"isLive"`
	Namespace     string  `json:"namespace,omitempty"`
	Role          string  `json:"role,omitempty"`
	Codec         string  `json:"codec,omitempty"`
	Bitrate       int     `json:"bitrate,omitempty"`
	Width         int     `json:"width,omitempty"`
	Height        int     `json:"height,omitempty"`
	Framerate     float64 `json:"framerate,omitempty"`
	Samplerate    int     `json:"samplerate,omitempty"`
	ChannelConfig string  `json:"channelConfig,omitempty"`
	InitRef       string  `json:"initRef,omitempty"`
}
