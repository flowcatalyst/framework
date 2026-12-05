---
name: flowcatalyst-application-layout
description: Use when working out where a change goes in a Go service made by fw new on the FlowCatalyst framework (app, the aggregate's package, sql, i18n, config), when adding a second aggregate beside the first, or when wiring a new module or role into the one build function.
---

# Where things go in a service made by `fw new`

`fw new` wrote a service of one shape: the wiring in `app/`, one package per aggregate, the schema
and queries beside it, and nothing that finds code by itself. Keep the shape: an agent or a person
reading the service later finds each kind of code in one place, and `make check` stays the whole
gate. The generated `AGENTS.md` names the aggregate's package; below it is `orders`.

Full page: <https://docs.flowcatalyst.tech/framework/getting-started/>.

## The map

| A change to | Goes in |
|---|---|
| A record, its fields, its status | `orders/orders.go` (the aggregate), then a migration |
| What happened (an event type and its data) | `orders/events.go`, declared to the platform in `orders/definitions.go` |
| A command and its field rules | `orders/commands.go` (`validate.FieldOf`) |
| Anything that writes business data | a use case in `orders/usecases.go` (skill `flowcatalyst-use-case`) |
| A query | `sql/orders.sql`, then `make generate`; read it through `orders/repository.go` |
| A table or a column | a new file in `orders/migrations/` (skill `flowcatalyst-schema`) |
| A JSON operation | `orders/api.go`: declare it in `DeclareAPI`, bind it in `Bind` (skill `flowcatalyst-http-operation`) |
| A page | `orders/pages.templ` and `orders/pages.go`; its words in `i18n/en.json` |
| A delivery from the platform, a timer | `orders/receiver.go`, on a named endpoint of its own (skill `flowcatalyst-events-and-dispatch`) |
| An admin page | `orders/admin.go` (skill `flowcatalyst-admin-pages`) |
| A permission | `orders/permissions.go`; a role that grants it in `app/roles.go` |
| A setting | `config/application.yaml`; a secret in `config/secrets.local.example.yaml` with an empty value |
| A framework module (flags, push, long runs) | declared in `app.Declare`, built in `app.Build` |

## Adding a second aggregate

1. Make a package beside the first (`invoices/`), with the same files, written for the new record.
   Copy the shape, not the names: every `orders` word becomes the new one, the id prefix included.
2. Give it its own migration set: `const ModuleID = "invoices"`, its `migrations/` embedded and
   declared with `app.Module(ModuleID).Migrations(...)` in its `Declare`. A set's files are applied
   in order and never edited once released.
3. Add the set to `tools/fwsql/main.go` after the others, its queries in `sql/invoices.sql`, and
   run `make generate`: the checked SQL covers it from then on.
4. Declare it in `app.Declare` beside the first: its `Declare`, its operations (`DeclareAPI`), its
   admin section, its definitions (`DefineFor`).
5. Build it in `app.Build` beside the first: its use cases from the same runner, its repository,
   its receiver registered before `fc.Routes()`, its routes added to the tables `httpfw.NewServer` is
   given. A dispatch target is asked once (`fc.DispatchTarget(endpoint)`) and handed in as a value.
6. Give its permissions to roles in `app/roles.go`; `sync` declares them to the platform.
7. Copy the tests' shape: use cases, repository (`usecasetest.Repository`), operations and pages,
   receiver. `make check`, then `make generate` for the OpenAPI document.

From the template's `app.Build`, the order the services are made in (in the template the aggregate's
package is `sampleitem`; in your service it has your aggregate's name):

```go
runner, err := usecase.NewRunner(b, d.outbox, db)
// ...
reviewTarget, err := fc.DispatchTarget(sampleitem.ReviewEndpoint)
// ...
useCases, err := sampleitem.NewUseCases(runner, sampleitem.Deps{
	Store: store, Ids: b.Ids(), Events: event.NewFactory(b.Clock(), b.Ids()), Clock: b.Clock(),
	Review: sampleitem.Review{After: sampleitem.ReviewAfter, Target: reviewTarget},
})
```

## Rules

- One package per aggregate, and the wiring only in `app/`: a package that builds another's
  services hides the order things are made in, which the one build function exists to show.
- No container, no registry that finds packages, no `init()` that registers anything: the
  framework's wiring is plain calls, so a missing one fails at compile time or at start-up.
- An aggregate's package does not import another aggregate's package. When one must react to the
  other, it subscribes to the other's event on a named dispatch endpoint of its own.
- A use case's dependencies are values in its `Deps`: the clock and ids from the `Boot`, a dispatch
  target as a string. A test changes them through `app.Deps`, never through globals.
- Roles are declared once, in `app/roles.go`: the sign-in's permission mapping and `sync` read the
  same list, so the platform and the service cannot disagree.
- A table that only grows is partitioned (skill `flowcatalyst-schema`); the template's table is not,
  because its rows change and stay.
- Every message a page shows is a key in `i18n/en.json` under the package's prefix.
- The `flowcatalyst-*` skills are replaced by `fw skills update`; this service's own rules go in
  `AGENTS.md` (copied to `CLAUDE.md`, which `make check` compares).

## Done when

- `make check` passes, and `make generate` changes nothing.
- Built-in declaration commands (`go run . list`, `go run . routes`, `go run . config-schema`,
  `go run . sync --dry-run`) print commands, operations, settings and definitions without starting
  a database. Run `scripts/docs-path.sh` when you need the path to local sibling docs.
- The new aggregate has its own migration set, queries, tests, permissions and roles.
