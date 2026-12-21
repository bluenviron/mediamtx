package conf

import "regexp"

const uiMaxGridDimension = 6

var reUIViewName = regexp.MustCompile(`^[\p{L}\p{M}\p{N}_ -]+$`)

// UIViewPath is a stream tile in a Web UI view.
type UIViewPath struct {
	Name string `json:"name"`
	Rows *int   `json:"rows,omitempty"`
	Cols *int   `json:"cols,omitempty"`
}

// UIView is a named list of paths shown as a dedicated view in the Web UI.
type UIView struct {
	Name  string       `json:"name"`
	Rows  *int         `json:"rows,omitempty"`
	Cols  *int         `json:"cols,omitempty"`
	Paths []UIViewPath `json:"paths"`
}
