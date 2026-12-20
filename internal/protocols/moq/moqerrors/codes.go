package moqerrors

// Code is a MoQ session termination code.
type Code uint64

const (
	// CodeProtocolViolation is used for protocol violations in earlier drafts.
	// spec:
	// - draft-17/18/19/20, section 3.5
	// - draft-21/22, section 12.2
	CodeProtocolViolation Code = 0x3

	// CodeDuplicateTrackAlias is used when different tracks claim the same alias.
	// spec:
	// - draft-17/18/19/20, section 3.5
	// - draft-21/22/23, section 12.2
	CodeDuplicateTrackAlias Code = 0x5

	// CodeInvalidParameter is used for invalid parameters.
	// spec: draft-23, section 12.2
	CodeInvalidParameter Code = 0x305

	// CodeMalformedKeyValue is used when a value does not match its type.
	// spec: draft-23, section 12.2
	CodeMalformedKeyValue Code = 0x6

	// CodeMalformedMessage is used when a control message cannot be parsed or is missing a required element.
	// spec: draft-23, section 12.2
	CodeMalformedMessage Code = 0x300

	// CodeClosedControlStream is used when the peer closes a control stream.
	// spec: draft-23, section 12.2
	CodeClosedControlStream Code = 0x306

	// CodeDeltaEncodingOverflow is used when a delta-encoded value is out of range.
	// spec: draft-23, section 12.2
	CodeDeltaEncodingOverflow Code = 0x400

	// CodeFieldLengthExceeded is used when a field exceeds its length limit.
	// spec: draft-23, section 12.2
	CodeFieldLengthExceeded Code = 0x401
)
