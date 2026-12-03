<!-- types: Appender, Load, LoadedCheck, LoadedExecute, DispatchJob, Aggregate, AggregateId, Repository, Tx, UseCase, UseCases, UseCaseResult, UseCaseError, ErrorOrigin, ErrorLog, ErrorKind, Check, Authorize, Execute, Decision, Plan, Rejected, ConflictPolicy, DomainEvent, EventMetadata, EventType, Events, AuditData, AuditEntry, Sink, OutboxWriter, OutboxModule, UseCaseModule, Jdbc, Row, RowMapper, Ids, Context, Database, Databases, MigrationSet, Push -->
# The write path

All behaviour that changes data goes through a **use case**. A use case validates, authorizes,
loads, decides, and returns a *plan*; one runner then applies the plan in a single transaction,
together with the domain events and an audit row. Application code never begins, commits or rolls
back a transaction.

The running example is `examples/orders-demo`: an `Order` with `OrderLine`s and three use cases,
`placeOrder`, `addLine` and `cancelOrder`.
[Source](https://github.com/flowcatalyst/framework/tree/main/examples/orders-demo/src).

## The modules

```java
App.builder()
    .module(new DatabaseModule())
    .module(new OutboxModule())     // the outbox table and OutboxWriter
    .module(new UseCaseModule())    // provides Events and UseCases
    .module(new OrdersModule());    // yours: migrations and use cases
```

`UseCaseModule` provides `UseCases` (the runner, on the **default** database instance) and `Events`
(makes event metadata). `OutboxModule` provides `OutboxWriter` and contributes the `outbox_messages`
migration under module id `outbox`. Your module contributes its own migrations and provides its use
cases (see `OrdersModule`):

```java
@Override
public void register(AppBuilder app) {
  MigrationSet.contribute(app, OrdersModule.class, "db/migration/orders");
  app.provide(
      OrderUseCases.class,
      lookup ->
          new OrderUseCases(
              new OrderRepository(),
              lookup.get(Databases.class).defaultInstance(),
              lookup.get(Events.class),
              lookup.get(Ids.class),
              OrderUseCases.Policies.defaults()));
}
```

Use cases run against the default database instance only.

## 1. Aggregates

An aggregate is a record implementing `Aggregate`: `id()` (a typed id), `client()` (the `ClientId`
it belongs to) and `version()` (a `long`; `0` for an aggregate not yet stored). It holds what its
rules need to decide. Methods that change it **return a new value** and write nothing. Child
collections belong to the aggregate: they are saved with it and covered by its version.

```java
public record OrderId(String value) implements AggregateId {}

public record Order(
    OrderId id, ClientId client, long version, String customer,
    OrderStatus status, List<OrderLine> lines)
    implements Aggregate {

  public static Order place(OrderId id, ClientId client, String customer) {
    return new Order(id, client, 0, customer, OrderStatus.OPEN, List.of());
  }

  public Order withLine(OrderLine line) { ... }   // returns a new Order
  public Order cancel() { ... }
}
```

Ids are typed records, usually a prefix and a TSID: `new OrderId(ids.generate("ord"))` gives
`ord_` plus 13 time-ordered characters, monotonic within the application.

## 2. Repositories

You write the repository, with explicit SQL (or [checked SQL](checked-sql.md)). It implements
`Repository<I, A>`:

| Method | Runs in | Contract |
|---|---|---|
| `Optional<A> find(Database db, ClientId client, I id)` | no transaction | filters by `client_id`; returns the aggregate with the stored version |
| `void insert(Tx tx, A a)` | the attempt's transaction | stores `a` with version `1` |
| `int update(Tx tx, A a)` | the attempt's transaction | `UPDATE ... SET version = <a.version() + 1> ... WHERE id = ? AND client_id = ? AND version = <a.version()>`, then writes children; **returns the root update's row count** |
| `int delete(Tx tx, A a)` | the attempt's transaction | `DELETE ... WHERE id = ? AND client_id = ? AND version = ?`; returns the row count |

`tx.connection()` gives the `java.sql.Connection` to write on. The runner calls `insert` when
`version() == 0` and `update` otherwise. This is the whole of the repository from the example:

```java
@Override
public int update(Tx tx, Order order) throws SQLException {
  Connection c = tx.connection();
  int rows =
      OrderSql.updateOrder(
          c, order.version() + 1, order.customer(), order.status(),
          order.id(), order.client(), order.version());
  if (rows == 1) {
    OrderSql.deleteLines(c, order.id());
    writeLines(c, order);
  }
  return rows;
}
```

### Optimistic locking

A row count of `0` from `update` or `delete` means the aggregate is **stale**: someone else
committed a change since it was loaded. The version is on the root row; because the lines are
rewritten together with it, adding a line bumps the order's version, so a concurrent edit of
the header conflicts (this is exercised in `OrdersDemoTest`). A count above `1` is a bug and fails
the attempt as `INTERNAL`.

You need a `version BIGINT NOT NULL` column and the `WHERE ... AND version = ?` guard in every
update; the framework cannot add them for you.

## 3. Use cases

A use case is defined once, with a builder, and run many times (abridged from `OrderUseCases`). `UseCase.named(name, CommandType.class, EventClass.class)`
starts it; the name matches `[a-z][a-z0-9-]*` and appears in logs and the audit row.

```java
UseCase.named("add-line", AddLine.class, OrderLineAdded.class)
    .validate(
        (context, command) ->
            command.quantity() <= 0
                ? Optional.of(UseCaseError.validation("QUANTITY_INVALID", "The quantity must be positive."))
                : Optional.empty())
    .authorize(PRINCIPAL_REQUIRED)
    .conflict(ConflictPolicy.retry(3, Duration.ofMillis(25)))
    .execute(
        (context, command) -> {
          Optional<Order> found = repository.find(database, context.client(), new OrderId(command.orderId()));
          if (found.isEmpty()) {
            return Decision.reject(UseCaseError.notFound("ORDER_NOT_FOUND", "There is no such order."));
          }
          Order updated = found.get().withLine(newLine);
          return Plan.save(updated, repository, new OrderLineAdded(...));
        });
```

| Part | Required | Contract |
|---|---|---|
| name | yes | `[a-z][a-z0-9-]*` |
| `validate(Check)` | no | checks the command's shape without loading data; returns `Optional<UseCaseError>` |
| `authorize(Check)` | **yes** | resource-level access check, same shape. `Authorize.PUBLIC` declares an operation deliberately open. Calling `execute(...)` without one throws `IllegalStateException` when the use case is *defined* |
| `conflict(ConflictPolicy)` | no | `ConflictPolicy.fail()` (the default) or `ConflictPolicy.retry(maxAttempts, backoff)` |
| `load(Load, whenMissing)`, `authorizeLoaded(LoadedCheck)` | no | a use case on one stored record: the runner loads it once per attempt, the record-level check sees it, and `execute(LoadedExecute)` receives it (below) |
| `execute(Execute)` | yes | loads what it needs (once), applies the rules, returns a `Decision` |

A `Check<C>` is `Optional<UseCaseError> check(Context context, C command) throws Exception`. Each
phase receives the `Context` and the command. **Load once**: `execute` finds each aggregate once;
if it needs fresher state the attempt has failed and runs again from the start.

The authorize step in the example, a `Check<Object>` shared by all three use cases:

```java
private static final Check<Object> PRINCIPAL_REQUIRED =
    (context, command) ->
        context.principal() == null
            ? Optional.of(UseCaseError.authorization("PRINCIPAL_REQUIRED", "Sign in to change orders."))
            : Optional.empty();
```

There is **no built-in permission model** (roles and permissions arrive with login and sessions;
see [STATUS](STATUS.md)). Authorize is your own check of the `Context`.

Two checks ship with the framework. `Authorize.PUBLIC` declares an operation open to anyone.
`Authorize.SERVICE` grants only a service principal (`PrincipalKind.SERVICE`: the receivers'
contexts, and `Context.ofService(client, principal)` for an inbound webhook the application
verified itself), and refuses everyone else with `AUTHORIZATION` / `SERVICE_REQUIRED`; inside your
own check, `Authorize.requireService(context)` returns the same `Optional<UseCaseError>`
(`UseCaseDefinitionTest`):

```java
UseCase.named("record-delivery", RecordDelivery.class, DeliveryRecorded.class)
    .authorize(Authorize.SERVICE)            // a courier's webhook, never a person
    .execute(...);

// in the webhook handler, after checking the provider's signature:
Context ctx = Context.ofService(new ClientId("acme"), new PrincipalId("svc:courier-webhook"));
useCases.run(recordDelivery, ctx, command);
```

### A rule that needs the record: `load` and `authorizeLoaded`

`authorize` is permission-level: it sees the command and the context, not the stored record. A rule that
depends on the record belongs after the load. Declare the load in the builder and the record-level check
next to the other access checks (`TicketUseCases.defineAddComment`):

```java
UseCase.named("add-comment", AddComment.class, TicketCommented.class)
    .validate(...)
    .authorize(requires(Permissions.COMMENT))
    .conflict(policy)
    .load((context, command) -> load(context, command.ticketId()), TICKET_NOT_FOUND)
    .authorizeLoaded(
        (context, command, ticket) ->
            context.hasPermission(Permissions.WORK) || requester(context).equals(ticket.requesterId())
                ? Optional.empty()
                : Optional.of(UseCaseError.authorization("NOT_YOUR_TICKET", "You may comment only on tickets you opened.")))
    .execute((context, command, ticket) -> ...);
```

The order is validate, authorize, load, authorizeLoaded, execute. A missing record is the error you gave
`load` and nothing after it runs; a refusal from `authorizeLoaded` is the result and `execute` does not
run; a retry after a conflict loads and checks again. `authorizeLoaded` is optional (a load with no
record-level rule is fine), and `authorize` is still required. Answer with the not-found error from
`authorizeLoaded` when the rule must not reveal that the record exists. A throwing `load` is `INTERNAL`
`LOAD`; a throwing check is `INTERNAL` `AUTHORIZE`.

### Plans

`execute` returns a `Decision`: either `Decision.reject(UseCaseError)` (a `Rejected`, nothing is
written) or a `Plan`:

- `Plan.save(aggregate, repository, event)`: insert (version 0) or update.
- `Plan.delete(aggregate, repository, event)`.
- `Plan.emit(event)`: an event with no aggregate write.
- `.andSave(...)`, `.andDelete(...)`, `.andEmit(event)` add further steps.
- `.andDispatch(DispatchJob)` adds a dispatch job for the platform, written to the outbox in the
  same transaction ([Dispatch jobs](#dispatch-jobs)).
- `.andAppend(row, appender)` adds an append-only row, written in the same transaction
  ([Append-only rows](#append-only-rows)).
- `.andPush(Push.of(topic, type, data))` adds a [push to clients](push.md): a row of
  `fw_push_outbox`, written in the same transaction right after the steps added so far, for the
  context's client, and sent only if the transaction commits. It is not an event (not audited, never
  the result). An invalid push, or data over `push.max-data-bytes`, fails the run as `INTERNAL` /
  `INVALID_PUSH`; a failure writing it is `INTERNAL` / `PUSH`.

Every plan carries at least one event; the **first is the use case's result**. Events are written
in step order. `Plan.save` is generic in the aggregate type, so the repository must match it.

### Append-only rows

Some rows are only ever inserted: an activity log line, a live-update record, a projection row.
They are not aggregates (nobody loads, changes or deletes them), so they need no version, produce no
event and must not become the audit row's subject. Write them with an `Appender<R>`, a function
`void append(Tx tx, R row) throws SQLException`, and add them to the plan (`RunnerTest`):

```java
static final Appender<LogLine> LOG =
    (tx, line) -> {
      try (var st = tx.connection().prepareStatement("INSERT INTO thing_log (thing_id, note, things_then) SELECT ?, ?, count(*) FROM thing")) {
        st.setString(1, line.thingId());
        st.setString(2, line.note());
        st.executeUpdate();
      }
    };

return Plan.save(a, repo, eventFor(c, THING_CREATED, a))
    .andAppend(new LogLine(a.id().value(), cmd.name() + "-a"), LOG)
    .andSave(b, repo, eventFor(c, THING_CREATED, b))
    .andAppend(new LogLine(b.id().value(), cmd.name() + "-b"), LOG);
```

- An append is written **in plan order**: right after the steps added before it (so it may refer
  to an aggregate the plan just inserted) and before the steps added after it, in the attempt's
  transaction. A failed attempt rolls it back with everything else; a retried one writes it again.
- It is never version-checked (the runner ignores what the appender did) and never the audit row's
  subject: the audit row still names the plan's first aggregate, or the first event's subject.
- A plan still needs at least one step, the use case's result event; appends alone are not a plan
  (`new Plan<>(...)` with appends and no step throws `IllegalArgumentException`, and `andAppend` is
  only offered on a plan that already has a step).
- A throwing appender fails the attempt like a repository: `UNIQUE_VIOLATION` for a unique
  constraint, otherwise `INTERNAL` / `PERSIST`.

**Append or aggregate?** If the application ever updates or deletes the row, or a rule reads it to
decide, it is an aggregate (with a version). If it is written once and only read by screens,
reports or other services, append it. Do not fake an append-only row as an insert-only aggregate:
it would need a version column, and placing it first would make it the audit row's subject.

## 4. Running a use case

```java
UseCaseResult<OrderEvents.OrderPlaced> placed =
    useCases.run(orders.placeOrder(), context, new PlaceOrder("Ada Lovelace"));
```

`UseCaseResult<E>` is sealed: `Committed(E event)` or `Failed(UseCaseError error)`. It never throws
for an expected outcome.

```java
return switch (result) {
  case UseCaseResult.Committed<?> ok -> "committed " + ok.event().metadata().type();
  case UseCaseResult.Failed<?> failed -> failed.error().kind() + " " + failed.error().code();
};
```

One attempt:

1. `validate`, then `authorize`; the first error is the result.
2. `execute` (with a load phase: `load`, then `authorizeLoaded`, then `execute`); a rejection is the result.
3. Every aggregate in the plan must belong to `context.client()`. A mismatch fails as `INTERNAL` /
   `CROSS_CLIENT_WRITE`, is logged as a bug, and writes nothing.
4. Begin a transaction (READ COMMITTED) on the default database.
5. Apply the plan's writes in order, then write each event to the outbox, then one audit row.
6. Commit.

| Failure | Result |
|---|---|
| stale aggregate (row count 0) | conflict: the use case's policy applies |
| SQLSTATE `40001` or `40P01` (serialization failure, deadlock) | conflict: the policy applies |
| SQLSTATE `23505` (unique violation) | `CONFLICT` / `UNIQUE_VIOLATION`, constraint name in the details, not retried |
| any other exception from a phase, repository or the database | `INTERNAL`, code names the step (`VALIDATE`, `AUTHORIZE`, `LOAD`, `EXECUTE`, `BEGIN`, `PERSIST`, `OUTBOX`, `AUDIT`, `COMMIT`); the cause is logged, never put in the message |
| interrupted while waiting between attempts | `INTERNAL` / `INTERRUPTED`; the interrupt flag is restored |

Every failed attempt rolls back fully: a failing line insert rolls back the order header and the
outbox rows too (tested in `OrdersDemoTest`).

### Conflict policy

`fail()` returns `CONFLICT` / `STALE_AGGREGATE`. `retry(n, backoff)` runs the **whole use case
again from step 1**, up to `n` attempts in total (2 to 10), waiting `backoff` randomised between
half and one and a half times its value; when attempts run out the result is `CONFLICT` /
`STALE_AGGREGATE`. Choose per use case: adding a line is safe to repeat on fresh state, so it
retries; a cancellation made on a stale view is for the caller to decide again, so it fails.

**The default is `fail()`.** A use case that does not call `.conflict(...)` gives up at the first
conflict. That suits a person editing a form: they get `409 STALE_AGGREGATE`, reload and decide
again. It rarely suits a use case that a **receiver** (a dispatch or scheduled-job handler) or a
process step runs: nobody is there to reload, and a concurrent request or another delivery touching
the same aggregate fails the attempt where running it again on fresh state would have succeeded.
Those use cases usually want `retry`; opt in where you define them (abridged from `OrderUseCases`,
whose `Policies.defaults()` give adding a line `ConflictPolicy.retry(3, Duration.ofMillis(25))`):

```java
UseCase.named("add-line", AddLine.class, OrderLineAdded.class)
    .validate(...)
    .authorize(PRINCIPAL_REQUIRED)
    .conflict(ConflictPolicy.retry(3, Duration.ofMillis(25)))   // without this line: ConflictPolicy.fail()
    .execute(...);
```

A handler that still gets `CONFLICT` after the attempts can answer `DispatchResult.defer()` so the
platform delivers the job again later.

### Errors

`UseCaseError` is a record: `kind`, `code` (`UPPER_SNAKE`), `message` (safe to show a caller), and
`details` (a string map). Build them with `UseCaseError.validation`, `authorization`, `notFound`,
`conflict`, `businessRule` (each takes a code and a message) and `internal(code)`.

| `ErrorKind` | HTTP status (`httpStatus()`) |
|---|---|
| `VALIDATION` | 400 |
| `AUTHORIZATION` | 403 |
| `NOT_FOUND` | 404 |
| `CONFLICT` | 409 |
| `BUSINESS_RULE` | 409 |
| `INTERNAL` | 500 |

`UseCaseError` implements core's `ServiceError`, so `HttpErrors.of(error)` turns one into the error
response ([HTTP](http.md#errors)) without `framework-http` depending on the write path.

### What an error carries for the log

A `UseCaseError` has three more components. They are for the log and never reach a caller: they are
not in the message, the details or the HTTP envelope.

| Component | What it holds |
|---|---|
| `origin()` | an `ErrorOrigin`: the method, file and line that called `UseCaseError.notFound`, `conflict` and the rest (or the four-argument constructor). `null` for an `INTERNAL` the runner made from a step that threw; its code is the step |
| `cause()` | what went wrong underneath, given with `withCause(throwable)`; `null` when there is none |
| `reported()` | whether the runner already logged the error at `ERROR` |

Make an `INTERNAL` with its cause instead of logging the cause by hand beside it. From
`UseCaseErrorLogTest`:

```java
    ConnectException cause = new ConnectException("dial 10.0.0.7:443: connection refused");
    UseCaseError internal = UseCaseError.internal("RATES_UNAVAILABLE").withCause(cause);
    assertThat(internal.cause()).isSameAs(cause);
    assertThat(internal.message()).isEqualTo("The operation could not be completed (RATES_UNAVAILABLE).");
    assertThat(internal.details()).isEmpty();
    assertThat(internal.toString()).doesNotContain("refused").doesNotContain("10.0.0.7");
```

`UseCaseError` is still a record, and **two errors a caller cannot tell apart are equal**: `equals`,
`hashCode` and `toString` use the kind, the code, the message and the details only, so a test that
compares a result with `UseCaseError.conflict("TAKEN", "already taken")` passes although the two were
made on different lines. From the same test:

```java
    UseCaseError here = UseCaseError.conflict("TAKEN", "already taken");
    UseCaseError there = elsewhere();
    assertThat(here.origin()).isNotEqualTo(there.origin());

    assertThat(here).isEqualTo(there).hasSameHashCodeAs(there);
    assertThat(here.withCause(new IllegalStateException("x"))).isEqualTo(here);
```

**The runner logs every `INTERNAL` it returns, once, at `ERROR`**, and marks it reported: one a use
case returned itself (from `validate`, `authorize` or `Decision.reject`), and one it made because a
step threw. The line keeps its text, `use case <name> failed at step <STEP>`, and carries the use
case, the client, the correlation id, the principal when there is one, the step, and
[the fields of an error](http.md#an-error-on-a-log-line) as SLF4J key-value pairs; the cause is the
line's throwable, so its stack trace follows. A use case that returns

```java
                  priceThing((c, cmd) -> Decision.reject(UseCaseError.internal("RATES_UNAVAILABLE").withCause(cause))),
```

is logged like this (one line, as slf4j-simple prints it in the test run; a backend that knows
key-value pairs writes them as fields):

```text
[main] ERROR io.flowcatalyst.framework.usecase.UseCases - usecase=price-thing client=acme correlation_id=dcf485eb-3864-4a63-b3a3-dbe678836951 principal=prn_importer step=EXECUTE error=The operation could not be completed (RATES_UNAVAILABLE). error_type=io.flowcatalyst.framework.usecase.UseCaseError error_kind=INTERNAL error_code=RATES_UNAVAILABLE error_origin=usecase.UseCaseErrorLogTest.lambda$anInternalTheUseCaseReturnedIsLoggedOnceWithItsCauseAndWhereItWasMade$0 (UseCaseErrorLogTest.java:177) error_cause=dial 10.0.0.7:443: connection refused error_cause_type=java.net.ConnectException use case price-thing failed at step EXECUTE
```

When a step throws, the error is `INTERNAL` with the step as its code, the exception as its cause
and no origin, and the line names the exception: `error=loading the rates: dial 10.0.0.7:443:
connection refused error_type=java.net.ConnectException`.

An expected outcome (`VALIDATION`, `AUTHORIZATION`, `NOT_FOUND`, `CONFLICT`, `BUSINESS_RULE`) is not
logged at `ERROR` by anyone. Over HTTP it is on the access line, with its code and its origin, and
because the runner's `INTERNAL` is marked reported the HTTP layer does not log it a second time
([what is logged for a failed request](http.md#what-is-logged-for-a-failed-request)). An `INTERNAL`
that never went through the runner is not reported, so the HTTP layer logs it when it answers it.

### Inside another transaction

Work that owns the transaction (the dispatch receiver's `delivery.once`) can run a use case in it:

```java
OnceResult<UseCaseResult<InvoiceSent>> once =
    d.once(db, "send-invoice", connection ->
        useCases.run(sendInvoice, context, new SendInvoice("42"), Tx.of(connection)));
```

`run(useCase, context, command, Tx)` writes the plan, the events and the audit row on that connection
under a savepoint and never commits: the record `once` keeps, the use case's writes and its outbox rows
commit together when `once` returns, or all roll back when the work throws (the platform redelivers and
the use case runs once). A failed or conflicting attempt rolls back to the savepoint only, so the caller's
earlier work survives; the conflict policy retries on the same transaction (assuming READ COMMITTED, which
`once` uses). The connection must be in a transaction, else `IllegalArgumentException`
(`DispatchOnceUseCaseTest`, `RunnerTest`).

What still does not compose: reads through a repository's `find(db, ...)` use their own connections and do
not see the caller's uncommitted writes; and an HTTP call, an email or a message is in no transaction at all
(a rolled-back transaction does not unsend it). Make those calls idempotent with the dispatch job id as the
key, as the tickets example's `NotifyAssignee` does.

## 5. Events

A domain event is a record implementing `DomainEvent`, with `EventMetadata metadata()` first and
its own data fields. The type is an `EventType(application, domain, aggregate, action)`, each
segment `[a-z][a-z0-9-]*`:

```java
public static final EventType PLACED = new EventType("orders", "sales", "order", "placed");

public record OrderPlaced(EventMetadata metadata, String orderId, String customer)
    implements DomainEvent {}
```

`events.metadata(context, OrderEvents.PLACED, order.id())` (an `Events`, provided by
`UseCaseModule`) fills in:

| Field | Value |
|---|---|
| event id | a TSID |
| spec version | `1.0` |
| type | `orders:sales:order:placed` (`application:domain:aggregate:action`) |
| source | `orders:sales` |
| subject | `sales.order.<id>` (`domain.aggregate.id`) |
| time | from the injected `InstantSource` |
| correlation id, principal id | from the `Context` |
| causation id, execution id | from the `Context` when present |
| message group | `sales:order:<id>` (`domain:aggregate:id`), so one aggregate's events stay in order. `metadata.withMessageGroup(group)` changes it |

The event's **data payload is the record's own fields** as JSON (Jackson 3; records only), without
`metadata`. Keep event records plain: strings, numbers, nested records, lists.

The event type must also exist on the platform for it to be delivered. The framework's
[definition sync](flowcatalyst-module.md#declaring-definitions) can declare it.

## 6. The outbox

Events and audit rows are written to `outbox_messages` in the **same transaction** as the
aggregate. The table and the payloads are those of the FlowCatalyst Java SDK, so the platform's
outbox processor reads them unchanged:

- an event row has type `EVENT`, the event's message group, the SDK's `CreateEventDto` JSON, status
  `0`, and `client_id` set. `deduplicationId` is the event id; `clientCode` is the `ClientId`
  value, which must therefore be the platform's **client code** (the identifier such as `acme`),
  not the `clt_...` id ([Context](context.md#what-goes-in-a-clientid)); the principal and execution id travel as `contextData` entries;
- the audit row has type `AUDIT_LOG` and the SDK's `CreateAuditLogDto` JSON: entity type and id
  from the first aggregate (or the event subject), `operation` = the use case name, the principal,
  time, correlation id and client;
- a command's data goes into the audit row **only if the command implements `AuditData`**
  (`Map<String, Object> auditData()`). Otherwise just the fact of the operation is recorded. Take
  care not to put secrets in `auditData()`.

```java
public record PlaceOrder(String customer) implements AuditData {
  @Override
  public Map<String, Object> auditData() {
    return Map.of("customer", customer);
  }
}
```

> **The framework writes the outbox; it does not deliver it.** Delivery is the platform's outbox
> processor, pointed at your database. Without a platform nothing consumes the rows. See
> [How the outbox gets delivered](flowcatalyst-module.md#how-the-outbox-gets-delivered),
> [The FlowCatalyst module](flowcatalyst-module.md) and [STATUS](STATUS.md).

### Dispatch jobs

A plan can carry **dispatch jobs**: work the platform delivers to a URL, such as a webhook to
another system. Each becomes an outbox row of type `DISPATCH_JOB`, written after the events in the
same transaction, and the platform's outbox processor sends it to `/api/dispatch-jobs/batch`. From
`DispatchJobOutboxTest`:

```java
Plan<ThingEvent> plan =
    Plan.save(
        t,
        repo,
        new ThingEvent(
            events.metadata(c, CREATED, t.id()), cmd.id(), t.name(), t.code()));
for (DispatchJob job : cmd.jobs()) {
  plan = plan.andDispatch(job);
}
return plan;
```

and a job:

```java
DispatchJob.builder("orders:billing:export", TARGET)
    .payload("<invoice id=\"inv_1\"/>", "application/xml")
    .messageGroup("invoice:inv_1")
    .mode(DispatchJob.Mode.BLOCK_ON_ERROR)
    .maxRetries(5)
    .metadata("invoice", "inv_1")
    .queue(DispatchJob.Queue.HIGH_PRIORITY)
    .build();
```

- `code` is `{application}:...`; for an application's own service account the platform requires
  the first segment to be one of its applications. `targetUrl` is an absolute `http(s)` URL.
- The payload is `payload(text, contentType)` or `jsonPayload(value)` (Jackson, `application/json`);
  without one it is `{}`. `dataOnly(true)` delivers it without the platform's envelope.
- Defaults: kind `TASK` (`kind(EVENT)` to change it), source = the code's application segment,
  correlation id = the context's. `mode`, `sequence`, `timeoutSeconds` and `maxRetries` are left to
  the platform (`NEXT_ON_ERROR`, 99, 30 s, 3) unless set; when set they must be at least 1.
- `id(...)` sets the job id (at most 17 characters); otherwise one is generated. The id travels in
  the payload, so if the processor sends a batch twice the platform gets the same id and your
  receiver's `DispatchDelivery.once` runs the work once ([Receivers](receivers.md)).
- **The context's client.** A job made in a client's context carries that client: the writer sends
  the `ClientId` as the item's `clientCode`, the platform resolves it to the client, and delivers
  the job with `X-FlowCatalyst-Client`, so the [receiver](receivers.md#who-runs-the-handler) runs
  it as that client (`ReceiverOutboxTest` follows one job from a use case in client `acme`'s context
  to the receiving use case, whose context is `acme`). No `clientCode` is written when the context
  is `ClientId.PLATFORM` (`_platform`, a scheduled job's context: the job is platform-scoped) or when
  `platformClientId(...)` names the platform's id of the client explicitly, which wins. The code must
  be a client the platform knows and the application's service account may write for, as for the
  events of the same use case; otherwise the platform refuses the whole batch (`400
  CLIENT_NOT_FOUND` for an anchor account, `403` otherwise) and the row stays undelivered.
- **Idempotency.** `idempotencyKey(key)` (not blank, at most 100 bytes) makes the create
  idempotent: the platform keeps a key for 7 days, scoped by the application (the code's first
  segment) and the client, and answers a later item with the same key with the first job's id,
  creating nothing. It is explicit only: `externalId` never becomes the key, because two jobs that
  share a reference must not silently merge into one.
- **Who signs the delivery.** `connectionId(id)` names the connection (the platform's id) the job
  is delivered through: pausing the connection holds the job, and for a job without a subscription
  the connection's service account signs the delivery. Without a connection (and without a
  subscription), the platform signs with the **oldest active service account of the application
  named by the code's first segment** (`orders:billing:export` → `orders`); a job with a
  subscription is signed by the subscription's own account, else its connection's. The platform
  refuses the whole batch when the connection does not exist, belongs to another client or
  application, or is not the named subscription's connection.
- Values the platform would refuse for the whole batch are refused when the job is built
  (`IllegalArgumentException`): a malformed code or URL, text over the platform's column sizes,
  platform ids over 17 characters, `0` for the numbers above, blank metadata keys.
- Fields the platform's batch endpoint does not read (`headers`, `retryStrategy`, `scheduledFor`,
  `expiresAt`) are not offered. `metadata` is sent as the platform's array of key/value pairs.

The exact row and payload are in the contract,
[write-path section 7a](../contracts/write-path.md#7a-dispatch-job-rows-ma-item-4-2026-10-10).

An application that already ran the SDK's outbox migration by other means has the table and must
not also list `OutboxModule`'s migration; the first migration file's content (and checksum) is the
SDK's, and a second migration widens `client_id` to `VARCHAR(100)`.

## 7. Reading

Screens and lists do not load aggregates. They use plain typed queries on the database:

```java
public static List<Summary> summaries(Database db, ClientId client) throws SQLException {
  try (Connection c = db.dataSource().getConnection()) {
    return OrderSql.summaries(c, client).stream().map(r -> new Summary(...)).toList();
  }
}
```

Write those queries as [checked SQL](checked-sql.md). For dynamic queries (optional filters, a
variable `IN` list) there is a small JDBC helper in `io.flowcatalyst.framework.usecase.jdbc`:
`Jdbc.query(dataSource, sql, mapper, params...)`, `Jdbc.queryOne(...)`, `Jdbc.update(...)`, a `Row`
with typed column getters (`string`, `integer`, `longValue`, `instant`, `optionalString`, ...) and
`Jdbc.nullOf(sqlType)` for a null parameter. Always filter by `client_id`.

**Parameter types `Jdbc` can bind** (anything else throws `IllegalArgumentException` at run time
naming the parameter position and the class, for example `parameter 2 has unsupported type
java.sql.Timestamp`):

| You pass | Bound as |
|---|---|
| `String` | text |
| `Integer`, `Long`, `Short`, `Double`, `Boolean` | the matching SQL type |
| `BigDecimal` | numeric |
| `Instant` | `timestamptz`, as a UTC `OffsetDateTime` |
| `UUID` | `uuid` |
| `byte[]` | `bytea` |
| any `Enum` | its `name()` as text |
| `AggregateId`, `ClientId`, `PrincipalId`, `CorrelationId` | their `value()` as text |
| `Jdbc.nullOf(Types.X)` | a typed SQL `NULL` |

**Rejected:** a bare `null` (a `NullPointerException`; write `Jdbc.nullOf(Types.VARCHAR)`), `float`/`Float`,
`byte`/`Byte`, `char`, and every date and time type except `Instant`: `java.sql.Timestamp`,
`java.sql.Date`, `java.util.Date`, `LocalDateTime`, `LocalDate`, `OffsetDateTime`, `ZonedDateTime`.
The helper has exactly one way to say "a moment in time" (`Instant`, bound at UTC); the other
types either carry no zone (`LocalDateTime`, `LocalDate`) or the JVM's default one
(`java.sql.Timestamp`), so the helper does not guess. Convert instead: `timestamp.toInstant()`, `localDateTime.toInstant(ZoneOffset.UTC)` (choose the
zone yourself), `offsetDateTime.toInstant()`, `zonedDateTime.toInstant()`; a `LocalDate` is
passed as its ISO text with an explicit cast in the SQL (`localDate.toString()` bound to `?::date`),
or the query is written as [checked SQL](checked-sql.md). Reading is the matching set on `Row`: `instant`, `optionalInstant`,
`uuid`, `bytes`, `decimal` and the string and number getters.

## 8. What to watch for

- **Client scoping is yours to write into the SQL.** The runner refuses a cross-client plan, but a
  query you write that forgets `client_id` leaks. The repository contract requires it.
- **Use cases and migrations use the default database instance.** You may configure several named
  instances (`Databases.get(name)`, each with its own pool) and query another one yourself with
  `Jdbc`; only the runner, the outbox and the migrations are tied to the default.
- **Idempotence of retries.** A retried use case re-runs `validate`, `authorize` and `execute`
  from scratch; do not do side effects (HTTP calls, emails) inside them.
- **Tests** run use cases against a real PostgreSQL; see [Testing](testing.md).

Specification: [contracts/write-path.md](../contracts/write-path.md).
