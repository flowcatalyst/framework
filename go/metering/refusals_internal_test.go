package metering

import (
	"strings"
	"testing"
)

// The code of a refused row is the word before the first colon of its stored message, after the
// platform processor's markers; nothing else of the message is read.
func TestRefusalCodeIsTheStoredMessagesLeadingCode(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ message, want string }{
		{"[blocking] METER_NOT_FOUND: no meter orders:fulfilment:shipment:dispatched", "METER_NOT_FOUND"},
		{"[blocking] CLIENT_FORBIDDEN: the application does not serve the client", "CLIENT_FORBIDDEN"},
		{"[skipped by operator] INVALID_ITEM: quantity", "INVALID_ITEM"},
		{"[skipped by operator] [skipped before upgrade] METER_NOT_OWNED: x", "METER_NOT_OWNED"},
		{"[blocking] PAYLOAD_TOO_LARGE: the item (9 bytes as sent) is larger", "PAYLOAD_TOO_LARGE"},
		{"[blocking] SKIPPED: the platform did not store this item", "SKIPPED"},
		{"METER_NOT_FOUND: without a marker", "METER_NOT_FOUND"},
		{"[blocking] marshal: json: unsupported value", unknownCode},
		{"[blocking] ", unknownCode},
		{"", unknownCode},
		{"[blocking] METER_NOT_FOUND without a colon", unknownCode},
		{"[blocking] Meter_Not_Found: mixed case", unknownCode},
		{"[blocking] " + strings.Repeat("A", 64) + ": 64 characters", strings.Repeat("A", 64)},
		{"[blocking] " + strings.Repeat("A", 65) + ": 65 characters", unknownCode},
	} {
		if got := refusalCode(c.message); got != c.want {
			t.Errorf("refusalCode(%q) = %q, want %q", c.message, got, c.want)
		}
	}
}
