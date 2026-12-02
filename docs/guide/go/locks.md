<!-- types: Key, Lease, Acquisition, Acquired, Busy, Store, Lock, Outcome, WithResult, Locks, StoreFactory, BuildOption, Declared, Gate, MemoryStore, Harness, Env, OffsetClock -->
# Go: locks

Package `locks` implements the [locks contract](../../contracts/locks.md): a key held by one holder
at a time for a lease, with a fencing token that grows with each acquisition. The drivers are
packages compiled only when imported: the memory driver in `locks`, `locks/dblock` (PostgreSQL) and
`locks/redislock` (Redis).

## Declaring and building

Lock stores are code, not configuration (config-and-code contract section 3.7): there is no `locks`
section, and a leftover one fails start-up naming where it moved. Declare the module, then name
the stores where they are built (from `examples/locks-demo`):

```go
d := declared{locks: locks.Declare(app)}
dblock.Declare(app) // the fw_lock migration
```

```go
all, err := locks.Build(ctx, b, d.locks,
	locks.WithStore("main", dblock.Store(dbs)),
	locks.WithStore("shared", redislock.Store(clients, redislock.Connection("default"), redislock.Prefix("fw:lock:"))),
	locks.WithStore("local", locks.Memory()),
	locks.DefaultStore("main"))
```

Names match `[a-z][a-z0-9-]*` and are unique. One store is the default; with several,
`locks.DefaultStore` must name one. The database and Redis instances a store uses are
configuration (`database.instances.*`, `redis.instances.*`). The Redis prefix defaults to
`fw:lock:`, is not blank and has at most 100 characters.

`dblock.Declare` also contributes the lock table's migration set (module `locks-database`, the Java
file byte for byte). A database instance other than the default one is checked for `fw_lock` at
start-up.

## Using a lock

```go
res, err := locks.With(ctx, lock, key, 10*time.Second, 5*time.Second,
	func(_ context.Context, lease locks.Lease) (string, error) {
		return fmt.Sprintf("token %d", lease.Fence()), nil
	})
```

`With` acquires (retrying with backoff from 10 ms doubling to 250 ms, with jitter, until `maxWait`),
runs the action, refreshes the lease every `lease / 3`, and releases it afterwards. The action's
context is **cancelled when the lease is lost**; the result's `Outcome` is `Completed`,
`NotAcquired` or `Lost` (with the action's value when it still returned one). An error from the
action is returned beside the outcome; the context error caused by a loss is not. An action that
ignores its context keeps running, as a Java thread that ignores interrupts does.

`Lock.TryAcquire` and `Lock.Acquire` return an `Acquisition` (`Acquired` with the `Lease`, or
`Busy`); `Refresh` returns the refreshed lease and whether it was still held; `Release` whether it
was. Keys are `locks.ServiceKey(name)` (stored `svc:<name>`) and `locks.ClientKey(client, name)`
(`client:<id>:<name>`). Lease 100 ms to 24 h, wait 0 to 24 h; anything else is
`ErrInvalidArgument`; an infrastructure failure wraps `ErrStoreUnavailable`.

### Funnels

A funnel lets at most `slots` holders of one key run at once **across every replica** (Laravel's
`Redis::funnel`), on any driver ([resilience contract](../../contracts/resilience.md), section 2a).
From `funnel_test.go`:

```go
res, err := locks.WithFunnel(t.Context(), l, k, slots, 5*time.Second, 30*time.Second,
	func(context.Context, locks.Lease) (int, error) {
		// at most slots of these run at once, on every replica together
	})
```

Slot `n` of key `K` is the lock `K:slot:<n>` (same scope; `:slot:<n>` is reserved). `TryAcquireFunnel`
tries the slots once from a random one; `AcquireFunnel` repeats with the lock backoff until
`maxWait`; `WithFunnel` then runs the action exactly as `With` does. `slots` is 1 to 100
(`locks.MinFunnelSlots`, `MaxFunnelSlots`), every holder must use the same number, and the longest
slot name must fit the 200-character limit. Waiters poll, with no queue and no fairness, and a try
costs up to `slots` round trips. A slot's fencing token protects the slot, not a resource: a funnel
limits load, use a plain lock for exclusion.

`locks.NewGate` / `locks.ServiceGate` gate a background loop: a run happens only on the holder of
the lock (no wait), with the fencing token in its tick.

## Shared with Java

The database statements are `conformance/sql/locks/*.sql` and the Redis scripts
`conformance/lua/locks/*.lua`, copied into the driver packages and checked byte for byte by the
conformance tests (`make -C go go-sync-shared` refreshes the copies). Placeholders are numbered once
when the package initialises. So a Java and a Go replica exclude each other on one database or one
Redis server.

## The contract suite

`lockstest.Run(t, harness)` is the contract's test suite, one subtest per case (50 racing
acquirers, increasing tokens over release and expiry cycles, refresh, loss after expiry, stale
release, not reentrant, waiting, key scopes, `With` refreshing, losing and releasing, argument
limits). Every driver's tests call it:

```go
lockstest.Run(t, lockstest.Harness{New: func(t *testing.T) lockstest.Env {
	clock := &lockstest.OffsetClock{}
	store := locks.NewMemoryStore(clock)
	return lockstest.Env{
		Lock:   locks.New(store, locks.WithClock(clock)),
		Expire: func(_ *testing.T, k locks.Key) { store.ExpireNow(k.Stored()) },
		Pass:   func(_ *testing.T, d time.Duration) { clock.Advance(d) },
	}
}})
```
