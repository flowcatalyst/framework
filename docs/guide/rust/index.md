<!-- types: PgServer, TestDatabase, RedisServer, Router, RateLimiter, HttpClient, SecretsResolver, ClientSettingsStore, Flags, PartitionManager, AuthService, AdminRegistry, PlatformClient, PushHub, Bundle, Views -->
# The Rust framework

A second implementation of the [contracts](../reference/contracts.md), in Rust, in the `rust/`
workspace of this repository. Applications built on either implementation are meant to be
interchangeable to the FlowCatalyst platform: the same outbox rows, ids, config semantics and
framework tables. The design is in [`docs/rust/`](../../rust/design.md); the plan and its state in
[Rust milestones](../../rust/milestones.md).

**State:** full feature and conformance parity with the Java and Go frameworks across all core,
web, platform, real-time push, i18n, and server-rendered UI crates: foundation and locks
([application and config](core.md), [database and Redis](database.md), [locks](locks.md)),
[object stores](object-stores.md), the [write path](write-path.md) and
[checked SQL](checked-sql.md), arbitrary-precision measure/money/units (`fw-measure`),
HTTP/SPA/OpenAPI 3.1 (`fw-http`, `fw-openapi-derive`), GCRA rate limiting (`fw-ratelimit`),
outbound HTTP client & circuit breaker (`fw-httpclient`), per-client secrets (`fw-secrets`),
per-client settings (`fw-client-settings`), feature flags (`fw-flags`), PostgreSQL table
partitioning (`fw-partitions`), sessions/OIDC/DPoP field workers (`fw-auth`), admin area
(`fw-admin`), FlowCatalyst platform client/receivers/admin (`fw-flowcatalyst`), real-time SSE
push (`fw-push`), localization (`fw-i18n`), and the 83-component server-rendered UI kit (`fw-ui`).
Nothing is published; crate names are the design's working names (`fw-*`). The Java pages of this
guide describe the Java framework only.

## The workspace

```
rust/
  Cargo.toml                 workspace: members, shared package fields, lint table, dependency versions
  rust-toolchain.toml        1.98.1, the platform's pin
  deny.toml                  licences (permissive only), advisories, crates.io only
  clippy.toml                tests may unwrap, expect and panic
  .cargo/config.toml         SQLX_OFFLINE=true
  crates/fw-core             lifecycle, modules, config, Context and ids, health, background loops, metrics
  crates/fw-db               PostgreSQL instances, the migration runner, Db and Tx
  crates/fw-redis            Redis connections
  crates/fw-locks            leases, funnels, with_lock, lock gate; drivers memory, database, redis
  crates/fw-objectstore      object stores: put, get, delete by key; drivers memory, folder, s3
  crates/fw-usecase          use cases, runner, plans, Fresh/Loaded, events, outbox, dispatch jobs
  crates/fw-measure          Decimal, ISO-4217 Currency, Money, ExchangeRate, Unit, Quantity, Packaging, UnitPrice
  crates/fw-openapi-derive   #[derive(ApiSchema)] proc-macro for deterministic OpenAPI 3.1 emission
  crates/fw-http             Router, error envelope, validation, CSRF, CORS, SSE, idempotency, SPA, OpenAPI 3.1
  crates/fw-ratelimit        GCRA rate limiter (memory and Redis) and HTTP middleware
  crates/fw-httpclient       Service HTTP client, auth caching, retries, circuit breaker, compression
  crates/fw-secrets          Per-client SecretsResolver with env, file, memory, and cached stores
  crates/fw-client-settings  Per-client typed settings store and fw_client_settings migrations
  crates/fw-flags            Boolean and closed-enum feature flags (memory, Postgres, Redis)
  crates/fw-partitions       PostgreSQL time-range table partition manager and retention
  crates/fw-auth             OIDC sessions, AES-256-GCM cookies, RS256 JWKS, RFC 9449 DPoP field workers
  crates/fw-admin            AdminRegistry, navigation, about, config, partitions, and flags sections
  crates/fw-flowcatalyst     PlatformClient, definitions sync, HMAC/Bearer receivers, once-delivery, platform admin
  crates/fw-push             PushHub SSE streaming, Ed25519 tickets/JWKS, topic rules, Memory/Postgres/Redis logs
  crates/fw-i18n             Flat JSON message catalogs, layered fallback, CLDR plurals (en/af/zu), locale resolver
  crates/fw-ui               83-component server-rendered UI kit, Datastar 1.0 SSE, Markdown, CSP, assets, PushLive
  crates/fw-test             PostgreSQL 18 and Redis for tests, a fresh database per test
  conformance/               the conformance runner: checks all shared vectors in ../conformance/ and ../ui-kit/fixtures/
  examples/locks-demo        three lock instances through the lifecycle (the Java locks-demo)
  examples/orders-demo       the Java orders-demo: table, use cases, outbox rows, checked SQL, OpenAPI 3.1 API
  tools/cargo-fw             cargo fw sql prepare|check
  fw-sql.toml                the migration sets cargo-fw applies before describing the queries
  .sqlx/                     the committed query descriptions
```

The shared vectors live at the repository root in [`conformance/`](../../../conformance/README.md),
beside `ui-kit/`. The Java tests write them; the Rust tests compare all shared vectors and all
`ui-kit/fixtures/` component goldens. The build rules (edition, MSRV, features, lints, supply
chain) are the [Rust build contract](../../contracts/rust-build.md).

## Building and testing

From `rust/`:

```
cargo fmt --all --check
cargo clippy --workspace --all-targets --all-features -- -D warnings
cargo test --workspace --all-features
cargo deny check
```

Tests that need PostgreSQL or Redis get them from `fw-test`. One server of each per test binary,
and a fresh database per test (`PgServer::fresh_database`, which returns a `TestDatabase` with a
`postgres://` URL and the same database as a `jdbc:` URL), so tests run in parallel:

- With `FW_TEST_DATABASE_URL` (a `postgres://user[:password]@host:port[/db]` URL of a role that may
  `CREATE DATABASE`) and `FW_TEST_REDIS_URL` set, those servers are used. CI sets them to its
  service containers. Use a throwaway server: test databases are never dropped.
- Otherwise Testcontainers starts `postgres:18-alpine` and `redis:8-alpine` once per test binary
  (Docker must be running) and removes them when the binary exits.

`RedisServer::unique_prefix` gives each test its own key prefix on the shared Redis.

## The conformance vectors

Run the Java side to (re)write them, from the repository root:

```
./mvnw -q verify -Dconformance.update=true
```

then review `git diff conformance/`. The Java helper is `Conformance` (and `JsonVectors`) in the
`framework-core` test-jar. The Rust side is `cargo test -p fw-conformance`.
