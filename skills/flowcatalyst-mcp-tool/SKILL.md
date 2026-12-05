---
name: flowcatalyst-mcp-tool
description: Use when exposing an existing HTTP operation of an application built on the FlowCatalyst framework to AI agents as an MCP tool (Go `mcp`, Java `framework-http` `Mcp`), which means naming a tool, writing its description for a model, marking it as writing or destructive, the agent's role and permissions, the required rate limit, the `mcp.*` settings and the committed tool list.
---

# Exposing an operation as an MCP tool

A **tool** is a typed operation the application already has, plus a name and a description written
for a model. A tool call runs the operation's own route inside the process: the permission check,
the validation, the route's middleware, the handler, the use case and its audit row. There is no
second handler for agents, and you do not add one.

Full page: <https://docs.flowcatalyst.tech/framework/web/mcp-tools/>.
Typed operations: <https://docs.flowcatalyst.tech/framework/web/typed-operations-and-openapi/>.
The required limit: <https://docs.flowcatalyst.tech/framework/web/rate-limiting/>.

## Before you start

1. The operation exists as a typed operation, is declared with the HTTP module, names a permission
   and is not for operators only. If there is none, write it first (skill
   `flowcatalyst-http-operation`).
2. Decide that an agent should do this at all. Nothing becomes a tool because it exists.
3. Choose the name: `[a-z][a-z0-9_]{0,63}`, unique, chosen for an agent (`cancel_order`), not
   derived from the operation's id.
4. Find where the application declares its tools. The orders example in the framework's repository
   shows all of it: `go/examples/orders-demo/orders/api.go` (`DeclareTools`) and
   `go/examples/orders-demo/ordersweb/app.go`; Java `OrdersWeb` in `examples/orders-demo`.

## Naming the tools

At declaration time. Go, next to the HTTP module (`d.agents = mcp.Declare(app, d.web)`):

```go
func DeclareTools(agents *mcp.Declared) {
	agents.Instructions("orders-demo holds a client's orders. An order has a customer, lines and a status, OPEN or CANCELLED; " +
		"only an open order can change. Amounts are in cents.")
	agents.Tools(
		mcp.ToolFor(GetOrderOp, "get_order", "Read one order with its lines and its total, by the order's id."),
		mcp.ToolFor(PlaceOrderOp, "place_order",
			"Place a new, empty order for a customer. Returns the order; add its lines with add_order_line.").Writes(),
		mcp.ToolFor(CancelOrderOp, "cancel_order",
			"Cancel an open order, with a reason. A cancelled order cannot be opened again.").Destructive(),
	)
}
```

Java, declared with `Mcp.declare(app, APPLICATION, tools)` and mounted with `Mcp.builder(boot, decl).instructions(...).limit(...).mount(routes)`:

```java
McpTool.of(OrdersApi.CANCEL, "cancel_order",
    "Cancel an open order, with a reason. A cancelled order cannot be opened again.").destructive()
```

| The operation | Mark the tool |
|---|---|
| `GET` | nothing: it is read-only. Marking it as writing stops start-up |
| Any other method | `.Writes()` (Java `.writes()`) |
| `DELETE`, or an effect no other tool can undo (a cancellation) | `.Destructive()`, which implies writing |
| A write that changes nothing more when repeated with the same arguments | add `.Idempotent()` |

The agent sends one JSON object: each path and query parameter by its name, and the request body
under `body`. It gets the operation's response JSON. A refusal by the operation comes back as a tool
error that carries the error envelope of the HTTP call, so the model can correct itself.

## Serving the endpoint

Go, in the build function, with the other route tables:

```go
agentBudget, err := ratelimit.NewMemory("mcp", ratelimit.MustPolicy(120, time.Minute, 30))
if err != nil {
	return nil, err
}
agentLimit, err := ratelimit.Middleware(agentBudget, ratelimit.Principal())
if err != nil {
	return nil, err
}
agentRoutes, err := d.agents.Build(b, mcp.Options{Limit: agentLimit})
if err != nil {
	return nil, err
}
tables := []*httpfw.Routes{mod.Routes(), rt, agentRoutes}
```

Java: `.limit(RateLimit.by(MemoryRateLimiter.create("mcp", new RateLimitPolicy(120, Duration.ofMinutes(1), 30)),
KeyResolvers.principal()).build())` on `Mcp.builder(boot, decl)` (or with `RedisRateLimiter`).

