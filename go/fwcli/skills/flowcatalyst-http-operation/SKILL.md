---
name: flowcatalyst-http-operation
description: Use when adding or changing an HTTP route or JSON endpoint in an application built on the FlowCatalyst framework (Go `httpfw`, Java `framework-http`), such as a typed operation, its permission, request validation, error answers, an `Idempotency-Key`, a rate limit, and the committed OpenAPI document with the test that compares it.
---

# Adding an HTTP operation

A JSON endpoint is a **typed operation**: one value that states the method, the path, the
parameters, the body and its validator, the response, the permission and the expected failures. The
framework serves the route from it and writes the OpenAPI document from it, and the browser's client
is generated from that document. A handler reads. To write, it calls a use case (skill
`flowcatalyst-use-case`).

Full page: <https://docs.flowcatalyst.tech/framework/web/typed-operations-and-openapi/>.
Routes, errors, middleware, idempotency keys: <https://docs.flowcatalyst.tech/framework/web/http/>.
Rate limits: <https://docs.flowcatalyst.tech/framework/web/rate-limiting/>.

## Before you start

1. Find an operation of the same kind in the application and copy its shape. The orders example in
   the framework's repository has list, read and write operations (Go
   `go/examples/orders-demo/orders/api.go`, Java `OrdersApi` and `OrdersWeb` in
   `examples/orders-demo`).
2. Decide the id: `[a-z][A-Za-z0-9]*`, unique. It becomes the function name in the generated
   client. Do not rename an existing one.
3. Decide the permission, and each failure a caller can expect with its status and a stable code.
4. If the route writes, write the use case first.

## Which kind of route

| The endpoint | Write |
|---|---|
| JSON that a page, another service or an integration calls | a typed operation |
| A server-rendered page, or a native form post from one | a plain route (a form route for the post) |
| A file download, a feed, a stream, a redirect | a plain route |
| Health, metrics, the platform's deliveries, the SPA's files | nothing: the framework serves them |

## The operation

```go
AddOrderLineOp = httpfw.Post[AddLineBody, OrderView]("/api/orders/{orderId}/lines", addLineRules).
		ID("addOrderLine").Summary("Add a line to an open order").Tag("orders").
		Path(orderID).Permission(Manage).
		Error(404, "ORDER_NOT_FOUND", "there is no such order").
		Error(409, "ORDER_NOT_OPEN", "the order is cancelled and cannot change").
		Error(409, "STALE_AGGREGATE", "the order was changed by someone else; reload it and try again").Build()
```

| Step | Go | Java |
|---|---|---|
| Describe | `httpfw.Get`, `Post`, `Put`, `Patch`, `Delete`, `PostNoBody` | `Operation.get`, `post`, `put`, `patch`, `delete` |
| Declare, before configuration is read | `web.Operations(...)` on the `*httpfw.Declared` | `OpenApi.declare(app.module(id), ...)` during declare |
| Bind the handler | `rt.Bind(httpfw.Handle(op, handler))` in the build function (`web.AddRoutes(rt)` merges tables automatically) | `routes.bind(op, handler)` during build |
| Read the request | `in.Body`, `param.Value(in.Params)`, the `fw.Context` | `r.body()`, `r.path(P)`, `r.query(P)`, `r.context()` |
| Answer | the response value, or an error | `Outcome.ok(v)`, `Outcome.noContent()`, `Outcome.failed(...)` |

A request is checked in a fixed order before the handler runs: the context (`401`), the permission
(`403 FORBIDDEN`), every parameter (one `400 VALIDATION`), then the body (`415`, `400`).

## Choosing the answer to a failure

| The situation | Answer |
|---|---|
| A bad body or parameter | nothing to write: the validator and the typed parameters answer `400 VALIDATION`, naming every field |
| The use case failed | pass its error on: Go return the `*usecase.Error`, Java `Outcome.failed(f.error())` |
| The use case changed nothing | not a failure: answer from the stored record. There is no event to read (Go `Changed()` is false, Java `UseCaseResult.Unchanged`) |
| The handler itself refuses (no such record) | an error with a status and a code: Go `httpfw.NewError(status, code, message)`, Java `Outcome.failed(status, code, message)` |
| Anything unexpected | return or throw it: the caller gets `500 INTERNAL` and the cause is logged once, with the correlation id |

## What a route may also need

