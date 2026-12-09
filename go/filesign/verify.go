package filesign

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/json"
	"io"
)

// ParseEnvelope parses and structurally validates an fc-file-sig/v1 JSON envelope without
// verifying signatures yet.
func ParseEnvelope(data []byte) (*Envelope, []byte, error) {
	if len(data) == 0 {
		return nil, nil, refuse(ReasonMalformed, "empty envelope")
	}
	if len(data) > MaxEnvelopeBytes {
		return nil, nil, refuse(ReasonEnvelopeTooLarge, "envelope is %d bytes (max %d)", len(data), MaxEnvelopeBytes)
	}
	var env Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, nil, refuse(ReasonMalformed, "invalid envelope JSON: %v", err)
	}
	if env.Version != Version {
		return nil, nil, refuse(ReasonUnsupportedVersion, "unsupported version %q", env.Version)
	}
	if env.PayloadCanonical == "" || len(env.Signatures) == 0 {
		return nil, nil, refuse(ReasonMalformed, "missing payloadCanonical or signatures")
	}
	payloadBytes, err := decodeB64(env.PayloadCanonical)
	if err != nil || len(payloadBytes) == 0 {
		return nil, nil, refuse(ReasonMalformed, "invalid payloadCanonical encoding")
	}
	return &env, payloadBytes, nil
}

// VerifyEnvelope verifies the cryptographic signatures, policy, and payload claims
// (issuer, clientId, purpose, file path validity) of an fc-file-sig/v1 manifest.
func VerifyEnvelope(ctx context.Context, keys KeySource, envelopeBytes []byte, opts VerifyOptions) (*VerifiedManifest, error) {
	if keys == nil {
		return nil, refuse(ReasonKeyUnavailable, "nil key source")
	}
	policy := opts.Policy
	if policy == "" {
		policy = PolicyClassical
	}
	switch policy {
	case PolicyClassical, PolicyHybrid, PolicyPQ:
	default:
		return nil, refuse(ReasonMalformed, "unknown policy %q", policy)
	}

	env, payloadBytes, err := ParseEnvelope(envelopeBytes)
	if err != nil {
		return nil, err
	}

	signingInput := make([]byte, len(domainPrefix)+len(payloadBytes))
	copy(signingInput, domainPrefix)
	copy(signingInput[len(domainPrefix):], payloadBytes)

	verified := make([]VerifiedSignature, 0, len(env.Signatures))
	hasClassical := false
	hasPQ := false

	for _, entry := range env.Signatures {
		if !isAllowedAlg(entry.Alg) {
			return nil, refuse(ReasonUnsupportedAlg, "unsupported alg %q", entry.Alg)
		}
		if err := ValidateKID(entry.KID); err != nil {
			return nil, refuse(ReasonMalformed, "invalid kid %q", entry.KID)
		}
		sigBytes, err := decodeB64(entry.Sig)
		if err != nil || len(sigBytes) == 0 {
			return nil, refuse(ReasonMalformed, "invalid signature encoding for kid %q", entry.KID)
		}
		// Enforce exact ML-DSA-65 signature length before key lookup / verify.
		if entry.Alg == AlgMLDSA65 && len(sigBytes) != mldsa65SigBytes {
			return nil, refuse(ReasonInvalidSignature, "ML-DSA-65 signature length %d != %d", len(sigBytes), mldsa65SigBytes)
		}

		pub, err := keys.Key(ctx, entry.KID)
		if err != nil {
			return nil, err
		}
		if pub == nil {
			if opts.StrictAllSignatures {
				return nil, refuse(ReasonUnknownKey, "unknown kid %q", entry.KID)
			}
			continue
		}
		if pub.Alg != entry.Alg {
			return nil, refuse(ReasonKeyAlgMismatch, "kid %q has alg %q, signature claims %q", entry.KID, pub.Alg, entry.Alg)
		}
		if !pub.verifyMessage(signingInput, sigBytes) {
			return nil, refuse(ReasonInvalidSignature, "signature failed for %s/%s", entry.Alg, entry.KID)
		}
		verified = append(verified, VerifiedSignature{Alg: entry.Alg, KID: entry.KID})
		if isClassicalAlg(entry.Alg) {
			hasClassical = true
		} else if entry.Alg == AlgMLDSA65 {
			hasPQ = true
		}
	}

	if len(verified) == 0 {
		return nil, refuse(ReasonUnknownKey, "no signature matched a known trusted key")
	}

	switch policy {
	case PolicyClassical:
		if !hasClassical {
			return nil, refuse(ReasonPolicyNotMet, "classical policy requires a valid EdDSA or RS256 signature")
		}
	case PolicyHybrid:
		if !hasClassical || !hasPQ {
			return nil, refuse(ReasonPolicyNotMet, "hybrid policy requires both a valid classical (EdDSA/RS256) and a valid ML-DSA-65 signature")
		}
	case PolicyPQ:
		if !hasPQ {
			return nil, refuse(ReasonPolicyNotMet, "pq policy requires a valid ML-DSA-65 signature")
		}
	}

	var payload Payload
	if err := json.Unmarshal(payloadBytes, &payload); err != nil {
		return nil, refuse(ReasonMalformed, "invalid payload JSON: %v", err)
	}
	if payload.Version != Version {
		return nil, refuse(ReasonUnsupportedVersion, "payload version %q != %q", payload.Version, Version)
	}
	if payload.Issuer == "" || payload.IssuedAt.IsZero() || len(payload.Files) == 0 {
		return nil, refuse(ReasonMalformed, "payload missing required issuer, issuedAt, or files")
	}

	seen := make(map[string]struct{}, len(payload.Files))
	for _, f := range payload.Files {
		if err := ValidatePath(f.Path); err != nil {
			return nil, err
		}
		if _, dup := seen[f.Path]; dup {
			return nil, refuse(ReasonMalformed, "duplicate file path %q in manifest", f.Path)
		}
		seen[f.Path] = struct{}{}
		if f.SizeBytes < 0 {
			return nil, refuse(ReasonMalformed, "negative sizeBytes for %q", f.Path)
		}
		s256, err := decodeB64(f.SHA256)
		if err != nil || len(s256) != sha256.Size {
			return nil, refuse(ReasonMalformed, "invalid sha256 for %q", f.Path)
		}
		s512, err := decodeB64(f.SHA512)
		if err != nil || len(s512) != sha512.Size {
			return nil, refuse(ReasonMalformed, "invalid sha512 for %q", f.Path)
		}
	}

	if opts.ExpectedIssuer != "" && payload.Issuer != opts.ExpectedIssuer {
		return nil, refuse(ReasonIssuerMismatch, "got issuer %q, want %q", payload.Issuer, opts.ExpectedIssuer)
	}
	if opts.ExpectedClientID != "" && payload.ClientID != opts.ExpectedClientID {
		return nil, refuse(ReasonClientMismatch, "got clientId %q, want %q", payload.ClientID, opts.ExpectedClientID)
	}
	if opts.ExpectedPurpose != "" && payload.Purpose != opts.ExpectedPurpose {
		return nil, refuse(ReasonPurposeMismatch, "got purpose %q, want %q", payload.Purpose, opts.ExpectedPurpose)
	}

	return &VerifiedManifest{
		Payload:    payload,
		Signatures: verified,
		Hybrid:     hasClassical && hasPQ,
	}, nil
}

