---
name: flowcatalyst-client-lifecycle
description: Use when an application built on the FlowCatalyst framework must do something when a client (a tenant) arrives, is suspended, returns or leaves, must refuse a suspended client's requests, must hand a leaving client its data and then delete it by a date, or needs the list of clients it serves (Go `clientlifecycle` with `flowcatalyst.ServeClientLifecycle`, Java `framework-data` `ClientLifecycle` with `ClientLifecycleReceiver` in `framework-flowcatalyst`). Covers the registry, the gate, the hooks, the export, the purge and its proof, and tests.
---

# Clients that arrive, are held and leave

Both languages: Go package `clientlifecycle` with the receiving half in `flowcatalyst`; Java
`framework-data` (`ClientLifecycle`, `ClientRegistry`) with `ClientLifecycleReceiver` from
`framework-flowcatalyst`.

The platform decides which clients an application serves, which are held and which leave, and by
when a leaving client's data must be gone. The module keeps the registry `fw_clients` from what the
platform says, refuses requests and holds deliveries for a client that is not served, and runs the
**hooks** your modules register at each transition. An offboarding exports the client's data, waits
for the date with a durable timer, claims it on the platform, destroys the client's data key,
runs your purge hooks, deletes the framework's rows and your objects, writes a proof and reports it.

Full page: <https://docs.flowcatalyst.tech/framework/core/client-lifecycle/>.

## Before you start

1. The module needs the long-run module, the use-case runner and, with the platform, the
   FlowCatalyst module with its receivers and `flowcatalyst.subscription-target-base-url` set.
2. A complete example is in the framework's tests: `go/clientlifecycle/harness_test.go`, Java
   `framework-data/src/test/java/io/flowcatalyst/framework/clientlifecycle/Rig.java`
   (the wiring and five hooks), and `go/flowcatalyst/clientlifecycle_test.go`, Java
   `ClientLifecycleReceiverTest` in `framework-flowcatalyst` (over the wire).

## The parts

| Part | Go | Java (`ClientLifecycle`) |
|---|---|---|
| Declare and build | `clientlifecycle.Declare(app, web, clientlifecycle.ExportPermission(p), clientlifecycle.WithAdmin(adm))`, then `cl.Build(ctx, b, db, runner, runs, opts...)` | `ClientLifecycle.declare(app).exportPermission(p).admin(code).register()`, then `ClientLifecycle.builder(boot, decl, db, runs, uc, events)...mount(routes)` |
| Where exports go, what to delete | `clientlifecycle.ExportStore(stores, name)`, `clientlifecycle.ObjectStores(stores)`, `clientlifecycle.PurgePrefix(store, prefix)` | `.exportStore(name)`, `.objectStores(stores)`, `.purgePrefix(store, prefix)` |
| The client's data key | `clientlifecycle.WithProtector(protector)` | `.protector(protector)` |
| Several replicas | `clientlifecycle.WithLocks(locks)` (the reconcile runs on one) | `.locks(lockStore)` |
| The platform's half | `flowcatalyst.ServeClientLifecycle(fc, registry)`, beside `flowcatalyst.ServeLongRuns` | `ClientLifecycleReceiver.declare(app)` and `fc.serveClientLifecycle(registry)`, beside `LongRunReceiver` |
| The gate of requests | `authModule.GateClients(registry.Check)` | `auth.resolver().gateClients(registry::check)` |
| A service that already has clients | `clientlifecycle.AdoptExisting()` | `.adoptExistingClients()` |
| No platform (local, fixed clients): onboarding only | `clientlifecycle.Static(clients...)` | `.staticClients(clients...)` |

## Hooks

In Java each is a method of `ClientRegistry` (`onOnboard`, `onSuspend`, `onResume`, `onExport`,
`beforeErase`, `onPurge`) taking a name, the checkpoint's class and the hook, called during build.

| Hook | Runs | Order |
|---|---|---|
| `clientlifecycle.OnOnboard` | before the client is `ACTIVE`; its requests get `503 CLIENT_NOT_READY` meanwhile | registration |
| `clientlifecycle.OnSuspend`, `clientlifecycle.OnResume` | after the state is written | registration |
| `clientlifecycle.OnExport` | in an export run; write files with `s.Write(ctx, name, contentType, reader)` | registration |
| `clientlifecycle.BeforeErase` | at the start of the purge, while the key still opens the data | registration |
| `clientlifecycle.OnPurge` | after the key is destroyed | **reverse** |

A purge hook and an onboarding hook, from the framework's tests:

