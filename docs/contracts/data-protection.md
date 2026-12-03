# Contract: data protection

Status: **written 2026-12-03 for plan item N6. Not approved, not built.** One owner ruling is in
(section 13); the other points this contract decides are listed there for the owner to confirm.
Security-sensitive: read the threat model (section 2) before changing anything here. Go first, then
Java.

An application holds data about people on behalf of its clients: names, addresses, identity numbers,
bank details. Three things are asked of it sooner or later. A copy of the database (a backup, a
dump on a laptop, a replica in the wrong account) must not hand that data to whoever holds the copy.
A value of that kind must not end up in a log line, a trace or an error message. And when a client
leaves, its data must be gone, including from backups nobody can edit.

This contract gives an application four things, and takes the key custody it needs from what
already exists:

1. **Field-level encryption with a key per client.** A protected field is stored as ciphertext that
   only that client's key opens.
2. **A value type that cannot be printed or logged.**
3. **A keyed hash for equality search**, so that "find the customer with this identity number" does
   not need the plaintext in an index.
4. **Erasure by destroying a client's key**, which makes every ciphertext of that client unreadable
   wherever it lies, with an honest statement of when that is complete.

## 1. Who holds the key

**Owner ruling 1 (2026-12-03):** the framework builds no key service. A client's key is a
**per-client secret**, resolved through the per-client secrets the framework already has
([secrets](secrets.md); the `platform` driver of [platform-config](platform-config.md) section 3).
On the platform a per-client secret is either a **reference** to AWS Secrets Manager or Parameter
Store, which the platform resolves each time it hands the secret out, or a **value the platform
stores encrypted**. Both are existing platform features.

| Where the key lies | Protects against | Does not protect against | Use it |
|---|---|---|---|
| A reference to AWS Secrets Manager or Parameter Store | A copy of the application's database; a copy of the platform's database | Someone who holds the platform's AWS role, or the application's service-account credential | Production, and any client with a contractual erasure duty |
| A value the platform stores encrypted | A copy of the application's database | A compromise of the platform (it holds the encrypted key and the means to open it) | The default, and for clients without an AWS secret set up |
| The `env` or `file` secret driver | Nothing beyond the host | | `local` and `test` |

The application's service account already may reveal only its own application's secrets for the
clients it serves, and the platform's allow-list can bind a reference to the application and the
client (`aws-sm://<env>/{app}/{client}/`). Nothing new is needed for confinement.

## 2. Threat model

Assets: the plaintext of protected fields, and each client's key.

| Threat | Mitigation |
|---|---|
| A copy of the application's database or of its backup | Protected fields are ciphertext. The key is never in the application's database, configuration or logs |
| A ciphertext copied from one client's row to another's, or from one field to another (to read it through a field the attacker may see) | The client and the field are bound into every ciphertext as associated data; opening it for another client or field fails |
| A value reaches a log line, a span, an error message or a JSON response by accident | The value type redacts itself in every formatting and logging path and refuses to be serialised; the plaintext is taken out with one named call |
| One client's key opens another client's data | One key per client; the client of every seal and open comes from the caller's `Context`, never from the stored value |
| An index of a hashed field is used to guess values (a dictionary of identity numbers) | The hash is keyed with a key derived from the client's key, so a dictionary must be built per client and needs the key. Equal values still look equal within a client: section 6 says where that is not acceptable |
| A key is used for too many values | A key of its own is derived per field; AES-GCM with a random nonce is limited to 2^32 values per derived key, and section 7's rotation is the remedy long before that |
| Ciphertext is altered | AES-GCM authenticates it; an altered value fails to open and is never returned in part |
| The key store cannot be reached | Seal and open fail as *unavailable*. Nothing is ever stored or returned in plaintext as a fallback |

Out of scope: a compromised application process (it holds keys in memory while it works), the
platform's or AWS's own access control, wiping values from memory, and hiding from a database
administrator which rows changed and when.

## 3. Protected fields

A protected field is **declared in code**: a label `[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)+`, such as
`customer.identity-number`, unique in the application. The label is part of the ciphertext's
binding, so it never changes once data is stored under it; renaming a column does not rename the
field.

What to protect, and what not:

- Protect values that identify or harm a person if disclosed and that the application only stores
  and shows: names, addresses, contact details, identity and account numbers, free text about a
  person.
- Do **not** protect a field the application filters by range, sorts, joins on or aggregates:
  ciphertext cannot do that, and the capability guidance (real indexed columns for query predicates)
  still applies. Equality search works through section 6. Do not protect ids, statuses, amounts and
  timestamps.
- Protecting a field does not replace the permission check that decides who may read it.

## 4. The stored form

