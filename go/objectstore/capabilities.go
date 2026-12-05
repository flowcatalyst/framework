package objectstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"
)

// The capabilities beside the whole-value operations (object-stores contract sections 10 to 16):
// signed URLs, streaming, listing and multipart uploads. Each is an optional part of the driver
// contract ([Presigner], [Streamer], [Lister], [Multiparter]); the framework's three drivers
// implement all four. Applications call the package functions ([ReadURL], [Open], [List],
// [StartUpload] and the rest), which check the arguments and answer an error wrapping
// [ErrUnsupported] for a store whose driver lacks the capability.

// ErrUnsupported is returned (wrapped, naming the store) when a store's driver cannot do what was
// asked: a driver without the capability, or the memory or folder driver asked for a signed URL
// when object-stores.signed-urls.public-base-url is not set.
var ErrUnsupported = errors.New("not supported by this object store")

// ErrUploadNotFound is returned (wrapped) when a multipart upload does not exist: never started,
// already completed, or aborted.
var ErrUploadNotFound = errors.New("no such multipart upload")

// Limits of the capabilities (contract section 11).
const (
	// DefaultMaxStreamBytes is the largest value a streamed write, a write URL or a multipart
	// upload may store on the folder and s3 drivers unless told otherwise: 5 GiB.
	DefaultMaxStreamBytes int64 = 5 << 30
	// DefaultURLExpiry is how long a signed URL works when no expiry is given.
	DefaultURLExpiry = 15 * time.Minute
	// MinURLExpiry is the shortest expiry of a signed URL.
	MinURLExpiry = time.Second
	// MaxURLExpiry is the longest expiry of a signed URL (the most S3's signature allows).
	MaxURLExpiry = 7 * 24 * time.Hour
	// MinPartBytes is the least size of every part of a multipart upload except the last: 5 MiB.
	MinPartBytes int64 = 5 << 20
	// MaxParts is the highest part number.
	MaxParts = 10_000
	// MaxListLimit is the most entries one page of a listing holds, and the default.
	MaxListLimit = 1000
	// MaxDownloadNameLength is the longest download name, in characters.
	MaxDownloadNameLength = 255
	// MaxUploadIDLength is the longest upload id, in characters.
	MaxUploadIDLength = 1024
)

// SignedURL is a URL that gives whoever holds it one kind of access to one key until it expires.
// It is a credential: hand it to the client it is for and nowhere else. Printed or logged as a
// whole it shows "[signed url]"; the URL field is the text to send.
type SignedURL struct {
	// Method is the HTTP method the URL accepts: GET or PUT.
	Method string
	// URL is the absolute URL.
	URL string
	// Headers are the headers the client must send with exactly these values (Content-Type for a
	// write). A write's body must also be exactly the signed number of bytes.
	Headers map[string]string
	// ExpiresAt is when the URL stops working.
	ExpiresAt time.Time
}

const redactedURL = "[signed url]"

// Format prints the redaction for every verb, so a SignedURL never reaches a log by accident.
func (u SignedURL) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, redactedURL) }

// LogValue is the redaction, with the method and the expiry.
func (u SignedURL) LogValue() slog.Value {
	return slog.GroupValue(slog.String("method", u.Method), slog.String("url", redactedURL), slog.Time("expires_at", u.ExpiresAt))
}

// ReadURLOptions are the options of [ReadURL]. The zero value is a URL that works for
// [DefaultURLExpiry].
type ReadURLOptions struct {
	// Expires is how long the URL works: [MinURLExpiry] to [MaxURLExpiry]; zero means
	// [DefaultURLExpiry].
	Expires time.Duration
	// DownloadAs, when not empty, makes the answer a download with this file name
	// (Content-Disposition: attachment). It is held to a key segment's characters
	// ([CheckDownloadName]).
	DownloadAs string
}

// WriteURLOptions are the options of [WriteURL].
type WriteURLOptions struct {
	// ContentType is the content type the value is stored with, which the client must send
	// exactly; "" means [DefaultContentType].
	ContentType string
	// Size is the exact number of bytes the client will send: at least 1, at most the store's
	// stream limit. The URL accepts no other length.
	Size int64
	// Expires is how long the URL works; zero means [DefaultURLExpiry].
	Expires time.Duration
}

