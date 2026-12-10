package filesign

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// Version is the wire format version of FlowCatalyst file signature manifests.
	Version = "fc-file-sig/v1"

	// domainPrefix separates file-signing bytes from JWTs and all other signatures.
	domainPrefix = "fc-file-sig/v1\x00"

	// ZipManifestPath is the fixed path of the manifest inside a signed ZIP bundle.
	ZipManifestPath = "META-INF/signature.fcsig.json"

	// WellKnownKeysPath is the standard discovery path for file-signing public keys.
	WellKnownKeysPath = "/.well-known/file-signing-keys.json"

	// HeaderContentDigest is the RFC 9530 HTTP Content-Digest header name.
	HeaderContentDigest = "Content-Digest"

	// HeaderSignatureManifest carries a base64url-encoded fc-file-sig/v1 manifest on HTTP responses.
	HeaderSignatureManifest = "X-FC-Signature-Manifest"

	// MaxEnvelopeBytes bounds detached manifest and signature envelopes before parsing (256 KiB).
	MaxEnvelopeBytes = 256 * 1024

	// MaxHeaderManifestBytes bounds X-FC-Signature-Manifest header size (12 KiB).
	MaxHeaderManifestBytes = 12 * 1024

	// MaxSignatures bounds the number of signature entries allowed in a single envelope.
	MaxSignatures = 16

	// MaxPathLen is the maximum length of a manifest file path.
	MaxPathLen = 512

	// AlgEdDSA selects Ed25519 signing for fc-file-sig/v1.
	AlgEdDSA = "EdDSA"
	// AlgRS256 selects RSASSA-PKCS1-v1_5 with SHA-256 signing for fc-file-sig/v1.
	AlgRS256 = "RS256"
	// AlgMLDSA65 selects FIPS 204 ML-DSA-65 post-quantum signing for fc-file-sig/v1.
	AlgMLDSA65 = "ML-DSA-65"
)

// Policy selects which signature algorithms must verify for a manifest to be accepted.
type Policy string

const (
	// PolicyClassical (default) requires at least one valid EdDSA or RS256 signature.
	PolicyClassical Policy = "classical"
	// PolicyHybrid (opt-in) requires at least one valid classical signature (EdDSA or RS256)
	// AND at least one valid ML-DSA-65 signature.
	PolicyHybrid Policy = "hybrid"
	// PolicyPQ (opt-in) requires at least one valid ML-DSA-65 signature.
	PolicyPQ Policy = "pq"
)

// Verification refusal reasons (also returned via VerificationError.Reason).
const (
	ReasonEnvelopeTooLarge   = "envelope_too_large"
	ReasonMalformed          = "malformed"
	ReasonUnsupportedVersion = "unsupported_version"
	ReasonUnsupportedAlg     = "unsupported_alg"
	ReasonUnknownKey         = "unknown_key"
	ReasonKeyAlgMismatch     = "key_alg_mismatch"
	ReasonInvalidSignature   = "invalid_signature"
	ReasonPolicyNotMet       = "policy_not_met"
	ReasonIssuerMismatch     = "issuer_mismatch"
	ReasonClientMismatch     = "client_mismatch"
	ReasonPurposeMismatch    = "purpose_mismatch"
	ReasonDigestMismatch     = "digest_mismatch"
	ReasonSizeMismatch       = "size_mismatch"
	ReasonFileMissing        = "file_missing"
	ReasonUnexpectedFile     = "unexpected_file"
	ReasonInvalidPath        = "invalid_path"
	ReasonKeyUnavailable     = "key_unavailable"
	ReasonManifestExpired    = "manifest_expired"
)

// VerificationError describes why a file or manifest failed verification.
type VerificationError struct {
	Reason string
	Detail string
}

func (e *VerificationError) Error() string {
	if e.Detail == "" {
		return "filesign: " + e.Reason
	}
	return fmt.Sprintf("filesign: %s: %s", e.Reason, e.Detail)
}

func refuse(reason, format string, args ...any) error {
	return &VerificationError{Reason: reason, Detail: fmt.Sprintf(format, args...)}
}

// ReasonOf returns the verification refusal reason if err is a *VerificationError.
func ReasonOf(err error) string {
	if ve, ok := errors.AsType[*VerificationError](err); ok {
		return ve.Reason
	}
	return ""
}

// Envelope is the outer JSON document stored in a .fcsig.json sidecar, HTTP header, or ZIP entry.
type Envelope struct {
	Version          string           `json:"version"`
	PayloadCanonical string           `json:"payloadCanonical"`
	Signatures       []SignatureEntry `json:"signatures"`
}

