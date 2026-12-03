# Working rules for this repository

Java 25, Maven multi-module (`framework-*`, `examples/*`). Application framework for business
services next to the FlowCatalyst platform. Read `docs/guide/STATUS.md` for what exists.

## Documentation is part of the change

- Every change to public API or behaviour updates the matching page in `docs/guide/` and
  `docs/guide/STATUS.md` **in the same commit**, then runs `docs/guide/verify.sh` (it must print OK).
- Each guide page starts with `<!-- types: A, B -->` naming the public types it documents; the
  script fails if a name is no longer declared under `framework-*/src`. Add the types you add.
- After verifying, set `Last verified against commit <hash>` in STATUS.md to
  `git rev-parse --short HEAD` (a commit that is already an ancestor of the one you are making).
- Guide snippets must come from the examples, the tests or compiled code. Do not invent APIs. If a
  contract and the code disagree, say so in STATUS.md ("Where the guide and the contracts can
  differ"); do not silently change either.
- No Liquid markers (`{{`, `{%`) in guide pages; Jekyll would evaluate them.
- Adding a page is one line in `docs/_data/nav.yml` (`- { title: ..., path: guide/x.md }`, in the
  right group; the order there is the reading order and drives the sidebar and previous/next).
  `verify.sh` fails if a guide page is not listed or a listed path does not exist.
- Site look: `docs/_layouts/default.html`, `docs/_includes/` and the single stylesheet
  `docs/assets/css/docs.css` (the UI kit's tokens copied in as plain CSS; no Node, no theme gem).
  Use only Liquid tags and filters that GitHub Pages' Jekyll supports (`verify.sh` checks an
  allow-list) and `relative_url` on every link, because the site lives under `/framework/`.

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
- Docs-only changes need no build; run `docs/guide/verify.sh`.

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
- **Idempotent no-op use cases (`go/usecase`, `framework-usecase`):**
  - Return `usecase.NoChange[E]()` / `usecase.NoChangeBecause[E](reason)` (Go) or `Decision.noChange()` (Java) when `Execute` decides nothing needs to be written. Never disguise no-ops as `BusinessRule` errors (which pollute error metrics).
- **Unbounded tables → Partition Manager (`go/partitions`, `framework-partitions`):**
  - Every append-only or unbounded operational, audit, decision, outbox, or idempotency/dedup table must be range-partitioned on its timestamp and registered with the framework partition manager (`partitions`) for automatic partition creation and drop-partition retention. Do not rely on ad-hoc `DELETE` sweeps for high-volume tables.
- **Relational columns vs. JSONB:**
  - Promote fields used in `WHERE`, `ORDER BY`, joins, tenant/site scoping, or pagination to real indexed relational columns on the aggregate table. Reserve `JSONB` for cohesive value objects, variable schemas, or archived snapshots — not hot query predicates.
- **Server-rendered live updates (`go/ui/fwui`, `framework-ui`):**
  - Prefer `fwui.Live` (Go) / `PushLive.stream` (Java) bridging `push.Pushes.Watch` → debounced Datastar SSE morphs instead of fixed-interval browser polling loops.

## Platform or framework, and the capabilities being added (owner rulings 2026-12-03)

- **The rule:** the platform takes only what is genuinely shared or needs central control (a count every replica of every service must share, a credential or a reputation held once, a public endpoint a provider calls, a switch an operator needs in one place). Everything else is the application's, and the framework makes it direct to write. Apply it before proposing a platform feature or a framework driver. The plan and the state of each item: `docs/implementation-plan.md`, "The next capabilities" (N1 to N9).
- **Durable timers (built in Go, `go/usecase`; Java not yet; `docs/contracts/write-path.md` section 7a):**
  - A deadline, a reminder or a process manager's timeout is a dispatch job to the application's own named dispatch endpoint with `usecase.ScheduledFor(t)`, bounded with `usecase.ExpiresAt(t)` when lateness makes it useless, added with `Plan.Dispatch` so it commits with the change that needs it. Take `t` from the injected clock.
  - Do not add an in-process timer (`time.AfterFunc`, a sleeping goroutine) or a polling loop over a due-date table for this, and do not build a workflow engine.
  - A timer cannot be taken back: its handler loads the record, decides from the state it finds, and returns `NoChange` and `Ack` when nothing is left to do. Name an `IdempotencyKey` so a use case that runs twice sets one timer.
- **Outbound mail (`docs/contracts/mail.md`: approved 2026-12-03, NOT built; Go first, then Java):**
  - Mail is always sent by the platform. Never add an SMTP client or a provider SDK (SES, SendGrid, Postmark) to the framework or to an application on it, and never a provider credential to configuration.
  - The shape to build to: message types declared in code and synced (`{application}:{subdomain}:{aggregate}:{message}`); the mail rendered in the application (templ or JTE with the i18n catalogs); a `MAIL` outbox row written by a plan step; outcomes received as platform events on a named dispatch endpoint. Limits, repeat and loop protection, the suppression list and pausing belong to the platform; do not rebuild them in a service.
  - The only local driver is `log`, allowed only when `APP_ENV` is `local` or `test`.
  - No attachments: a mail links to a presigned object-store URL. A message type is never exempt from the limits in code; only a platform operator marks a type essential.
  - Until it is built, do not document it as available, and do not add a private sender in its place.
- **Tracing and logging (built in Go 2026-12-03, `go/trace`; Java not yet; `docs/contracts/tracing.md`, `docs/guide/go/core.md`):**
  - The framework makes the spans: a request, a use case, a database statement, an outgoing HTTP attempt, a dispatch handler, a scheduled job, a loop run, a turn of `fw.EachClient`, a lock wait. Do not add a second span around one of these, and do not add another tracing library or a global tracer.
  - A span of your own is `ctx, span := trace.Start(ctx, name, attrs...)` with `defer span.End()`. Pass the `ctx` you were given on: the active span travels in it, and a call made with a fresh context falls out of the trace.
  - Log with the context (`log.InfoContext(ctx, ...)`): the line then carries `trace_id`, `span_id` and the `Context`'s fields without the call site adding them.
  - Never put on a span a value bound to a query, a request or response body, a query string, a credential, an e-mail address or a `Secret`. `span.Fail(err)` records the error's text, so keep customer data out of error text.
  - Outbox rows carry the trace context in the row's `headers` column, never in the payload (the platform refuses a batch item with an unknown key). The platform does not read the column yet, so a delivery starts a new trace.
  - Keeping every trace of one client is the feature flag `tracing-capture` (`flags.TracingCapture`, declared by the flags module, operators only). Do not declare that key, and do not build another capture switch.
  - `go vet -vettool=bin/fwvet` (analyzer `logctx`) reports a log call without the context inside a function that has one. Profiles of a running service are `http.profiling.enabled` with `http.profiling.bearer-token`; never import `net/http/pprof`.
  - Not built: the Java side, the platform's pass-through.
- **Planned, not built** (each needs its contract first; do not hand-build a private substitute, and do not write guide pages for them): an MCP adapter over typed operations (a marked operation served as a tool through the same validation, permission and audit path), metering and billing (usage as an outbox row; counters and quotas on the platform), tenant lifecycle (a client registry; onboarding, suspension and offboarding hooks), data protection (field-level encryption with a key per client, erasure), object-store presigned URLs and multipart uploads, long-running operations (an operation record, `202`, a resumable dispatch job, progress over push), the application template (`fw new`, with a React Native app type).
- **Not wanted, by ruling:** a query builder, an ORM, a container, discovery or macro code generation, and (2026-12-03) a task or fan-out helper: several things at once is an `errgroup` written out with a limit and a `recover` (`docs/go/design.md` section 1.5, `go/fw/concurrent_example_test.go`); in Java `PerClient.each` stays in order. Static queries are checked SQL (sqlc in Go, the Maven plugin in Java); dynamic ones use `database.Filter` or go-jet.
- **Phone apps:** over-the-air updates are the platform's app updates (the Expo Updates protocol, published with `fcdev updates publish`). The framework serves none and an application does not host its own.
