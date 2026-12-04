# Working rules for this repository

Java 25, Maven multi-module (`framework-*`, `examples/*`). Application framework for business
services next to the FlowCatalyst platform. Read `docs/STATUS.md` for what exists.

## Documentation is part of the change

- The documentation for using the framework is the docs site, <https://docs.flowcatalyst.tech/framework/>,
  whose source is the sibling repository `../flowcatalyst-docs` (Astro Starlight; read its `WRITING.md`
  before writing a page). One page per capability, with Go and Java tabs (Go first). There is no guide
  in this repository any more.
- `skills/` holds the agent skills an application copies into its own repository (one `SKILL.md` per
  task; `skills/README.md` has the rules for writing one, the site page is `/framework/coding-agents/`).
  A change to an API or a rule that a skill states updates the skill in the same piece of work.
  `go/internal/skillscheck` fails when a skill names an API that does not exist or links a page the
  site does not have. A skill describes only what is built.
- Every change to public API or behaviour updates the matching page on the site and `docs/STATUS.md`
  here, as part of the same piece of work. The repositories commit separately: commit here, then the
  docs change, naming this repository's commit in its message.
- Pages explain the why, the when and the caveats as well as the API (the shape is in `WRITING.md`):
  a reader is a developer new to FlowCatalyst or a coding agent.
