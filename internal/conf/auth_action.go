package conf

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/conf/jsonwrapper"
)

// AuthAction is an authentication action.
type AuthAction string

// auth actions
const (
	AuthActionPublish         AuthAction = "publish"
	AuthActionRead            AuthAction = "read"
	AuthActionPlayback        AuthAction = "playback"
	AuthActionDashboardConfig AuthAction = "dashboardConfig"
	AuthActionAPI             AuthAction = "api"
	AuthActionMetrics         AuthAction = "metrics"
	AuthActionPprof           AuthAction = "pprof"
	AuthActionUI              AuthAction = "ui"
)

// UnmarshalJSON implements json.Unmarshaler.
func (d *AuthAction) UnmarshalJSON(b []byte) error {
	var in string
	if err := jsonwrapper.Unmarshal(b, &in); err != nil {
		return err
	}

	switch in {
	case string(AuthActionPublish),
		string(AuthActionRead),
		string(AuthActionPlayback),
		string(AuthActionAPI),
		string(AuthActionDashboardConfig),
		string(AuthActionMetrics),
		string(AuthActionPprof),
		string(AuthActionUI):
		*d = AuthAction(in)

	default:
		return fmt.Errorf("invalid auth action: '%s'", in)
	}

	return nil
}

// UnmarshalEnv implements env.Unmarshaler.
func (d *AuthAction) UnmarshalEnv(_ string, v string) error {
	return d.UnmarshalJSON([]byte(`"` + v + `"`))
}
