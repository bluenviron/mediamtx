package conf

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/bluenviron/mediamtx/internal/conf/jsonwrapper"
)

const durationDay = 24 * time.Hour

var reDays = regexp.MustCompile("^([+-]?)([0-9]+)d")

// Duration is a duration. It differs from the standard duration in these ways:
// - it is unmarshaled/marshaled from/to a string (instead of a number)
// - it supports days
type Duration time.Duration

func (d Duration) marshalInternal() string {
	days := time.Duration(d) / durationDay
	nonDays := time.Duration(d) % durationDay
	ret := ""
	if d < 0 {
		ret = "-"
		days = -days
		nonDays = -nonDays
	}

	if days > 0 {
		ret += strconv.FormatInt(int64(days), 10) + "d"
	}

	if nonDays != 0 {
		ret += nonDays.String()
	}

	return ret
}

// MarshalJSON implements json.Marshaler.
func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(d.marshalInternal())
}

func (d *Duration) unmarshalInternal(in string) error {
	if in == "" {
		*d = 0
		return nil
	}

	if m := reDays.FindStringSubmatch(in); m != nil {
		// Bound the day count before converting to hours. ParseDuration checks
		// the combined value, including any additional hours or smaller units.
		days, err := strconv.ParseUint(m[2], 10, 32)
		if err != nil {
			return fmt.Errorf("invalid duration %q: %w", in, err)
		}
		in = m[1] + strconv.FormatUint(days*24, 10) + "h" + in[len(m[0]):]
	}

	value, err := time.ParseDuration(in)
	if err != nil {
		return err
	}
	*d = Duration(value)
	return nil
}

// UnmarshalJSON implements json.Unmarshaler.
func (d *Duration) UnmarshalJSON(b []byte) error {
	var in string
	if err := jsonwrapper.Unmarshal(b, &in); err != nil {
		return err
	}

	err := d.unmarshalInternal(in)
	if err != nil {
		return err
	}

	return nil
}

// UnmarshalEnv implements env.Unmarshaler.
func (d *Duration) UnmarshalEnv(_ string, v string) error {
	return d.UnmarshalJSON([]byte(`"` + v + `"`))
}
