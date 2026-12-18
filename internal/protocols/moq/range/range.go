// Package moqrange encodes and decodes MoQ range filter values.
package moqrange

// Range is an inclusive range. A nil End makes it open-ended.
// spec:
// - draft-19, section 5.1.3
// - draft-20, section 5.1.4
// - draft-21/22, section 8.6
type Range struct {
	Start uint64
	End   *uint64
}
