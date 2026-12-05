---
name: flowcatalyst-protected-field
description: Use when storing personal data in an application built on the FlowCatalyst framework (Go `protect`, Java `framework-core` `Protector`), which means encrypting a field such as a name, an address, contact details or an identity or account number with a key per client, finding a row by a protected value, showing the value after a permission check, or erasing a client's data. Covers what to protect and what to leave plain, sealing and opening, equality search, every failure, erasure, and what must never be done with a plaintext or the key.
---

# Protecting a field

A **protected field** is stored as ciphertext that only its client's key opens. While the program
holds the plaintext it holds it in `protect.Value` (Java `ProtectedValue`), which cannot be
printed, logged or encoded as JSON. Destroying a client's key makes every protected value of that client unreadable in the
database, in every replica and in every backup, without touching a row.

Go `protect` and Java `framework-core` (`Protector`) share the stored form: either opens what the
other sealed. Go names are used below; the Java names are under "In Java".

Full page: <https://docs.flowcatalyst.tech/framework/core/data-protection/>.
The key is a per-client secret: <https://docs.flowcatalyst.tech/framework/core/secrets/>.

## Protect it or not

| The field | Do |
|---|---|
| Identifies a person, or harms them if disclosed, and is only stored and shown: a name, an address, contact details, an identity or account number, free text about a person | protect it |
| Is also looked up by its exact value ("the customer with this identity number") | protect it, and store an index value beside it (see the rules) |
| Is filtered by range, sorted, joined on or aggregated | a plain indexed column: ciphertext cannot be compared or ordered |
| An id, a status, an amount, a timestamp | plain: queries run on them |
| A credential of a client's system (a password, an API key) | the secrets module, not this: only a reference to it is stored |

Protecting a field does not replace the permission check: anyone the application opens the value for
sees it.

## Before you start

1. Find `protect.Declare` and `protect.Build` in the application. A new field is one more argument
   of `Declare`. If the module is not wired yet, the set-up is on the page: `Build` takes the
   secrets resolver that holds the clients' keys, and `protect.WithLock`.
2. Choose the label: lower-case words joined by dots (`customer.identity-number`), at most 100
   characters, unique in the application. Renaming the column later does not rename the field.
3. Add a text column for the sealed text. It is longer than the value: allow the value plus 28
   bytes, and a third more for the encoding. A searched field gets a second, indexed text column.
4. For a searched field decide what counts as equal (trimmed, lower-cased) and give it as
   `protect.Normalise`.

Fields are package-level values, declared once. From the framework's tests:

```go
var (
	IdentityNumber = protect.NewField("customer.identity-number", protect.Normalise(strings.TrimSpace))
	Email          = protect.NewField("customer.email", protect.Normalise(func(v string) string {
		return strings.ToLower(strings.TrimSpace(v))
	}))
	Name = protect.NewField("customer.name")
)
```

Seal where you write the row, open where you read it (`r.p` is the `*protect.Protector`):

```go
sealed, err := r.p.Seal(t.Context(), cx, IdentityNumber, protect.NewValue(number))
if err != nil {
	t.Fatal(err)
}
opening, err := r.p.Open(t.Context(), cx, IdentityNumber, sealed)
if err != nil {
	t.Fatal(err)
}
switch o := opening.(type) {
case protect.Opened:
	if o.Value.Reveal() != number {
		t.Fatal("another value came back")
	}
case protect.Erased:
	t.Fatal("erased")
}
```

## Handling each outcome

| Outcome | Means | Do |
|---|---|---|
| `protect.Opened` from `Open` | the value | use `o.Value`; call `Reveal` only after the permission check |
| `protect.Erased` from `Open` | the client's key was destroyed, or is not there | show the field as erased: an expected outcome, not an error and not a `500` |
| `protect.ErrErased` from a write | the client's key was destroyed | refuse the write |
| `protect.ErrNoKey` from a write | the client has no key and the secret store cannot be written to | store nothing; an operator provisions the key |
| `protect.ErrUnavailable` | the key could not be read or created now | answer `503` or retry; store nothing |
| `protect.ErrMalformed` from `Open` | not a sealed text of this field and client | a defect or tampering: treat it as one |

