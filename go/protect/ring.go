package protect

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// MaxKeys is the most keys a client's key ring may hold (contract section 7).
	MaxKeys = 16
	// keyLength is the length of a ring key and of every key derived from it, in bytes.
	keyLength = 32
	// maxKidLength is the longest key id.
	maxKidLength = 16
	// markerPrefix opens the marker that takes a destroyed key's place: erased:<instant>.
	markerPrefix = "erased:"
	// markerKid is the one key id no ring may use: a ring that began with it would read as a marker.
	markerKid = "erased"
	// markerLayout is how the marker's instant is written: UTC, to the second.
	markerLayout = "2006-01-02T15:04:05Z"
)

// b64 is base64url without padding, refusing an encoding that is not canonical.
var b64 = base64.RawURLEncoding.Strict()

// decode reads canonical base64url without padding. Go's decoder skips line breaks; a stored text
// has none, so anything outside the alphabet is refused first.
func decode(s string) ([]byte, bool) {
	for i := range len(s) {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_'
		if !ok {
			return nil, false
		}
	}
	out, err := b64.DecodeString(s)
	return out, err == nil
}

// trim removes the white space a secret store or an operator leaves around a secret's text or an
// entry of it: spaces, tabs, carriage returns and line feeds, and nothing else.
func trim(s string) string { return strings.Trim(s, " \t\r\n") }

// ringKey is one entry of a client's key ring.
type ringKey struct {
	kid string
	key []byte
}

func validKid(s string) bool {
	if s == "" || len(s) > maxKidLength || s == markerKid {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// parseRing reads "<kid>:<base64url of 32 bytes>[,...]", the current key first: 1 to [MaxKeys]
// entries, each kid [a-z0-9]{1,16}, not "erased" and distinct. White space ([trim]) around the text
// and around an entry is ignored, and so is '=' padding of the key. The error never contains key
// material.
func parseRing(text string) ([]ringKey, error) {
	var out []ringKey
	for entry := range strings.SplitSeq(trim(text), ",") {
		kid, material, ok := strings.Cut(trim(entry), ":")
		if !ok || !validKid(kid) {
			return nil, errors.New("each entry is <kid>:<base64url of 32 random bytes>, the kid [a-z0-9]{1,16} and not 'erased'")
		}
		key, ok := decode(strings.TrimRight(material, "="))
		if !ok || len(key) != keyLength {
			return nil, fmt.Errorf("the key '%s' is not the base64url of 32 bytes", kid)
		}
		for _, k := range out {
			if k.kid == kid {
				return nil, fmt.Errorf("the kid '%s' is given twice", kid)
			}
		}
		if len(out) == MaxKeys {
			return nil, fmt.Errorf("a key ring holds at most %d keys", MaxKeys)
		}
		out = append(out, ringKey{kid: kid, key: key})
	}
	return out, nil
}

// formatRing writes a ring as [parseRing] reads it, without padding.
func formatRing(keys []ringKey) string {
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k.kid + ":" + b64.EncodeToString(k.key)
	}
	return strings.Join(parts, ",")
}

// parseMarker reports whether text is the marker of a destroyed key, and the instant it carries
// (the zero time when what follows the prefix is not exactly YYYY-MM-DDTHH:MM:SSZ: the client is
// erased all the same).
func parseMarker(text string) (time.Time, bool) {
	rest, ok := strings.CutPrefix(trim(text), markerPrefix)
	if !ok {
		return time.Time{}, false
	}
	// exactly YYYY-MM-DDTHH:MM:SSZ (time.Parse alone would also take a fraction of a second)
	if len(rest) != len(markerLayout) {
		return time.Time{}, true
	}
	at, err := time.Parse(markerLayout, rest)
	if err != nil {
		return time.Time{}, true
	}
	return at.UTC(), true
}

// formatMarker writes the marker of a key destroyed at an instant.
func formatMarker(at time.Time) string { return markerPrefix + at.UTC().Format(markerLayout) }

// byKid looks a key up by its id.
func byKid(keys []ringKey, kid string) (ringKey, bool) {
	for _, k := range keys {
		if k.kid == kid {
			return k, true
		}
	}
	return ringKey{}, false
}