// Stream is a stored value opened for reading ([Open]). Close Body when done.
type Stream struct {
	// Body yields the value's bytes.
	Body io.ReadCloser
	// Size is the value's size in bytes (-1 from an S3-compatible service that does not send a
	// Content-Length; S3 always does).
	Size int64
	// ContentType is its content type as stored.
	ContentType string
}

// WriteOptions are the options of [Write].
type WriteOptions struct {
	// ContentType is the content type to store; "" means [DefaultContentType].
	ContentType string
	// Size is the exact number of bytes the reader yields when that is known: a reader that yields
	// more or fewer is refused and nothing is stored. Zero means not known: the reader is read to
	// its end.
	Size int64
}

// ListOptions are the options of [List]. The zero value lists every key from the start.
type ListOptions struct {
	// Prefix limits the listing to keys that start with it: "" (every key), or a key optionally
	// followed by one '/'. It is a prefix of the text: end it with '/' to list one "folder".
	Prefix string
	// After limits the listing to keys greater than it: "" or a key. Pass a page's Next.
	After string
	// Limit is the most entries wanted: 1 to [MaxListLimit]; zero means [MaxListLimit].
	Limit int
}

// Page is one page of a listing.
type Page struct {
	// Entries are the values, in ascending order of the key's bytes.
	Entries []Entry
	// Next is the After of the next page, "" when the listing is complete.
	Next string
}

// Entry is one value of a listing.
type Entry struct {
	// Key is the value's key.
	Key string
	// Size is its size in bytes.
	Size int64
}

// Upload names a multipart upload in progress ([StartUpload]). It is plain data: an application
// keeps it between requests, or hands the ID to its client and takes it back.
type Upload struct {
	// Key is the key the value will have.
	Key string
	// ID is the upload's id, opaque text made by the driver.
	ID string
}

// UploadOptions are the options of [StartUpload].
type UploadOptions struct {
	// ContentType is the content type the value is stored with; "" means [DefaultContentType].
	ContentType string
}

// PartURLOptions are the options of [PartURL].
type PartURLOptions struct {
	// Size is the exact number of bytes of the part: at least 1.
	Size int64
	// Expires is how long the URL works; zero means [DefaultURLExpiry].
	Expires time.Duration
}

// Part is a stored part of a multipart upload: what [CompleteUpload] is given for each.
type Part struct {
	// Number is the part's number, 1 to [MaxParts].
	Number int
	// ETag is the part's tag: the ETag header of the answer to the part's PUT, or what [WritePart]
	// returned. With or without its double quotes.
	ETag string
}

// Presigner is the driver contract of signed URLs. Drivers are given a key, a content type and an
// expiry that passed the checks, with the expiry never zero.
type Presigner interface {
	// PresignRead returns a URL that answers GET with the value until it expires.
	PresignRead(ctx context.Context, key string, o ReadURLOptions) (SignedURL, error)
	// PresignWrite returns a URL that accepts a PUT of exactly o.Size bytes of o.ContentType.
	PresignWrite(ctx context.Context, key string, o WriteURLOptions) (SignedURL, error)
}

// Streamer is the driver contract of streamed reads and writes.
type Streamer interface {
	// OpenStream opens the value; false (with a nil error) when there is none.
	OpenStream(ctx context.Context, key string) (Stream, bool, error)
	// WriteStream stores what r yields, replacing any earlier value atomically for readers. It
	// enforces o.Size when it is not zero and the store's stream limit always, storing nothing
	// when either is broken (an error wrapping [ErrInvalidArgument]).
	WriteStream(ctx context.Context, key string, r io.Reader, o WriteOptions) error
}

// Lister is the driver contract of listing.
type Lister interface {
	// ListPage returns the keys that start with o.Prefix and are greater than o.After, ascending,
	// at most o.Limit (never zero here).
	ListPage(ctx context.Context, o ListOptions) (Page, error)
}

