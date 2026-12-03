// Package protect is data protection (data-protection contract): field-level encryption with a key
// per client, a value type that cannot be printed, logged or serialised, a keyed hash for equality
// search, and erasure by destroying a client's key.
//
// A protected field is declared in code and given to the module; the client's key is a per-client
// secret, read through the secrets module, so the framework holds no key service of its own:
//
//	var IdentityNumber = protect.NewField("customer.identity-number", protect.Normalise(strings.TrimSpace))
//
//	pd := protect.Declare(app, IdentityNumber)                          // in main
//	p, err := protect.Build(ctx, b, pd, resolver, protect.WithLock(lk)) // in build
//
//	sealed, err := p.Seal(ctx, cx, IdentityNumber, protect.NewValue(number)) // a text column
//	index, err := p.Index(ctx, cx, IdentityNumber, protect.NewValue(number)) // an indexed column beside it
//
//	opening, err := p.Open(ctx, cx, IdentityNumber, sealed)
//	switch o := opening.(type) {
//	case protect.Opened:
//		number := o.Value.Reveal() // after the permission check, and nowhere near a log line
//	case protect.Erased:
//		// the client's key is gone: show the value as erased
//	}
//
// The stored form is fixed and shared with the Java framework (conformance/protect): the client's
// secret holds a key ring "<kid>:<base64url of 32 bytes>[,...]", the current key first; a key per
// field is derived from a ring key with HKDF-SHA-256; a value is sealed with AES-256-GCM under the
// field key of the current ring key, with the client and the field's label as associated data, and
// written "fwp1.<kid>.<base64url of nonce, ciphertext and tag>". The client always comes from the
// caller's fw.Context, never from the stored text, so a sealed text copied to another client's row
// or to another field does not open.
//
// What a caller must handle: a write for a client without a key creates one when the secret store
// can be written to and otherwise fails with [ErrNoKey]; a client whose key was destroyed
// ([Protector.Destroy]) cannot be written to ([ErrErased]) and reads as [Erased], an expected
// outcome and not an error; a secret store that cannot be read is [ErrUnavailable], and nothing is
// ever stored or returned in plaintext instead; a stored text that is not a sealed text of this
// field and client is [ErrMalformed].
//
// Out of scope, as the contract says: a compromised application process (it holds keys in memory
// while it works), wiping values from memory, search beyond equality, and files in object stores.
package protect
