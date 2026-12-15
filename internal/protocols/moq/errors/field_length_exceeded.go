package errors

import "errors"

// FieldLengthExceededCode is the session termination code for a field exceeding its length limit.
// spec: draft-23, section 12.2
const FieldLengthExceededCode = 0x401

// ErrFieldLengthExceeded reports a field exceeding its length limit.
// spec: draft-23, section 12.2
var ErrFieldLengthExceeded = errors.New("field length exceeded")
