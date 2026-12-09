package filesign

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"errors"
	"fmt"
	"io"
)

// WriteSignedZip streams one or more files into a ZIP archive written to w while computing
// SHA-256, SHA-512, and size in a single pass, then signs the manifest and writes it to
// META-INF/signature.fcsig.json inside the ZIP. Returns the signed Envelope and its JSON bytes.
func WriteSignedZip(w io.Writer, signers []*SigningKey, files []FileInput, opts SignOptions) (*Envelope, []byte, error) {
	if w == nil {
		return nil, nil, errors.New("filesign: nil writer")
	}
	if len(files) == 0 {
		return nil, nil, errors.New("filesign: at least one file is required")
	}

	zw := zip.NewWriter(w)
	digests := make([]FileDigest, 0, len(files))
	seen := make(map[string]struct{}, len(files))

	for _, f := range files {
		if err := ValidatePath(f.Path); err != nil {
			_ = zw.Close()
			return nil, nil, err
		}
		if _, dup := seen[f.Path]; dup {
			_ = zw.Close()
			return nil, nil, fmt.Errorf("filesign: duplicate path %q", f.Path)
		}
		seen[f.Path] = struct{}{}
		if f.Reader == nil {
			_ = zw.Close()
			return nil, nil, fmt.Errorf("filesign: nil reader for %q", f.Path)
		}

		hdr := &zip.FileHeader{
			Name:   f.Path,
			Method: zip.Deflate,
		}
		if !opts.IssuedAt.IsZero() {
			hdr.Modified = opts.IssuedAt.UTC()
		}
		ew, err := zw.CreateHeader(hdr)
		if err != nil {
			_ = zw.Close()
			return nil, nil, fmt.Errorf("filesign: create zip entry %q: %w", f.Path, err)
		}

		h256 := sha256.New()
		h512 := sha512.New()
		n, err := io.Copy(io.MultiWriter(ew, h256, h512), f.Reader)
		if err != nil {
			_ = zw.Close()
			return nil, nil, fmt.Errorf("filesign: write zip entry %q: %w", f.Path, err)
		}
		digests = append(digests, FileDigest{
			Path:        f.Path,
			SHA256:      encodeB64(h256.Sum(nil)),
			SHA512:      encodeB64(h512.Sum(nil)),
			SizeBytes:   n,
			ContentType: f.ContentType,
		})
	}

	env, envBytes, err := SignDigests(signers, digests, opts)
	if err != nil {
		_ = zw.Close()
		return nil, nil, err
	}

	mhdr := &zip.FileHeader{
		Name:   ZipManifestPath,
		Method: zip.Deflate,
	}
	if !opts.IssuedAt.IsZero() {
		mhdr.Modified = opts.IssuedAt.UTC()
	}
	mw, err := zw.CreateHeader(mhdr)
	if err != nil {
		_ = zw.Close()
		return nil, nil, fmt.Errorf("filesign: create manifest entry: %w", err)
	}
	if _, err := mw.Write(envBytes); err != nil {
		_ = zw.Close()
		return nil, nil, fmt.Errorf("filesign: write manifest entry: %w", err)
	}
	if err := zw.Close(); err != nil {
		return nil, nil, fmt.Errorf("filesign: close zip: %w", err)
	}
	return env, envBytes, nil
}

// VerifySignedZip verifies a signed ZIP bundle:
//  1. Locates META-INF/signature.fcsig.json (must appear exactly once, <= MaxEnvelopeBytes).
//  2. Verifies its signatures, policy, and payload claims.
//  3. Rejects any duplicate entry, unsafe path, missing listed entry, or extra unsigned entry.
//  4. Streams every payload entry to verify its exact size, SHA-256, and SHA-512.
func VerifySignedZip(ctx context.Context, r io.ReaderAt, size int64, keys KeySource, opts VerifyOptions) (*VerifiedManifest, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, refuse(ReasonMalformed, "open zip: %v", err)
	}

	var manifestFile *zip.File
	entries := make(map[string]*zip.File, len(zr.File))
	for _, zf := range zr.File {
		if zf.Name == ZipManifestPath {
			if manifestFile != nil {
				return nil, refuse(ReasonMalformed, "duplicate manifest entry in zip")
			}
			manifestFile = zf
			continue
		}
		if zf.FileInfo().IsDir() {
			return nil, refuse(ReasonUnexpectedFile, "unexpected directory entry %q in signed zip", zf.Name)
		}
		if err := ValidatePath(zf.Name); err != nil {
			return nil, err
		}
		if _, dup := entries[zf.Name]; dup {
			return nil, refuse(ReasonMalformed, "duplicate zip entry %q", zf.Name)
		}
		entries[zf.Name] = zf
	}
	if manifestFile == nil {
		return nil, refuse(ReasonFileMissing, "zip missing %s", ZipManifestPath)
	}

	mrc, err := manifestFile.Open()
	if err != nil {
		return nil, refuse(ReasonMalformed, "open manifest in zip: %v", err)
	}
	manifestBytes, err := io.ReadAll(io.LimitReader(mrc, MaxEnvelopeBytes+1))
	_ = mrc.Close()
	if err != nil {
		return nil, refuse(ReasonMalformed, "read manifest in zip: %v", err)
	}
	if len(manifestBytes) > MaxEnvelopeBytes {
		return nil, refuse(ReasonEnvelopeTooLarge, "zip manifest exceeds %d bytes", MaxEnvelopeBytes)
	}

	vm, err := VerifyEnvelope(ctx, keys, manifestBytes, opts)
	if err != nil {
		return nil, err
	}

	// Exact bijection: every ZIP payload entry must be in the manifest and vice versa.
	if len(entries) != len(vm.Payload.Files) {
		for name := range entries {
			found := false
			for _, fd := range vm.Payload.Files {
				if fd.Path == name {
					found = true
					break
				}
			}
			if !found {
				return nil, refuse(ReasonUnexpectedFile, "unsigned entry %q present in zip", name)
			}
		}
		return nil, refuse(ReasonFileMissing, "zip has %d files, manifest lists %d", len(entries), len(vm.Payload.Files))
	}

	for _, fd := range vm.Payload.Files {
		zf, ok := entries[fd.Path]
		if !ok {
			return nil, refuse(ReasonFileMissing, "manifest file %q missing from zip", fd.Path)
		}
		rc, err := zf.Open()
		if err != nil {
			return nil, refuse(ReasonMalformed, "open zip entry %q: %v", fd.Path, err)
		}
		// Bound decompression against zip bombs: read at most want.SizeBytes + 1.
		verr := verifyStreamAgainstDigest(io.LimitReader(rc, fd.SizeBytes+1), fd)
		_ = rc.Close()
		if verr != nil {
			return nil, verr
		}
	}
	return vm, nil
}

// VerifySignedZipBytes is a convenience wrapper around VerifySignedZip for an in-memory ZIP.
func VerifySignedZipBytes(ctx context.Context, data []byte, keys KeySource, opts VerifyOptions) (*VerifiedManifest, error) {
	return VerifySignedZip(ctx, bytes.NewReader(data), int64(len(data)), keys, opts)
}