| The need | Add to the route |
|---|---|
| A client retries a `POST` (an offline queue) | the `Idempotency-Key` middleware: Go `httpfw.With(keys.Middleware)` from `httpfw/idempotency`, Java `DatabaseIdempotencyStore.declare(app)` and `DatabaseIdempotencyStore.build(boot, db).middleware()` (`framework-data`) |
| "How often may this caller do this?" | a rate limit: Go `ratelimit.Middleware(limiter, ratelimit.Principal())` in `httpfw.With`, Java `RateLimit.by(limiter, KeyResolvers.principal()).build()` in `RouteOptions.none().with` |
| One route takes a larger body than `http.max-body-bytes` | the route's own limit: Go `httpfw.MaxBody(n)`, Java `RouteOptions.none().maxBodyBytes(n)` |

## Rules

- **A handler does not write.** It calls a use case: a row written in a handler has no version
  check, no event and no audit row.
- **Declare and bind in the same change.** An operation declared but not bound, bound but not
  declared, bound twice, or sharing an id stops start-up.
- **Every operation names a permission**, unless it is open on purpose. The check runs before the
  request is read, so a caller without it learns nothing. Never open a route with a feature flag
  in place of the permission.
- **The client comes from the `Context`**, never from the path, the query or the body, and every
  query filters on it. Answer another client's record as not found, so that its existence does not
  leak.
- **In Go, name validated fields with `validate.For` or `validate.FieldOf`**:
  `validate.For(func(v *validate.Validator[Body], b *Body) { validate.Bind(v, &b.Name, ...) })`
  (or `validate.BindOptional` for pointer fields) takes the JSON name from the field pointer.
  `validate.Field` writes the name as text beside a getter, so keep it for converted or computed
  values. One spec per field in both languages. In Java `Validator` lives in
  `io.flowcatalyst.framework.validate` and `framework-errorprone` checks field names at compile time.
- **Constraints live in the body's validator and nowhere else.** The document and the browser's form
  read the same rules, so a second copy drifts. Share expected errors across use case and operation
  with Go `usecase.ErrorSpec` + `ErrorSpec(...)` on the operation builder.
- **Give the API its own view types.** Never return an aggregate: the document refuses types it
  cannot describe, and internal fields would reach the wire. In Go use `int32`, `int64` and
  `float64`, and a pointer with `omitzero` for an optional field. In Java `@Nullable` means "may be
  absent". Ids are strings.
- **Declare every expected failure** on the operation. A status that is not in the document is
  answered but logged at `WARN`, and the generated client does not know it.
- **An expected outcome is an error with a status and a code.** A plain error or exception becomes
  `500 INTERNAL`, which tells the caller nothing.
- **Keep customer data out of error text.** It is logged and recorded on the trace.
- **A `GET` changes nothing.** Clients, caches and agents treat it as safe to repeat.
- **An idempotency key belongs on a route that requires a context**, because it is scoped to the
  caller. It guards a client's retry only: the version check still guards concurrent edits. In Java
  use the database store in a deployed service: the memory store is one process.
- **Key a limit by client or principal only on the route.** Global middleware runs before the
  context is resolved, and every request then shares one bucket.
- **Use the Redis limiter where the number matters** (sign-in, a promised limit, more than one
  replica), and deny on a store failure for a security limit. The memory limiter counts per process.
- **Never read a limit's numbers from the request.** The caller would choose its own limit.
- **Never edit the OpenAPI document by hand.** It is written from the declarations with the
  `openapi` command and committed, so that the web build needs no running server.
- **Do not wrap the handler in a span or an access log of your own.** The framework makes the
  request's span and its log line. In Go, log with the `ctx` you were given.

## When you are done

- The document is regenerated and committed (`<app> openapi --out web/openapi.json`), and a test
  fails when it is stale. In Java that is `OpenApiTesting.assertCommitted(app, path)`, which
  rewrites the file when run with `-Dopenapi.update=true`. In Go it is the comparison below.
- Tests cover the success answer, a `400` that names each bad field, each declared error, `403`
  without the permission and `401` without credentials (skill `flowcatalyst-testing`).
- The browser's generated client is regenerated from the new document.
- If agents should call the operation, see the skill `flowcatalyst-mcp-tool`.

The Go test of the orders example. `d.web` is the `*httpfw.Declared`; `fwtest.OpenAPI(t, web)` does
the first half, returning the document or failing the test with every problem.

```go
func TestTheCommittedOpenAPIDocumentIsCurrent(t *testing.T) {
	t.Parallel()
	app := NewApp(fw.WithEnvironment(map[string]string{}), fw.WithConfigDir(t.TempDir()))
	d := Declare(app, nil)
	doc, problems := d.web.OpenAPI()
	if len(problems) > 0 {
		t.Fatalf("the document cannot be written: %v", problems)
	}
	if !bytes.Equal(doc, web.OpenAPI()) {
		t.Fatal("web/openapi.json is stale: run `go run ./examples/orders-demo openapi --out examples/orders-demo/web/openapi.json` from go/")
	}
}
```
