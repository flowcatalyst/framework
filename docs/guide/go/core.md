<!-- types: App, Declarer, Boot, BuildFunc, Serve, ServeFunc, Running, StartupError, InstancesHandle, MigrationSet, CommandFunc, Criticality, HealthCheck, HealthReport, HealthResult, Setting, Handle, Secret, Values, Instances, Instance, Section, Problem, Context, ClientResult, PanicError, Options, Tick, Gate, Ran, Skipped, Lost, Loops, Registry, Counter, Gauge, Timer, LogLevel, LogFormat, TraceExporter, Tracer, Exporter, Fielder, Origin -->
# Go: the application and config

Packages `fw`, `config`, `background` and `metrics` are the Go counterpart of `framework-core`: the
lifecycle, configuration, `Context` and ids, health, background loops and metrics. The contracts
are the same ([core](../../contracts/core.md),
[background and metrics](../../contracts/background-and-metrics.md)); the API is shaped for Go
([design](../../go/design.md) section 1). Snippets come from `go/examples/locks-demo` and the
packages' tests.

## No container: declare, then build

There is no service container and no lookup by type. Each capability package has a `Declare`
function that registers its settings, instance sections and migration sets on the `fw.App` and
returns a typed handle. The application then builds its services in one function, passing each
its dependencies, so a missing dependency is a compile error (from `examples/locks-demo/demo.go`):

```go
func declare(app *fw.App) declared {
	d := declared{
		db:    database.Declare(app),
		redis: redisfw.Declare(app),
		locks: locks.Declare(app),
	}
	dblock.Declare(app) // the fw_lock migration
	return d
}
```

```go
dbs, err := database.Connect(ctx, b, d.db)
if err != nil {
	return nil, err
}
if err := database.Migrate(ctx, b, dbs); err != nil {
	return nil, err
}
clients, err := redisfw.Connect(ctx, b, d.redis)
if err != nil {
	return nil, err
}
all, err := locks.Build(ctx, b, d.locks,
	locks.WithStore("main", dblock.Store(dbs)),
	locks.WithStore("shared", redislock.Store(clients)),
	locks.DefaultStore("main"))
```

`App.Launch(ctx, args, build)` runs, and returns the exit code:

1. **configure**: every declared setting and every instance section (its keys, declared
   with `fw.Declarer.Instances`) is checked, as are the removed keys and claimed components below; every problem is reported at once as a
   `*fw.StartupError` (exit 1);
2. **build**: the `BuildFunc` constructs the services and registers lifecycle work on the `*fw.Boot`
   (`Health`, `Loop`, `OnStarted`, `OnShutdown`, `Command`); it returns what to serve (`fw.Serve`,
   usually the HTTP server, or a `ServeFunc`);
3. a first argument claimed with `Boot.Command` runs that command after build, without started
   actions, loops or serving, then shuts down;
4. **start**: the started actions in registration order, then the loops, then serve;
5. it runs until SIGTERM or SIGINT, or until serve returns;
6. **shutdown**: not ready from then on; loops stopped **first**; serve cancelled and waited for;
   then the shutdown actions in **reverse** registration order, each bounded by
   `app.shutdown.drain` (an overrun is logged and abandoned, a failure logged, the rest still run).

Tests use `App.Start(ctx, build)`, which returns a `*fw.Running` (`Health`, `Ready`, `Done`,
`Shutdown`). A build that fails runs the shutdown actions registered so far. A panic in build, a
started action, a command or serve is recovered and treated as a failure. Declaring after `Launch`
or `Start` began panics.

What is lost against Java, as in Rust: problems found while building (a database that does not
answer) stop at the first failing component; configuration problems are still reported together.
There is no `override`: a `build` takes the collaborators a test replaces as parameters (the demo's
`deps`).

## Config

Settings are immutable descriptors with a type; `config.Declare` returns the handle that reads the
value after configuration:

```go
drain: config.Declare(d, config.Duration("app.shutdown.drain",
	"Time each shutdown step may take before it is logged as overrun.").WithDefault(10*time.Second)),
```

