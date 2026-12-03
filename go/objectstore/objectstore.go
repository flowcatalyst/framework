// Package objectstore keeps named byte values by key (object-stores contract). A [Store] puts, gets
// and deletes whole values, the same on every driver. Beside that, for values that should not pass
// through the application or do not fit in memory (contract sections 10 to 16): signed URLs
// ([ReadURL], [WriteURL]), streaming ([Open], [Write]), listing ([List]) and multipart uploads
// ([StartUpload], [PartURL], [CompleteUpload]). The drivers are the memory driver and the folder
// driver here and the S3 driver in objectstore/s3store (compiled only when imported); the signed
// URLs of the first two are routes of the application, in objectstore/objectroutes. Stores are
// named in code and built by [Build], like lock stores.
//
//	d := objectstore.Declare(app)                                     // in main
//	all, err := objectstore.Build(ctx, b, d,                          // in build
//		objectstore.WithStore("archive", s3store.Bucket("acme-archive", s3store.Prefix("ingest/sets"))),
//		objectstore.WithStore("scratch", objectstore.Folder("/var/tmp/archive")), // local and test only
//		objectstore.DefaultStore("archive"))
//	archive, _ := all.Default()
//	err = archive.Put(ctx, "sets/2026-10-21/apply-1.json", data)
package objectstore

import (
	"context"
	"errors"
	"fmt"
	"mime"
)

// MaxKeyLength is the longest key, in characters.
const MaxKeyLength = 512

// DefaultMaxBytes is the largest value a store accepts unless told otherwise: 64 MiB.
const DefaultMaxBytes = 64 * 1024 * 1024

// ErrInvalidArgument is returned (wrapped) for a key that is not allowed and for a value over the
// store's limit; nothing is stored.
var ErrInvalidArgument = errors.New("invalid object store argument")

// ErrStore wraps every input/output or service failure of a store, and a stored value found over
// the limit. The message names the store and key. The framework does not retry.
var ErrStore = errors.New("object store failure")

// Store is the driver contract: three operations on keys that [CheckKey] accepts, and the forms of
// put and get that carry the value's content type. Safe for
// concurrent use. Returned and stored slices are copies.
type Store interface {
	// Name returns the name the store was given in [WithStore].
	Name() string
	// Put stores content under key, replacing any earlier value completely and atomically for
	// readers (the old value or the new one, never a mixture). Empty content is a value.
	Put(ctx context.Context, key string, content []byte) error
	// Get returns the value, and false (with a nil error) when there is none.
	Get(ctx context.Context, key string) ([]byte, bool, error)
	// Delete removes the value; removing an absent value is not an error.
	Delete(ctx context.Context, key string) error
	// PutObject stores a value with its content type (a media type such as "image/jpeg", parameters
	// allowed; "" stores [DefaultContentType]), replacing any earlier value and type. A type that
	// [CheckContentType] refuses is an error wrapping [ErrInvalidArgument], and nothing is stored.
	// Put is PutObject with no type.
	PutObject(ctx context.Context, key string, o Object) error
	// GetObject returns the value with its content type, exactly as stored ([DefaultContentType] for
	// a value stored without one), and false (with a nil error and the zero Object) when there is
	// none.
	GetObject(ctx context.Context, key string) (Object, bool, error)
}

// Object is a stored value with its content type.
type Object struct {
	// Content is the value's bytes.
	Content []byte
	// ContentType is its media type; on a put, "" means [DefaultContentType].
	ContentType string
}

// DefaultContentType is the content type of a value stored without one.
const DefaultContentType = "application/octet-stream"

// MaxContentTypeLength is the longest content type, in characters.
const MaxContentTypeLength = 255

// CheckContentType checks a content type: "" (the default), or a media type that mime.ParseMediaType
// accepts, of printable ASCII, at most [MaxContentTypeLength] characters. The error wraps
// [ErrInvalidArgument]. Drivers use it before storing.
func CheckContentType(ct string) error {
	if ct == "" {
		return nil
	}
	if len(ct) > MaxContentTypeLength {
		return fmt.Errorf("%w: a content type is at most %d characters, was %d", ErrInvalidArgument, MaxContentTypeLength, len(ct))
	}
	for i := 0; i < len(ct); i++ {
		if ct[i] < 0x20 || ct[i] > 0x7e {
			return fmt.Errorf("%w: a content type is printable ASCII", ErrInvalidArgument)
		}
	}
	if _, _, err := mime.ParseMediaType(ct); err != nil {
		return fmt.Errorf("%w: '%s' is not a media type", ErrInvalidArgument, ct)
	}
	return nil
}

// ContentTypeOrDefault returns ct, or [DefaultContentType] when it is "". Drivers store what it
// returns.
func ContentTypeOrDefault(ct string) string {
	if ct == "" {
		return DefaultContentType
	}
	return ct
}

// CheckKey checks a key: 1 to [MaxKeyLength] characters, segments separated by a single '/', each
// segment starting with a letter or digit and holding only ASCII letters, digits, '.', '-' and
// '_'. So no leading or trailing slash, no empty segment, and no "." or ".." (which is what keeps
// a key inside a folder store). The error wraps [ErrInvalidArgument].
func CheckKey(key string) error {
	if key == "" || len(key) > MaxKeyLength {
		return fmt.Errorf("%w: key must be 1 to %d characters, was %d", ErrInvalidArgument, MaxKeyLength, len(key))
	}
	start := true // at the start of a segment
	for i := 0; i < len(key); i++ {
		c := key[i]
		alnum := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		switch {
		case c == '/' && !start:
			start = true
		case alnum:
			start = false
		case !start && (c == '.' || c == '-' || c == '_'):
		default:
			return fmt.Errorf("%w: key '%s' has an invalid segment; segments are letters, digits, '.', '-' and '_', starting with a letter or digit, separated by '/'",
				ErrInvalidArgument, printable(key))
		}
	}
	if start {
		return fmt.Errorf("%w: key '%s' ends with '/'", ErrInvalidArgument, printable(key))
	}
	return nil
}

// printable shortens a key for a message and replaces what is not printable ASCII.
func printable(key string) string {
	b := make([]byte, 0, 80)
	for i := 0; i < len(key) && i < 80; i++ {
		c := key[i]
		if c < 32 || c >= 127 {
			c = '?'
		}
		b = append(b, c)
	}
	return string(b)
}

// CheckSize returns an error wrapping [ErrInvalidArgument] when n bytes are over the limit. Drivers
// use it before storing.
func CheckSize(n, maxBytes int) error {
	if n > maxBytes {
		return fmt.Errorf("%w: content is %d bytes, over the store's limit of %d", ErrInvalidArgument, n, maxBytes)
	}
	return nil
}
