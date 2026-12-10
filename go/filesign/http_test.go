package filesign

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func TestParseManifestHeader_ChecksLengthBeforeDecoding(t *testing.T) {
	t.Parallel()

	maxEncoded := base64.RawURLEncoding.EncodedLen(MaxEnvelopeBytes)

	// Invalid base64 characters exceeding the encoded limit must fail with ReasonEnvelopeTooLarge
	// rather than ReasonMalformed, proving the length bound runs before base64 decoding.
	oversizedInvalid := strings.Repeat("!", maxEncoded+1)
	_, err := ParseManifestHeader(oversizedInvalid)
	if err == nil {
		t.Fatal("expected error for oversized header")
	}
	if got := ReasonOf(err); got != ReasonEnvelopeTooLarge {
		t.Errorf("reason = %q, want %q", got, ReasonEnvelopeTooLarge)
	}

	// Valid base64url at the exact MaxEnvelopeBytes boundary succeeds.
	exactPayload := make([]byte, MaxEnvelopeBytes)
	for i := range exactPayload {
		exactPayload[i] = 'a'
	}
	got, err := ParseManifestHeader(encodeB64(exactPayload))
	if err != nil {
		t.Fatalf("exact boundary unexpected err: %v", err)
	}
	if !bytes.Equal(got, exactPayload) {
		t.Fatal("decoded payload mismatch at exact boundary")
	}

	// One byte over MaxEnvelopeBytes fails with ReasonEnvelopeTooLarge.
	tooBig := make([]byte, MaxEnvelopeBytes+1)
	_, err = ParseManifestHeader(encodeB64(tooBig))
	if err == nil {
		t.Fatal("expected error for MaxEnvelopeBytes+1")
	}
	if got := ReasonOf(err); got != ReasonEnvelopeTooLarge {
		t.Errorf("reason = %q, want %q", got, ReasonEnvelopeTooLarge)
	}
}