Algorithms, fixed for version 1; the standard library of both languages has all of them.

- The client's secret holds a **key ring**: one or more entries `<kid>:<base64url of 32 random
  bytes>`, separated by commas, the current key first. `kid` is `[a-z0-9]{1,16}`. (The form of
  `push.ticket.key`.)
- For each field a **field key** is derived from a ring key with HKDF-SHA-256, with no salt and the
  info `fw-protect/v1/seal/<field label>`; and an **index key** with the info
  `fw-protect/v1/index/<field label>`.
- **Seal:** AES-256-GCM with a random 96-bit nonce under the field key of the current ring key.
  Associated data: `fw-protect/v1`, the client id and the field label, each followed by a zero byte.
- **The sealed text:** `fwp1.<kid>.<base64url, no padding, of nonce, ciphertext and tag>`. It is
  stored in a text column. It is longer than the plaintext by 28 bytes before encoding.
- **Open** reads the `kid`, takes that key from the ring and verifies. A sealed text whose `kid` is
  not in the ring, and any sealed text when the client has no key at all, opens as **erased**
  (section 8), which is an expected outcome and not an error.

The exact bytes are fixed by vectors in `conformance/protect/` (a key ring, a client, a field, a
nonce, a plaintext, the sealed text; and the index values), so that a Go replica opens what a Java
replica sealed.

## 5. The value type

A protected plaintext lives in the program as a value type of its own:

- Formatting it, logging it (as a value or inside a structure) and printing it for debugging give
  a fixed redaction mark. Serialising it to JSON fails, as the framework's `Secret` does: a
  protected value is not sent out by accident.
- The plaintext is taken out with one named call (`reveal`), which is what a reviewer searches for.
  A response type holds a plain string that the handler filled with that call, after the
  permission check.
- Equality compares in constant time.
- It never goes on a span, into an error's text, into an event or an audit row (section 9).

## 6. Equality search

For "find the row with this value" the application stores, beside the sealed text, an **index
value**: HMAC-SHA-256 of the normalised plaintext under the field's index key, written as
`<kid>.<base64url of the 32 bytes>` in an indexed column of its own.

- **Normalising** is the application's, per field, and is part of the field's declaration (trim,
  lower-case an e-mail address, strip spaces from an account number). Change it and existing index
  values no longer match; it is as fixed as the label.
- A search computes the index value under **every key in the ring** and matches any of them, so
  that a search keeps working while a rotation is under way.
- **What it reveals.** Within one client, two rows with the same value have the same index value,
  and anyone who can read the column can count how often a value occurs. That is acceptable for
  values that are close to unique (an identity number, an e-mail address) and not for values with
  few possibilities (a gender, a blood group, a yes or no): do not index those.
- No ordering, no prefix or partial match, and no search across clients.

## 7. Keys: provision, rotation

- **Provision.** A client needs a key before its first protected write. The framework offers one
  call that, under a fleet-wide lock for that client ([locks](locks.md)), reveals the secret and,
  only when there is none, generates 32 random bytes and stores the ring through the secret store.
  Two replicas provisioning at once therefore end with one key. An operator who wants the key in
  AWS creates the secret there and sets the reference on the platform first; provisioning then
  finds a key and writes nothing. It is meant to be called from tenant onboarding (plan item N5).
  A store that cannot be written to (`env`, `file`) is provisioned by hand.
- **A write without a key** fails with a typed outcome (`NO_KEY`). It is never stored in plaintext.
- **Rotation.** A new key is put first in the ring and the old ones stay. New values are sealed
  under the new key; old values still open. The application re-seals at its own pace (a sweep that
  opens and seals each row whose `kid` is not the current one; the framework says whether a sealed
  text needs it) and recomputes index values, and only then is the old key removed from the ring.
  Removing a key that still has rows makes them read as erased, so the sweep's count is checked
  first.
- **Caching.** Keys are cached in the process by the secret store's cache policy (default five
  minutes, never caching "not found"; platform-config section 3). A replica therefore notices a
  new ring within that time.

## 8. Erasure

Destroying a client's key makes every protected value of that client unreadable, in the live
database, in every replica and in every backup, without touching a row.

- **The call:** delete the client's secret through the secret store, then drop it from this
  process's cache. Other replicas stop opening values within the cache time of section 7.
- **Reading afterwards:** every open gives **erased**. The application shows that as such; it is
  not an error and not a `500`.
- **When it is complete.** Erasure is only as final as the last copy of the key:
  - *A value the platform stored:* gone from the platform at once, and from the platform's database
    backups when those age out. The contract's answer to "by when" is the platform's backup
    retention.
  - *An AWS reference:* deleting the platform's secret removes the reference, not the AWS secret.
    An operator deletes that in AWS; Secrets Manager keeps a deleted secret recoverable for 7 to 30
    days unless deletion is forced.
  The application's erasure record therefore carries two instants: when the key was destroyed here,
  and the date after which no copy can exist.
- **What erasure does not cover:** fields that were not protected, index values (they are hashes
  under a key that is gone, and are deleted with the rows), copies the application sent elsewhere
  in plaintext (section 9), and the platform's own records about the client.
- Rows are purged afterwards by the application's offboarding (plan item N5: export, then destroy
  the key, then purge after the stated wait). The export step runs **before** the key is destroyed
  and is the application's own code.

## 9. Events, audit rows, logs and other copies

A protected field that leaves the database in plaintext is outside erasure. So:

- An event and an audit row never carry the plaintext of a protected field. They carry the record's
  id, or the sealed text when a subscriber inside the same application needs the value (it opens it
  with the same key). Another application reads the value through the owning application's API,
  under a permission.
- Logs, spans, metrics labels and error texts never carry it; the value type enforces this for
  formatting and logging, and review enforces it for `reveal`.
- Push messages, mail bodies, exports and search indexes are copies: each is the application's to
  account for in its erasure.

## 10. Configuration and code

No configuration of its own. Code: the protected fields with their normalising, and the secret
reference that holds the key ring (a `SecretRef`, by default the name `data-key` in the default
secret store). The secret store, its cache and its driver are the secrets module's.

Start-up problems, reported together: two fields with one label, a malformed label, no secrets
module.

Outcomes of seal and open, all typed: sealed or opened; `NO_KEY` (seal only); **erased** (open
only); *unavailable* (the store could not be read: the caller answers `503` or retries; never a
fallback); *malformed* (a stored text that is not a sealed text of this field and client: a bug or
tampering, logged at ERROR without the text).

## 11. Tracing, logs and metrics

- Reading a key from the store is the secret store's call and is traced and cached as it is today.
  Seal and open make no span.
- Metrics: `fw_protect_operations_total{op,outcome}` (`seal`, `open`, `index`; `ok`, `erased`,
  `no_key`, `unavailable`, `malformed`). No label carries a field's value or a client.
- Provisioning, rotation steps and key destruction are logged at INFO with the client and the
  `kid`, never key material, and each is an audit row of the use case that did it.

## 12. Not in scope

- A key service or a cloud KMS driver. The key source is an interface, so one can be added; none is
  planned (ruling 1).
- A data key per record or per row wrapped by the client's key. One derived key per field is
  enough at the volumes a field holds, and rotation is the remedy for more.
- Encrypting whole tables, databases or disks: that is infrastructure, and it does not give erasure
  per client.
- Search beyond equality: ranges, sorting, partial matches, search across clients.
- Tokenisation, format-preserving encryption, masking for display (an application formats what it
  reveals).
- Protecting object-store content and files. A file's bytes are not a field; say so on the page
  and leave it to a later contract.
- Key escrow and recovery of an erased client.

## 13. Rulings and decisions

Owner ruling:

1. **(2026-12-03) Key custody is the per-client secret that exists:** an AWS Parameter Store or
   Secrets Manager reference, falling back to a value the platform stores encrypted. No key service.

For the owner to confirm:

2. One key ring per client holding the keys directly; a key derived per field; no data key per
   record (sections 4 and 12).
3. AES-256-GCM, HKDF-SHA-256 and HMAC-SHA-256, with the text form `fwp1.<kid>.<data>` (section 4).
4. A missing key reads as *erased*, an expected outcome, and a write without a key fails; nothing
   falls back to plaintext (sections 4, 7 and 8).
5. Equality search by a keyed hash per client and field, with the warning about values of few
   possibilities (section 6).
6. Events and audit rows never carry a protected plaintext (section 9).
7. Erasure is stated with two instants, because backups and AWS's recovery window keep a key alive
   for a time (section 8).
8. Provisioning writes the key through the platform as the application's service account, under a
   framework lock (section 7).

## 14. Open questions

1. Should the platform offer a **conditional create** for a secret (write only when absent)? The
   framework's lock protects replicas of one application; a create that cannot overwrite would
   protect against every other writer too.
2. Should the platform announce a client's offboarding with a date by which keys must be destroyed
   (plan item N5), so that every application of that client erases on the same day?
3. What is the platform's backup retention, the figure section 8 depends on for a platform-stored
   key?
4. Should a protected field be allowed in an event as sealed text at all, or only ever as an id?
   Sealed text in an event outlives the row it came from until the key is destroyed.
5. Files in object stores: a later contract, or part of this one's second version?
