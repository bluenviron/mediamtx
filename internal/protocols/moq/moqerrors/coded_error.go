// Package moqerrors contains MoQ errors with session termination codes.
package moqerrors

// CodedError wraps an error with a MoQ session termination code.
type CodedError struct {
	Code Code
	Err  error
}

func (e *CodedError) Error() string {
	return e.Err.Error()
}

// Unwrap returns the wrapped error.
func (e *CodedError) Unwrap() error {
	return e.Err
}
