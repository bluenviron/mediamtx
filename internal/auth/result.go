package auth

import "time"

// Result is the result of Authenticate().
type Result struct {
	User      string
	ExpiresAt *time.Time

	// Path overrides the requested path. It is empty when the authentication does not override it.
	Path string
}
