package filesign

import (
	"crypto/rand"
	"crypto/rsa"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNewJWKSFetcher_UsesUTCClock(t *testing.T) {
	t.Parallel()
	f := NewJWKSFetcher("https://example.test/.well-known/file-signing-keys.json", nil)
	if got := f.now().Location(); got != time.UTC {
		t.Fatalf("now location = %v, want UTC", got)
	}
}

func TestJWKSFetcher_RejectsHTTPWithDefaultClient(t *testing.T) {
	t.Parallel()
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	f := NewJWKSFetcher(srv.URL, nil)
	_, err := f.Key(t.Context(), "ed-1")
	if err == nil {
		t.Fatal("expected error for http:// URL with default client")
	}
	if got := ReasonOf(err); got != ReasonKeyUnavailable {
		t.Errorf("reason = %q, want %q", got, ReasonKeyUnavailable)
	}
	if !strings.Contains(err.Error(), "https") {
		t.Errorf("err = %q, want mention of https", err.Error())
	}
	if hit {
		t.Error("default client must reject http:// before issuing any network request")
	}
}

func TestJWKSFetcher_AllowsHTTPWithCustomClient(t *testing.T) {
	t.Parallel()
	sk, err := GenerateEd25519Key("ed-1")
	if err != nil {
		t.Fatal(err)
	}
	ks, err := KeySetFromSigners(sk)
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(ServeKeysHandler(ks))
	defer srv.Close()

	f := NewJWKSFetcher(srv.URL, srv.Client())
	pub, err := f.Key(t.Context(), "ed-1")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if pub == nil {
		t.Fatal("expected non-nil PublicKey")
	}
	if pub.KID != "ed-1" {
		t.Errorf("KID = %q, want %q", pub.KID, "ed-1")
	}
}

func TestJWKSFetcher_DefaultClientRefusesRedirects(t *testing.T) {
	t.Parallel()
	targetHit := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		targetHit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	redirector := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redirector.Close()

	// Construct default fetcher, then swap only Transport to trust the test TLS cert
	// while preserving the default CheckRedirect policy.
	f := NewJWKSFetcher(redirector.URL, nil)
	f.client.Transport = redirector.Client().Transport

	_, err := f.Key(t.Context(), "ed-1")
	if err == nil {
		t.Fatal("expected error for redirect")
	}
	if got := ReasonOf(err); got != ReasonKeyUnavailable {
		t.Errorf("reason = %q, want %q", got, ReasonKeyUnavailable)
	}
	if !strings.Contains(err.Error(), "redirect") {
		t.Errorf("err = %q, want mention of redirect", err.Error())
	}
	if targetHit {
		t.Error("redirect target must never be requested")
	}
}

func TestParseJWK_RSAExponentValidation(t *testing.T) {
	t.Parallel()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	nB64 := encodeB64(priv.N.Bytes())

	tests := []struct {
		name    string
		e       int64
		wantErr bool
	}{
		{name: "e=0_rejected", e: 0, wantErr: true},
		{name: "e=1_rejected", e: 1, wantErr: true},
		{name: "e=2_even_rejected", e: 2, wantErr: true},
		{name: "e=4_even_rejected", e: 4, wantErr: true},
		{name: "e=65536_even_rejected", e: 65536, wantErr: true},
		{name: "e=3_odd_accepted", e: 3, wantErr: false},
		{name: "e=65537_odd_accepted", e: 65537, wantErr: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var eBytes []byte
			if tc.e == 0 {
				eBytes = []byte{0}
			} else {
				eBytes = big.NewInt(tc.e).Bytes()
			}
			jwk := map[string]any{
				"kty": "RSA",
				"use": "sig",
				"alg": AlgRS256,
				"kid": "rsa-test",
				"n":   nB64,
				"e":   encodeB64(eBytes),
			}
			pub, err := ParseJWK(jwk)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for e=%d", tc.e)
				}
				if pub != nil {
					t.Fatalf("expected nil pub on error, got %v", pub)
				}
			} else {
				if err != nil {
					t.Fatalf("unexpected error for e=%d: %v", tc.e, err)
				}
				if pub == nil {
					t.Fatalf("expected non-nil pub for e=%d", tc.e)
				}
				if pub.rsa.E != int(tc.e) {
					t.Errorf("E = %d, want %d", pub.rsa.E, tc.e)
				}
			}
		})
	}
}
