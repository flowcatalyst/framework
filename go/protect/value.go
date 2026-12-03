package protect

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
)

// redacted is what every formatting path prints for a Value.
const redacted = "Protected[****]"

// Value is the plaintext of a protected field while the program holds it (contract section 5).
// Every formatting path prints Protected[****], slog prints Protected[****], and encoding it as
// JSON or text fails, so that a value does not reach a log line, an error message or a response by
// accident. The plaintext is taken out with [Value.Reveal], the one call a reviewer searches for: a
// response type holds a plain string that the handler filled with it, after the permission check.
//
// Never put the revealed text on a span, in an error's text, in an event or in an audit row.
type Value struct {
	// value is a pointer so that fmt's fallback for a verb that cannot format the struct (%p)
	// prints an address, not the text.
	value *string
}

// NewValue wraps a plaintext.
func NewValue(plaintext string) Value { return Value{value: &plaintext} }

// Reveal returns the plaintext. Do not log or print it.
func (v Value) Reveal() string {
	if v.value == nil {
		return ""
	}
	return *v.value
}

// String returns Protected[****].
func (v Value) String() string { return redacted }

// GoString returns Protected[****], so %#v does not print the plaintext either.
func (v Value) GoString() string { return redacted }

// Format implements [fmt.Formatter]: whatever the verb and flags, it prints Protected[****].
func (v Value) Format(f fmt.State, _ rune) {
	_, _ = f.Write([]byte(redacted))
}

// LogValue implements [slog.LogValuer]: a Value in a log record is Protected[****].
func (v Value) LogValue() slog.Value { return slog.StringValue(redacted) }

var errNotSerialisable = errors.New("protect: a protected Value is not serialisable; call Reveal where the plaintext is needed, after the permission check")

// MarshalJSON always fails: a protected value is not sent out by accident.
func (v Value) MarshalJSON() ([]byte, error) { return nil, errNotSerialisable }

// MarshalText always fails: a protected value is not sent out by accident.
func (v Value) MarshalText() ([]byte, error) { return nil, errNotSerialisable }

// Equal reports whether two values hold the same plaintext, in constant time: both are hashed with
// SHA-256 and the digests compared, so neither the content nor the length shows in the timing.
func (v Value) Equal(other Value) bool {
	a, b := sha256.Sum256([]byte(v.Reveal())), sha256.Sum256([]byte(other.Reveal()))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}
