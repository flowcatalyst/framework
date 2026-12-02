<!-- types: HttpClients, ServiceClient, ServiceOptions, RequestBuilder, ClientResponse, RequestMethod, RetryPolicy, Auth, ClientCredentials, HttpClientException, UnexpectedStatusException, ClientObserver, CircuitBreakerPolicy, CircuitState, Circuit, CircuitObserver, CircuitChange, HttpCapture, HttpClientModule, HttpClientOptions, ClientAuth, ServiceClients -->
# Calling other services: the HTTP client

A blocking client for virtual threads, built on Vert.x: one `ServiceClient` per service you call,
each with its base URL, timeouts, auth and retry policy. Two artifacts:

- `framework-httpclient`: the library. It does not depend on `framework-core`, so it works outside
  the framework too.
- `framework-httpclient-module`: `HttpClientModule`, which builds the clients you name in code
  (their base URL and credentials from configuration), adds the `Context`'s correlation id,
  records metrics and closes the engine at shutdown.

The specification is [contracts/http-client.md](../contracts/http-client.md).

## Configured clients

Name each client in code with how it behaves; configuration gives its base URL and the credentials
of its auth strategy (an application can have many clients, each with its own policy, so they are
code, [Config](config.md#what-configuration-holds)). From
`HttpClientModuleTest`:

```java
HttpClientModule module =
    HttpClientModule.builder()
        .client("platform", HttpClientOptions.defaults().withAuth(ClientAuth.clientCredentials().withScope("api")))
        .build();
```

```yaml
http-clients:
  instances:
    platform:
      base-url: https://platform.example.com
      auth:
        token-url: https://platform.example.com/oauth/token
        client-id: orders-service
        # client-secret: from the environment, HTTP_CLIENTS_INSTANCES_PLATFORM_AUTH_CLIENT_SECRET
```

Then, in a handler or use case, with the `Context` you are working in (from
`HttpClientModuleTest`):

```java
ServiceClient billing = app.get(ServiceClients.class).get("billing", ctx);
assertThat(billing.get("/invoices/{id}").pathParam("id", "i1").send().status()).isEqualTo(200);
```

`get(name, ctx)` sends `X-Correlation-Id` with the context's correlation id on every request, and
nothing else from the context (the client id is not sent to other services).

`HttpClientOptions` (checked when built, `IllegalArgumentException`):

| Method | Default | Meaning |
|---|---|---|
| `withConnectTimeout(Duration)` | `5s` | more than 0, at most 1 h |
| `withRequestTimeout(Duration)` | `30s` | per attempt, the whole exchange including the body; more than 0, at most 1 h |
| `withMaxResponseBytes(long)` | `10485760` | 1 B to 1 GiB; larger answers fail (`RESPONSE_TOO_LARGE`) |
| `withRetry(RetryPolicy)` | `RetryPolicy.defaults()`: 3 attempts, `200ms` to `5s`, `Retry-After` up to `30s` | see [Retries](#retries) |
| `withAuth(ClientAuth)` | `ClientAuth.none()` | the strategy; its credentials come from configuration |

Configuration of a client `<n>`, under `http-clients.instances.<n>`: `base-url` (required; absolute
`http(s)`, its path a prefix of every request) and the credentials its `ClientAuth` reads, all
required:

| `ClientAuth` | Keys under `auth` |
|---|---|
| `none()` | none |
| `bearer()` | `token` (secret) |
| `basic()` | `username`, `password` (secret) |
| `header(name)` | `value` (secret); the header name is code |
| `clientCredentials()`, then `withScope`, `withAudience`, `withMethod(POST or BASIC)` | `token-url`, `client-id`, `client-secret` (secret) |

Give secrets through the environment or `config/secrets.local.yaml`. A key in a client's section
that its strategy does not read, a section with no client of that name in code, and a client named
in code without a `base-url` all fail start-up. `.client(name, config -> ...)` computes the options
from a setting of your own ([Config](config.md#making-a-code-defined-thing-differ-per-deployment)). The engine every client
shares is configuration: `http-client.event-loops` (default 2, 1 to 64, `HTTP_CLIENT_EVENT_LOOPS`)
and `http-client.max-connections-per-host` (default 50, 1 to 1000,
`HTTP_CLIENT_MAX_CONNECTIONS_PER_HOST`); a value out of range fails start-up naming the key.
`new HttpClientModule()` is the engine defaults with no named client.

A client built in code (for example authenticated with the platform's own token) is added with
`register` (from `PlatformApiCallTest`):

```java
ServiceClient api =
    app.get(ServiceClients.class)
        .register(
            ServiceOptions.builder("platform", app.config().get(FlowCatalystModule.BASE_URL))
                .auth(Auth.bearer(platformClient::accessToken, platformClient::clearToken))
                .build());
```

### Clients that come and go

A name is unique, and a client lives until it is removed, so a client per route version, tenant
or ingestion must be removed when it is done or its metrics series pile up. Use a scoped
registration, `unregister` or `replace` (from `HttpClientModuleTest`):

```java
try (ServiceClients.Registration r = clients.registerScoped(options)) {
  r.client().get("/ping").send();
}
clients.unregister("route-v1");          // true when it was registered here
clients.replace(options);                // register, or swap the registered client of that name
```

Removing a client removes its `service` series from `fw_http_client_requests_total` and
`fw_http_client_request_duration_seconds` (via `Counter.removeSeries` and `Timer.removeSeries`).
It is safe while the client is in use: calls in flight finish, a reference still held keeps
working but is no longer measured (it never re-creates a series), and `get(name)` stops finding
it. The connection pool belongs to the engine, so nothing else is released. A scoped
registration's `close` removes only its own client, not one that replaced it. Configured clients
(`HttpClientModule.builder().client(...)`) cannot be removed or replaced: that throws.

In a unit test with no `App`, build the registry directly:
`ServiceClients.create(HttpClients.create(), Metrics.memory(1000, MonotonicClock.system()))`. It
starts empty and behaves as the module's does, so code that registers clients can be tested
without the module.

## Requests and responses

```java
Order order =
    client()
        .get("/orders/{id}")
        .pathParam("id", "a/b c?#")
        .query("q", "x&y=z")
        .sendJson(Order.class);
```

(from `ServiceClientTest`). `get`, `post`, `put`, `patch`, `delete`, `head` and
`request(method, path)` start a request; then `pathParam`, `query`, `header`, `json(value)`,
`body(bytes, contentType)`, `form(map)`, `idempotencyKey(key)`, `retryable(boolean)`,
`timeout(duration)`.

- `send()` returns a `ClientResponse` **whatever the status**: `status()`, `isSuccess()`,
  `header(name)`, `headers()` (every header, by lower-case name), `bodyText()`, `bodyBytes()`, `json(Class)` and `json(TypeReference)`.
- `sendJson(type)` decodes a 2xx body and throws `UnexpectedStatusException` otherwise, with the
  status and, when the answer is the platform's error envelope, its `error` code; never the body.
- `getJson(path, type, pathParams...)` and `postJson(path, body, type)` are shorthands.
- JSON is the framework's Jackson 3, **tolerant of unknown properties** when reading (other services
  add fields).

### What the client refuses

A request can never leave its service: the path must start with `/` and may not contain `//`, `?`,
`#`, `\`, or `.`/`..` segments, and a path parameter is percent-encoded as one segment (so `/`, `?`,
`#` cannot sneak in) and may not be empty, `.` or `..`. Header values with CR, LF or NUL are refused
(no header injection), and `Host`, `Content-Length`, `Transfer-Encoding` and `Connection` are set by
the client only. All of these are `IllegalArgumentException` before anything is sent. Redirects are
**not followed** (they would carry your `Authorization` header elsewhere); a `3xx` is returned.

### Failures

No response is an `HttpClientException` with a `kind()`: `CONNECT`, `TIMEOUT`,
`RESPONSE_TOO_LARGE`, `IO`, `DECODE` (the body is not the JSON asked for), `AUTH` (no credentials,
for example a failing token endpoint) or `INTERRUPTED` (the interrupt flag is set again). Messages
name the service, method and path template, never header values, bodies, tokens or query strings.

## Retries

Only requests that are safe to repeat are retried: `GET`, `HEAD`, `OPTIONS`, `PUT`, `DELETE`, a
request with `idempotencyKey(key)` (sent as `Idempotency-Key`), or one marked `retryable(true)`.
**`POST` and `PATCH` are never retried otherwise.** `retryable(false)` sends any request once.

Retried: `CONNECT`, `TIMEOUT` and `IO` failures, and the statuses 429, 502, 503 and 504. Waits
double from the policy's initial backoff to its maximum with jitter; a `Retry-After` up to its
`maxRetryAfter` is honoured, and a longer one returns the response at once instead of blocking. When attempts run
out, the last response is returned.

## Circuit breaker

Each configured or registered client has a circuit breaker ([resilience
contract](../contracts/resilience.md), section 1); `ServiceOptions` built for the bare library have
none unless they ask. From `CircuitBreakerModuleTest`:

```java
.client("billing", HttpClientOptions.defaults())
.client("legacy", HttpClientOptions.defaults().withCircuitBreaker(CircuitBreakerPolicy.none()))
```

Of the last 50 attempts within 60 s, once at least 10 were judged and half failed, it opens.
Connect, timeout and I/O failures and 500, 502, 503 and 504 are failures; a 429 and an interrupted
caller are neither; every other answer, 4xx included, is a success. Open, it refuses for 10 s
(doubling on each re-open, up to 2 minutes), then lets one probe through; three probe successes
close it. Tune it with `CircuitBreakerPolicy.builder()`.

- Refused before the first attempt: `HttpClientException` of kind `CIRCUIT_OPEN`, with
  `retryAfter()` when the wait is known; never retried. Refused during its own retries: the last
  response is returned, or the last failure thrown.
- `ServiceClient.circuit()` gives `state()` and `reset()`.
- Metrics `fw_http_client_circuit_state{service}` (0 closed, 1 open, 2 half-open),
  `fw_http_client_circuit_opened_total`, `fw_http_client_circuit_rejected_total` (refusals are not
  in the request metrics), the informational health check `http-client:<name>`, a `WARN` on open
  and an `INFO` on close.
- A handler that lets a `CIRCUIT_OPEN` failure escape is answered `503 UNAVAILABLE` with
  `Retry-After`, not `500` ([HTTP](http.md#errors)).

## Auth

| Strategy | Sends |
|---|---|
| `Auth.none()` | nothing |
| `Auth.bearer(supplier)` | `Authorization: Bearer ...`, asked per attempt |
| `Auth.bearer(supplier, onUnauthorized)` | as above; after a `401` the callback runs and the request is sent once more |
| `Auth.basic(user, passwordSupplier)` | `Authorization: Basic ...` |
| `Auth.header(name, valueSupplier)` | an API-key header |
| `Auth.clientCredentials(...)` | OAuth 2 client credentials |

**Client credentials** fetch a token once and reuse it until shortly before it expires
(`expires_in` minus up to 30 seconds); concurrent callers share one token request. After a `401` the
token is dropped and the request is sent once more with a new one, whatever the method (a `401` was
not processed). The client id and secret go in the form body by default (`Method.BASIC` puts them
in an `Authorization` header). The token URL must be `https`, or `http` to `localhost`.

## Metrics

Every attempt is counted in `fw_http_client_requests_total{service, method, outcome}` (the status,
or the failure kind in lower case) and timed in `fw_http_client_request_duration_seconds{service,
method}` ([metrics](background-and-metrics.md#built-in-metrics)). Without the module, pass a
`ClientObserver` to `ServiceOptions.builder(...).observer(...)`.

## Capturing calls (HttpCapture)

To see what a piece of work's outbound calls sent and received (a trace, a diagnostic), bind a sink
around it. Every attempt a `ServiceClient` makes while it is bound, a retry included, is handed to
the sink as an `HttpCapture.Exchange`:

```java
ScopedValue.where(HttpCapture.CURRENT, exchange -> record(exchange))
    .run(() -> client.get("/x").send());
```

An `Exchange` holds the service name, method, the full URL with its query, the request headers as
sent, the request body, the status, the response headers and body as received, the `attempt`
(1 for the first) and the duration. A transport failure has status 0, empty response headers, no
response body and the failure `Kind`. Header values of a sensitive name (containing, in any case,
`auth`, `key`, `token`, `secret`, `password`, `signature`, `cookie` or `session`) are already
`[redacted]`; `HttpCapture.redactHeaders(map)` applies the same rule to other headers. Bodies are
not redacted: they are yours to filter. The sink runs on the calling thread after the attempt, so
keep it quick; anything it throws is logged (WARN) and ignored, so capturing never changes a
request, its retries or its response. Unbound, a call pays one `isBound()` check.

## Without the framework

```java
try (HttpClients clients = HttpClients.create()) {
  ServiceClient orders =
      clients.service(ServiceOptions.builder("orders", URI.create("https://orders.example.com")).build());
}
```

`HttpClients` owns the engine (Vert.x and its connection pools); create one and close it at the end.
Using a client after that is `IllegalStateException`.

## Testing

The framework's own tests run the client against the JDK's `com.sun.net.httpserver` on a free local
port (`FakeServer` in `framework-httpclient`'s tests). TLS is not covered by a test: `https` uses
Vert.x's TLS with host verification and the JDK's default trust store.