- Snippets must come from the examples, the tests or compiled code. Do not invent APIs. If a
  contract and the code disagree, say so in STATUS.md ("Where the guide and the contracts can
  differ"); do not silently change either.
- After verifying, set `Last verified against commit <hash>` in STATUS.md to
  `git rev-parse --short HEAD` (a commit that is already an ancestor of the one you are making).
- In the docs repository run `pnpm check` (content checks, then the build, which fails on a broken
  link or anchor). A new page is one entry in its `src/site-map.mjs`. No customer names: the check
  refuses them.

## Contracts first

Contracts live in `docs/contracts/` and are written before the code; the code is a port of the
text. Amend a contract when the build finds it wrong, in the same commit as the fix.
Plan and rulings: `docs/implementation-plan.md`, `docs/framework-plumbing.md`.

## Build and test

- `./mvnw -q verify` runs everything and needs Docker (Testcontainers PostgreSQL 18 and Redis; the
  `orders-demo` checked-SQL `check` goal also starts a container).
- Count tests from the reports, never from memory:
  `find . -path '*/surefire-reports/TEST-*.xml' -exec grep -ho '<testsuite [^>]*' {} + | grep -o ' tests="[0-9]*"' | grep -o '[0-9]*' | paste -sd+ - | bc`
- Error Prone with NullAway is an error in main code; every package is `@NullMarked`. The JVM flags
  Error Prone needs on JDK 25 are in `.mvn/jvm.config`; keep them.
- House rules: values are records; expected outcomes are sealed result types; no reflection or
  scanning for wiring; time from an injected `InstantSource`; SLF4J API only in libraries.
- Docs-only changes need no build here; run `pnpm check` in `../flowcatalyst-docs`.

## Git

- Stage explicit paths (`git add path ...`). Never `git commit -a`, never `git add -A`/`.`.
- Never chain a commit after a build or test command. Run the build alone, read the result, then
  commit as a separate step.
- One focused commit per step. End every commit message with the trailer of the model that did the
  work, for example `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`.
- Do not push unless asked. Do not enable GitHub Pages.

## Secrets

No secrets in the repository: no passwords, tokens or client secrets in code, config, tests or
docs. Config values for secrets come from the environment; `config/secrets.local.yaml` is git-ignored
and read only when `APP_ENV` is `local` or `test`.

## Capability Guidance (Flags, Partitions, JSONB, Dispatch & Live UI)

- **Feature flags (`go/flags`, `framework-flags`, `docs/contracts/flags.md`):**
  - Strictly **`BOOL` and closed `ENUM` only** — never add free-form string/int flags.
  - Use **Config / Secrets** for deployment URLs, pool sizes, and credentials; **`clientsettings`** for per-client business parameters (SLAs, timezones, retention, mappings); **`flags`** strictly for runtime capability toggles, kill switches, gradual rollouts, and small closed algorithm variants.
  - Always evaluate from an explicit `fw.Context` / `Context` (never thread-locals or `context.Value`); pin resolved flags onto long-running workflow aggregates at workflow start; never bypass RBAC permissions with a feature flag.
  - Keep `Governance = OPERATORS_ONLY` by default; `flagsadmin` / `framework-flags-admin` marks operator operations `operatorsOnly()` so start-up and `sync` refuse any `clientManaged` role granting `{app}:admin:flags:manage` (including wildcards).
- **Multi-subscriber dispatch endpoints (`go/flowcatalyst`, `framework-flowcatalyst`):**
  - Each independent subscriber or cross-system process manager must register its own named dispatch endpoint (`POST {prefix}/dispatch/{endpoint}` via `flowcatalyst.OnDispatchNamed` / `receivers.onDispatch(endpoint, pattern, handler)`) with its own FlowCatalyst `Subscription` and dispatch pool. Never serially chain unrelated consumers inside one closure on `/fc/dispatch`.
  - The target of a dispatch job or a durable timer sent to an endpoint of the service's own is `fc.DispatchTarget(endpoint)` (Go, on `*flowcatalyst.Platform`) / `receivers.dispatchTarget(endpoint)` (Java, a `URI`); an empty name is the default endpoint. Ask once where the application is wired and pass the result to the use case as a value: do not build the URL by hand from `flowcatalyst.subscription-target-base-url`, `flowcatalyst.receivers.path` and the name, and do not make `usecase` / `framework-usecase` depend on the platform module. It fails without the base URL. By ruling (2026-12-03) nothing at start-up ties a job's target to a registered endpoint: do not add such a check.
  - A test delivers to a named endpoint with `fakeplatform.DeliverTo(ctx, receivers, endpoint, signing, job)` (Go) / `ReceiverTesting.deliver(client, secret, now, endpoint, delivery)` (Java, which always posts under `/fc`): do not sign a named endpoint's request by hand.
- **A validated field is named by the field, not by a string (`go/httpfw/validate`, `framework-http`; owner ruling 2026-12-03, `docs/contracts/http.md` section 7):**
  - In Go write `validate.FieldOf(func(b *Body) *V { return &b.Field }, rules...)`: the name is the field's JSON name, read once at declaration. Use `validate.Field(name, get, ...)` only for a value that is not the field as it stands (a converted or computed one); the OpenAPI emitter refuses a name that is not a field and a getter whose type the named field cannot have.
  - One spec per field: `validate.Of` panics on a name given twice, and Java's `Validator.field` throws on a second call with one name (a name may be given once to `field` and once to `nested`).
  - Java keeps the name as text. Do not derive it from the method reference (`SerializedLambda`, a serializable functional interface, a probe instance): that is reflection for wiring and is refused by ruling.
  - Where a string must agree with something declared elsewhere, prefer passing the declared value (a handle from `config.Declare`, `flags.Bool`, `longrun.NewKind`, an `Operation`) to writing the string a second time.
- **Idempotent no-op use cases (`go/usecase`, `framework-usecase`):**
  - Return `usecase.NoChange[E]()` / `usecase.NoChangeBecause[E](reason)` (Go) or `Decision.noChange()` (Java) when `Execute` decides nothing needs to be written. Never disguise no-ops as `BusinessRule` errors (which pollute error metrics).
- **Unbounded tables → Partition Manager (`go/partitions`, `framework-partitions`):**
  - Every append-only table that only grows (operational records, readings, history, audit entries, decisions) must be range-partitioned on its timestamp or its time-ordered id and registered with the framework partition manager (`partitions`) for automatic partition creation and drop-partition retention. Do not rely on ad-hoc `DELETE` sweeps for high-volume tables.
  - Two kinds of table are **not** partitioned (owner ruling 2026-12-03, `docs/contracts/partitions.md` section 8a). A table that is correct only because of a unique key with no time in it (deduplication and idempotency records: the framework's `fw_dispatch_once` and `fw_idempotency_keys`): PostgreSQL requires the partition column in every unique key, so the same key could be written twice, once in each partition. It keeps its key and is pruned by a batched `DELETE` on an indexed timestamp. And a queue whose rows are deleted when they are delivered (`outbox_messages`, whose shape is the platform's, and `fw_push_outbox`): it does not grow. Do not partition these, and do not weaken a unique key to make a table partitionable.
  - The push log (`fw_push_log`, `push.driver=postgres`) is partitioned by day in both languages (owner ruling 2026-12-03, `docs/contracts/push.md` section 17, amendment 18). Register it or the module refuses to start: Go `partitions.WithTable(push.LogTable())` on `partitions.Build`, then `push.LogPartitions(parts)` on push's `Build`, partitions built first; Java `PartitionsModule.builder().table(PushModule.logTable())`. Its ids come from the one row of `fw_push_log_head`, never from `max(id)`: never write to that row or to `fw_push_log` yourself. Retention moves the edge `trimmed_id` (the `push-retention` loop) and the partition manager drops the day: do not add a `DELETE` on the log, an index, a DEFAULT partition or a hand-made partition. The migration file is shared byte for byte by Go and Java.
- **Relational columns vs. JSONB:**
  - Promote fields used in `WHERE`, `ORDER BY`, joins, tenant/site scoping, or pagination to real indexed relational columns on the aggregate table. Reserve `JSONB` for cohesive value objects, variable schemas, or archived snapshots — not hot query predicates.
- **Server-rendered live updates (`go/ui/fwui`, `framework-ui`):**
  - Prefer `fwui.Live` (Go) / `PushLive.stream` (Java) bridging `push.Pushes.Watch` → debounced Datastar SSE morphs instead of fixed-interval browser polling loops.

## Platform or framework, and the capabilities being added (owner rulings 2026-12-03)

- **The rule:** the platform takes only what is genuinely shared or needs central control (a count every replica of every service must share, a credential or a reputation held once, a public endpoint a provider calls, a switch an operator needs in one place). Everything else is the application's, and the framework makes it direct to write. Apply it before proposing a platform feature or a framework driver. The plan and the state of each item: `docs/implementation-plan.md`, "The next capabilities" (N1 to N9).
- **Durable timers (built in Go, `go/usecase`, and Java, `framework-usecase`; `docs/contracts/write-path.md` section 7a):**
  - A deadline, a reminder or a process manager's timeout is a dispatch job to the application's own named dispatch endpoint with `usecase.ScheduledFor(t)` (Java `DispatchJob.Builder.scheduledFor(Instant)`), bounded with `usecase.ExpiresAt(t)` (`expiresAt(Instant)`) when lateness makes it useless, added with `Plan.Dispatch` (`Plan.andDispatch`) so it commits with the change that needs it. Take `t` from the injected clock (Java: the injected `InstantSource`). The target of your own endpoint is `Platform.DispatchTarget(endpoint)` (Java `Receivers.dispatchTarget(endpoint)`).
  - Do not add an in-process timer (`time.AfterFunc`, a sleeping goroutine, a `ScheduledExecutorService`) or a polling loop over a due-date table for this, and do not build a workflow engine.
  - A timer cannot be taken back: its handler loads the record, decides from the state it finds, and returns `NoChange` (Java `Decision.noChange()`) and `Ack` when nothing is left to do. Name an `IdempotencyKey` (Java `idempotencyKey(..)`) so a use case that runs twice sets one timer.
- **Outbound mail (`docs/contracts/mail.md`: approved 2026-12-03, NOT built; Go first, then Java):**
  - Mail is always sent by the platform. Never add an SMTP client or a provider SDK (SES, SendGrid, Postmark) to the framework or to an application on it, and never a provider credential to configuration.
  - The shape to build to: message types declared in code and synced (`{application}:{subdomain}:{aggregate}:{message}`); the mail rendered in the application (templ or JTE with the i18n catalogs); a `MAIL` outbox row written by a plan step; outcomes received as platform events on a named dispatch endpoint. Limits, repeat and loop protection, the suppression list and pausing belong to the platform; do not rebuild them in a service.
  - The only local driver is `log`, allowed only when `APP_ENV` is `local` or `test`.
  - No attachments: a mail links to a presigned object-store URL. A message type is never exempt from the limits in code; only a platform operator marks a type essential.
  - Until it is built, do not document it as available, and do not add a private sender in its place.
- **Tracing and logging (built 2026-12-03: Go `go/trace`, Java `io.flowcatalyst.framework.trace` in `framework-core`; `docs/contracts/tracing.md`, whose section 15 is Java's, the site page `/framework/core/tracing-and-logging/`):**
  - The framework makes the spans: a request, a use case, a database statement, an outgoing HTTP attempt, a dispatch handler, a scheduled job, a loop run, a turn of `fw.EachClient`, a lock wait. Do not add a second span around one of these, and do not add another tracing library or a global tracer.
  - A span of your own is `ctx, span := trace.Start(ctx, name, attrs...)` with `defer span.End()`. Pass the `ctx` you were given on: the active span travels in it, and a call made with a fresh context falls out of the trace.
  - In Java the active span travels in a `ScopedValue`, never a `ThreadLocal`, and `Context` has no trace field. A span of your own is `Trace.call(name, span -> ...)` (`Trace.run` when the body returns nothing); it does nothing and never throws outside a trace. Work handed to another thread is bound there with `span.run(...)`, or it is outside the trace. `trace_id`, `span_id` and the `Context`'s fields reach log lines through SLF4J's `MDC`, set while the span is bound: never read anything back from the `MDC`.
  - Log with the context (`log.InfoContext(ctx, ...)`): the line then carries `trace_id`, `span_id` and the `Context`'s fields without the call site adding them.
  - Never put on a span a value bound to a query, a request or response body, a query string, a credential, an e-mail address or a `Secret`. `span.Fail(err)` records the error's text, so keep customer data out of error text.
  - Outbox rows carry the trace context in the row's `headers` column, never in the payload (the platform refuses a batch item with an unknown key). The platform does not read the column yet, so a delivery starts a new trace.
  - Keeping every trace of one client is the feature flag `tracing-capture` (`flags.TracingCapture`, Java `Flags.TRACING_CAPTURE`, declared by the flags module, operators only). Do not declare that key, and do not build another capture switch.
  - `go vet -vettool=bin/fwvet` (analyzer `logctx`) reports a log call without the context inside a function that has one. Profiles of a running service are `http.profiling.enabled` with `http.profiling.bearer-token`; never import `net/http/pprof`.
  - In Java a database statement is traced by the JDBC wrappers in `framework-database` (`TracedDataSource`, `TracedConnection`, `TracedStatement`, `TracedPreparedStatement`, `TracedCallableStatement`: hand-written delegates, owner ruling 2026-12-03). Get connections from `Database.dataSource()`; do not build a second pool, add a proxy or a JDBC tracing library, or wrap `ResultSet`. Reach the driver with `connection.unwrap(PGConnection.class)` and the pool with `dataSource.unwrap(HikariDataSource.class)`, never with a cast; what runs on an unwrapped object is not traced. Only `StatementTracer` decides what a span carries: never pass it a value given to a setter. A method added to a JDBC interface must be written out in the wrapper (`JdbcDelegationTest` fails until it is).
  - A query generated from checked SQL is named by its name on its span and in the `query` label, in both languages (`db FindHeader` in Go, `db findHeader` in Java: the name is the one in the query file). The generated text starts with `-- name: {name} :{kind}` (sqlc in Go; the Java generator since 2026-12-03, `docs/contracts/checked-sql.md` section 3). Do not put anything before that line or strip it, and do not write such a comment on a statement whose name is not fixed in code; a hand-written statement is named by its first keyword.
  - Not built: `app.log.level`, `app.log.format`, the profiling endpoints and `fwvet` stay Go only; the platform's pass-through.
- **MCP tools for agents (built in Go 2026-12-03, `go/mcp`; Java not yet; `docs/contracts/mcp.md`, the site page `/framework/web/mcp-tools/`):**
  - A tool is a typed operation the application already has, named in code: `mcp.ToolFor(op, name, description)` on `mcp.Declare(app, web)`, at declaration time. Never write a second handler, a private route or a separate data path for an agent, and never generate tools from every operation.
  - A tool call runs the operation's own route in process (the permission check, validation, route middleware, handler, use case and audit row of the HTTP call). Do not validate or authorize again in front of it. `httpfw.CallOperation` is the seam for such adapters only: a handler that needs another operation's behaviour calls the use case.
  - A tool over a method other than `GET` must be marked `.Writes()`, and one over `DELETE` or one that cannot be undone `.Destructive()`; start-up refuses otherwise. The operation must name a permission and must not be operators-only.
  - Write the description for a model (what it does, when to use it, what comes back). Never put stored data in a description or in `Instructions`: a record's text would become an instruction to every agent.
  - The endpoint accepts only a platform bearer token. The agent is a service account with roles (client-credentials grant) or acts for a signed-in person. A role for agents grants `{application}:admin:mcp:call` beside the tools' permissions; do not grant it through a wildcard role, and never add an API key or a credential of the adapter's own.
  - `Build` needs a rate limit (`mcp.Options{Limit: ...}`, keyed by principal; the Redis limiter with more than one replica). The endpoint is off unless `mcp.enabled` is true.
  - Commit the output of the `mcp-tools` command and compare it in a test, like the OpenAPI document (`go/examples/orders-demo/web/mcp-tools.json`).
  - Do not add an MCP SDK to the framework's module; the official SDK's client is used only by the interoperability test in `go/mcp/interop`, a module of its own.
  - Not built: the Java side; a token audience per application and self-registration of agent applications (platform work); resources, prompts, streams and the stdio transport are out of scope.
- **Long-running operations (built in Go 2026-12-03, `go/longrun`; Java not yet; `docs/contracts/long-running-operations.md`, the site page `/framework/core/long-running-operations/`):**
  - Work a caller waits minutes for (an export, an import, a bulk change) is a **run**: a kind declared once with `longrun.NewKind[P, C, R]`, a step function registered with `longrun.Handle`, and `flowcatalyst.ServeLongRuns(platform, runs)` for the receiving half. Do not build a status table, a polling loop, an in-process worker or a workflow engine for it. One thing later is a durable timer; several steps that wait for events are a process manager on its own endpoint.
  - Start a run only inside a use case: `longrun.Start(runs, cx, kind, params)` in `Execute`, with `started.Step()` in the plan and `started.ID()` in the event. `Start` writes nothing itself. The HTTP route is the application's own typed operation with status `202`, answering `runs.Accepted(ctx, cx, in.Header, id)`.
  - A step is bounded (a second or two) and writes through `s.Tx` (`s.Tx.Conn()`, or a use case joined with `RunJoined`), so its work commits with the checkpoint. Never open another transaction for a step's work, and never keep state in memory between steps. Anything outside the transaction (an HTTP call, an object-store write) can repeat: key it on `s.Run` and `s.Number`.
  - Return an error for a failure that may pass (the step is retried with a backoff, then `STEP_FAILED`); return `s.Fail(code, message)` for one that cannot. Keep customer data out of error text: it is logged.
  - The step runs as the application's service principal for the run's client; `s.StartedBy` is a fact, not an identity. Never put a credential or a `Secret` in the parameters, the checkpoint or the result: they are stored as written.
  - Register the table: `partitions.WithTable(longrun.Table(retention))`. The module refuses to start without it.
  - Readers are the starter or a holder of the permission given to `longrun.ReadAll` (`CancelAll` to cancel); another client always gets `404`. Do not add a second read route that skips this, and do not expose `Runs.Read` (client rule only) to callers.
  - Progress for a page is the push `long-run.changed` on the topic the view names (`longrun.WithPushes`, rules from `longrun.OwnTopicPattern` and `AnyTopicPattern`); the read route is the truth. Do not poll in a tight loop.
  - The endpoint `long-runs` is the module's: register nothing else on it, and do not handle a run's jobs on the default dispatch endpoint.
  - A result too large for memory: the step writes it with `objectstore.Write`, and the module is built with `longrun.WithSignedResults()`, so the result route redirects to a signed URL made for that request (one minute). Never put a signed URL in a view, a push, an event or the result: link to the result route.
  - A run that ends writes the event `{application}:long-run:run:ended` (`longrun.Ended`, `longrun.EndedType(app)`) in the transaction that ends it, once. React to a run's end by subscribing to it on a named dispatch endpoint of your own (filter on `kind`; `state` is `SUCCEEDED`, `FAILED` or `CANCELLED`, a time-out is `FAILED` with `errorCode` `TIMED_OUT`), not by having the last step do it: a run that fails or times out has no last step. The event carries ids, the state, the code and instants; never add the parameters, the checkpoint, the result or the error message to it, and do not declare the type yourself (`ServeLongRuns` does).
  - The repair loop (`longrun.repair-interval`, hourly; `longrun.repair-grace`) ends a run whose jobs the platform lost, through the deadline timer's own delivery. It is a repair, not the deadline: do not shorten the interval to enforce deadlines, do not add another sweep over `fw_long_runs`, and do not add a second way to end a run. Alert on any rise of `fw_longrun_repaired_total`: it means dispatch jobs were lost. Give the build `longrun.WithLocks(locks)` when there is more than one replica.
  - Without the platform (`flowcatalyst.enabled` false) runs are delivered in process only with `longrun.WithLocalDelivery()`, and only when `APP_ENV` is `local` or `test`: start-up refuses it anywhere else and beside the platform's receiver. Choose it in code from the environment, never from a setting, and never read timing, ordering or pool behaviour off a local run (one job at a time, only the runs' jobs; the end event is not delivered locally). In a test that must decide what is delivered and when, use `longruntest`, not the local driver, and never both.
  - Not built: Java, the UI kit's progress component, clean-up of result objects, running without the platform outside local and test.
- **Object stores: signed URLs, streaming, listing, multipart uploads (built in Go 2026-12-03, `go/objectstore`; Java 2026-12-04, `ObjectStoreCapabilities` in `framework-objectstore` and `ObjectRoutesModule` in `framework-objectstore-routes`; `docs/contracts/object-stores.md` sections 10 to 22, the site page `/framework/core/object-stores/`):**
  - A value a browser, a phone or a mail reader should fetch or send itself goes by a signed URL: `objectstore.ReadURL` and `objectstore.WriteURL` (Java `ObjectStoreCapabilities.readUrl` and `writeUrl`). Never proxy large bytes through a handler, never hand a client AWS credentials, and never sign with a second AWS client or a hand-written signature.
  - Check the caller's permission and client first, then sign: signing is not a permission check. Build the key from the `Context` and your own ids, never from request input; in a service with several clients the client id is a segment of every key, and a listing prefix built from it ends with `/` (`clients/c1` is also a prefix of `clients/c10/...`).
  - A write URL states the content type and the exact size in bytes (at least 1): ask the client for the size, decide whether it is allowed, sign it. There is no "up to N bytes" URL. Use the shortest expiry the client can work with (1 second to 7 days, default 15 minutes); an S3 URL also dies when the role's credentials expire, so a link that must live for days points at a route of your own that redirects to a fresh URL.
  - A `SignedURL` (Java `SignedUrl`) is a credential: never log it, never put it on a span, in an event or in an audit row. It prints as `[signed url]`; do not log its `URL` field (Java `url()`).
  - A value larger than you want in memory is `objectstore.Write` and `objectstore.Open` (Java `write` and `open`), not `Put`/`Get` with a raised `MaxBytes`. The whole-value limit (`MaxBytes`, 64 MiB) and the stream limit (`MaxStreamBytes`, 5 GiB) are separate.
  - A large upload from a client is a multipart upload (`StartUpload`, `PartURL`, `CompleteUpload`, `AbortUpload`): every part but the last at least 5 MiB, the client reports each part's `ETag`, the value exists only after `CompleteUpload`. Do not add a timer or a sweep for abandoned uploads: the module's loop aborts them (`object-stores.uploads.max-age`), and an S3 bucket also gets the lifecycle rule in the contract.
  - `memory` and `folder` serve their signed URLs from the application: mount `objectroutes.New(stores)` (Java: add `ObjectRoutesModule`) and set `object-stores.signed-urls.public-base-url` and `object-stores.signed-urls.key`, a secret (required outside `local` and `test`; without it a process signs with a random key of its own, so set it too when several processes share a folder). `folder` stays local and test only.
  - `Store` did not change: the capabilities are package functions over optional driver interfaces, and a driver without one answers `objectstore.ErrUnsupported` (Java: static methods over `Presigner`, `Streamer`, `Lister` and `Multiparter`, `ObjectStoreUnsupportedException`; an unknown upload is the sealed `UploadResult.NotFound`). Do not add methods to `Store` or `ObjectStore`.
  - Uploaded bytes are untrusted and the content type is what the uploader claimed: validate before serving an upload to other users.
  - Not built: Rust; spans and metrics for object-store calls; POST-policy uploads; `Range` on the signed routes; a per-client view of a store.
- **Data protection (built in Go 2026-12-03, `go/protect`; Java 2026-12-04, `framework-protect`, contract section 17; `docs/contracts/data-protection.md`, the site page `/framework/core/data-protection/`):**
  - Protect a field that identifies or harms a person and that the application only stores and shows. A field you filter by range, sort, join on or aggregate stays a plain indexed column; ids, statuses, amounts and timestamps stay plain. A client's credential is the secrets module's, not this.
  - A field is a package-level `protect.NewField("customer.identity-number", protect.Normalise(fn))` given to `protect.Declare`. Never change a label, a `Normalise` function or `protect.KeyRef` once data exists.
  - Store what `Protector.Seal` returns in a text column; hold a plaintext only in `protect.Value`. `Reveal` is called after the permission check, into a response's plain string, and nowhere else: never into a log line, a span, an error text, an event, an audit row or a metric label.
  - The client is always the `Context`'s. Use one form of the client id (the platform's `clt_...` id or the identifier, not both) wherever protected data is touched: the id is bound into every sealed text.
  - When sealing fails (`ErrNoKey`, `ErrErased`, `ErrUnavailable`) store nothing; never the plaintext instead. `ErrUnavailable` is a `503` or a retry. `protect.Erased` from `Open` is an expected outcome to show, not an error. `ErrMalformed` is a defect or tampering.
  - Never write, overwrite or delete the `data-key` secret from application code, and do not use `secrets.Resolver.Put` for anything else: the module creates a key on the first protected write and `Destroy` replaces it with the marker. Removing a marker and rotating a ring are an operator's acts.
  - Build with `protect.WithLock` over a lock store every replica shares (dblock or redislock), never the memory lock outside tests. The memory secret store (`secrets.Memory`) is refused unless `APP_ENV` is `local` or `test`.
  - Search by equality only: store `Index` in an indexed column of its own and match `SearchValues` with `= ANY`. Do not index a field with few possible values, and do not search by the sealed text.
  - An event or an audit row carries the sealed text or nothing. Another application reads a value through the owner's API by the record's id; never hand out the key or build an endpoint that opens any sealed text it is given.
  - Erasure: export first, then the stated wait (an offboarding can still be cancelled), then `Destroy` as the first step of the purge, then the rows; record both `At` and `CompleteAfter`. Re-seal rows before a key is removed from a ring; a key stays in the ring while events sealed under it must stay readable.
  - Do not add another crypto library, a key service, a KMS driver or a per-record data key.
  - In Java the same rules hold for `ProtectedField`, `ProtectedValue` (`reveal()`), `Protector` (`seal`, `open`, `index`, `searchValues`, `destroy`) and `ProtectModule.builder().locks()`; failures are `ProtectException` with `kind()`, and `SecretResolver.put` is the module's alone.
  - Not built: the platform's "create only if absent", the offboarding flow (N5; its contract is approved, not built).
