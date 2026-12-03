package protect

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"strings"
)

// The stored form, version 1 (contract section 4). Every name here is part of the bytes a Java
// replica must reproduce; conformance/protect pins them.
const (
	// formatName opens the associated data and every HKDF info.
	formatName = "fw-protect/v1"
	// sealedPrefix opens a sealed text: fwp1.<kid>.<data>.
	sealedPrefix = "fwp1"
	// nonceSize and tagSize are AES-GCM's: a sealed text is 28 bytes longer than its plaintext
	// before encoding.
	nonceSize = 12
	tagSize   = 16
)

// derive returns the key of one purpose ("seal" or "index") for one field: HKDF-SHA-256 of the ring
// key, no salt, the info fw-protect/v1/<purpose>/<label>, 32 bytes.
func derive(key []byte, purpose, label string) ([]byte, error) {
	return hkdf.Key(sha256.New, key, nil, formatName+"/"+purpose+"/"+label, keyLength)
}

// associated is the data bound into every sealed text: the format name, the client id and the
// field's label, each followed by a zero byte. None of the three can contain one.
func associated(client, label string) []byte {
	out := make([]byte, 0, len(formatName)+len(client)+len(label)+3)
	for _, part := range []string{formatName, client, label} {
		out = append(out, part...)
		out = append(out, 0)
	}
	return out
}

// gcm returns AES-256-GCM under the field's sealing key.
func gcm(k ringKey, label string) (cipher.AEAD, error) {
	key, err := derive(k.key, "seal", label)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// sealText seals a plaintext for a client and a field under a ring key with the nonce given, and
// writes it fwp1.<kid>.<base64url, no padding, of nonce, ciphertext and tag>.
func sealText(k ringKey, client, label string, nonce, plaintext []byte) (string, error) {
	aead, err := gcm(k, label)
	if err != nil {
		return "", err
	}
	data := make([]byte, 0, nonceSize+len(plaintext)+tagSize)
	data = append(data, nonce...)
	data = aead.Seal(data, nonce, plaintext, associated(client, label))
	return sealedPrefix + "." + k.kid + "." + b64.EncodeToString(data), nil
}

// parseSealed splits a sealed text into its key id and its bytes (nonce, ciphertext and tag). It
// reports false for anything that is not fwp1.<kid>.<canonical base64url of at least 28 bytes>.
func parseSealed(text string) (kid string, data []byte, ok bool) {
	parts := strings.Split(text, ".")
	if len(parts) != 3 || parts[0] != sealedPrefix || !validKid(parts[1]) {
		return "", nil, false
	}
	data, ok = decode(parts[2])
	if !ok || len(data) < nonceSize+tagSize {
		return "", nil, false
	}
	return parts[1], data, true
}

// openData opens the bytes of a sealed text for a client and a field under a ring key. It reports
// false when the text was sealed for another client, another field or under another key, or was
// altered; nothing of the plaintext is returned then.
func openData(k ringKey, client, label string, data []byte) ([]byte, bool) {
	aead, err := gcm(k, label)
	if err != nil {
		return nil, false
	}
	plaintext, err := aead.Open(nil, data[:nonceSize], data[nonceSize:], associated(client, label))
	if err != nil {
		return nil, false
	}
	return plaintext, true
}

// indexText is the equality-index value of a normalised plaintext for a field under a ring key:
// <kid>.<base64url, no padding, of HMAC-SHA-256 under the field's index key>.
func indexText(k ringKey, label, normalised string) (string, error) {
	key, err := derive(k.key, "index", label)
	if err != nil {
		return "", err
	}
	m := hmac.New(sha256.New, key)
	_, _ = m.Write([]byte(normalised))
	return k.kid + "." + b64.EncodeToString(m.Sum(nil)), nil
}