// Multiparter is the driver contract of multipart uploads (contract section 16).
type Multiparter interface {
	// StartUpload begins an upload to key.
	StartUpload(ctx context.Context, key string, o UploadOptions) (Upload, error)
	// PresignPart returns a URL that accepts a PUT of exactly o.Size bytes as the part.
	PresignPart(ctx context.Context, up Upload, part int, o PartURLOptions) (SignedURL, error)
	// WritePart stores exactly size bytes of r as the part and returns its tag.
	WritePart(ctx context.Context, up Upload, part int, r io.Reader, size int64) (Part, error)
	// CompleteUpload makes the parts (ascending, checked by the caller) the value and returns its
	// size. A total over the stream limit is refused and the upload aborted.
	CompleteUpload(ctx context.Context, up Upload, parts []Part) (int64, error)
	// AbortUpload discards the upload; an unknown upload is not an error.
	AbortUpload(ctx context.Context, up Upload) error
	// AbortUploadsBefore aborts every unfinished upload started before the moment and returns how
	// many.
	AbortUploadsBefore(ctx context.Context, before time.Time) (int, error)
	// CleansUploads reports whether the module's clean-up loop should abort this store's abandoned
	// uploads.
	CleansUploads() bool
}

func unsupported(s Store, what string) error {
	if s == nil {
		return fmt.Errorf("%w: no object store was given", ErrInvalidArgument)
	}
	return fmt.Errorf("%w: object store '%s' cannot %s", ErrUnsupported, s.Name(), what)
}

func storeNameOf(s Store) string {
	if s == nil {
		return ""
	}
	return s.Name()
}

// ReadURL returns a signed URL that answers GET with the value of key until it expires. (The
// application's signed routes also answer HEAD; S3 signs the method, so its URL does not.) It does
// not check that the value exists: the URL answers 404 when it does not. The caller has already
// decided that whoever gets the URL may read the value.
func ReadURL(ctx context.Context, s Store, key string, o ReadURLOptions) (SignedURL, error) {
	inner, obs := unwrapStore(s)
	p, ok := inner.(Presigner)
	if !ok {
		return SignedURL{}, unsupported(s, "sign URLs")
	}
	if err := CheckKey(key); err != nil {
		return SignedURL{}, err
	}
	if err := CheckDownloadName(o.DownloadAs); err != nil {
		return SignedURL{}, err
	}
	var err error
	if o.Expires, err = checkExpiry(o.Expires); err != nil {
		return SignedURL{}, err
	}
	var out SignedURL
	err = observeOp(ctx, storeNameOf(inner), "presign_read", obs, func(ctx context.Context) error {
		var err error
		out, err = p.PresignRead(ctx, key, o)
		return err
	})
	return out, err
}

// WriteURL returns a signed URL that accepts one shape of PUT until it expires: this key, exactly
// o.Size bytes, sent with the Content-Type in the result's Headers. The upload replaces any earlier
// value. The caller has already decided that whoever gets the URL may write the value, and how
// large it may be.
func WriteURL(ctx context.Context, s Store, key string, o WriteURLOptions) (SignedURL, error) {
	inner, obs := unwrapStore(s)
	p, ok := inner.(Presigner)
	if !ok {
		return SignedURL{}, unsupported(s, "sign URLs")
	}
	if err := CheckKey(key); err != nil {
		return SignedURL{}, err
	}
	if err := CheckContentType(o.ContentType); err != nil {
		return SignedURL{}, err
	}
	if o.Size < 1 {
		return SignedURL{}, fmt.Errorf("%w: a write URL states the exact size, at least 1 byte, was %d", ErrInvalidArgument, o.Size)
	}
	var err error
	if o.Expires, err = checkExpiry(o.Expires); err != nil {
		return SignedURL{}, err
	}
	o.ContentType = ContentTypeOrDefault(o.ContentType)
	var out SignedURL
	err = observeOp(ctx, storeNameOf(inner), "presign_write", obs, func(ctx context.Context) error {
		var err error
		out, err = p.PresignWrite(ctx, key, o)
		return err
	})
	return out, err
}

