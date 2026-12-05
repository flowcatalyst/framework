---
name: flowcatalyst-testing
description: Use when writing or fixing tests in an application built on the FlowCatalyst framework (Go `fwtest`, `usecase/usecasetest`, `flowcatalyst/fakeplatform`, `auth/authtest`, `longrun/longruntest`, `clientlifecycle/clientlifecycletest`; Java `TestClient` in `framework-http` and the test-jars of `framework-database`, `framework-redis`, `framework-flowcatalyst` and `framework-auth`, `LongRunTestPlatform` in `framework-longrun`, `MeteringTestPlatform` in `framework-metering`, `WrittenMail` in `framework-mail`), to decide which test kit to use, what a test of a use case, an HTTP operation or a dispatch handler must assert, fixing the clock and the ids, and what a test must never do.
---

# Testing an application

Tests run against **real PostgreSQL and Redis**, never a mock database. The version check, the
client filter, the rollback and the outbox row are the database's own behaviour, and a mock only
answers what its author expected. Go starts one embedded PostgreSQL per test binary and clones a
fresh database for each test, without Docker. Java starts a Testcontainers container per test class
and needs Docker.

Full page: <https://docs.flowcatalyst.tech/framework/testing/testing/>.
Receivers and signed deliveries: <https://docs.flowcatalyst.tech/framework/flowcatalyst/receivers/>.
Browser tests: <https://docs.flowcatalyst.tech/framework/testing/e2e-kit/>.

## Before you start

1. Find a test of the same kind in the application and copy its set-up. The orders example in the
   framework's repository has one of each (Go `go/examples/orders-demo`: `orders/orders_test.go`,
   `ordersweb/web_test.go`; Java `examples/orders-demo`: `OrdersDemoTest`, `OrdersApiTest`).
2. Choose the level from the table below. Most tests are use-case tests.
3. In Go, a package whose tests use PostgreSQL or Redis needs a `TestMain` that calls
   `fwtest.Main`. `fwtest.Template` prepares the template database once, and
   `fwtest.NewDatabase(t)` clones it for one test:

```go
func TestMain(m *testing.M) {
	fwtest.Main(m, fwtest.Template(func(ctx context.Context, url string) error {
		db, err := database.Open(ctx, "main", url)
		if err != nil {
			return err
		}
		defer db.Close()
		return database.ApplyMigrations(ctx, db, []fw.MigrationSet{
			{Module: usecase.OutboxModuleID, Files: usecase.OutboxMigrations()},
			{Module: orders.ModuleID, Files: orders.Migrations()},
		}, slog.New(slog.DiscardHandler))
	}))
}

func open(t *testing.T) *database.DB {
	t.Helper()
	db, err := database.Open(t.Context(), "main", fwtest.NewDatabase(t).URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}
```

## What to test where, and what it must assert

| What you changed | Test | It must assert |
|---|---|---|
| A use case | the real use case on a real database | the result; the committed aggregate; the event and its row in `outbox_messages`; that a rejected command writes nothing; the no-change outcome; that another client cannot see or change the record |
| An HTTP operation | the route, through the whole pipeline | the success status and body; a `400` that names each bad field; each declared error's status and code; `403` without the permission; `401` without credentials. Not the business rules again |
| A dispatch handler or a scheduled job | a signed delivery, built from the outbox row your use case wrote | the handler's answer; that a second delivery of the same job does not repeat its effect; a reject for data it can never process |
| A repository (Go) | `usecasetest.Repository(t, usecasetest.Harness{...})` | the contract's subtests pass |
| A long run | Go `longruntest.New(runs, db, clock)`, then `Run(ctx)`; Java `LongRunTestPlatform.of(runs, clock)`, then `run()` | the run's end state and what its steps wrote |
| A client lifecycle hook (Go only) | `clientlifecycletest.New(registry, runs, db, clock, application)`; `Serve`, `Suspend`, `Offboard`, then `Announce(ctx)` and `Run(ctx)` | the client's state; the hook's rows; after a purge, no rows, no objects and one proof; see the skill `flowcatalyst-client-lifecycle` |
| A page of the SPA | a few journeys with the browser kit, which is used from a checkout of the framework | the journey; a clean content security policy; axe |

A rejection that writes nothing, from the Java orders example:

```java
@Test
void aRejectedCommandWritesNothing() {
  String id = placeOrder(acme);
  int outbox = count("SELECT count(*) FROM outbox_messages");

  assertThat(failed(useCases.run(orders.addLine(), context(acme), new AddLine(id, "X", 0, 1))).code())
      .isEqualTo("QUANTITY_INVALID");

  assertThat(order(id)).isEqualTo("1:OPEN:0");
  assertThat(count("SELECT count(*) FROM outbox_messages")).isEqualTo(outbox);
}
```

## The kits

