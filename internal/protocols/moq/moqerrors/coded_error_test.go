package moqerrors_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/protocols/moq/moqerrors"
)

func TestCodedError(t *testing.T) {
	cause := errors.New("invalid parameter value")
	err := &moqerrors.CodedError{Code: moqerrors.CodeInvalidParameter, Err: cause}
	require.EqualError(t, err, cause.Error())
	require.ErrorIs(t, err, cause)
}