```go
return clientlifecycle.OnPurge(r.registry, "tickets", func(ctx context.Context, cx fw.Context, s *clientlifecycle.Step[none]) (clientlifecycle.Outcome[none], error) {
	tag, err := s.Tx.Conn().Exec(ctx, "DELETE FROM tickets WHERE client_id = $1", cx.Client().String())
	if err != nil {
		return clientlifecycle.Outcome[none]{}, err
	}
	return s.Done(tag.RowsAffected()), nil
})
```

```go
clientlifecycle.OnOnboard(r.registry, "welcome-ticket", func(ctx context.Context, cx fw.Context, s *clientlifecycle.Step[none]) (clientlifecycle.Outcome[none], error) {
	sealed, err := r.prot.Seal(ctx, cx, note, protect.NewValue("welcome"))
	if err != nil {
		return clientlifecycle.Outcome[none]{}, err
	}
	if _, err := s.Tx.Conn().Exec(ctx, "INSERT INTO tickets (client_id, id, note) VALUES ($1, 1, $2) ON CONFLICT DO NOTHING", cx.Client().String(), sealed); err != nil {
		return clientlifecycle.Outcome[none]{}, err
	}
	return s.Done(1), nil
})
```

```java
registry.onPurge("tickets", None.class, (cx, s) -> {
  try (PreparedStatement ps = s.tx().connection().prepareStatement("DELETE FROM tickets WHERE client_id = ?")) {
    ps.setString(1, cx.client().value());
    return s.done(ps.executeUpdate());
  }
});
```

A step answers `s.Continue(next)` (more to do, `next` is the checkpoint), `s.Done(count)`, or
`s.Fail(code, message)` (fails for good); Java `continueWith`, `done`, `fail`. An error (an
exception in Java) is retried with the long run's backoff.

## Rules

- **Take the list of clients from the registry**: `registry.Active`, `registry.OnlyActive`, or
  `clientlifecycle.Each` in place of `fw.EachClient` over a list of your own. A held client is then
  left out without code.
- **Only an announced offboarding purges.** A client deleted, deactivated or disabled on the
  platform is held, never erased: a mistake there must not destroy data.
- **Never start a purge, a claim or a key destruction yourself**, and add no route that does. The
  timer, the reconcile and an operator's admin operations start it; the platform's claim decides.
- **Do not subscribe to `platform:admin:client:*` or handle `platform:lifecycle:client:changed`.**
  They carry other clients' data, or are the module's; register nothing on the endpoint
  `client-lifecycle`.
- **Place the gate in both edges** and check the state nowhere else. Mark with
  `httpfw.OpenToHeldClients()` only a route a held client must still reach; the export routes
  are marked already.
- **A hook is a bounded step, safe to repeat.** It writes through `s.Tx`, so its work commits with
  the checkpoint; a step can run twice and a failed transition starts again from its first hook.
- **A hook deletes and reads by the `Context`'s client**, never by a client taken from its
  checkpoint. Anything outside the transaction (an HTTP call, an object write) is keyed on `s.Run`
  and `s.Number`.
- **Delete in bounded batches**: return `s.Continue` until a batch deletes nothing.
- **Rows the law says to keep** are reported with `s.Done(n).Kept(count, basis, until)`; what is
  left is `Remaining(count)`. A remainder above what was kept fails the run.
- **A purge prefix ends with `/` after the client segment** (`clients/{client}/`), because
  `clients/c1` is also a prefix of `clients/c10/`. Start-up refuses a prefix without the client.
- **No customer data in a failure code or message**: the code is stored on the row and in the
  proof, the message is logged.
- **Do not write to `fw_clients` or `fw_client_purges`.** The proof is kept for ever and is not
  partitioned by ruling.

## Tests

`clientlifecycletest.New(registry, runs, db, clock, application)` (Java
`ClientLifecycleTestPlatform.of(registry, runs, dataSource, clock, application)`) stands in for
the platform: `Serve`, `Suspend`, `Disable`, `Offboard(client, date)`, `CancelOffboarding`, then
`Announce(ctx)` and `Run(ctx)` to deliver; move the clock and `Run` again for the timers. See the
skill `flowcatalyst-testing`.

## When you are done

- A test serves a client and asserts the onboarding hook's rows, then that
  `registry.Check` answers `CLIENT_SUSPENDED` after `Suspend`.
- A test offboards a client, moves the clock past the purge, and asserts the client's rows and
  objects are gone, `registry.Proofs` has one proof, and the platform has the report.
- A test runs each hook twice for one client and asserts one effect.
- An alert exists on `fw_client_lifecycle_purge_overdue` and `fw_client_lifecycle_stuck`.
