package filesign

import (
	"bytes"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func signRawPayload(t *testing.T, signers []*SigningKey, payloadJSON []byte) []byte {
	t.Helper()
	signingInput := make([]byte, len(domainPrefix)+len(payloadJSON))
	copy(signingInput, domainPrefix)
	copy(signingInput[len(domainPrefix):], payloadJSON)

	sigs := make([]SignatureEntry, 0, len(signers))
	for _, sk := range signers {
		rawSig, err := sk.signMessage(signingInput)
		if err != nil {
			t.Fatal(err)
		}
		sigs = append(sigs, SignatureEntry{
			Alg: sk.Alg,
			KID: sk.KID,
			Sig: encodeB64(rawSig),
		})
	}
	env := Envelope{
		Version:          Version,
		PayloadCanonical: encodeB64(payloadJSON),
		Signatures:       sigs,
	}
	envBytes, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	return envBytes
}

func TestVerifyEnvelope_MaxSignaturesAndDuplicateKID(t *testing.T) {
	t.Parallel()

	content := []byte("hello world")
	baseTime := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	// 16 distinct keys succeeds.
	signers16 := make([]*SigningKey, MaxSignatures)
	for i := range MaxSignatures {
		sk, err := GenerateEd25519Key(fmt.Sprintf("ed-%d", i))
		if err != nil {
			t.Fatal(err)
		}
		signers16[i] = sk
	}
	ks16, err := KeySetFromSigners(signers16...)
	if err != nil {
		t.Fatal(err)
	}

	_, env16, err := SignFile(signers16, "data.txt", "text/plain", bytes.NewReader(content), SignOptions{
		Issuer:   "https://issuer.example",
		IssuedAt: baseTime,
	})
	if err != nil {
		t.Fatal(err)
	}

	vm, err := VerifyEnvelope(t.Context(), ks16, env16, VerifyOptions{})
	if err != nil {
		t.Fatalf("16 signatures unexpected err: %v", err)
	}
	if len(vm.Signatures) != MaxSignatures {
		t.Errorf("verified signatures = %d, want %d", len(vm.Signatures), MaxSignatures)
	}

	// 17 signatures is rejected by both ParseEnvelope and VerifyEnvelope.
	extraKey, err := GenerateEd25519Key("ed-extra")
	if err != nil {
		t.Fatal(err)
	}
	signers17 := append(append([]*SigningKey(nil), signers16...), extraKey)
	_, env17, err := SignFile(signers17, "data.txt", "text/plain", bytes.NewReader(content), SignOptions{
		Issuer:   "https://issuer.example",
		IssuedAt: baseTime,
	})
	if err != nil {
		t.Fatal(err)
	}

	_, _, err = ParseEnvelope(env17)
	if err == nil {
		t.Fatal("ParseEnvelope expected error for 17 signatures")
	}
	if got := ReasonOf(err); got != ReasonMalformed {
		t.Errorf("ParseEnvelope reason = %q, want %q", got, ReasonMalformed)
	}

	_, err = VerifyEnvelope(t.Context(), ks16, env17, VerifyOptions{})
	if err == nil {
		t.Fatal("VerifyEnvelope expected error for 17 signatures")
	}
	if got := ReasonOf(err); got != ReasonMalformed {
		t.Errorf("VerifyEnvelope reason = %q, want %q", got, ReasonMalformed)
	}

	// Duplicate KID in signatures is rejected even if both signatures are valid.
	dupSigners := []*SigningKey{signers16[0], signers16[0]}
	_, dupEnv, err := SignFile(dupSigners, "data.txt", "text/plain", bytes.NewReader(content), SignOptions{
		Issuer:   "https://issuer.example",
		IssuedAt: baseTime,
	})
	if err != nil {
		t.Fatal(err)
	}

	_, err = VerifyEnvelope(t.Context(), ks16, dupEnv, VerifyOptions{})
	if err == nil {
		t.Fatal("expected error for duplicate KID")
	}
	if got := ReasonOf(err); got != ReasonMalformed {
		t.Errorf("reason = %q, want %q", got, ReasonMalformed)
	}
	if !strings.Contains(err.Error(), "duplicate signature kid") {
		t.Errorf("err = %q, want mention of duplicate signature kid", err.Error())
	}
}

func TestVerifyEnvelope_StrictJSONPayloadValidation(t *testing.T) {
	t.Parallel()

	sk, err := GenerateEd25519Key("ed-strict")
	if err != nil {
		t.Fatal(err)
	}
	ks, err := KeySetFromSigners(sk)
	if err != nil {
		t.Fatal(err)
	}

	sum256 := sha256.Sum256([]byte("abc"))
	sum512 := sha512.Sum512([]byte("abc"))
	h256 := encodeB64(sum256[:])
	h512 := encodeB64(sum512[:])

	fileObj := fmt.Sprintf(`{"path":"a.txt","sha256":%q,"sha512":%q,"sizeBytes":3}`, h256, h512)

	tests := []struct {
		name    string
		payload string
		wantErr bool
	}{
		{
			name:    "valid_canonical_payload",
			payload: fmt.Sprintf(`{"version":"fc-file-sig/v1","issuer":"https://a.test","issuedAt":"2026-12-10T00:00:00Z","files":[%s],"metadata":{"env":"prod"}}`, fileObj),
			wantErr: false,
		},
		{
			name:    "duplicate_top_level_key",
			payload: fmt.Sprintf(`{"version":"fc-file-sig/v1","issuer":"https://a.test","issuer":"https://evil.test","issuedAt":"2026-12-10T00:00:00Z","files":[%s]}`, fileObj),
			wantErr: true,
		},
		{
			name:    "duplicate_file_entry_key",
			payload: fmt.Sprintf(`{"version":"fc-file-sig/v1","issuer":"https://a.test","issuedAt":"2026-12-10T00:00:00Z","files":[{"path":"a.txt","path":"b.txt","sha256":%q,"sha512":%q,"sizeBytes":3}]}`, h256, h512),
			wantErr: true,
		},
		{
			name:    "duplicate_metadata_key",
			payload: fmt.Sprintf(`{"version":"fc-file-sig/v1","issuer":"https://a.test","issuedAt":"2026-12-10T00:00:00Z","files":[%s],"metadata":{"k":"1","k":"2"}}`, fileObj),
			wantErr: true,
		},
		{
			name:    "case_variant_issuer_only",
			payload: fmt.Sprintf(`{"version":"fc-file-sig/v1","Issuer":"https://a.test","issuedAt":"2026-12-10T00:00:00Z","files":[%s]}`, fileObj),
			wantErr: true,
		},
		{
			name:    "case_variant_issuer_shadowing",
			payload: fmt.Sprintf(`{"version":"fc-file-sig/v1","issuer":"https://a.test","ISSUER":"https://evil.test","issuedAt":"2026-12-10T00:00:00Z","files":[%s]}`, fileObj),
			wantErr: true,
		},
		{
			name:    "case_variant_clientId",
			payload: fmt.Sprintf(`{"version":"fc-file-sig/v1","issuer":"https://a.test","issuedAt":"2026-12-10T00:00:00Z","ClientID":"clt_1","files":[%s]}`, fileObj),
			wantErr: true,
		},
		{
			name:    "case_variant_file_sha256",
			payload: fmt.Sprintf(`{"version":"fc-file-sig/v1","issuer":"https://a.test","issuedAt":"2026-12-10T00:00:00Z","files":[{"path":"a.txt","SHA256":%q,"sha512":%q,"sizeBytes":3}]}`, h256, h512),
			wantErr: true,
		},
		{
			name:    "trailing_json_value",
			payload: fmt.Sprintf(`{"version":"fc-file-sig/v1","issuer":"https://a.test","issuedAt":"2026-12-10T00:00:00Z","files":[%s]}{"extra":1}`, fileObj),
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			envBytes := signRawPayload(t, []*SigningKey{sk}, []byte(tc.payload))
			_, err := VerifyEnvelope(t.Context(), ks, envBytes, VerifyOptions{})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %s", tc.name)
				}
				if got := ReasonOf(err); got != ReasonMalformed {
					t.Errorf("reason = %q, want %q (err=%v)", got, ReasonMalformed, err)
				}
			} else if err != nil {
				t.Fatalf("unexpected error for %s: %v", tc.name, err)
			}
		})
	}
}