`handle.Get(b)` cannot fail for a required setting or one with a default; `Lookup` returns
`(value, false)` for an optional one. Types: `String`, `Int` (32 bits), `Int64`, `Bool`, `Duration`
(`500ms`, `30s`, `5m`, `2h`, `1d`, ISO-8601), `URL`, `StringList`, `SecretValue` and `Enum`. The
rules are the Java framework's, checked against `conformance/config/config.json` (every entry
passes): sources from the default, `config/application.yaml`, `config/application-{env}.yaml`,
`config/secrets.local.yaml` (only for `APP_ENV` `local` or `test`) to environment variables named
after the key; every problem at once with the Java texts; two keys reading one environment variable
refused.

`config.Secret` prints `Secret[****]` through every `fmt` verb and `slog`, and refuses to be
encoded as JSON; `Reveal` gives the value, `Matches` compares SHA-256 digests in constant time.

**Instance sections are checked at configure time**, which Java does when building: a capability
declares the keys of its instances (`fw.Declarer.Instances`; there is no driver registry, one
schema for every instance), so an unknown or malformed key, a missing default and so on are reported with the other configuration problems. An
instance exists only when a file names it; its values may then come from the environment
(`DATABASE_INSTANCES_MAIN_URL`).

**Removed keys and claimed components** (config-and-code contract section 5). A key whose
behaviour moved to code (`locks.*`, `database.instances.*.driver`, `http-clients.instances.*.retry`,
and the rest of `config.FrameworkRemovedKeys()`) fails start-up with `moved to code: ...`, in a file
or as the environment variable derived from it. A module claims a component with
`Declarer.ClaimComponent` (the core claims `app`): any key under it that no module declares fails
start-up as unknown, listing the declared ones. Range checks are part of a setting
(`Setting.Checked(config.Between(lo, hi))`): a value out of range is a problem naming the key, never
corrected silently.

**Allowed difference:** a YAML file with a duplicate key is refused (`invalid YAML: ... mapping key
"k" already defined ...`), where the Java reader keeps the last value. No config vector case has a
duplicate key, so the difference is recorded here and in STATUS, not in the vector.

## Context and ids

`fw.Context` holds the client and correlation id (always), the principal, application, causation
and execution ids and the permissions (`HasPermission` uses the platform's wildcard rule). It is
passed explicitly beside `context.Context`, never stored in one. `fw.Ids` generates TSIDs
([Go overview](index.md)).

- `fw.PlatformClient` is `_platform`, "no particular client": the client of a receiver run whose
  delivery named none and of every scheduled-job firing (`auth.PlatformClient` and
  `flowcatalyst.PlatformClientID` are the same value). A dispatch job written in its context names
  no client.
- `cx.SubjectName()` returns the principal's display name when the auth layer knew it: a field
  worker's (the token's `name`), a user's when the token carries one. It is for showing and recording
  who did something; it identifies nobody (use `Principal`) and grants nothing. `cx.Actor()` stays the
  operator acting as the principal (the `act` claim). `WithSubjectName(name)` sets it (set it after the
  principal: a new principal drops it, `ForClient` keeps it).
- `fw.ServiceContextFor(client, principal)` is the context of work a service does for a client with no
  platform principal behind it, such as a provider's webhook matched to its client by the provider's
  reference: the principal of kind `PrincipalService`, a new correlation id, no permissions. The use
  case it runs authorizes with `usecase.RequireService(cx)` ([write path](write-path.md)):

```go
cx := fw.ServiceContextFor(fw.MustClientID("acme"), fw.MustPrincipalID("svc_uber"))
```

### Work for one client after another

A scheduled job's context is the platform's (`_platform`) and a background loop has none, but the work
goes through use cases, which are scoped to one client ([core contract](../../contracts/core.md) section 3a).
`cx.ForClient(client)` copies the context for another client and keeps the principal, its kind, the
application, the correlation, causation and execution ids and the permissions; it panics on the zero
client or the zero `Context`. `fw.EachClient(ctx, log, base, clients, task)` is Java's `PerClient.each`:
it runs `task(ctx, cx)` for each client in order with `base.ForClient(client)`, each client once, and
returns a `[]fw.ClientResult[R]` (client, value, error) in the order the clients ran:

