---
name: flowcatalyst-schema
description: Use when changing the database of an application built on the FlowCatalyst framework (Go `database`, `sqlfw` and `partitions`; Java `framework-data` `Databases` and `Partitions`, and `framework-sql-maven-plugin`). Covers a migration, a new table, column or index, a query written as checked SQL, a list query with optional filters, a table that only grows, and the choice between a column and JSONB.
---

# Changing the database

PostgreSQL is the only database. The schema changes only through **migrations**: plain SQL files
that every replica applies at start-up. A query with a fixed shape is **checked SQL**: you write the
SQL, a generator checks it against the migrated schema and writes typed code, and that code is
committed. There is no ORM and no query builder, and you do not add one: the SQL you read is the SQL
that runs.

Migrations and connections: <https://docs.flowcatalyst.tech/framework/core/database-and-redis/>.
Checked SQL and dynamic queries: <https://docs.flowcatalyst.tech/framework/core/checked-sql/>.
Partitioned tables: <https://docs.flowcatalyst.tech/framework/core/partitions/>.

## Before you start

1. Find the application's migration directory and its query files and copy their shape. The orders
   example in the framework's repository has both (Go `go/examples/orders-demo`, Java
   `examples/orders-demo`).
2. Find the highest version in your module's migration set. The new file is the next one.
3. Choose from the table below. A write to business data is the skill `flowcatalyst-use-case`.

## Which one

| The change | Do |
|---|---|
| A table, a column, an index, a constraint | a new migration file |
| A query whose text is the same every time | checked SQL: add it to a query file and regenerate |
| A query whose text changes with the input (optional filters, a variable `IN` list) | a hand-written dynamic query: Go `database.Filter` or go-jet; Java the `Jdbc` helper in `framework-data` (`io.flowcatalyst.framework.usecase.jdbc`) |
| A table that only grows (readings, history, audit, decisions) | a range-partitioned table, declared to the partition manager |
| Where a field of a record goes | a column or JSONB (the last table below) |

## Migrations

A file is `V<version>__<description>.sql`, forward only, in the module's one migration set. In Go
the module contributes its embedded directory with `app.Module(id).Migrations(files)` and the build
function calls `database.Migrate(ctx, b, dbs)`. In Java declare calls
`MigrationSet.contribute(app.module(id), owner, location)` (a class from the jar that holds the
files, and their classpath directory such as `db/migration/orders`), and `Databases.build(boot)`
applies what is pending at start-up.

## Checked SQL

| | Go (sqlc) | Java (the Maven plugin) |
|---|---|---|
| Query file | a `.sql` file; `-- name: FindHeader :one` headers, `@name` parameters | `src/main/sql/<package path>/<ClassName>.sql`; `-- name: findHeader :one` headers (`:one`, `:many`, `:exec`), `:snake_name` parameters |
| Generate | `go run ./tools/fwsql generate` | `./mvnw io.flowcatalyst.framework:framework-sql-maven-plugin:generate` |
| Commit | the generated code and `.fw/schema` | `src/main/java-generated/` |
| Check | `go run ./tools/fwsql check` in CI | the plugin's `check` goal, run by `./mvnw verify` |

In Go `tools/fwsql` is the application's own command: a few lines over `sqlfw.Main` that list the
migration sets. From the Go orders example's query file:

```sql
-- name: FindHeader :one
-- The order's root row, for its client only.
SELECT version, customer, status
  FROM orders
 WHERE id = @id AND client_id = @client_id;

-- name: UpdateOrder :execrows
-- The optimistic-locking write: the row count says whether the version still matched.
UPDATE orders
   SET version = @new_version, customer = @customer, status = @status
 WHERE id = @id AND client_id = @client_id AND version = @version;
```

## A table that only grows

The migration creates the partitioned parent and nothing else; code declares the table, its key, its
interval and its retention, and the partition manager creates partitions ahead and removes old ones.

| Partition on | Go | Java | In the migration |
|---|---|---|---|
| the framework id, `<prefix>_<TSID>` | `partitions.ByID("rdg")` | `Key.byId("rdg")` | `id text COLLATE "C" PRIMARY KEY`, `PARTITION BY RANGE (id)` |
| a `timestamptz` column | `partitions.ByColumn("recorded_at")` | `Key.byColumn("recorded_at")` | `PRIMARY KEY (id, recorded_at)`, `PARTITION BY RANGE (recorded_at)` |
| a `date` column | `partitions.ByDateColumn("service_day")` | `Key.byDateColumn("service_day")` | as for a timestamp, with the date column |

