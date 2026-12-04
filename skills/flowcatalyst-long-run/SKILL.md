---
name: flowcatalyst-long-run
description: Use when a request in an application built on the FlowCatalyst framework starts work that takes minutes (an export, an import, a bulk change, a report) and the caller wants its progress, its result or a way to cancel it (Go `longrun` with `flowcatalyst.ServeLongRuns`, Java `framework-longrun` with `LongRunReceiverModule`). Covers declaring a kind, starting a run inside a use case, the 202 route, bounded steps and their checkpoint, failures, who may read a run, progress pushes, large results, the event when a run ends, the repair loop, the local driver and tests.
---

# Work a caller waits minutes for: a run

Both languages have every part below: Go's package `longrun`, Java's module `framework-longrun`
(`LongRunModule`, `LongRuns`) with `LongRunReceiverModule` from `framework-flowcatalyst`.

A **run** is a record in your database with a state, a progress count and a result or an error. A
use case starts it, the platform delivers it to the service as dispatch jobs, and your code does the
work one bounded **step** at a time, saving a **checkpoint** with each step, so a restart goes on
where it stopped. Do not build a status table, a polling loop, an in-process worker or a workflow
engine for this.

Full page: <https://docs.flowcatalyst.tech/framework/core/long-running-operations/>.

## Before you start

1. Check that the work is a run (the table below). A run is more machinery than most work needs.
2. A run needs the platform to deliver its jobs: the FlowCatalyst module enabled, its receivers
   enabled, and `flowcatalyst.subscription-target-base-url` set.
3. A complete example is in the framework's repository, in its tests: the kind, the step, the use
   case, the route and the wiring are in `go/longrun/harness_test.go` and, for Java, in
   `framework-longrun/src/test/java/io/flowcatalyst/framework/longrun/Rig.java`.

## Is it a run

| The work | Use |
|---|---|
| Takes minutes; someone watches it and may cancel it | a run |
| One thing later (a reminder, a timeout) | a durable timer: the skill `flowcatalyst-events-and-dispatch` |
| A short reaction to an event | a dispatch job, or a subscription on its own named endpoint |
| Several steps that wait for events | a process manager on its own named endpoint |
| On a schedule, and nobody watches | a scheduled job; if its work is long, the job starts a run |
| A second or two | do it in the request |

## The parts

| Part | Go | Java |
|---|---|---|
| Kind: the parameters, the checkpoint and the result, stored as JSON | a package-level `longrun.NewKind[P, C, R](name, opts...)`; limits `longrun.MaxActive`, `longrun.TimeLimit`, `longrun.StepAttempts` | a constant `Kind.of(name, P.class, C.class, R.class)`; `maxActive`, `timeLimit`, `stepAttempts` |
| Step function, one per kind | `longrun.Handle(runs, kind, step)` | a `StepFunction`, given to `LongRuns.handle` in a module's `boot` |
| Start, in a use case's execute | `longrun.Start(runs, cx, kind, params)` | `runs.start(cx, kind, params)`, a sealed `Starting` |
| Your route with status `202`: it runs the use case and answers | `runs.Accepted(ctx, cx, in.Header, id)` | `runs.accepted(cx, id)` |
| Wiring | `longrun.Declare`; `partitions.WithTable(longrun.Table(retention))`; `Build`; `runs.Routes()` mounted; `flowcatalyst.ServeLongRuns(fc, runs)` before `fc.Routes()` | `PartitionsModule.builder().table(LongRunModule.table(retention))`; `LongRunModule.builder()...build()`; `LongRunReceiverModule` after it |

A step and the use case that starts the run, from the framework's tests:

```go
// exportPage is one step of the export: it writes one page in the step's transaction, so the page
// and the checkpoint that says it is done commit together, and says whether there is more.
func exportPage(ctx context.Context, cx fw.Context, s *longrun.Step[ExportParams, ExportCheckpoint, ExportResult]) (longrun.Outcome[ExportCheckpoint, ExportResult], error) {
	page := s.Checkpoint.Page
	if _, err := s.Tx.Conn().Exec(ctx, "INSERT INTO exported_pages (run, client_id, page) VALUES ($1, $2, $3)",
		s.Run, cx.Client().String(), page); err != nil {
		return longrun.Outcome[ExportCheckpoint, ExportResult]{}, err
	}
	next := ExportCheckpoint{Page: page + 1, Rows: s.Checkpoint.Rows + rowsPerPage}
	if next.Page >= s.Params.Pages {
		return s.Done(ExportResult{Rows: next.Rows}), nil
	}
	return s.Continue(next, longrun.Progress{Done: int64(next.Page), Total: int64(s.Params.Pages)}), nil
}
```

```go
func (u requestExport) Execute(_ context.Context, cx fw.Context, a usecase.Authorized[RequestExport], _ *database.DB) (*usecase.Plan[ExportRequested], error) {
	started, err := longrun.Start(u.runs, cx, OrdersExport, ExportParams{Pages: a.Command().Pages})
	if err != nil {
		return nil, err
	}
	requested := ExportRequested{
		Meta: u.events.Metadata(cx, event.MustType("orders:reporting:export:requested"), started.ID()),
		Run:  started.ID(),
	}
	return usecase.NewPlan(requested, started.Step()), nil
}
```

