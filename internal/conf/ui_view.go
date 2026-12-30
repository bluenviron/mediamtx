package conf

import "regexp"

const uiMaxGridDimension = 6

var reUIViewName = regexp.MustCompile(`^[\p{L}\p{M}\p{N}_ -]+$`)

// UIViewPath is a stream tile in a Web UI view.
type UIViewPath struct {
	Name string `json:"name"`
	Rows uint64 `json:"rows"`
	Cols uint64 `json:"cols"`
}

// UIView is a named list of paths shown as a dedicated view in the Web UI.
type UIView struct {
	Name  string       `json:"name"`
	Rows  uint64       `json:"rows"`
	Cols  uint64       `json:"cols"`
	Paths []UIViewPath `json:"paths"`
}
