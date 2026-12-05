---
name: flowcatalyst-events-and-dispatch
description: Use when an application built on the FlowCatalyst framework must tell another system that something happened, react to an event, queue work for after the commit, or do something later (Go `usecase` and `flowcatalyst`, Java `framework-data` and `framework-flowcatalyst`). Covers declaring an event type, a dispatch job in a plan, a receiver, a named dispatch endpoint for a subscriber or a process manager, acknowledging a delivery, idempotent handlers, syncing definitions to the platform, and durable timers.
---

# Events, dispatch jobs and receivers

A use case never calls another system. It returns a plan, and the runner writes the event, any
dispatch jobs and the audit row to the table `outbox_messages` in the transaction that saves the
change. The platform's outbox relay reads those rows, and the platform posts signed deliveries back
to your **receivers**. The framework writes the outbox and never delivers it, and a delivery can
arrive more than once.

Events, the outbox, dispatch jobs and timers: <https://docs.flowcatalyst.tech/framework/core/events-and-outbox/>.
Receivers: <https://docs.flowcatalyst.tech/framework/flowcatalyst/receivers/>.
Definitions and the sync: <https://docs.flowcatalyst.tech/framework/flowcatalyst/module/>.

## Before you start

1. Find a receiver and its definitions in the application and copy their shape. The framework's
   repository has worked examples: Go `go/flowcatalyst/examples/receivers-demo` and
   `go/flowcatalyst/examples/tickets-trial`, Java `examples/tickets-trial`.
2. Choose the mechanism from the table below. Most mistakes here are a wrong choice.
3. The event or the job is written by a use case: see the skill `flowcatalyst-use-case`.

## Which one

| You need | Use |
|---|---|
| Another system, or another module, to know that something happened | a domain event in the plan; each consumer has its own subscription |
| Work done after the commit, with retries (a call that may fail) | a dispatch job in the plan, delivered to a receiver |
| Something later: a deadline, a reminder, a timeout | a durable timer (below) |
| Several steps that wait for events from other systems | a process manager: a small aggregate that holds the flow's state, its handlers on a named endpoint of its own, a timer for each timeout |
| Work a caller waits minutes for (an export, an import, a bulk change) | a run: the skill `flowcatalyst-long-run` |

## The parts

An event type is `application:domain:aggregate:action`, each segment `[a-z][a-z0-9-]*`. A job's code
starts with the application's code, and its target is an absolute URL. A job reaches the handler
registered for its code, as an event reaches the handler registered for its type.

| Part | Go | Java |
|---|---|---|
| Event type | `event.MustType("orders:sales:order:placed")` | `new EventType("orders", "sales", "order", "placed")` |
| Its definition | `d.Definitions(module).EventTypeOf(type, name, description)` | `Definitions.in(app.module(id)).eventType(type, name, description)` |
| Job in a plan | `usecase.NewDispatchJob(code, targetURL, opts...)`, then `plan.Dispatch(job)` | `DispatchJob.builder(code, targetUrl)...build()`, then `plan.andDispatch(job)` |
| Handler, default endpoint | `flowcatalyst.OnDispatch(fc.Receivers(), pattern, h)` | `receivers.onDispatch(pattern, h)` |
| Handler, named endpoint | `flowcatalyst.OnDispatchNamed(fc.Receivers(), endpoint, pattern, h)` | `receivers.onDispatch(endpoint, pattern, h)` |
| Target of a job to your own endpoint | `fc.DispatchTarget(endpoint)` | `receivers.dispatchTarget(endpoint)` |
| Subscription | `flowcatalyst.NewSubscription(code, name, target, types...).InPool(pool)` | `Definition.Subscription.of(code, name, target, types...).inPool(pool)` |

A named endpoint is the route `POST {flowcatalyst.receivers.path}/dispatch/{endpoint}` (the prefix
is `/fc` by default); its name matches `[a-z0-9][a-z0-9._-]{0,63}`. A subscription's target is that
path, resolved against `flowcatalyst.subscription-target-base-url`. The target of a job (or a
durable timer) to an endpoint of your own is what `Platform.DispatchTarget` (Java
`Receivers.dispatchTarget`) returns: that base, the prefix and the name, or the default endpoint
for an empty name. Ask for it once where the application is wired and give the use case the value;
do not build the string yourself. It fails without the base URL, and nothing checks that a handler
is registered on the name. In Go `d` is what `flowcatalyst.Declare(app)` returned and `fc` what
`flowcatalyst.Build` returned.

## Answering a delivery

| The handler | Go | Java | The platform then |
|---|---|---|---|
| did the work, or found nothing left to do | `Ack{}` | `DispatchResult.ack()` | completes the job |
| cannot take it yet, and the wait will end | `Defer{Delay: d}` | `DispatchResult.defer(d)` | tries later; no attempt is spent |
| can never succeed (bad payload, record gone) | `Reject{Reason: r}` | `DispatchResult.reject(r)` | fails the job for good |
| hit a failure that may pass | returns an error | throws | retries with a backoff until the attempts run out |

