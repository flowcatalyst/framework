package pgp_test

import (
	"bytes"
	"crypto"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
	"github.com/ProtonMail/go-crypto/openpgp/packet"

	"github.com/flowcatalyst/framework/go/filesign/pgp"
	"github.com/flowcatalyst/framework/go/internal/conformance"
)

type pgpVector struct {
	Description  string    `json:"description"`
	Now          string    `json:"now"`
	PublicKeyASC string    `json:"publicKeyAsc"`
	Fingerprint  string    `json:"fingerprint"`
	Cases        []pgpCase `json:"cases"`
}

type pgpCase struct {
	Name            string `json:"name"`
	Inline          bool   `json:"inline"`
	PinFingerprint  string `json:"pinFingerprint,omitempty"`
	SignatureBase64 string `json:"signatureBase64"`
	PayloadBase64   string `json:"payloadBase64,omitempty"`
	Expect          string `json:"expect"`
}

func TestConformanceVectors_PGP(t *testing.T) {
	t.Parallel()
	raw := conformance.ReadFile(t, "filesign/pgp.json")
	var v pgpVector
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	now, err := time.Parse(time.RFC3339, v.Now)
	if err != nil {
		t.Fatal(err)
	}
	kr, err := pgp.ParseKeyRing([]byte(v.PublicKeyASC))
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range v.Cases {
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			sigBytes, err := base64.StdEncoding.DecodeString(c.SignatureBase64)
			if err != nil {
				t.Fatal(err)
			}
			opts := pgp.VerifyOptions{
				KeyRing:    kr,
				VerifyTime: now,
			}
			if c.PinFingerprint != "" {
				opts.AllowedFingerprints = []string{c.PinFingerprint}
			}

			var verifyErr error
			if c.Inline {
				_, gotPayload, err := pgp.VerifyInline(sigBytes, opts)
				verifyErr = err
				if err == nil && c.PayloadBase64 != "" {
					wantPayload, _ := base64.StdEncoding.DecodeString(c.PayloadBase64)
					if !bytes.Equal(bytes.TrimSpace(gotPayload), bytes.TrimSpace(wantPayload)) {
						t.Fatalf("inline payload mismatch: got %q want %q", gotPayload, wantPayload)
					}
				}
			} else {
				payload, err := base64.StdEncoding.DecodeString(c.PayloadBase64)
				if err != nil {
					t.Fatal(err)
				}
				_, verifyErr = pgp.VerifyDetached(sigBytes, bytes.NewReader(payload), opts)
			}

			got := "valid"
			if verifyErr != nil {
				got = pgp.ReasonOf(verifyErr)
				if got == "" {
					t.Fatalf("non-VerificationError: %v", verifyErr)
				}
			}
			if got != c.Expect {
				t.Fatalf("got %q (%v), want %q", got, verifyErr, c.Expect)
			}
		})
	}
}

func TestPGP_WriteVectors(t *testing.T) {
	if os.Getenv("FC_WRITE_VECTORS") != "1" {
		t.Skip("set FC_WRITE_VECTORS=1 to regenerate conformance/filesign/pgp.json")
	}
	now := time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC)
	cfg := &packet.Config{
		Time:        func() time.Time { return now },
		DefaultHash: crypto.SHA256,
		Algorithm:   packet.PubKeyAlgoEdDSA,
	}
	partner, err := openpgp.NewEntity("Partner SAP CPI", "Batch signing", "sap-cpi@partner.example.test", cfg)
	if err != nil {
		t.Fatal(err)
	}
	rogue, err := openpgp.NewEntity("Rogue", "", "rogue@evil.example.test", cfg)
	if err != nil {
		t.Fatal(err)
	}

	var pubBuf bytes.Buffer
	aw, err := armor.Encode(&pubBuf, openpgp.PublicKeyType, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := partner.Serialize(aw); err != nil {
		t.Fatal(err)
	}
	if err := aw.Close(); err != nil {
		t.Fatal(err)
	}

	payload := []byte("BATCH_ID,AMOUNT\nB001,1234.56\n")
	payB64 := base64.StdEncoding.EncodeToString(payload)
	tamperedB64 := base64.StdEncoding.EncodeToString([]byte("BATCH_ID,AMOUNT\nB001,9999.99\n"))

	var ascSig bytes.Buffer
	if err := openpgp.ArmoredDetachSign(&ascSig, partner, bytes.NewReader(payload), cfg); err != nil {
		t.Fatal(err)
	}
	var binSig bytes.Buffer
	if err := openpgp.DetachSign(&binSig, partner, bytes.NewReader(payload), cfg); err != nil {
		t.Fatal(err)
	}
	var rogueSig bytes.Buffer
	if err := openpgp.ArmoredDetachSign(&rogueSig, rogue, bytes.NewReader(payload), cfg); err != nil {
		t.Fatal(err)
	}

	var clearBuf bytes.Buffer
	cw, err := clearsign.Encode(&clearBuf, partner.PrivateKey, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := cw.Close(); err != nil {
		t.Fatal(err)
	}
	clearWithTrailing := append(append([]byte{}, clearBuf.Bytes()...), []byte("\nUNSIGNED TRAILING GARBAGE\n")...)

	fp := strings.ToLower(hex.EncodeToString(partner.PrimaryKey.Fingerprint))
	pv := pgpVector{
		Description:  "Shared OpenPGP (RFC 4880/9580) conformance vectors for detached (.asc/.sig) and clearsigned inline files. Public key only.",
		Now:          now.Format(time.RFC3339),
		PublicKeyASC: pubBuf.String(),
		Fingerprint:  fp,
		Cases: []pgpCase{
			{Name: "valid_detached_armored", PinFingerprint: fp, SignatureBase64: base64.StdEncoding.EncodeToString(ascSig.Bytes()), PayloadBase64: payB64, Expect: "valid"},
			{Name: "valid_detached_binary", SignatureBase64: base64.StdEncoding.EncodeToString(binSig.Bytes()), PayloadBase64: payB64, Expect: "valid"},
			{Name: "valid_inline_clearsigned", Inline: true, SignatureBase64: base64.StdEncoding.EncodeToString(clearBuf.Bytes()), PayloadBase64: payB64, Expect: "valid"},
			{Name: "tampered_payload", SignatureBase64: base64.StdEncoding.EncodeToString(ascSig.Bytes()), PayloadBase64: tamperedB64, Expect: "invalid_signature"},
			{Name: "untrusted_rogue_signer", SignatureBase64: base64.StdEncoding.EncodeToString(rogueSig.Bytes()), PayloadBase64: payB64, Expect: "untrusted_signer"},
			{Name: "pin_fingerprint_mismatch", PinFingerprint: "0000000000000000000000000000000000000000", SignatureBase64: base64.StdEncoding.EncodeToString(ascSig.Bytes()), PayloadBase64: payB64, Expect: "pin_mismatch"},
			{Name: "clearsigned_unsigned_trailing_garbage", Inline: true, SignatureBase64: base64.StdEncoding.EncodeToString(clearWithTrailing), Expect: "malformed"},
		},
	}

	dir := filepath.Join(filepath.Dir(conformance.ModuleDir(t)), "conformance", "filesign")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := json.MarshalIndent(pv, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pgp.json"), append(b, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}