- **Metering (the framework's half built in Go 2026-12-04, `go/metering`; Java not yet; `docs/contracts/metering.md`, whose section 15 is the build; no site page yet):**
  - It works end to end only when the platform's half is deployed (the `USAGE` outbox item, `POST /api/usage/batch`, `POST /api/usage/check`, meters as a synced category): an older platform's outbox processor fails a `USAGE` row. Until then use `metering.driver=log` (only when `APP_ENV` is `local` or `test`), and do not document metering as available.
  - A meter is a package-level `metering.NewMeter(code, unit, name, description)` given to `metering.Declare`; the code is `{application}:{subdomain}:{aggregate}:{meter}` with the application's code on the platform first. Never change a unit once usage is recorded: a new unit is a new meter. Meters reach the platform through `flowcatalyst.Metering(platform, declared)`, given to `metering.Build` with `metering.WithPlatform`, which also adds them to `sync` (category `METERS`).
  - Record usage only in the use case that caused it: `rec, err := meters.Record(cx, meter, quantity, metering.Reference(id))` in `Execute`, `rec` in the plan. It commits with the change and is counted once. Never write a `USAGE` row yourself, never record in a `NoChange` plan, never record per HTTP request (that is rate limiting), and never put a person's name, address or e-mail in the reference.
  - Check before expensive work, not after: `meters.Check(ctx, cx, meter, quantity, metering.AllowWhenUnavailable | metering.RefuseWhenUnavailable)`; the choice is required at each call. From a route return `answer.Refusal()` (`429 QUOTA_EXCEEDED` with `Retry-After`, or `503`). The check is advisory and cached, not a reservation and never a permission: a limit that must hold exactly is state in your own aggregate.
  - The platform owns the counts, the quotas (an operator's data) and the statements, and stops at the statement: never add prices, invoices, a local usage table or a counter of your own. Usage is always for the `Context`'s client, never from request input. Test with `meteringtest` (a stand-in for the check, `Recorded` for the rows).
  - A `USAGE` row the platform refuses is a bug, not an outcome. With the `platform` driver the module's loop `metering-refusals` (`metering.refusals.interval`, default `1m`; owner ruling 2026-12-04, contract section 4) reads the outbox for the rows the platform's processor kept as refused, counts each once in `fw_usage_refused_total{meter,code}` and logs one `ERROR` line. Build with `metering.WithDatabase(db)` (required unless the interval is `0s`) and `metering.WithLocks(locks)` with more than one replica. The loop marks a counted row with the key `fw-usage-refusal-counted` in its `headers` column: never write that key, never change a refused row's status or message to silence it (requeueing is an operator's act), and do not add a sweep or a table of your own for refusals.
  - Not built: Java; level meters; dimensions.
- **Planned, not built** (each needs its contract first; do not hand-build a private substitute, and do not write docs pages for them): tenant lifecycle (a client registry; onboarding, suspension and offboarding hooks; `docs/contracts/tenant-lifecycle.md` is approved 2026-12-03 and waits for platform work: only an announced offboarding purges, never a delete or a disabling; do not subscribe an application to the platform's `platform:admin:client:*` events), the application template (`fw new`, with a React Native app type).
- **Not wanted, by ruling:** a query builder, an ORM, a container, discovery or macro code generation, and (2026-12-03) a task or fan-out helper: several things at once is an `errgroup` written out with a limit and a `recover` (`docs/go/design.md` section 1.5, `go/fw/concurrent_example_test.go`); in Java `PerClient.each` stays in order. Static queries are checked SQL (sqlc in Go, the Maven plugin in Java); dynamic ones use `database.Filter` or go-jet.
- **Phone apps:** over-the-air updates are the platform's app updates (the Expo Updates protocol, published with `fcdev updates publish`). The framework serves none and an application does not host its own.
