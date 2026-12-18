// Package errors contains MoQ protocol errors.
package errors

// ProtocolViolationCode is the session termination code for a protocol violation.
// spec:
// - draft-16, section 3.4
// - draft-17/18/19/20, section 3.5
// - draft-21/22, section 12.2
const ProtocolViolationCode = 0x3

// ProtocolViolationError marks an error that requires closing the session with ProtocolViolationCode.
type ProtocolViolationError struct {
	Err error
}

func (e *ProtocolViolationError) Error() string {
	return "protocol violation: " + e.Err.Error()
}

// Unwrap returns the cause of the protocol violation.
func (e *ProtocolViolationError) Unwrap() error {
	return e.Err
}
