package conf

// UIView is a named list of paths shown as a dedicated view in the Web UI.
type UIView struct {
	Name  string   `json:"name"`
	Paths []string `json:"paths"`
}