// Open opens the value of key for reading, whatever its size: false (with a nil error) when there
// is none. Close the Stream's Body.
func Open(ctx context.Context, s Store, key string) (Stream, bool, error) {
	inner, obs := unwrapStore(s)
	st, ok := inner.(Streamer)
	if !ok {
		return Stream{}, false, unsupported(s, "stream values")
	}
	if err := CheckKey(key); err != nil {
		return Stream{}, false, err
	}
	var (
		stream Stream
		found  bool
	)
	err := observeOp(ctx, storeNameOf(inner), "open_stream", obs, func(ctx context.Context) error {
		var err error
		stream, found, err = st.OpenStream(ctx, key)
		return err
	})
	return stream, found, err
}

// Write stores what r yields under key, replacing any earlier value completely and atomically for
// readers, without holding the value in memory (the s3 driver holds one part of it). A value over
// the store's stream limit, or a reader that does not yield exactly o.Size bytes when that is
// given, is an error wrapping [ErrInvalidArgument] and nothing is stored.
func Write(ctx context.Context, s Store, key string, r io.Reader, o WriteOptions) error {
	inner, obs := unwrapStore(s)
	st, ok := inner.(Streamer)
	if !ok {
		return unsupported(s, "stream values")
	}
	if err := CheckKey(key); err != nil {
		return err
	}
	if err := CheckContentType(o.ContentType); err != nil {
		return err
	}
	if o.Size < 0 {
		return fmt.Errorf("%w: a size is not negative, was %d", ErrInvalidArgument, o.Size)
	}
	if r == nil {
		return fmt.Errorf("%w: no reader", ErrInvalidArgument)
	}
	return observeOp(ctx, storeNameOf(inner), "write_stream", obs, func(ctx context.Context) error {
		return st.WriteStream(ctx, key, r, o)
	})
}

// List returns one page of the store's keys that start with o.Prefix and are greater than o.After,
// in ascending order. Pass the page's Next as After to read on; an empty Next ends the listing.
func List(ctx context.Context, s Store, o ListOptions) (Page, error) {
	inner, obs := unwrapStore(s)
	l, ok := inner.(Lister)
	if !ok {
		return Page{}, unsupported(s, "list keys")
	}
	if err := CheckPrefix(o.Prefix); err != nil {
		return Page{}, err
	}
	if o.After != "" {
		if err := CheckKey(o.After); err != nil {
			return Page{}, fmt.Errorf("after: %w", err)
		}
	}
	switch {
	case o.Limit == 0:
		o.Limit = MaxListLimit
	case o.Limit < 1 || o.Limit > MaxListLimit:
		return Page{}, fmt.Errorf("%w: a listing's limit is 1 to %d, was %d", ErrInvalidArgument, MaxListLimit, o.Limit)
	}
	var out Page
	err := observeOp(ctx, storeNameOf(inner), "list", obs, func(ctx context.Context) error {
		var err error
		out, err = l.ListPage(ctx, o)
		return err
	})
	return out, err
}

// StartUpload begins a multipart upload to key. Nothing is readable under key until
// [CompleteUpload]; an earlier value stays until then.
func StartUpload(ctx context.Context, s Store, key string, o UploadOptions) (Upload, error) {
	inner, obs := unwrapStore(s)
	m, ok := inner.(Multiparter)
	if !ok {
		return Upload{}, unsupported(s, "take multipart uploads")
	}
	if err := CheckKey(key); err != nil {
		return Upload{}, err
	}
	if err := CheckContentType(o.ContentType); err != nil {
		return Upload{}, err
	}
	o.ContentType = ContentTypeOrDefault(o.ContentType)
	var out Upload
	err := observeOp(ctx, storeNameOf(inner), "start_upload", obs, func(ctx context.Context) error {
		var err error
		out, err = m.StartUpload(ctx, key, o)
		return err
	})
	return out, err
}