Test the errors with `errors.Is`.

## Rules

- **Never change a label, a `Normalise` function or `protect.KeyRef` once data exists.** The label
  is bound into every sealed text and the function decides every index value: old rows stop opening
  or stop matching.
- **Store what `Seal` returns, and hold a plaintext only in `protect.Value`.** A request's string is
  wrapped with `protect.NewValue` at once; a struct that holds a `Value` then cannot leak it.
- **`Reveal` is called after the permission check, into a response's plain string, and nowhere
  else.** Never into a log line, a span, an error text, an event, an audit row or a metric label:
  the type cannot follow the string once it is out.
- **When sealing fails, store nothing.** Never the plaintext instead: one fallback undoes the
  module.
- **The client is always the `Context`'s.** Use one form of the client id (the platform's `clt_...`
  id or the identifier, not both) wherever protected data is touched: the id is bound into every
  sealed text, and a value sealed under one form does not open under the other.
- **Search by equality only.** Store `Index` in an indexed column of its own and match the column
  against `SearchValues` with `= ANY`: it returns one value per key the client has, so rows indexed
  before a rotation are still found. Never search by the sealed text: sealing a value twice gives
  two texts.
- **Do not index a field with few possible values** (a gender, a yes or no). Equal values have equal
  index values within a client, so the column shows how often each occurs.
- **An event or an audit row carries the sealed text or nothing.** A plaintext that left the
  database is outside erasure.
- **Another application reads a value through the owner's API, by the record's id.** Never hand out
  the key, and never build an endpoint that opens any sealed text it is given: the permission check
  must be the owner's, on a record it knows.
- **Never write, overwrite or delete the `data-key` secret from application code**, and do not use
  `secrets.Resolver.Put` for anything else. The module creates a key on the first protected write
  and `Destroy` replaces it with a marker; an overwritten key makes its data unreadable for good.
  Removing a marker and rotating a key ring are an operator's acts.
- **Build with `protect.WithLock` over a lock store every replica shares** (`dblock` or
  `redislock`), never the memory lock outside tests: two replicas could each create a key and one
  would overwrite the other's. The memory secret store (`secrets.Memory`) is refused unless
  `APP_ENV` is `local` or `test`.
- **Erasure has an order.** Export what must be kept, wait as long as the application promised
  (until then the erasure can still be called off), call `Destroy` as the first step of the purge,
  then delete the rows and their index values. Record both `At` and `CompleteAfter` from the result,
  and tell the client the second.
- **Re-seal rows before a key is removed from a ring** (`NeedsReseal`, then `Open`, `Seal` and
  `Index`): what is still sealed under a removed key reads as erased. A key stays in the ring while
  events sealed under it must stay readable.
- **Do not add another crypto library, a key service, a KMS driver or a key per record.**

## In Java

`Protector.declare(app)` beside `SecretResolver.declare(app)` and `Locks.declare(app)`, then
`Protector.builder(boot, secrets).fields(...).locks(lockStore).build()` builds `Protector`. Fields
are `static final` (`ProtectedField.of(label, String::strip)`); calls are `seal`, `open`, `index`,
`searchValues`, `needsReseal`, `destroy`, with the `Context` first. `open` returns `Opening.Opened`
or `Opening.Erased`; the failures are one `ProtectException` whose `kind()` is `NO_KEY`, `ERASED`,
`UNAVAILABLE`, `MALFORMED` or `READ_ONLY`. Tests use `SecretStores.memory(new MemorySecretStore())`.

## When you are done

- The tests build the module over the memory secret and lock stores, with `APP_ENV` set to `test`.
- A test shows a record of a client whose key was destroyed as erased, not as an error.
- A test finds a row by a value written with other spacing or capitals, where the field is searched.
- Every call of `Reveal` in the change sits after a permission check and fills a response.
- No log line, span, event or audit row in the change carries a revealed value.
- The migration adds the text column, and the indexed column for a searched field.