The endpoint is off until `mcp.enabled` is true. `mcp.path` is `/mcp`. `mcp.public-url` and
`mcp.authorization-server` default from the auth module's settings and are required without it.
`mcp.allowed-origins` lists the origins of browser-based clients, and `mcp.max-result-bytes`
(262144) caps a result.

Declare the endpoint to the platform, or no agent can get a token for it: Go
`flowcatalyst.Build(ctx, b, fcd, flowcatalyst.WithMCP(d.agents))`, Java `.sync(PlatformResources.sync())`
on `Mcp.declare(...)`. The sync then sends the canonical `mcp.public-url` as the application's
resource, last, while the endpoint is enabled.

## Who the agent is

| The agent | Signs in as | The audit row names |
|---|---|---|
| Works on its own | a service account on the platform, with roles, through the client-credentials grant | the service account |
| Acts for a person, in that person's chat | the person, through an OAuth client the platform knows | the person |

Either way the agent asks the platform for a token with `resource` set to the endpoint's URL
(`mcp.public-url`). The endpoint accepts only a platform bearer token whose `aud` is that URL in
canonical form; a token for the platform itself opens every other route and not this one, and a
token for the endpoint opens nothing else. Two permissions decide every call:
`{application}:admin:mcp:call` for the endpoint, and the operation's own permission for each tool.
A caller is listed only the tools it holds the permission for.

## Rules

- **Never write a second handler, a private route or a separate data path for an agent.** It would
  skip the permission check, the validation and the audit row the operation has.
- **Name tools one by one. Never generate them from every operation.** Each tool is a decision
  about what an agent may do.
- **Do not validate or authorize again in front of a tool.** The route does both, so the tool and
  the HTTP call can never disagree.
- **A handler never calls another operation through `httpfw.CallOperation`** (Java
  `OperationCalls.call`). That is the seam for
  adapters such as this module. A handler calls the use case.
- **Write the description for a model**: what the tool does, when to use it, what comes back, what a
  common error means. It is all the model has to choose a tool by. It is required, at most 1,024
  characters.
- **Never put stored data in a description or in `Instructions`.** Anyone who can edit that record
  could then instruct every agent.
- **Make a role for agents** that grants `{application}:admin:mcp:call` and exactly the tools'
  permissions. Never grant it through a wildcard role or hand an agent an administrator's role: the
  audience says which tokens reach the endpoint, the permission which principals.
- **Never loosen the audience.** Do not serve the endpoint behind a resolver of your own that skips
  it (start-up refuses one that is not a `httpfw.ResourceResolver`, Java `ResourceResolver`). `mcp.accept-issuer-audience`
  is a transition for agents that do not send `resource` yet: off by default, logged, and removed
  in the release after next.
- **Never add an API key or a credential of the endpoint's own.** The agent is a platform principal.
- **The endpoint needs a limit keyed by principal** when it is on. An agent in a loop calls far
  faster than a person, and one agent must not spend another's budget. With more than one replica
  use the Redis limiter (`ratelimit/redisrl`, Java `RedisRateLimiter`): the memory one counts per process.
- **A tool call can arrive twice, and there is no idempotency key for it.** An operation that must
  be safe to repeat takes a reference of the caller's in its request, and its use case returns no
  change the second time.
- **Keep `GET` operations free of effects.** The tool is announced as read-only.
- **Give list operations a page size and a filter**, and say in the description how to read on. A
  result over `mcp.max-result-bytes` is refused after the operation ran; for a writing tool the
  write has already happened.
- **Do not add an MCP SDK or an MCP client.** The module serves the protocol itself, tools only.

## When you are done

- The tool list is regenerated and committed (`<app> mcp-tools --out web/mcp-tools.json`), and a
  test compares it with the command's output, as for the OpenAPI document
  (`TestTheCommittedToolListIsCurrent` in the example's `ordersweb/web_test.go`; Java
  `McpTesting.assertCommitted(app, file)`, `-Dmcp.update=true` to
  rewrite). A new tool then shows up in review as a change to that file.
- A test through the endpoint shows the reach: which tools a role is listed, and that a tool outside
  the role is refused with `403`. Mint the token with `authtest.Provider.AccessToken` (Java
  `TestOidcProvider.accessToken`), with `aud` set to the endpoint's URL. The
  operation's behaviour is tested as an HTTP operation, not a second time here.
- The role for agents is in the application's definitions.
- `mcp.enabled` is set where the endpoint should be served.