// PartURL returns a signed URL that accepts a PUT of exactly o.Size bytes as one part of the
// upload. The answer to that PUT carries the part's tag in its ETag header, which the client
// reports for [CompleteUpload].
func PartURL(ctx context.Context, s Store, up Upload, part int, o PartURLOptions) (SignedURL, error) {
	inner, obs := unwrapStore(s)
	m, ok := inner.(Multiparter)
	if !ok {
		return SignedURL{}, unsupported(s, "take multipart uploads")
	}
	if err := checkPart(up, part, o.Size); err != nil {
		return SignedURL{}, err
	}
	var err error
	if o.Expires, err = checkExpiry(o.Expires); err != nil {
		return SignedURL{}, err
	}
	var out SignedURL
	err = observeOp(ctx, storeNameOf(inner), "presign_part", obs, func(ctx context.Context) error {
		var err error
		out, err = m.PresignPart(ctx, up, part, o)
		return err
	})
	return out, err
}

// WritePart stores exactly size bytes of r as one part of the upload and returns it with its tag,
// for an application that sends a part itself. The s3 driver holds the part in memory unless r can
// seek (an *os.File, a *bytes.Reader).
func WritePart(ctx context.Context, s Store, up Upload, part int, r io.Reader, size int64) (Part, error) {
	inner, obs := unwrapStore(s)
	m, ok := inner.(Multiparter)
	if !ok {
		return Part{}, unsupported(s, "take multipart uploads")
	}
	if err := checkPart(up, part, size); err != nil {
		return Part{}, err
	}
	if r == nil {
		return Part{}, fmt.Errorf("%w: no reader", ErrInvalidArgument)
	}
	var out Part
	err := observeOp(ctx, storeNameOf(inner), "write_part", obs, func(ctx context.Context) error {
		var err error
		out, err = m.WritePart(ctx, up, part, r, size)
		return err
	})
	return out, err
}

// CompleteUpload makes the parts the value of the upload's key, atomically for readers, and returns
// the value's size. parts lists every part in ascending order of number, each with its tag. A tag
// that does not match, a missing part, or a part other than the last under [MinPartBytes] is an
// error wrapping [ErrInvalidArgument] and the upload stays open; a total over the store's stream
// limit is the same error and the upload is aborted. An unknown upload wraps [ErrUploadNotFound].
func CompleteUpload(ctx context.Context, s Store, up Upload, parts []Part) (int64, error) {
	inner, obs := unwrapStore(s)
	m, ok := inner.(Multiparter)
	if !ok {
		return 0, unsupported(s, "take multipart uploads")
	}
	if err := checkUpload(up); err != nil {
		return 0, err
	}
	if len(parts) == 0 {
		return 0, fmt.Errorf("%w: an upload is completed with at least one part", ErrInvalidArgument)
	}
	last := 0
	for _, p := range parts {
		if p.Number < 1 || p.Number > MaxParts {
			return 0, fmt.Errorf("%w: a part number is 1 to %d, was %d", ErrInvalidArgument, MaxParts, p.Number)
		}
		if p.Number <= last {
			return 0, fmt.Errorf("%w: parts are given in ascending order of number, each once (part %d after part %d)", ErrInvalidArgument, p.Number, last)
		}
		if BareETag(p.ETag) == "" {
			return 0, fmt.Errorf("%w: part %d has no tag", ErrInvalidArgument, p.Number)
		}
		last = p.Number
	}
	var size int64
	err := observeOp(ctx, storeNameOf(inner), "complete_upload", obs, func(ctx context.Context) error {
		var err error
		size, err = m.CompleteUpload(ctx, up, parts)
		return err
	})
	return size, err
}

// AbortUpload discards the upload and its parts. Aborting an upload that does not exist is not an
// error.
func AbortUpload(ctx context.Context, s Store, up Upload) error {
	inner, obs := unwrapStore(s)
	m, ok := inner.(Multiparter)
	if !ok {
		return unsupported(s, "take multipart uploads")
	}
	if err := checkUpload(up); err != nil {
		return err
	}
	return observeOp(ctx, storeNameOf(inner), "abort_upload", obs, func(ctx context.Context) error {
		return m.AbortUpload(ctx, up)
	})
}

