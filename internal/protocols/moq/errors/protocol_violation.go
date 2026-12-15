// Package errors contains MoQ protocol errors.
package errors

// ProtocolViolationCode is the session termination code for a protocol violation.
// spec:
// - draft-17/18/19/20, section 3.5
// - draft-21/22, section 12.2
const ProtocolViolationCode = 0x3

// InvalidParameterCode is the session termination code for an invalid parameter.
// spec: draft-23, section 12.2
const InvalidParameterCode = 0x305

// InvalidParameterError marks a parameter error that requires closing the session.
// spec: draft-23, section 9.19
type InvalidParameterError struct {
	Err error
}

func (e *InvalidParameterError) Error() string {
	return e.Err.Error()
}

// Unwrap returns the cause of the parameter error.
func (e *InvalidParameterError) Unwrap() error {
	return e.Err
}