A handler that writes runs its use case inside `once`, so the record of the job and the use case's
rows commit together and a repeat is skipped. From the framework's tests (in a handler the first
arguments are `ctx, d.Meta, db`):

```go
res, err := flowcatalyst.Once(t.Context(), deliveryMeta("dj_1"), r.db, "mark-paid", func(ctx context.Context, tx *database.Tx) (string, error) {
	done, err := r.d.RunJoined(ctx, r.cx, paidCmd{ID: "inv_1"}, tx)
	if err != nil {
		return "", err
	}
	ev, _ := done.Event()
	return ev.ID, nil
})
```

In Java the same is `d.once(db, name, work)`, and the work calls
`useCases.run(useCase, context, command, Tx.of(connection))`.

## Durable timers

A deadline, a reminder or a process manager's timeout is a dispatch job to your own named endpoint
that the platform holds until it is due, added to the plan so that it commits with the change that
needs it. From the framework's tests; `due` comes from the injected clock (Java `InstantSource`):

```go
j, err := usecase.NewDispatchJob("test:things:remind", "https://hooks.example.com/n",
	usecase.IdempotencyKey("remind:ord_1"), usecase.ExpiresAt(due.Add(time.Hour)), usecase.ScheduledFor(due))
```
```java
DispatchJob.builder("orders:sales:payment-reminder", reminders).scheduledFor(due)
    .expiresAt(due.plus(Duration.ofHours(24))).idempotencyKey("remind:" + cmd.id()).build();
```

## Rules

- **One named endpoint per independent subscriber or process manager**, each with its own
  subscription, and its own dispatch pool where it needs its own pace. Never call unrelated
  consumers one after another in one handler: they would share one result, one retry budget, one
  timeout and one ordering lane, so a failure in one repeats or blocks the other.
- **Every handler is safe to repeat.** The platform learns the outcome only from your answer, so a
  lost answer means a second delivery. Use `once`, or a use case that decides from the stored state.
- **A repeat that finds nothing to do is no change and an ack.** The use case returns Go
  `usecase.NoChange[E]()` or Java `Decision.noChange()`, never a business-rule error: that pollutes
  the error metrics and fails a redelivery that should be acknowledged.
- **Give each step in a handler its own `once` name.** The record is keyed by the name and the job
  id, so a second step under the same name is skipped.
- **A call made inside the work is not undone by a rollback.** Send the job id as the idempotency
  key to the other system.
- **Reject only what can never succeed, and fail only what may pass.** An error for a bad payload
  spends every attempt; a reject for a database blip needs an operator to requeue the job.
- **A use case run by a receiver admits the service principal** (Go `usecase.RequireService(cx)`)
  and sets a retry conflict policy. A handler has no user and no session.
- **Declare every event type, subscription and dispatch pool in code, and run the application's
  `sync` command as a deploy step** (`app sync`; `app sync --dry-run` validates and sends nothing).
  The platform delivers only types it knows. A change made in the platform's console is overwritten
  by the next sync, and a definition removed from code is not deleted there.
- **Do not deliver the outbox yourself, and do not write to `outbox_messages`.** Ordering, retries
  and delivery are the relay's and the platform's.
- **Keep credentials out of events and job payloads.** They are stored in the outbox and copied to
  every subscriber.
- **A timer cannot be taken back.** Its handler loads the record, decides from the state it finds,
  and answers no change and an ack when nothing is left to do.
- **A timer names an idempotency key** (`usecase.IdempotencyKey`, Java `idempotencyKey`), so a use
  case that runs twice sets one timer. Add `usecase.ExpiresAt(t)` (Java `expiresAt`) when a late
  delivery is worse than none.
- **No in-process timer** (`time.AfterFunc`, a goroutine, a scheduled executor), **no loop over a
  due-date table, no workflow engine.** One is lost on a restart; the other is load needing a lock.
- **Do not check a client's state in a handler.** With the client lifecycle the receiver holds
  a held client's deliveries before any handler runs; see the skill `flowcatalyst-client-lifecycle`.
- In Go, register handlers before `fc.Routes()`; in Java, during build before start-up completes.
  Registration closes at start-up, and a late one is an error.

## When you are done

- A test delivers the job the use case wrote, twice, and asserts one effect. Go: `fakeplatform`
  (`JobFromOutbox`, `JobFromEvent`, `Deliver`). Java: `ReceiverTesting.deliver` with
  `ReceiverTesting.Delivery.ofJob` or `ofEvent`, in `framework-flowcatalyst`.
- A test covers the handler's reject for data it can never process.
- The event type, the subscription and its pool are in the application's definitions, and
  `app sync --dry-run` lists them.
- Each new consumer has its own named endpoint, and its subscription's target is that endpoint.
- For a timer: a test delivers it after the record has moved on and asserts no change and an ack.
