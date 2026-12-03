package protect

import (
	"fmt"
	"regexp"
)

// MaxLabelLength is the longest label a field may have.
const MaxLabelLength = 100

var labelPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)+$`)

// fieldSpec is what a field says.
type fieldSpec struct {
	label     string
	normalise func(string) string
}

func (s *fieldSpec) problem() string {
	if len(s.label) > MaxLabelLength || !labelPattern.MatchString(s.label) {
		return fmt.Sprintf("the label %q must match [a-z][a-z0-9-]*(\\.[a-z][a-z0-9-]*)+ and be at most %d characters, such as customer.identity-number",
			s.label, MaxLabelLength)
	}
	return ""
}

// Field is a protected field, declared once as a package-level value with [NewField] and given to
// [Declare]. Its label is bound into every sealed text and into the keys derived for it, so the
// label never changes once data is stored under it: renaming a column does not rename the field.
type Field struct{ spec *fieldSpec }

// Label returns the field's label, "" for the zero Field.
func (f Field) Label() string {
	if f.spec == nil {
		return ""
	}
	return f.spec.label
}

// IsZero reports whether f is the zero Field, which no operation accepts.
func (f Field) IsZero() bool { return f.spec == nil }

// FieldOption sets a fact of a field.
type FieldOption func(*fieldSpec)

// Normalise sets the function that brings a value to the form it is compared in, for the equality
// index ([Protector.Index], [Protector.SearchValues]): trim, lower-case an e-mail address, strip the
// spaces of an account number. Without it a value is compared as it is. It is as fixed as the
// label: change it and the index values already stored no longer match. Sealing never applies it;
// the value that opens is the value that was sealed.
func Normalise(fn func(string) string) FieldOption {
	return func(s *fieldSpec) {
		if fn != nil {
			s.normalise = fn
		}
	}
}

// NewField declares a protected field. The label matches [a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)+, at
// most [MaxLabelLength] characters, such as "customer.identity-number", and is unique in the
// application. NewField never fails: a malformed label and a label used twice are start-up
// problems of [Build], reported together.
func NewField(label string, opts ...FieldOption) Field {
	s := &fieldSpec{label: label, normalise: func(v string) string { return v }}
	for _, o := range opts {
		o(s)
	}
	return Field{spec: s}
}