One table among the options given to `partitions.Build`, from the framework's tests:

```go
partitions.WithTable(partitions.Table{
	Name: "samples", By: partitions.ByColumn("recorded_at"), Interval: partitions.Week, Ahead: 1,
	Retention: partitions.DropAfter(30 * 24 * time.Hour),
}))
```

In Java a table is `Table.named("readings").by(Key.byId("rdg")).interval(Interval.MONTH).ahead(3)`
with `.retention(Retention.dropAfter(Duration.ofDays(90)))`, given to
`Partitions.builder(boot, dbs).table(...)` (after `Partitions.declare(app)`). A retention is
required: Go `partitions.DropAfter`, `ArchiveThenDropAfter` or `KeepForever`; Java
`Retention.dropAfter`, `archiveThenDropAfter` or `keepForever`.

## Column or JSONB

| The field | Store it as |
|---|---|
| Used in `WHERE`, `ORDER BY`, a join, client or site scoping, or paging | a real indexed column on the aggregate's table |
| A cohesive value object, read and written whole | JSONB |
| A shape that varies from record to record, or an archived snapshot | JSONB |

## Rules

- **Never edit a migration that has run.** Its checksum no longer matches and every replica refuses
  to start. A change is a new file with a higher version, never one below the highest applied.
- **No statement that cannot run in a transaction** (`CREATE INDEX CONCURRENTLY`). Each file runs in
  one transaction, so such a statement fails the migration and stops start-up.
- **Migrations run on the default database instance only**, in module registration order. Register
  your module after the modules whose tables it refers to. A table on another instance you create
  yourself and check at start-up (Go `RequireTable`, Java `requireTable`).
- **An aggregate's table has `client_id` and `version`, and a query on it names the client.** A
  query without the filter leaks one client's data to another.
- **Regenerate and commit after every change to a query or a migration, and never edit generated
  code.** The check compares the committed code with what the generator writes and fails the build.
- **Leave the `-- name:` line at the start of a generated statement.** It names the statement on its
  trace span and in the `query` metric label. Put nothing before it, and write no such comment on a
  hand-written statement: that one is named by its first keyword.
- **In Java never pass `-Dfw.sql.skip=true`.** It also skips `add-source`, so the committed
  generated sources leave the compile path and the build fails.
- **A dynamic query binds every value as a parameter.** Column names and SQL fragments are constants
  in the source, never input. With `database.Filter` a column name is a string, so a test that runs
  every filter combination is its only check.
- **Never clean a growing table with a `DELETE` sweep.** A delete costs as much write-ahead log and
  vacuum as the data it removes; dropping a partition costs the same whatever it holds.
- **Create no partition and no `DEFAULT` partition in the migration.** The module creates every
  partition, the first included, and start-up refuses a table that has a default one.
- **On a table partitioned by id, put `COLLATE "C"` on the id column, give every id the declared
  prefix, and query a time window with `partitions.IDRange` (Java `Key.idRange`).** A function of
  the id, or a filter on time alone, scans every partition.
- **A unique constraint on a partitioned table contains the partition key.** Keep a unique business
  key in a small unpartitioned side table written in the same transaction.
- **Do not partition master data, small tables, or tables mostly queried without the key.** Every
  such query scans every partition.
- **Do not partition a deduplication or idempotency table, or a queue.** The first is correct only
  through a unique key with no time in it, which a partitioned table cannot have; the second is
  emptied as it is delivered. Prune the first with a batched `DELETE` on an indexed timestamp.
- **Take connections from the framework** (Go `db.Pool()` and `tx.Conn()`, Java
  `Database.dataSource()`), never from a second pool: statements run elsewhere are not traced.

## When you are done

- The change is one new migration file, and a test starts the application on a real PostgreSQL (Go
  `fwtest.NewDatabase(t)`, Java `PostgresFixture` from `framework-testing`).
- The generated code is committed and the check passes (Go `go run ./tools/fwsql check`, Java
  `./mvnw verify`).
- A new partitioned table is declared with a retention someone decided, its health check
  `partitions:<table>` is up, and an alert exists on `fw_partition_failures_total`.
- A new query on an aggregate's table names `client_id`, and what it filters or sorts on is indexed.
