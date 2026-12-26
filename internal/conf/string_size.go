package conf

import (
	"strconv"
	"strings"

	"code.cloudfoundry.org/bytefmt"

	"github.com/bluenviron/mediamtx/internal/conf/jsonwrapper"
)

// StringSize is a size that is unmarshaled from a string.
type StringSize uint64

// MarshalJSON implements json.Marshaler.
func (s StringSize) MarshalJSON() ([]byte, error) {
	// ByteSize rounds to one decimal place. Keep the compact form only
	// when reading it back preserves the configured limit.
	out := bytefmt.ByteSize(uint64(s))
	if v, err := bytefmt.ToBytes(out); err != nil || v != uint64(s) {
		out = strconv.FormatUint(uint64(s), 10) + "B"
	}
	return []byte(`"` + out + `"`), nil
}

// UnmarshalJSON implements json.Unmarshaler.
func (s *StringSize) UnmarshalJSON(b []byte) error {
	var in string
	if err := jsonwrapper.Unmarshal(b, &in); err != nil {
		return err
	}

	// Read exact byte counts without bytefmt's conversion through float64.
	if raw, ok := strings.CutSuffix(strings.ToUpper(strings.TrimSpace(in)), "B"); ok {
		if v, err := strconv.ParseUint(raw, 10, 64); err == nil {
			*s = StringSize(v)
			return nil
		}
	}

	v, err := bytefmt.ToBytes(in)
	if err != nil {
		return err
	}
	*s = StringSize(v)

	return nil
}

// UnmarshalEnv implements env.Unmarshaler.
func (s *StringSize) UnmarshalEnv(_ string, v string) error {
	return s.UnmarshalJSON([]byte(`"` + v + `"`))
}