// SignatureEntry is one cryptographic signature over domainPrefix || decoded(PayloadCanonical).
type SignatureEntry struct {
	Alg string `json:"alg"`
	KID string `json:"kid"`
	Sig string `json:"sig"`
}

// Payload is the signed JSON metadata inside PayloadCanonical.
type Payload struct {
	Version  string            `json:"version"`
	Issuer   string            `json:"issuer"`
	IssuedAt time.Time         `json:"issuedAt"`
	ClientID string            `json:"clientId,omitempty"`
	Purpose  string            `json:"purpose,omitempty"`
	Files    []FileDigest      `json:"files"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

// FileDigest records the digests and metadata of one signed file.
type FileDigest struct {
	Path        string `json:"path"`
	SHA256      string `json:"sha256"`
	SHA512      string `json:"sha512"`
	SizeBytes   int64  `json:"sizeBytes"`
	ContentType string `json:"contentType,omitempty"`
}

// SignOptions configures outbound manifest signing.
type SignOptions struct {
	Issuer   string
	IssuedAt time.Time
	ClientID string
	Purpose  string
	Metadata map[string]string
}

// VerifyOptions configures inbound manifest and payload verification.
type VerifyOptions struct {
	// Policy defaults to PolicyClassical when empty.
	Policy Policy
	// ExpectedIssuer, when non-empty, must match payload.Issuer.
	ExpectedIssuer string
	// ExpectedClientID, when non-empty, must match payload.ClientID.
	ExpectedClientID string
	// ExpectedPurpose, when non-empty, must match payload.Purpose.
	ExpectedPurpose string
	// StrictAllSignatures fails if any signature entry names an unknown key,
	// even if Policy is already satisfied by other verified signatures.
	StrictAllSignatures bool
	// MaxAge, when positive, rejects manifests whose issuedAt is older than MaxAge
	// relative to Now (or fw.SystemClock().Now().UTC() when Now is zero).
	MaxAge time.Duration
	// Now overrides the current time used for MaxAge checks (defaults to fw.SystemClock().Now().UTC()).
	Now time.Time
}

// VerifiedSignature describes one signature entry that cryptographically verified.
type VerifiedSignature struct {
	Alg string
	KID string
}

// VerifiedManifest is returned when an fc-file-sig/v1 manifest (and its files) verify cleanly.
type VerifiedManifest struct {
	Payload    Payload
	Signatures []VerifiedSignature
	Hybrid     bool
}

// ValidatePath checks that a manifest or ZIP file path is a safe relative POSIX path:
// non-empty, <= 512 chars, segments [A-Za-z0-9._-]+ separated by single '/', no '.' or '..'
// segments, no leading/trailing '/', and not the reserved ZipManifestPath.
func ValidatePath(p string) error {
	if p == "" || len(p) > MaxPathLen {
		return refuse(ReasonInvalidPath, "path length out of range")
	}
	if p == ZipManifestPath {
		return refuse(ReasonInvalidPath, "reserved manifest path %q", p)
	}
	if strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") || strings.Contains(p, "\\") {
		return refuse(ReasonInvalidPath, "path %q must be relative POSIX without leading/trailing slash", p)
	}
	for seg := range strings.SplitSeq(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return refuse(ReasonInvalidPath, "path %q contains disallowed segment %q", p, seg)
		}
		for i := range len(seg) {
			c := seg[i]
			ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
				c == '.' || c == '_' || c == '-'
			if !ok {
				return refuse(ReasonInvalidPath, "path %q contains disallowed byte 0x%02x", p, c)
			}
		}
	}
	return nil
}

// ValidateKID checks that a key identifier is non-empty, <= 64 ASCII chars in [A-Za-z0-9._-].
func ValidateKID(kid string) error {
	if kid == "" || len(kid) > 64 {
		return fmt.Errorf("filesign: invalid kid length")
	}
	for i := range len(kid) {
		c := kid[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-'
		if !ok {
			return fmt.Errorf("filesign: invalid character in kid %q", kid)
		}
	}
	return nil
}

var b64url = base64.RawURLEncoding.Strict()

func encodeB64(b []byte) string {
	return b64url.EncodeToString(b)
}

func decodeB64(s string) ([]byte, error) {
	if strings.ContainsAny(s, "=\r\n \t") {
		return nil, errors.New("non-canonical base64url")
	}
	return b64url.DecodeString(s)
}

func isClassicalAlg(alg string) bool {
	return alg == AlgEdDSA || alg == AlgRS256
}

func isAllowedAlg(alg string) bool {
	return alg == AlgEdDSA || alg == AlgRS256 || alg == AlgMLDSA65
}
