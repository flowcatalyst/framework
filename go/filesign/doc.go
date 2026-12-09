// Package filesign implements FlowCatalyst file signing and verification
// (docs/contracts/file-signing.md):
//
//   - Outbound signing in fc-file-sig/v1 (single-file and multi-file manifests),
//     delivered as a signed ZIP bundle (META-INF/signature.fcsig.json), a detached
//     sidecar, or HTTP headers (Content-Digest + X-FC-Signature-Manifest).
//   - Classical algorithms (EdDSA / RS256) by default and opt-in post-quantum
//     hybrid (classical + ML-DSA-65, FIPS 204).
//   - Inbound verification against pinned keys or a cached JWKS endpoint
//     (/.well-known/file-signing-keys.json).
//
// External inbound formats live in subpackages:
//   - filesign/cms: SAP SSF / STRUST CMS / PKCS#7 (RFC 5652, zero external deps).
//   - filesign/pgp: OpenPGP (RFC 4880 / 9580) detached and inline verification.
package filesign