## What a step returns

| Return (Java: `step.continueWith`, `done`, `doneWithObject`, `fail`) | The step's transaction | The run |
|---|---|---|
| `s.Continue(next, progress)` | commits, with `next` as the checkpoint | goes on with another step |
| `s.Done(result)` or `s.DoneWithObject(result, object)` | commits | `SUCCEEDED` |
| `s.Fail(code, message)` | commits | `FAILED` for good; the reader sees the code and the message |
| an error (Java: an exception) | rolls back | the step is tried again after a wait; after the kind's `StepAttempts` failures in a row the run is `FAILED` with `STEP_FAILED` |

## Rules

- **Start a run only inside a use case**, with `started.Step()` in the plan and `started.ID()` in
  the event (Java: `Started.plan(event)`; the limit fails the use case with `LONG_RUN_LIMIT`). `Start` writes nothing itself, so the run exists exactly when the change committed.
- **Keep a step to a second or two.** A delivery lasts `longrun.delivery-budget` plus one step and
  must end before `flowcatalyst.receivers.dispatch-timeout`. A page or a batch is a step.
- **Write through `s.Tx`** (`s.Tx.Conn()`, or a use case joined with `RunJoined`; Java `step.tx()`). A transaction of
  your own commits even when the checkpoint does not, and its work runs again with the step.
- **Keep no state in memory between steps.** The next step may run on another replica. A checkpoint
  is a cursor, not a buffer: keep the work in a table or an object store.
- **Anything outside the transaction can repeat** (an HTTP call, an object-store write). Key it on
  `s.Run` and `s.Number`.
- **Return an error for a failure that may pass, `s.Fail` for one that cannot.** Keep customer data
  out of error text: it is logged.
- **The step runs as the application's service principal** for the run's client. `s.StartedBy` is a
  fact about the run, not an identity to authorize with.
- **No credential or secret in the parameters, the checkpoint or the result.** They are stored as
  written for as long as the table keeps the run.
- **Add fields to a kind's types; never rename or repurpose one, and never reuse a kind's name.**
  Runs queued during a deployment still hold the old JSON.
- **Register the table** with `partitions.WithTable(longrun.Table(retention))` (Java above). The table grows
  without bound, so the module refuses to start without it.
- **A run is read by its starter or by a holder of the permission given to `longrun.ReadAll`**
  (`longrun.CancelAll` to cancel); another client always gets `404`. Add no read route that skips
  this, and never expose `runs.Read` to callers: it applies the client rule only. Server code uses
  `runs.View`, `runs.List` and `runs.Cancel`.
- **Progress is a push, not a poll.** Build with `longrun.WithPushes` (Java `pushes()`) and allow the topics with
  `longrun.OwnTopicPattern` and `longrun.AnyTopicPattern`. The push `long-run.changed` on the topic
  the view names is a hint to read the run again; the read route is the truth.
- **A large result is an object.** The step writes it with `objectstore.Write` under
  `longrun.ObjectKey(s.Run, fileName)` and ends with `s.DoneWithObject`; the module is built with
  `longrun.WithObjectStores` and `longrun.WithSignedResults()` (Java `objectStores()`, `signedResults()`). A signed URL is a credential: never
  put one in a view, a push, an event or the result. Link to the result route, which redirects.
- **React to a run's end by subscribing to `{application}:long-run:run:ended`** (`longrun.Ended`,
  `longrun.EndedType(app)`) on a named dispatch endpoint of your own, not in the last step: a run
  that fails, is cancelled or times out has no last step. Filter on `kind` and read `state`. Do not
  declare the type (`ServeLongRuns` and `LongRunReceiverModule` do) or add data to it: read the run for the rest.
- **The endpoint `long-runs` is the module's.** Register nothing else on it, and do not handle a
  run's jobs on the default dispatch endpoint.
- **The repair loop is a repair, not the deadline** (`longrun.repair-interval`, hourly;
  `longrun.repair-grace`). Do not shorten it, add another sweep over `fw_long_runs`, or add a second
  way to end a run. Alert on any rise of `fw_longrun_repaired_total`: dispatch jobs were lost. With
  more than one replica, build with `longrun.WithLocks` (Java `locks()`).
- **`longrun.WithLocalDelivery()` (Java `localDelivery()`) is for `APP_ENV` `local` and `test` only.** Choose it in code from
  the environment, never from a setting: start-up refuses it anywhere else and beside the platform's
  receiver. It delivers one job at a time and not the end event, so read no timing, ordering or pool
  behaviour off a local run.

## When you are done

- A test with `longruntest.New(runs, db, clock)` (Java `LongRunTestPlatform.of(runs, clock)`) starts a run, delivers until it ends
  (`Platform.Run`) and asserts the state, the result and the rows the steps wrote. It moves the
  clock where a retry or the deadline must pass. Use `longruntest` or the local driver, never both.
- A test delivers one job twice (`Platform.Jobs`, `Platform.Deliver`) and asserts one effect.
- A test reads the run as another principal and as another client and gets `404`.
- The committed OpenAPI document has the run routes and your `202` operation.
- An alert exists on `fw_longrun_repaired_total`, and a lifecycle rule on the store's `long-runs/`
  prefix when a kind writes result objects: dropped runs leave their objects behind.