func TestVerifyEnvelope_MaxAge(t *testing.T) {
	t.Parallel()

	sk, err := GenerateEd25519Key("ed-age")
	if err != nil {
		t.Fatal(err)
	}
	ks, err := KeySetFromSigners(sk)
	if err != nil {
		t.Fatal(err)
	}

	issuedAt := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	_, envBytes, err := SignFile([]*SigningKey{sk}, "report.csv", "text/csv", bytes.NewReader([]byte("a,b\n")), SignOptions{
		Issuer:   "https://issuer.example",
		IssuedAt: issuedAt,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Exact boundary: now.Sub(issuedAt) == MaxAge -> accepted.
	if _, err := VerifyEnvelope(t.Context(), ks, envBytes, VerifyOptions{
		MaxAge: time.Hour,
		Now:    issuedAt.Add(time.Hour),
	}); err != nil {
		t.Fatalf("exact boundary unexpected err: %v", err)
	}

	// 1 second past MaxAge -> rejected with ReasonManifestExpired.
	_, err = VerifyEnvelope(t.Context(), ks, envBytes, VerifyOptions{
		MaxAge: time.Hour,
		Now:    issuedAt.Add(time.Hour + time.Second),
	})
	if err == nil {
		t.Fatal("expected error past MaxAge")
	}
	if got := ReasonOf(err); got != ReasonManifestExpired {
		t.Errorf("reason = %q, want %q", got, ReasonManifestExpired)
	}

	// MaxAge == 0 disables age check even if manifest is years old.
	if _, err := VerifyEnvelope(t.Context(), ks, envBytes, VerifyOptions{
		Now: issuedAt.Add(365 * 24 * time.Hour),
	}); err != nil {
		t.Fatalf("MaxAge=0 unexpected err: %v", err)
	}

	// Zero Now defaults to fw.SystemClock().Now().UTC().
	_, freshEnv, err := SignFile([]*SigningKey{sk}, "fresh.csv", "text/csv", bytes.NewReader([]byte("x\n")), SignOptions{
		Issuer: "https://issuer.example",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyEnvelope(t.Context(), ks, freshEnv, VerifyOptions{
		MaxAge: 5 * time.Minute,
	}); err != nil {
		t.Fatalf("fresh manifest unexpected err: %v", err)
	}
}
