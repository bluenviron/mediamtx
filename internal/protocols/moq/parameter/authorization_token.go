package parameter

import (
	"fmt"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/varint"
	"github.com/bluenviron/mediamtx/internal/protocols/moq/version"
)

const typeAuthorizationToken = 0x03

// AuthorizationTokenAliasType is a value of Alias Type.
// spec:
// - draft-16, section 9.2.2.1
// - draft-17, section 9.3.2
// - draft-18/19/20, section 10.2.2
// - draft-21/22, section 8.9
type AuthorizationTokenAliasType uint64

// spec:
// - draft-16, section 9.2.2.1
// - draft-17, section 9.3.2
// - draft-18/19/20, section 10.2.2
// - draft-21/22, section 8.9
const (
	AuthorizationTokenAliasTypeUseValue AuthorizationTokenAliasType = 0x03
)

// AuthorizationToken is the AUTHORIZATION_TOKEN parameter.
// spec:
// - draft-16, section 9.2.2.1
// - draft-17, section 9.3.2
// - draft-18/19/20, section 10.2.2
// - draft-21, section 9.20.3
// - draft-22, section 9.20.2
type AuthorizationToken struct {
	AliasType  AuthorizationTokenAliasType
	TokenType  uint64
	TokenValue []byte
}

func (*AuthorizationToken) isParameter() {}

func (*AuthorizationToken) paramType() uint64 {
	return typeAuthorizationToken
}

func (t *AuthorizationToken) unmarshal(buf []byte, versio version.Version) (int, error) {
	var le varint.Varint
	n1, err := le.Unmarshal(buf, versio)
	if err != nil {
		return 0, err
	}
	buf = buf[n1:]

	if uint64(len(buf)) < uint64(le) {
		return 0, fmt.Errorf("not enough bytes for parameter value")
	}

	buf = buf[:le]

	var aliasType varint.Varint
	n, err := aliasType.Unmarshal(buf, versio)
	if err != nil {
		return 0, err
	}
	buf = buf[n:]

	t.AliasType = AuthorizationTokenAliasType(aliasType)

	if t.AliasType != AuthorizationTokenAliasTypeUseValue {
		return 0, fmt.Errorf("unsupported token alias type: %d", aliasType)
	}

	var tokenType varint.Varint
	n, err = tokenType.Unmarshal(buf, versio)
	if err != nil {
		return 0, err
	}

	t.TokenType = uint64(tokenType)
	t.TokenValue = buf[n:]

	return n1 + int(le), nil
}

func (t AuthorizationToken) marshalSize(versio version.Version) int {
	n := varint.Varint(t.AliasType).MarshalSize(versio) +
		varint.Varint(t.TokenType).MarshalSize(versio) +
		len(t.TokenValue)

	return varint.Varint(n).MarshalSize(versio) + n
}

func (t AuthorizationToken) marshalTo(buf []byte, versio version.Version) int {
	innerSize := varint.Varint(t.AliasType).MarshalSize(versio) +
		varint.Varint(t.TokenType).MarshalSize(versio) +
		len(t.TokenValue)
	n := varint.Varint(innerSize).MarshalTo(buf, versio)
	n += varint.Varint(t.AliasType).MarshalTo(buf[n:], versio)
	n += varint.Varint(t.TokenType).MarshalTo(buf[n:], versio)
	n += copy(buf[n:], t.TokenValue)
	return n
}
