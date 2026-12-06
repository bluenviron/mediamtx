package parameter

import "fmt"

func unmarshalBool(buf []byte, value *bool, name string) (int, error) {
	if len(buf) == 0 || buf[0] > 1 {
		return 0, fmt.Errorf("invalid %s value", name)
	}
	*value = buf[0] == 1
	return 1, nil
}

func marshalBoolTo(buf []byte, value bool) int {
	if value {
		buf[0] = 1
	} else {
		buf[0] = 0
	}
	return 1
}