// VerifyFile verifies an fc-file-sig/v1 manifest and streams r to verify the matching file's
// exact size, SHA-256, and SHA-512 digests. If path is empty and the manifest lists exactly one
// file, that single entry is verified.
func VerifyFile(ctx context.Context, keys KeySource, envelopeBytes []byte, path string, r io.Reader, opts VerifyOptions) (*VerifiedManifest, error) {
	vm, err := VerifyEnvelope(ctx, keys, envelopeBytes, opts)
	if err != nil {
		return nil, err
	}
	var target *FileDigest
	if path == "" && len(vm.Payload.Files) == 1 {
		target = &vm.Payload.Files[0]
	} else {
		for i := range vm.Payload.Files {
			if vm.Payload.Files[i].Path == path {
				target = &vm.Payload.Files[i]
				break
			}
		}
	}
	if target == nil {
		return nil, refuse(ReasonFileMissing, "file %q not listed in manifest", path)
	}
	if err := verifyStreamAgainstDigest(r, *target); err != nil {
		return nil, err
	}
	return vm, nil
}

// VerifyFiles verifies a multi-file fc-file-sig/v1 manifest by calling open(path) for every file
// listed in the manifest and streaming each file to verify size, SHA-256, and SHA-512.
func VerifyFiles(ctx context.Context, keys KeySource, envelopeBytes []byte, open func(path string) (io.ReadCloser, error), opts VerifyOptions) (*VerifiedManifest, error) {
	vm, err := VerifyEnvelope(ctx, keys, envelopeBytes, opts)
	if err != nil {
		return nil, err
	}
	for _, fd := range vm.Payload.Files {
		rc, err := open(fd.Path)
		if err != nil {
			return nil, refuse(ReasonFileMissing, "open %q: %v", fd.Path, err)
		}
		verr := verifyStreamAgainstDigest(rc, fd)
		_ = rc.Close()
		if verr != nil {
			return nil, verr
		}
	}
	return vm, nil
}

func verifyStreamAgainstDigest(r io.Reader, want FileDigest) error {
	got256, got512, gotSize, err := HashReader(r)
	if err != nil {
		return err
	}
	if gotSize != want.SizeBytes {
		return refuse(ReasonSizeMismatch, "%s: got %d bytes, want %d", want.Path, gotSize, want.SizeBytes)
	}
	want256, err := decodeB64(want.SHA256)
	if err != nil || len(want256) != sha256.Size {
		return refuse(ReasonMalformed, "%s: invalid sha256", want.Path)
	}
	want512, err := decodeB64(want.SHA512)
	if err != nil || len(want512) != sha512.Size {
		return refuse(ReasonMalformed, "%s: invalid sha512", want.Path)
	}
	if subtle.ConstantTimeCompare(got256, want256) != 1 || subtle.ConstantTimeCompare(got512, want512) != 1 {
		return refuse(ReasonDigestMismatch, "%s: content digest does not match signed manifest", want.Path)
	}
	return nil
}