| You need | Go | Java |
|---|---|---|
| PostgreSQL | `fwtest.NewDatabase(t)` | `PostgresFixture` (test-jar of `framework-database`): `start()`, `reset()`, `query(sql)` |
| Redis | `fwtest.NewRedis(t)`: the URL and a key prefix of the test's own | `RedisFixture` (test-jar of `framework-redis`) |
| A clock the test moves | `fwtest.NewClock(start)`: `Set`, `Advance` | `builder.instantSource(...)`, `builder.monotonicClock(...)` |
| The application, wired as in production | `fw.WithEnvironment(map)`, `fw.WithConfigDir(dir)`, `fw.WithClock(clock)` | `builder.environment(map)`, `builder.configDirectory(path)` |
| HTTP without a port | `fwtest.NewClient(handler)` (`As`, `WithBearer`, `AssertOK`, `AssertError`) or `httpfw.Compile` | `TestClient`, `TestResponse` (main jar of `framework-http`) |
| Outbox and audit rows | `usecasetest.AssertEmitted`, `usecasetest.OutboxEvents`, `usecasetest.AuditLogs` | `OutboxTesting.assertEmitted`, `eventsOf`, `auditLogs` (`framework-usecase`) |
| A signed-in caller | `authtest.Start(clock)`; the auth module's `Testing()`, then `Cookie(ctx, auth.User(...))` | `AuthTesting.of(app).cookie(principal)`; `TestOidcProvider` (test-jar of `framework-auth`) |
| The platform | `fakeplatform.Start()`; `JobFromOutbox`, `JobFromEvent`, `Deliver`, `DeliverTo`, `Fire` | `FakePlatform`, `ReceiverTesting` (test-jar of `framework-flowcatalyst`) |
| Usage and quota checks (skill `flowcatalyst-metering`) | `meteringtest.New(app)` for the check, `meteringtest.Recorded(ctx, db)` for the rows | `MeteringTestPlatform` (main jar of `framework-metering`): `factory()` for the check, `recorded(dataSource)` for the rows |
| Mail (skill `flowcatalyst-mail`) | `mailtest.Written(ctx, db)`, with `mail.driver=platform` | `WrittenMail.read(dataSource)` (main jar of `framework-mail`), with `mail.driver=platform` |
| The OpenAPI document | `fwtest.OpenAPI(t, web)` | `OpenApiTesting.assertCommitted`, `assertBuilds` |

The contract suites (Go `locks/lockstest`, `objectstore/objectstoretest`, `auth/storetest`; Java
`LockStoreContract`, `ObjectStoreContract`, `IdempotencyStoreContract`) are for someone who writes a
driver. Application code that takes a lock uses the memory lock store in its tests.

## Rules

- **Never mock the database or the repository.** The mock hides the version check, the client
  filter and the rollback, which are what the test is for.
- **Time comes from the injected clock.** Give the test's clock to the application and move it.
  Code that reads the system clock writes event times and audit rows a test cannot predict.
- **Never sleep to wait for time to pass.** Advance the clock and deliver what is due yourself: a
  sleeping test is slow, and it fails on a busy machine.
- **Ids come from the injected id source** (Go `fw.NewIds(clock)` or `b.Ids()`, Java `Ids`). An id
  has a random part even under a fixed clock: read it from the result or match its shape, and never
  write a literal id into an assertion.
- **Each test starts from its own state.** In Go take a fresh database per test and keep Redis keys
  under the test's prefix, so tests can run in parallel. In Java call `pg.reset()` before each test.
  A test that depends on another test's rows fails when the order changes.
- **Put `APP_ENV` in the environment map.** Without it the environment is `local`, and `local` and
  `test` both read the developer's `config/secrets.local.yaml`, so the test differs per machine.
  Use another name (the examples use `ci`) unless the test needs `test` for a sign-in helper or an
  override.
- **Never point a test at port 15432 or 8080.** They are the platform's development database and
  server. Go refuses such a database URL. Take a free port (Go `fwtest.FreePort()`, Java
  `HTTP_PORT=0`).
- **Do not skip a Redis test.** It needs real Lua behaviour. A Go test that asks for Redis fails
  without `redis-server`, `valkey-server` or `FW_TEST_REDIS_URL`, on purpose.
- **Sign a delivery with the application's clock.** The receiver refuses a timestamp outside its
  tolerance, so build the application with the same clock the test signs with.
- **Build a delivery from the outbox row, not by hand.** It is then what the platform would send.
  For a named endpoint give its name: Go `fakeplatform.DeliverTo(ctx, receivers, endpoint, s, job)`,
  Java `ReceiverTesting.deliver(client, secret, now, endpoint, delivery)`, which posts under `/fc`.
- **A cookie request with an unsafe method sends `Sec-Fetch-Site: same-origin`.** The sessions
  guard refuses it otherwise, and the test would be testing the guard.
- **Sign a caller in through the kit, never through a back door in the application.** The test
  helpers are refused unless `APP_ENV` is `test`, so they cannot reach a deployed service.
- **Replace a collaborator by passing a fake to the constructor**, so that everything else stays
  wired as in production. In Java `AppBuilder.override(type, instance)` is for an object built deep
  inside a module, and only when `APP_ENV` is `test`.
- **Drive the client lifecycle with `clientlifecycletest`, not by writing `fw_clients` rows**: the
  hooks and the gate are what the test is for.
- **Drive a long run with `longruntest` (Java `LongRunTestPlatform`), never together with the local driver.** The local
  driver delivers one job at a time and says nothing about timing or order.
- **Keep business rules out of HTTP and browser tests.** They are slower there and fail for reasons
  that have nothing to do with the rule.
- **No secrets in tests.** The fixtures give the database's address and credentials, and the fake
  platform has its own client id and secret.

## When you are done

- The use case has a test for the commit, for each rejection and for the no-change outcome.
- Each operation has a test for the permission and for each declared error.
- Each dispatch handler is delivered its job twice, and the effect happens once.
- No test sleeps, reads the system clock, or needs another test to have run first.