```go
res := fw.EachClient(ctx, log, base, clients, func(ctx context.Context, cx fw.Context) (string, error) {
	done, err := d.Run(ctx, cx, cmd{Name: "swept-" + cx.Client().String()})
	return done.Event().Name, err
})
```

(from `usecase/runner_test.go`, `TestEachClientRunsUseCasesPerClientAndAuthorizeDecidesPerClient`). A task that
returns an error, or panics (`*fw.PanicError`), is logged to `log` (nothing when `log` is nil) and recorded
as failed for that client; the others still run. It stops starting clients once `ctx` is done; clients not
started are absent. Where the clients come from is the application's: one deliberate, unscoped query that
returns client codes, then every read and write is scoped to the client in hand. `ForClient` does not
check that the principal may act for the client; the use case's `Authorize` does, as for any caller.
Differences from Java: a slice instead of an ordered map; `ctx` done instead of thread interruption; a
panic is recorded as failed (Java records only exceptions).

### Several things at once

`EachClient` runs one client after another on purpose. To do several independent things at the same
time (price twenty lines, call three services for one page), write an `errgroup` out where you need
it. The framework has **no helper** for this, by ruling
([design](../../go/design.md) section 1.5): the lines a helper would hide are the decisions a reader
needs to see. From `go/fw/concurrent_example_test.go`:

```go
func priceAll(ctx context.Context, skus []string) ([]int, error) {
	prices := make([]int, len(skus)) // a slot per piece of work, so no lock is needed

	g, ctx := errgroup.WithContext(ctx) // the first error cancels ctx for the rest
	g.SetLimit(4)                       // always a limit: every piece may hold a connection
	for i, sku := range skus {
		g.Go(func() (err error) {
			// A panic in a goroutine you start ends the whole process, not only this request,
			// unless it is recovered here.
			defer func() {
				if p := recover(); p != nil {
					err = fmt.Errorf("pricing %q panicked: %v", sku, p)
				}
			}()
			prices[i], err = priceOf(ctx, sku)
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	return prices, nil
}
```

Four rules, each a line above:

| Rule | Why |
|---|---|
| Set a limit | Outside a transaction every piece takes its own database connection. Ten pieces hold ten, and a few such requests empty the pool |
| Recover in each goroutine | The framework recovers a panic in a handler, a use case, a job and a loop, but only on their own goroutine. A panic on one you started ends the process, and `errgroup` does not catch it |
| A slot per piece | Each goroutine writes only its own element, so there is nothing to lock |
| Never share a transaction | A transaction is one connection and cannot be used by two goroutines. Do not fan out inside a use case's `Execute` on its transaction: read what you need first, then decide |

This form is all or nothing: the first error cancels the rest. When every item should report its own
outcome and the others carry on, that is what `EachClient` does for clients; for other items collect
an error per slot instead of returning it.

## Health

