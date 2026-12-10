package filesign

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
)

// ServeKeysHandler returns an http.Handler that serves the public key set as a JWKS JSON
// document (suitable for mounting at /.well-known/file-signing-keys.json).
func ServeKeysHandler(ks *KeySet) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		body, err := ks.MarshalJWKS()
		if err != nil {
			http.Error(w, "failed to marshal key set", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=300")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(body)
		}
	})
}

// ContentDigestHeader formats an RFC 9530 Content-Digest header carrying both SHA-256 and SHA-512.
func ContentDigestHeader(sum256, sum512 []byte) string {
	return fmt.Sprintf("sha-256=:%s:, sha-512=:%s:",
		base64.StdEncoding.EncodeToString(sum256),
		base64.StdEncoding.EncodeToString(sum512),
	)
}

// ManifestHeader base64url-encodes an fc-file-sig/v1 manifest JSON for the
// X-FC-Signature-Manifest HTTP response header, refusing envelopes over MaxHeaderManifestBytes.
func ManifestHeader(envelopeBytes []byte) (string, error) {
	if len(envelopeBytes) == 0 {
		return "", refuse(ReasonMalformed, "empty manifest")
	}
	if len(envelopeBytes) > MaxHeaderManifestBytes {
		return "", refuse(ReasonEnvelopeTooLarge, "manifest is %d bytes (header max %d; use sidecar or signed ZIP)", len(envelopeBytes), MaxHeaderManifestBytes)
	}
	return encodeB64(envelopeBytes), nil
}

// ParseManifestHeader decodes an X-FC-Signature-Manifest HTTP header back to raw manifest JSON bytes.
func ParseManifestHeader(val string) ([]byte, error) {
	val = strings.TrimSpace(val)
	if val == "" {
		return nil, refuse(ReasonMalformed, "empty %s header", HeaderSignatureManifest)
	}
	if len(val) > base64.RawURLEncoding.EncodedLen(MaxEnvelopeBytes) {
		return nil, refuse(ReasonEnvelopeTooLarge, "manifest header exceeds limit")
	}
	raw, err := decodeB64(val)
	if err != nil || len(raw) == 0 {
		return nil, refuse(ReasonMalformed, "invalid %s header encoding", HeaderSignatureManifest)
	}
	if len(raw) > MaxEnvelopeBytes {
		return nil, refuse(ReasonEnvelopeTooLarge, "manifest header exceeds limit")
	}
	return raw, nil
}

// SetDownloadHeaders attaches Content-Digest and X-FC-Signature-Manifest headers for a signed
// single-file HTTP download. If the manifest exceeds MaxHeaderManifestBytes it returns an error.
func SetDownloadHeaders(h http.Header, fd FileDigest, envelopeBytes []byte) error {
	s256, err := decodeB64(fd.SHA256)
	if err != nil {
		return err
	}
	s512, err := decodeB64(fd.SHA512)
	if err != nil {
		return err
	}
	hdrVal, err := ManifestHeader(envelopeBytes)
	if err != nil {
		return err
	}
	h.Set(HeaderContentDigest, ContentDigestHeader(s256, s512))
	h.Set(HeaderSignatureManifest, hdrVal)
	return nil
}