// AbortUploadsBefore aborts every unfinished upload of the store that was started before the
// moment, and returns how many. The module's clean-up loop calls it; an application needs it only
// for a clean-up of its own.
func AbortUploadsBefore(ctx context.Context, s Store, before time.Time) (int, error) {
	inner, obs := unwrapStore(s)
	m, ok := inner.(Multiparter)
	if !ok {
		return 0, unsupported(s, "take multipart uploads")
	}
	var n int
	err := observeOp(ctx, storeNameOf(inner), "abort_uploads_before", obs, func(ctx context.Context) error {
		var err error
		n, err = m.AbortUploadsBefore(ctx, before)
		return err
	})
	return n, err
}

// checkExpiry returns the expiry to sign: the default for zero, else d when it is in range.
func checkExpiry(d time.Duration) (time.Duration, error) {
	if d == 0 {
		return DefaultURLExpiry, nil
	}
	if d < MinURLExpiry || d > MaxURLExpiry {
		return 0, fmt.Errorf("%w: a signed URL expires after %s to %s, was %s", ErrInvalidArgument, MinURLExpiry, MaxURLExpiry, d)
	}
	return d, nil
}

// CheckDownloadName checks a download name: "" (none), or one key segment (letters, digits, '.',
// '-' and '_', starting with a letter or digit) of at most [MaxDownloadNameLength] characters, so
// that it needs no escaping in a header or a URL. The error wraps [ErrInvalidArgument].
func CheckDownloadName(name string) error {
	if name == "" {
		return nil
	}
	if len(name) > MaxDownloadNameLength || strings.Contains(name, "/") || CheckKey(name) != nil {
		return fmt.Errorf("%w: a download name is letters, digits, '.', '-' and '_', starting with a letter or digit, at most %d characters: '%s'",
			ErrInvalidArgument, MaxDownloadNameLength, printable(name))
	}
	return nil
}

// CheckPrefix checks a listing prefix: "" (every key), or a key optionally followed by one '/'.
// The error wraps [ErrInvalidArgument].
func CheckPrefix(prefix string) error {
	if prefix == "" {
		return nil
	}
	if err := CheckKey(strings.TrimSuffix(prefix, "/")); err != nil {
		return fmt.Errorf("%w: a listing prefix is empty, or a key optionally followed by '/': '%s'", ErrInvalidArgument, printable(prefix))
	}
	return nil
}

// checkUpload checks an upload's key and the shape of its id (printable ASCII without spaces).
func checkUpload(up Upload) error {
	if err := CheckKey(up.Key); err != nil {
		return err
	}
	if up.ID == "" || len(up.ID) > MaxUploadIDLength {
		return fmt.Errorf("%w: an upload id is 1 to %d characters", ErrInvalidArgument, MaxUploadIDLength)
	}
	for i := 0; i < len(up.ID); i++ {
		if up.ID[i] <= 0x20 || up.ID[i] > 0x7e {
			return fmt.Errorf("%w: an upload id is printable ASCII without spaces", ErrInvalidArgument)
		}
	}
	return nil
}

func checkPart(up Upload, part int, size int64) error {
	if err := checkUpload(up); err != nil {
		return err
	}
	if part < 1 || part > MaxParts {
		return fmt.Errorf("%w: a part number is 1 to %d, was %d", ErrInvalidArgument, MaxParts, part)
	}
	if size < 1 {
		return fmt.Errorf("%w: a part states its exact size, at least 1 byte, was %d", ErrInvalidArgument, size)
	}
	return nil
}

// BareETag returns a part's tag without surrounding white space and double quotes, the form
// drivers compare.
func BareETag(tag string) string {
	return strings.Trim(strings.TrimSpace(tag), `"`)
}

// CheckStreamSize returns an error wrapping [ErrInvalidArgument] when n bytes are over a store's
// stream limit. Drivers use it before and while storing.
func CheckStreamSize(n, maxStreamBytes int64) error {
	if n > maxStreamBytes {
		return fmt.Errorf("%w: content is %d bytes, over the store's stream limit of %d", ErrInvalidArgument, n, maxStreamBytes)
	}
	return nil
}
