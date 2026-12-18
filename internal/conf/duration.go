package conf

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"time"

	"github.com/bluenviron/mediamtx/internal/conf/jsonwrapper"
)

const durationDay = 24 * time.Hour

var (
	reDays         = regexp.MustCompile("^([+-]?)([0-9]+)d")
	reDurationPart = regexp.MustCompile("^[0-9.]+[^0-9.]+")
)

func parseDayDuration(in string, match []string) (time.Duration, error) {
	days, err := strconv.ParseUint(match[2], 10, 64)
	if err != nil || days > math.MaxInt64/uint64(durationDay) {
		return 0, fmt.Errorf("invalid duration %q", in)
	}

	total := time.Duration(days) * durationDay
	sign := match[1]
	if sign == "-" {
		total = -total
	}

	for rest := in[len(match[0]):]; rest != ""; {
		part := reDurationPart.FindString(rest)
		if part == "" {
			return 0, fmt.Errorf("invalid duration %q", in)
		}

		value, err := time.ParseDuration(sign + part)
		if err != nil || (value > 0 && total > math.MaxInt64-value) ||
			(value < 0 && total < math.MinInt64-value) {
			return 0, fmt.Errorf("invalid duration %q", in)
		}

		total += value
		rest = rest[len(part):]
	}

	return total, nil
}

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

	var value time.Duration
	var err error
	if m := reDays.FindStringSubmatch(in); m != nil {
		value, err = parseDayDuration(in, m)
	} else {
		value, err = time.ParseDuration(in)
	}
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
