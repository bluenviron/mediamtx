package catalog

// InitData is an initialization data entry referenced by a catalog track.
// spec: draft-ietf-moq-msf-02, section 5.1.7
type InitData struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Data string `json:"data"`
}