`b.Health(name, fw.Critical or fw.Informational, check)`; each check runs with
`app.health.timeout` and reports `Up`, `Down` (the error's text) or `TimedOut`. `IsReady` looks at
the critical checks only; `app.health.critical` and `app.health.informational` override by name
(a name in both fails start-up, an unmatched name is a WARN). `database:<name>` and `redis:<name>`
are critical; `background:<name>` informational unless the loop's `Options.Critical`.

## Background loops

```go
b.Loop("sweeper", background.Options{Interval: 50 * time.Millisecond, Gate: gate},
	func(ctx context.Context, _ background.Tick) error {
		<-ctx.Done()
		x.trace("loop stopped")
		return nil
	})
```

A loop waits `InitialDelay`, runs, then waits `Interval` after the run ended (never overlapping).
An error is logged, with [the fields of an error](#an-error-on-a-log-line), and the loop continues;
a **panic** is recovered, logged, and ends the loop with its health check down (Java's `Error`). A `Gate` decides each run: `Ran`, `Skipped` or `Lost`;
`locks.Gate` admits only the holder of a lock. Metrics `fw_background_runs_total{loop,outcome}` and
`fw_background_run_duration_seconds{loop}`.

`Jitter` spreads the waits, so replicas started together do not all run at the same moment: each
wait is `Interval` lengthened or shortened by a random amount up to `Jitter`, which must be less
than `Interval`. The initial delay is not spread. From `go/background/jitter_test.go`, a loop that
runs every 40 to 80 seconds:

```go
const interval, jitter = time.Minute, 20 * time.Second
```

```go
e.register(t, "spread", background.Options{Interval: interval, Jitter: jitter, InitialDelay: time.Second},
```

A loop has **no last run at shutdown**. Loops stop first, before the server drains, so a last run
would miss what the requests still in flight do. Register work that must happen once when the
application stops (writing out what requests buffered, for example) with `b.OnShutdown`, which
runs after the server drained. Java has neither `Jitter` nor a different rule here yet.

## Metrics

`b.Metrics()` is the application's `*metrics.Registry` (never global): `Counter`, `Gauge`,
`GaugeFunc`, `Timer`, families with fixed label names and `With(values...)` per series; the naming,
label and cardinality rules of the contract; `metrics.WritePrometheus` writes the text exposition
byte for byte as the Java writer (numbers in Java's `Double.toString` form); `metrics.Handler`
serves it, with an optional bearer token compared as digests. `app.metrics.driver` is `memory` or
`noop`; `app.metrics.max-series` bounds each family.

## Logging

The application's logger writes one line per record to standard error. `b.Logger(module)` returns it
with `module` on every line. Two settings apply to it:

| Setting | Default | Values |
|---|---|---|
| `app.log.level` | `info` | `debug`, `info`, `warn`, `error`; read at start-up |
| `app.log.format` | `json` | `json`, or `text` for a terminal. `text` is a start-up problem unless `APP_ENV` is `local` or `test` |

A logger given in code (`fw.WithLogger`) is used as it is: the two settings do not apply to it.

**A line logged with the request's context carries the request's fields without the call site
adding them**: `trace_id` and `span_id` of the active span, and the fields of the `Context`
(`client`, `correlation_id`, and the principal, application, causation and execution ids when
present). `fw.WithLogContext(ctx, cx)` places a `Context`'s fields on `ctx`; from
`go/fw/tracing_test.go`:

```go
cx := fw.ContextFor(fw.MustClientID("acme"))
ctx, root := b.Tracer().Root(t.Context(), trace.Server, "GET /orders")
ctx = fw.WithLogContext(ctx, cx)
log := b.Logger("orders")

log.InfoContext(ctx, "with the context")
```

That line holds `trace_id`, `span_id`, `client`, `correlation_id` and `module`. A line logged
without the context (`log.Info`) gains none of them, and a line that also passes `cx.LogAttrs()`
does not repeat a field. This is the only thing the framework reads from a `context.Context` value
besides the active span: the `Context` itself stays an explicit argument, and no rule, permission
or client is ever decided from `ctx`.

**Not built yet:** the framework's own modules do not call `WithLogContext` or start a span, so
today the fields appear only where application code does what the snippet does. The route, receiver
and loop wiring is the next part of the [tracing contract](../../contracts/tracing.md).

### An error on a log line

Package `errlog` describes an error for a log line. The framework uses it wherever it logs a failure
(the use-case runner, the HTTP error mapping, a dispatch or scheduled-job handler, a loop run, a turn
of `EachClient`), so every failure reads the same, and an application uses the same call for its own
lines. From `go/errlog/example_test.go` (`Args` is `Attrs` for the methods that take `...any`):

```go
	err := fmt.Errorf("reading rates.csv: %w", errors.New("unexpected end of file"))

	log.LogAttrs(ctx, slog.LevelError, "import failed", errlog.Attrs(err)...)
	log.ErrorContext(ctx, "import failed", errlog.Args(err)...)
	// Output:
	// level=ERROR msg="import failed" error="reading rates.csv: unexpected end of file" error_type=*errors.errorString
	// level=ERROR msg="import failed" error="reading rates.csv: unexpected end of file" error_type=*errors.errorString
```

| Field | What it holds |
|---|---|
| `error` | the whole text, with the context added by `fmt.Errorf("...: %w", err)` on the way up |
| `error_type` | the Go type that failed: the first error in the chain that is not such context, so `*pgconn.PgError` under "loading order 7" |
| `error_kind`, `error_code` | from a `*usecase.Error` (`INTERNAL`, `RATES_UNAVAILABLE`); `error_code` also from a `*httpfw.Error` |
| `error_origin` | where the error was made: the function, file and line that called `usecase.NotFound`, `httpfw.NewError` and the rest |
| `error_cause`, `error_cause_type` | the cause an error carries outside its own text ([`WithCause`](write-path.md#errors-carry-a-cause-and-where-they-were-made)) |

From `go/usecase/errlog_test.go`, the fields of an `INTERNAL` with a cause that was wrapped with
context on its way up:

```go
	got := logFields(fmt.Errorf("pricing the line: %w", internal))
	for k, want := range map[string]string{
		errlog.KeyError:     "pricing the line: " + internal.Error(),
		errlog.KeyType:      "*usecase.Error",
		errlog.KeyKind:      "INTERNAL",
		errlog.KeyCode:      "RATES_UNAVAILABLE",
		errlog.KeyOrigin:    internal.Origin().String(),
		errlog.KeyCause:     cause.Error(),
		errlog.KeyCauseType: "*errors.errorString",
	} {
```

An error type of your own adds its fields by implementing `errlog.Fielder` (`LogFields()
[]slog.Attr`); give only what is safe to log, such as codes and ids, never a value a caller sent.
`errlog.Here(1)` in its constructor records the `Origin`.

**One failure is one `ERROR` line.** A failure is logged where the framework first catches it and
the error then says so (`errlog.Reported(err)`): the runner logs every `INTERNAL` it returns, and
the HTTP layer logs a `5xx` only when nobody did. An expected outcome (a `4xx`, a business rule,
`NotFound`) is never an `ERROR`; it is on the [access line](http.md#what-is-logged-for-a-failed-request).
This is Go only so far ([tracing contract](../../contracts/tracing.md) section 9, rules 7 and 8).

## Tracing settings

`b.Tracer()` is the application's `*trace.Tracer` (never global). With `tracing.exporter: none`, the
default, it makes and propagates ids and records nothing. With an exporter, the spans of each
request, delivery or run are recorded in memory and **kept** when one of them is an error, when the
root lasted at least `tracing.slow-threshold`, or when the trace id falls inside
`tracing.sample-ratio`; the rest are dropped.

| Setting | Default | Meaning |
|---|---|---|
| `tracing.exporter` | `none` | `none`, `otlp`, or `log` (one DEBUG line per span; a start-up problem unless `APP_ENV` is `local` or `test`) |
| `tracing.otlp.endpoint` | none | the collector's `http` or `https` URL, required by `otlp`; `/v1/traces` is used when it has no path |
| `tracing.otlp.headers` | none | a secret: `Name=value` pairs separated by commas, sent with every export |
| `tracing.sample-ratio` | `0.1` | a number from 0 to 1: the share of traces kept whatever happens in them |
| `tracing.slow-threshold` | `2s` | `0` turns the rule off |
| `tracing.queue-size` | `2048` | kept spans that wait to be exported; more are dropped and counted |
| `tracing.max-spans` | `512` | spans recorded for one request, delivery or run |
| `tracing.max-part-age` | `10m` | how long a long run's spans are held before they are decided |
| `tracing.database` | `true` | whether each database statement is a span; statements are timed as metrics either way |

`fw.WithTraceExporter(e)` sends the kept spans to a `trace.Exporter` given in code in place of the
setting, and `fw.WithVersion(v)` names the `service.version` of the exported spans. Kept spans wait
in a bounded queue that never blocks a request: they are sent in batches every 5 seconds, a failed
export is tried twice more and then dropped, and what is left is sent as the last shutdown action.
`fw_tracing_spans_total{result}`, `fw_tracing_parts_total{kept}` and
`fw_tracing_export_duration_seconds` count it, and the informational health check `tracing` is down
after three failed exports in a row.

## What is traced

The framework makes these spans itself; an application switches none of them on and cannot rename
them. A span is an error only for something unexpected, and the message of a framework span is
fixed text, never an error's own, because that text can repeat a bound value or an address.

| Span | Name | Made by |
|---|---|---|
| A request | `{METHOD} {route pattern}` | `httpfw`. It continues the caller's `traceparent` and writes its own on every response. `5xx` and a panic are errors |
| A use case | `usecase {name}` | the runner, one per `Run`, with `fw.usecase.outcome`; a conflict retry is an event. Only an internal failure is an error |
| A statement | `db {query name}`, else `db {FIRST KEYWORD}` | the pool of `database.Connect`, with the statement text and **never the bound values** |
| An outgoing call | `{METHOD} {service}` | `httpclient`, one per attempt; the attempt carries the span's `traceparent` |
| A dispatch handler | `dispatch {pattern}`, or `dispatch {endpoint} {pattern}` | the receiver, inside the request's span |
| A scheduled job | `job {code}` | the receiver's runner: a root that links to the request that delivered the firing |
| A loop run | `loop {name}` | `b.Loop`: a root per run; a run its gate skipped makes none |
| A client's turn | `client turn` | `fw.EachClient`, one per client; the turn's log lines carry its client |
| A lock wait | `lock service`, `lock client` | `locks`, only when an acquire had to wait |

Start a span of your own with `trace.Start(ctx, name, attrs...)` and end it with `End`; it does
nothing on a context without a trace. `span.Fail(err)` marks it an error with the error's text, so
keep customer data out of that text.

**Across the outbox.** Every outbox row (event, dispatch job, push, audit) written inside a trace
carries the trace context of the span that wrote it in the row's `headers` column, beside the
payload and never in it. The platform does not read that column yet, so today a delivery starts a
new trace and the two halves are joined by the correlation id. When the platform carries it, a
delivery continues the producer's trace, and one that arrives more than an hour after its row was
written starts a new trace that links back.

**Keeping more.** Besides errors, slow work and the share, a part is kept when:

- the feature flag `tracing-capture` is on for its client. The flags module declares the flag
  (`flags.TracingCapture`; `flags.Declare` adds it and `flags.Build` hands it to the tracer). It is
  off by default and for operators only. It has no expiry: `fw_tracing_capture_clients` and
  `fw_tracing_capture_all` say what it is on for, so alert on one left on;
- the request carries `X-Trace-Keep: 1` and its caller holds `{application}:admin:tracing:capture`;
- a caller the application verified kept it: a delivery whose signature passed or that presented
  the receivers' bearer token, or a request with a platform service token. Anyone else's `sampled`
  flag is ignored.

**Database metrics**, recorded whether or not tracing is on:
`fw_db_query_duration_seconds{database,query}`, `fw_db_query_errors_total{database,query}` (not a
cancelled caller, a retryable conflict or a constraint), `fw_db_pool_connections{database,state}`
and `fw_db_pool_wait_duration_seconds{database}`. `query` is a generated query's name or the
statement's first keyword, so it is a fixed set.

**Log with the context.** `go vet -vettool=bin/fwvet` reports a `slog` `Info`, `Warn`, `Error` or
`Debug` call made directly inside a function that has a `context.Context` parameter: use
`InfoContext(ctx, ...)` so the line carries its trace and `Context` fields. The profiling endpoints
are described with the [HTTP server](http.md).

**Seeing traces.** Nothing has to be installed for the ids to travel: they are on every request,
outbox row and log line with the default `tracing.exporter: none`. To see spans as a timeline, point
`tracing.otlp.endpoint` at anything that accepts OTLP over HTTP: Jaeger, Grafana Tempo, an
OpenTelemetry Collector or a hosted backend. A local Jaeger is one container
(`docker run -p 4318:4318 -p 16686:16686 jaegertracing/jaeger`), with
`TRACING_EXPORTER=otlp` and `TRACING_OTLP_ENDPOINT=http://127.0.0.1:4318`; its pages are on port
16686. The exporter was checked against Jaeger 2.1.0.

**What is not built:** the Java side, and the platform's part.