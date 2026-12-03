package objectstore

import (
	crand "crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"math"
)

// copyExact copies r to w under the rules of a streamed write: exactly size bytes when size is
// above zero, else everything r yields, and never more than limit. Breaking either is an error
// wrapping [ErrInvalidArgument]; a failure of r or w is returned as it is. It returns the bytes
// written to w, which the caller discards on an error.
func copyExact(w io.Writer, r io.Reader, size, limit int64) (int64, error) {
	if size > 0 {
		if err := CheckStreamSize(size, limit); err != nil {
			return 0, err
		}
		limit = size
	}
	take := limit
	if take < math.MaxInt64 {
		take++ // one more than allowed, to see that the reader has more
	}
	n, err := io.Copy(w, io.LimitReader(r, take))
	if err != nil {
		return n, err
	}
	switch {
	case n > limit && size > 0:
		return n, fmt.Errorf("%w: the content is longer than the %d bytes stated", ErrInvalidArgument, size)
	case n > limit:
		return n, CheckStreamSize(n, limit)
	case size > 0 && n < size:
		return n, fmt.Errorf("%w: the content is %d bytes, not the %d stated", ErrInvalidArgument, n, size)
	}
	return n, nil
}

// partTag is the tag the memory and folder drivers give a part: the first 32 hexadecimal digits of
// the SHA-256 of its bytes, in double quotes (contract section 16.1).
func partTag(h hash.Hash) string {
	return `"` + hex.EncodeToString(h.Sum(nil))[:32] + `"`
}

func newPartHash() hash.Hash { return sha256.New() }

// newUploadID returns the id the memory and folder drivers give an upload: 128 random bits in
// hexadecimal.
func newUploadID() (string, error) {
	var rnd [16]byte
	if _, err := crand.Read(rnd[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(rnd[:]), nil
}

// isUploadID reports whether id has the shape newUploadID makes, which is what keeps an id from
// naming a path in the folder driver.
func isUploadID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for i := range len(id) {
		if c := id[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func noUpload(store string, up Upload) error {
	return fmt.Errorf("%w: object store '%s' has no unfinished upload with that id for '%s'", ErrUploadNotFound, store, printable(up.Key))
}

// CheckParts checks the parts of a completion against the stored ones (number to size and tag):
// each asked part is there with that tag, every part but the last is at least [MinPartBytes]. It
// returns the total size. The error wraps [ErrInvalidArgument]. Drivers use it at completion.
func CheckParts(parts []Part, stored func(number int) (size int64, tag string, ok bool)) (int64, error) {
	var total int64
	for i, p := range parts {
		size, tag, ok := stored(p.Number)
		if !ok {
			return 0, fmt.Errorf("%w: part %d was never written", ErrInvalidArgument, p.Number)
		}
		if BareETag(tag) != BareETag(p.ETag) {
			return 0, fmt.Errorf("%w: the tag of part %d does not match the part that is stored", ErrInvalidArgument, p.Number)
		}
		if i < len(parts)-1 && size < MinPartBytes {
			return 0, fmt.Errorf("%w: part %d is %d bytes; every part but the last is at least %d", ErrInvalidArgument, p.Number, size, MinPartBytes)
		}
		total += size
	}
	return total, nil
}

// streamFailure classifies a failure while a stream was stored: a broken rule ([ErrInvalidArgument])
// and an unknown upload as they are, anything else (the reader failed, the disk did) as a store
// failure naming the store and key.
func streamFailure(store, key string, err error) error {
	if errors.Is(err, ErrInvalidArgument) || errors.Is(err, ErrUploadNotFound) {
		return err
	}
	return fmt.Errorf("%w: object store '%s': cannot write '%s': %w", ErrStore, store, key, err)
}
