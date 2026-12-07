//! Framework HTTP router, fixed middleware pipeline, server runtime, and in-process [`TestClient`].

use std::any::{Any, TypeId};
use std::cmp::Reverse;
use std::collections::{BTreeMap, BTreeSet, HashMap};
use std::convert::Infallible;
use std::io::Error as IoError;
use std::net::SocketAddr;
use std::sync::Arc;
use std::time::{Duration, Instant};

use axum::body::Body;
use bytes::Bytes;
use fw_core::health::{CheckResult, Health};
use fw_core::metrics::{CONTENT_TYPE as PROMETHEUS_CONTENT_TYPE, Metrics, prometheus_text};
use fw_core::{
    BoxFuture, Context, CorrelationId, DrainSignal, Permission, ServiceError, Unavailability,
};
use http::header::{ALLOW, CONTENT_LENGTH, CONTENT_TYPE};
use http::{HeaderMap, HeaderName, HeaderValue, Method, Response, StatusCode};
use http_body_util::BodyExt;
use hyper::body::Incoming;
use hyper::service::service_fn;
use hyper_util::rt::{TokioExecutor, TokioIo};
use hyper_util::server::conn::auto::Builder as AutoServerBuilder;
use percent_encoding::percent_decode_str;
use serde::de::DeserializeOwned;
use tokio::net::TcpListener;

use crate::cors::Cors;
use crate::error::{HttpError, error_envelope_bytes};
use crate::json::decode_json;
use crate::openapi::{NamedSecurityScheme, OpenApiInfo, OpenApiInput, OperationSpec, emit};
use crate::spa::{MountedSpa, RouteSummary, Spa, extract_if_none_match};

/// Correlation ID header name.
pub const CORRELATION_HEADER: &str = "X-Correlation-Id";
/// Default global request body size limit (`1 MiB`).
pub const DEFAULT_MAX_BODY_BYTES: usize = 1024 * 1024;

/// Framework HTTP request passed to handlers and middleware.
pub struct Request {
    /// HTTP method (`GET`, `POST`, ...).
    pub method: Method,
    /// Raw request path before percent-decoding (for example `"/api/orders/123"`).
    pub raw_path: String,
    /// Optional raw query string (without leading `?`).
    pub query: Option<String>,
    /// Request headers.
    pub headers: HeaderMap,
    /// Buffered request body bytes (checked against global/route body limits).
    pub body: Bytes,
    /// Optional peer address (`"10.0.0.1"` or `"10.0.0.1:54321"`).
    pub remote_addr: Option<String>,
    /// Extracted path parameter values (populated after routing).
    pub path_params: BTreeMap<String, String>,
    /// Correlation id assigned to this request.
    pub correlation_id: CorrelationId,
    /// Authenticated request [`Context`], populated when a route requires context or a resolver ran.
    context: Option<Context>,
    /// Whether the matched route permits HTML form bodies under CSRF checks.
    pub accept_forms: bool,
    /// Arbitrary typed extensions for middleware (such as auth session info).
    extensions: HashMap<TypeId, Box<dyn Any + Send + Sync>>,
}

impl Request {
    /// Creates a new request for testing or server dispatch.
    pub fn new(method: Method, uri: &str) -> Self {
        let (raw_path, query) = match uri.split_once('?') {
            Some((p, q)) => (p.to_owned(), Some(q.to_owned())),
            None => (uri.to_owned(), None),
        };
        Self {
            method,
            raw_path,
            query,
            headers: HeaderMap::new(),
            body: Bytes::new(),
            remote_addr: None,
            path_params: BTreeMap::new(),
            correlation_id: CorrelationId::generate(),
            context: None,
            accept_forms: false,
            extensions: HashMap::new(),
        }
    }

    /// Returns a path parameter by name.
    pub fn path_param(&self, name: &str) -> Option<&str> {
        self.path_params.get(name).map(String::as_str)
    }

    /// Returns all query parameters decoded as `(key, value)` pairs in order.
    pub fn query_pairs(&self) -> Vec<(String, String)> {
        let Some(q) = &self.query else {
            return Vec::new();
        };
        if q.is_empty() {
            return Vec::new();
        }
        q.split('&')
            .filter(|part| !part.is_empty())
            .map(|pair| match pair.split_once('=') {
                Some((k, v)) => (decode_query_part(k), decode_query_part(v)),
                None => (decode_query_part(pair), String::new()),
            })
            .collect()
    }

    /// Returns the first value of a query parameter by name.
    pub fn query_param(&self, name: &str) -> Option<String> {
        self.query_pairs()
            .into_iter()
            .find(|(k, _)| k == name)
            .map(|(_, v)| v)
    }

    /// Returns all values of a repeated query parameter.
    pub fn query_param_all(&self, name: &str) -> Vec<String> {
        self.query_pairs()
            .into_iter()
            .filter(|(k, _)| k == name)
            .map(|(_, v)| v)
            .collect()
    }

    /// Returns the authenticated request [`Context`], if present.
    pub const fn context(&self) -> Option<&Context> {
        self.context.as_ref()
    }

    /// Sets the request [`Context`].
    pub fn set_context(&mut self, ctx: Context) {
        self.context = Some(ctx);
    }

    /// Inserts a typed extension value.
    pub fn insert_ext<T: Send + Sync + 'static>(&mut self, val: T) {
        self.extensions.insert(TypeId::of::<T>(), Box::new(val));
    }

    /// Retrieves a typed extension value.
    pub fn ext<T: Send + Sync + 'static>(&self) -> Option<&T> {
        self.extensions
            .get(&TypeId::of::<T>())
            .and_then(|b| b.downcast_ref::<T>())
    }

    /// Decodes the request body strictly as JSON.
    pub fn json<T: DeserializeOwned>(&self) -> Result<T, HttpError> {
        decode_json(&self.headers, &self.body)
    }
}

fn decode_query_part(s: &str) -> String {
    let plus_spaces = s.replace('+', " ");
    percent_decode_str(&plus_spaces)
        .decode_utf8_lossy()
        .into_owned()
}

/// Result type returned by framework HTTP handlers and middleware.
pub type HandlerResult = Result<Response<Body>, HttpError>;

/// Continuation passed to [`Middleware`].
pub type Next = Box<dyn FnOnce(Request) -> BoxFuture<'static, HandlerResult> + Send>;

/// Framework HTTP handler function.
pub type HandlerFn = Arc<dyn Fn(Request) -> BoxFuture<'static, HandlerResult> + Send + Sync>;

/// Framework HTTP middleware function (global or per-route).
pub type Middleware = Arc<dyn Fn(Request, Next) -> BoxFuture<'static, HandlerResult> + Send + Sync>;

/// Resolves an authenticated [`Context`] from an incoming request (e.g. session cookie, bearer
/// JWT, or DPoP field token).
pub type ContextResolver =
    Arc<dyn Fn(&mut Request) -> BoxFuture<'static, Result<Context, HttpError>> + Send + Sync>;

/// Per-route options.
#[derive(Clone, Default)]
pub struct RouteOptions {
    /// Route-specific middleware (runs after routing and context resolution).
    pub middleware: Vec<Middleware>,
    /// Override global body byte limit for this route.
    pub max_body_bytes: Option<usize>,
    /// Require an authenticated [`Context`].
    pub require_context: bool,
    /// Require a specific permission string (implies `require_context`).
    pub permission: Option<String>,
    /// Restrict to platform operators (`ANCHOR` tier, implies `require_context`).
    pub operators_only: bool,
    /// Allow HTML form bodies on this route under F16 CSRF checks.
    pub accept_forms: bool,
    /// Module name for diagnostics and SPA mount checks.
    pub registrant: String,
    /// Server-owned route (bypasses application global middleware and drain guard).
    pub is_server_route: bool,
}

#[derive(Clone)]
struct Segment {
    literal: Option<String>,
    param: Option<String>,
}

#[derive(Clone)]
struct CompiledRoute {
    method: Method,
    pattern: String,
    segments: Vec<Segment>,
    raw_segments: Vec<String>,
    handler: HandlerFn,
    options: RouteOptions,
}

impl CompiledRoute {
    fn matches(&self, decoded: &[String]) -> Option<BTreeMap<String, String>> {
        if self.segments.len() != decoded.len() {
            return None;
        }
        let mut params = BTreeMap::new();
        for (seg, val) in self.segments.iter().zip(decoded.iter()) {
            if let Some(lit) = &seg.literal {
                if lit != val {
                    return None;
                }
            } else if let Some(name) = &seg.param {
                if val.is_empty() {
                    return None;
                }
                params.insert(name.clone(), val.clone());
            }
        }
        Some(params)
    }

    fn specificity(&self) -> (usize, usize) {
        let literals = self.segments.iter().filter(|s| s.literal.is_some()).count();
        (literals, self.segments.len())
    }
}

/// Builder collecting application routes, global middleware, typed OpenAPI operations, security
/// schemes, and an optional SPA fallback.
#[derive(Default)]
pub struct Router {
    routes: Vec<CompiledRoute>,
    global_middleware: Vec<Middleware>,
    context_resolver: Option<ContextResolver>,
    spa: Option<(Spa, String)>,
    openapi_info: Option<OpenApiInfo>,
    operations: Vec<OperationSpec>,
    security_schemes: Vec<NamedSecurityScheme>,
    problems: Vec<String>,
}

impl Router {
    /// Creates an empty router.
    pub fn new() -> Self {
        Self::default()
    }

    /// Sets the OpenAPI document `info` (`title`, `version`).
    pub fn openapi_info(&mut self, title: impl Into<String>, version: impl Into<String>) {
        if self.openapi_info.is_some() {
            self.problems
                .push("OpenAPI info was declared twice".to_owned());
        } else {
            self.openapi_info = Some(OpenApiInfo::new(title, version));
        }
    }

    /// Registers a security scheme for the OpenAPI document.
    pub fn security_scheme(&mut self, scheme: NamedSecurityScheme) {
        self.security_schemes.push(scheme);
    }

    /// Sets the [`ContextResolver`] used by routes requiring authentication.
    pub fn context_resolver(&mut self, resolver: ContextResolver) {
        self.context_resolver = Some(resolver);
    }

    /// Appends global middleware (runs on application routes, never on `/health/*` or `/metrics`).
    pub fn use_middleware(&mut self, mw: Middleware) {
        self.global_middleware.push(mw);
    }

    /// Mounts a built [`Spa`] as the router's unmatched-route fallback.
    pub fn spa(&mut self, spa: Spa, registrant: impl Into<String>) {
        if self.spa.is_some() {
            self.problems.push("SPA mounted twice".to_owned());
        } else {
            self.spa = Some((spa, registrant.into()));
        }
    }

    /// Registers a route with full [`RouteOptions`].
    pub fn route(
        &mut self,
        method: Method,
        pattern: &str,
        handler: HandlerFn,
        options: RouteOptions,
    ) {
        match parse_pattern(pattern) {
            Ok((segments, raw_segments)) => {
                self.routes.push(CompiledRoute {
                    method,
                    pattern: pattern.to_owned(),
                    segments,
                    raw_segments,
                    handler,
                    options,
                });
            }
            Err(e) => self.problems.push(format!("route {method} {pattern}: {e}")),
        }
    }

    /// Registers a public `GET` route.
    pub fn get(&mut self, pattern: &str, handler: HandlerFn) {
        self.route(Method::GET, pattern, handler, RouteOptions::default());
    }

    /// Registers a public `POST` route.
    pub fn post(&mut self, pattern: &str, handler: HandlerFn) {
        self.route(Method::POST, pattern, handler, RouteOptions::default());
    }

    /// Registers a public `PUT` route.
    pub fn put(&mut self, pattern: &str, handler: HandlerFn) {
        self.route(Method::PUT, pattern, handler, RouteOptions::default());
    }

    /// Registers a public `PATCH` route.
    pub fn patch(&mut self, pattern: &str, handler: HandlerFn) {
        self.route(Method::PATCH, pattern, handler, RouteOptions::default());
    }

    /// Registers a public `DELETE` route.
    pub fn delete(&mut self, pattern: &str, handler: HandlerFn) {
        self.route(Method::DELETE, pattern, handler, RouteOptions::default());
    }

    /// Records a typed operation's OpenAPI specification alongside its route.
    pub fn add_operation_spec(&mut self, spec: OperationSpec) {
        self.operations.push(spec);
    }

    /// Emits the OpenAPI 3.1 document from all declared operations.
    pub fn emit_openapi(&self) -> Result<Vec<u8>, Vec<String>> {
        emit(OpenApiInput {
            info: self.openapi_info.clone(),
            operations: self.operations.clone(),
            security: self.security_schemes.clone(),
            problems: self.problems.clone(),
            operations_only: false,
        })
    }

    /// Compiles the router into a runnable [`Dispatcher`].
    pub fn build(mut self, config: DispatcherConfig) -> Result<Dispatcher, Vec<String>> {
        let mut problems = self.problems;

        // Detect duplicate route shapes (method + param-normalized pattern).
        let mut seen: HashMap<(Method, Vec<String>), String> = HashMap::new();
        for r in &self.routes {
            let norm: Vec<String> = r
                .segments
                .iter()
                .map(|s| s.literal.clone().unwrap_or_else(|| "{}".to_owned()))
                .collect();
            if let Some(prev) = seen.insert((r.method.clone(), norm), r.pattern.clone()) {
                problems.push(format!(
                    "duplicate route {} {} (collides with {})",
                    r.method, r.pattern, prev
                ));
            }
        }

        // Validate OpenAPI operations (operations_only mode at server startup).
        if !self.operations.is_empty()
            && let Err(errs) = emit(OpenApiInput {
                info: self.openapi_info.clone(),
                operations: self.operations.clone(),
                security: self.security_schemes.clone(),
                problems: Vec::new(),
                operations_only: true,
            })
        {
            problems.extend(errs);
        }

        // Mount SPA against the route table.
        let mut mounted_spa = None;
        if let Some((spa, registrant)) = self.spa.take() {
            let summaries: Vec<RouteSummary> = self
                .routes
                .iter()
                .map(|r| RouteSummary {
                    method: r.method.as_str().to_owned(),
                    pattern: r.pattern.clone(),
                    segments: r.raw_segments.clone(),
                    registrant: if r.options.registrant.is_empty() {
                        "app".to_owned()
                    } else {
                        r.options.registrant.clone()
                    },
                })
                .collect();
            match MountedSpa::mount(spa, &registrant, &summaries, &config.environment) {
                Ok((h, line)) => {
                    tracing::info!("{line}");
                    mounted_spa = Some(h);
                }
                Err(errs) => problems.extend(errs),
            }
        }

        if !problems.is_empty() {
            return Err(problems);
        }

        // Sort routes so more specific (more literal segments) always win.
        self.routes.sort_by_key(|r| Reverse(r.specificity()));

        Ok(Dispatcher {
            inner: Arc::new(DispatcherInner {
                routes: self.routes,
                global_middleware: self.global_middleware,
                context_resolver: self.context_resolver,
                spa: mounted_spa,
                config,
            }),
        })
    }
}

/// Runtime configuration for [`Dispatcher`].
#[derive(Clone)]
pub struct DispatcherConfig {
    /// Global maximum request body bytes (default `1 MiB`).
    pub max_body_bytes: usize,
    /// Optional CORS handler.
    pub cors: Option<Cors>,
    /// `APP_ENV` (`local`, `test`, `staging`, `production`).
    pub environment: String,
    /// Optional framework health registry (enables `/health/live`, `/health/ready`).
    pub health: Option<Health>,
    /// Optional framework metrics registry (enables `/metrics` and HTTP metrics).
    pub metrics: Option<Metrics>,
    /// Optional drain signal (rejects new non-health requests with 503 when draining).
    pub drain: Option<DrainSignal>,
    /// Optional unavailability cause-chain detector.
    pub unavailability: Option<Unavailability>,
}

impl Default for DispatcherConfig {
    fn default() -> Self {
        Self {
            max_body_bytes: DEFAULT_MAX_BODY_BYTES,
            cors: None,
            environment: "test".to_owned(),
            health: None,
            metrics: None,
            drain: None,
            unavailability: None,
        }
    }
}

struct DispatcherInner {
    routes: Vec<CompiledRoute>,
    global_middleware: Vec<Middleware>,
    context_resolver: Option<ContextResolver>,
    spa: Option<MountedSpa>,
    config: DispatcherConfig,
}

/// Compiled HTTP dispatcher executing the fixed framework middleware pipeline.
#[derive(Clone)]
pub struct Dispatcher {
    inner: Arc<DispatcherInner>,
}

impl Dispatcher {
    /// Dispatches one framework [`Request`] through the fixed pipeline.
    pub async fn dispatch(&self, mut req: Request) -> Response<Body> {
        let started = Instant::now();
        let method = req.method.clone();
        let req_headers = req.headers.clone();

        // 1. Correlation ID (honor inbound valid X-Correlation-Id or generate one).
        if let Some(inbound) = req
            .headers
            .get(CORRELATION_HEADER)
            .and_then(|v| v.to_str().ok())
            .and_then(|s| CorrelationId::try_from(s).ok())
        {
            req.correlation_id = inbound;
        }
        let corr_id = req.correlation_id.clone();

        // 2. Built-in server endpoints (/health/live, /health/ready, /metrics) bypass app global middleware.
        if let Some(resp) = self.maybe_server_endpoint(&req).await {
            return finalize_response(resp, &corr_id, &method, None, &req_headers);
        }

        // 3. CORS preflight (outside auth and application middleware).
        if let Some(cors) = &self.inner.config.cors
            && let Some(preflight) = cors.maybe_preflight(&method, &req_headers)
        {
            return finalize_response(preflight, &corr_id, &method, None, &req_headers);
        }

        // 4. Drain guard: reject new requests once draining begins.
        if let Some(drain) = &self.inner.config.drain
            && drain.is_draining()
        {
            let resp = HttpError::unavailable("server is shutting down", 5).into_response();
            return finalize_response(
                resp,
                &corr_id,
                &method,
                self.inner.config.cors.as_ref(),
                &req_headers,
            );
        }

        // 5. Execute global middleware wrapping route matching + handler dispatch.
        let inner = Arc::clone(&self.inner);
        let core_handler: Next = Box::new(move |req: Request| {
            Box::pin(async move { dispatch_routed(&inner, req).await })
        });

        let chain = self
            .inner
            .global_middleware
            .iter()
            .rev()
            .fold(core_handler, |next, mw| {
                let mw = Arc::clone(mw);
                Box::new(move |req: Request| mw(req, next))
            });

        let resp = match chain(req).await {
            Ok(r) => r,
            Err(err) => err.into_response(),
        };

        let status = resp.status().as_u16();
        let elapsed = started.elapsed();
        if let Some(metrics) = &self.inner.config.metrics {
            let status_s = status.to_string();
            if let Ok(c) = metrics.counter(
                "fw_http_requests_total",
                "Total HTTP requests handled.",
                &["method", "status"],
            ) && let Ok(s) = c.labels(&[method.as_str(), status_s.as_str()])
            {
                s.inc();
            }
            if let Ok(t) = metrics.timer(
                "fw_http_request_duration_seconds",
                "HTTP request duration in seconds.",
                &["method"],
            ) && let Ok(s) = t.labels(&[method.as_str()])
            {
                s.record(elapsed);
            }
        }

        finalize_response(
            resp,
            &corr_id,
            &method,
            self.inner.config.cors.as_ref(),
            &req_headers,
        )
    }

    async fn maybe_server_endpoint(&self, req: &Request) -> Option<Response<Body>> {
        if req.method != Method::GET && req.method != Method::HEAD {
            return None;
        }
        match req.raw_path.as_str() {
            "/health/live" if self.inner.config.health.is_some() => {
                let body = br#"{"status":"UP"}"#.to_vec();
                let resp = build_static_json(StatusCode::OK, body, &req.method);
                Some(resp)
            }
            "/health/ready" => {
                let health = self.inner.config.health.as_ref()?;
                let report = health.check().await;
                let ready = report.is_ready();
                let status = if ready {
                    StatusCode::OK
                } else {
                    StatusCode::SERVICE_UNAVAILABLE
                };
                let mut checks = serde_json::Map::new();
                for (name, res, _) in report.results() {
                    let mut entry = serde_json::Map::new();
                    match res {
                        CheckResult::Up => {
                            entry.insert(
                                "status".to_owned(),
                                serde_json::Value::String("UP".to_owned()),
                            );
                        }
                        CheckResult::Down(msg) => {
                            entry.insert(
                                "status".to_owned(),
                                serde_json::Value::String("DOWN".to_owned()),
                            );
                            entry.insert(
                                "message".to_owned(),
                                serde_json::Value::String(msg.clone()),
                            );
                        }
                        CheckResult::TimedOut => {
                            entry.insert(
                                "status".to_owned(),
                                serde_json::Value::String("DOWN".to_owned()),
                            );
                            entry.insert(
                                "message".to_owned(),
                                serde_json::Value::String("timed out".to_owned()),
                            );
                        }
                    }
                    checks.insert(name.clone(), serde_json::Value::Object(entry));
                }
                let mut root = serde_json::Map::new();
                root.insert(
                    "status".to_owned(),
                    serde_json::Value::String(if ready { "UP" } else { "DOWN" }.to_owned()),
                );
                root.insert("checks".to_owned(), serde_json::Value::Object(checks));
                let body = serde_json::to_vec(&serde_json::Value::Object(root))
                    .unwrap_or_else(|_| br#"{"status":"DOWN"}"#.to_vec());
                Some(build_static_json(status, body, &req.method))
            }
            "/metrics" => {
                let metrics = self.inner.config.metrics.as_ref()?;
                let text = prometheus_text(&metrics.snapshot());
                let bytes = text.into_bytes();
                let body = if req.method == Method::HEAD {
                    Body::empty()
                } else {
                    Body::from(bytes.clone())
                };
                Some(
                    Response::builder()
                        .status(StatusCode::OK)
                        .header(CONTENT_TYPE, PROMETHEUS_CONTENT_TYPE)
                        .header(CONTENT_LENGTH, bytes.len().to_string())
                        .body(body)
                        .unwrap_or_else(|_| Response::new(Body::empty())),
                )
            }
            _ => None,
        }
    }

    /// Serves this dispatcher over TCP using `hyper` HTTP/1.1 until `drain` triggers.
    pub async fn serve(self, listener: TcpListener, drain: DrainSignal) -> Result<(), IoError> {
        let max_body = self.inner.config.max_body_bytes;
        loop {
            tokio::select! {
                _ = drain.draining() => {
                    break;
                }
                accepted = listener.accept() => {
                    let (stream, peer) = accepted?;
                    let disp = self.clone();
                    tokio::spawn(async move {
                        let io = TokioIo::new(stream);
                        let svc = service_fn(move |hyper_req: http::Request<Incoming>| {
                            let disp = disp.clone();
                            async move {
                                let resp = handle_hyper_request(disp, hyper_req, peer, max_body).await;
                                Ok::<_, Infallible>(resp)
                            }
                        });
                        if let Err(err) = AutoServerBuilder::new(TokioExecutor::new())
                            .serve_connection(io, svc)
                            .await
                        {
                            tracing::debug!(error = %err, "HTTP connection ended");
                        }
                    });
                }
            }
        }
        Ok(())
    }
}

async fn handle_hyper_request(
    dispatcher: Dispatcher,
    hyper_req: http::Request<Incoming>,
    peer: SocketAddr,
    max_body_bytes: usize,
) -> Response<Body> {
    let (parts, body) = hyper_req.into_parts();
    let collected = match body.collect().await {
        Ok(c) => c.to_bytes(),
        Err(_) => return HttpError::validation("failed to read request body").into_response(),
    };
    let uri = parts.uri.path_and_query().map_or("/", |pq| pq.as_str());
    let mut req = Request::new(parts.method, uri);
    req.headers = parts.headers;
    req.remote_addr = Some(peer.to_string());
    if collected.len() > max_body_bytes {
        // Still allow per-route larger limits if configured, handled in dispatch_routed;
        // default check happens there against route override or global max.
    }
    req.body = collected;
    dispatcher.dispatch(req).await
}

async fn dispatch_routed(inner: &DispatcherInner, mut req: Request) -> HandlerResult {
    // Split and percent-decode path segments.
    let decoded = match split_and_decode_segments(&req.raw_path) {
        Ok(segs) => segs,
        Err(()) => {
            return Err(
                HttpError::validation("request is invalid").with_details(vec![(
                    "path".to_owned(),
                    "INVALID_ENCODING: contains an invalid percent-escape".to_owned(),
                )]),
            );
        }
    };

    // Match exact method first (or GET for HEAD).
    let match_method = if req.method == Method::HEAD {
        Method::GET
    } else {
        req.method.clone()
    };

    let mut matched_route: Option<(&CompiledRoute, BTreeMap<String, String>)> = None;
    let mut allowed_methods: BTreeSet<String> = BTreeSet::new();

    for route in &inner.routes {
        if let Some(params) = route.matches(&decoded) {
            allowed_methods.insert(route.method.as_str().to_owned());
            if route.method == Method::GET {
                allowed_methods.insert("HEAD".to_owned());
            }
            if matched_route.is_none() && route.method == match_method {
                matched_route = Some((route, params));
            }
        }
    }

    if let Some((route, params)) = matched_route {
        // Check body limit (route override or global).
        let limit = route
            .options
            .max_body_bytes
            .unwrap_or(inner.config.max_body_bytes);
        if req.body.len() > limit {
            return Err(HttpError::payload_too_large("request body exceeds limit"));
        }

        req.path_params = params;
        req.accept_forms = route.options.accept_forms;

        // Resolve context if required.
        let needs_ctx = route.options.require_context
            || route.options.permission.is_some()
            || route.options.operators_only;
        if needs_ctx {
            let resolver = inner
                .context_resolver
                .as_ref()
                .ok_or_else(|| HttpError::unauthenticated("authentication is not configured"))?;
            let ctx = resolver(&mut req).await?;
            if let Some(perm) = &route.options.permission
                && let Ok(parsed_perm) = Permission::try_from(perm.as_str())
                && !ctx.has_permission(&parsed_perm)
            {
                return Err(HttpError::forbidden(
                    "FORBIDDEN",
                    format!("requires permission {perm}"),
                ));
            }
            if route.options.operators_only && !ctx.is_platform_operator() {
                return Err(HttpError::forbidden(
                    "FORBIDDEN",
                    "this operation is for platform operators only",
                ));
            }
            req.set_context(ctx);
        }

        // Run route-level middleware around the handler.
        let handler = Arc::clone(&route.handler);
        let base: Next = Box::new(move |r: Request| handler(r));
        let chain = route
            .options
            .middleware
            .iter()
            .rev()
            .fold(base, |next, mw| {
                let mw = Arc::clone(mw);
                Box::new(move |r: Request| mw(r, next))
            });
        let is_head = req.method == Method::HEAD;
        let resp = chain(req).await?;
        if is_head {
            let (parts, _) = resp.into_parts();
            return Ok(Response::from_parts(parts, Body::empty()));
        }
        return Ok(resp);
    }

    // Path matched another method -> OPTIONS or 405 Method Not Allowed.
    if !allowed_methods.is_empty() {
        allowed_methods.insert("OPTIONS".to_owned());
        let allow = allowed_methods.into_iter().collect::<Vec<_>>().join(", ");
        if req.method == Method::OPTIONS {
            return Ok(Response::builder()
                .status(StatusCode::NO_CONTENT)
                .header(ALLOW, allow)
                .body(Body::empty())
                .unwrap_or_else(|_| Response::new(Body::empty())));
        }
        return Err(HttpError::method_not_allowed(&allow));
    }

    // Fallback to mounted SPA if any.
    if let Some(spa) = &inner.spa {
        let inm = extract_if_none_match(&req.headers);
        if let Some((resp, _)) = spa.answer(&req.method, &decoded, &inm) {
            return Ok(resp);
        }
    }

    Err(HttpError::not_found("no route for this path"))
}

fn finalize_response(
    mut resp: Response<Body>,
    corr_id: &CorrelationId,
    method: &Method,
    cors: Option<&Cors>,
    req_headers: &HeaderMap,
) -> Response<Body> {
    if let Ok(hv) = HeaderValue::from_str(corr_id.as_str()) {
        resp.headers_mut()
            .insert(HeaderName::from_static("x-correlation-id"), hv);
    }
    resp.headers_mut()
        .entry(HeaderName::from_static("x-content-type-options"))
        .or_insert(HeaderValue::from_static("nosniff"));
    if let Some(c) = cors {
        c.apply_to_response(req_headers, resp.headers_mut());
    }
    if method == Method::HEAD {
        let (parts, _) = resp.into_parts();
        return Response::from_parts(parts, Body::empty());
    }
    resp
}

fn build_static_json(status: StatusCode, body: Vec<u8>, method: &Method) -> Response<Body> {
    let len = body.len().to_string();
    let payload = if method == Method::HEAD {
        Body::empty()
    } else {
        Body::from(body)
    };
    Response::builder()
        .status(status)
        .header(CONTENT_TYPE, "application/json")
        .header(CONTENT_LENGTH, len)
        .body(payload)
        .unwrap_or_else(|_| Response::new(Body::empty()))
}

fn parse_pattern(pattern: &str) -> Result<(Vec<Segment>, Vec<String>), String> {
    if !pattern.starts_with('/') {
        return Err("route pattern must start with '/'".to_owned());
    }
    if pattern == "/" {
        return Ok((
            vec![Segment {
                literal: Some(String::new()),
                param: None,
            }],
            vec![String::new()],
        ));
    }
    let mut segs = Vec::new();
    let mut raw = Vec::new();
    for part in pattern[1..].split('/') {
        raw.push(part.to_owned());
        if part.starts_with('{') && part.ends_with('}') && part.len() > 2 {
            segs.push(Segment {
                literal: None,
                param: Some(part[1..part.len() - 1].to_owned()),
            });
        } else {
            segs.push(Segment {
                literal: Some(part.to_owned()),
                param: None,
            });
        }
    }
    Ok((segs, raw))
}

fn split_and_decode_segments(raw_path: &str) -> Result<Vec<String>, ()> {
    if !raw_path.starts_with('/') {
        return Err(());
    }
    if raw_path == "/" {
        return Ok(vec![String::new()]);
    }
    let mut out = Vec::new();
    for seg in raw_path[1..].split('/') {
        // Reject malformed percent escapes such as `%ZZ` or trailing `%`.
        let bytes = seg.as_bytes();
        let mut i = 0;
        while i < bytes.len() {
            if bytes[i] == b'%' {
                if i + 2 >= bytes.len()
                    || !bytes[i + 1].is_ascii_hexdigit()
                    || !bytes[i + 2].is_ascii_hexdigit()
                {
                    return Err(());
                }
                i += 3;
            } else {
                i += 1;
            }
        }
        let decoded = percent_decode_str(seg)
            .decode_utf8()
            .map_err(|_| ())?
            .into_owned();
        out.push(decoded);
    }
    Ok(out)
}

/// In-process HTTP test client for [`Dispatcher`] (no TCP socket required).
#[derive(Clone)]
pub struct TestClient {
    dispatcher: Dispatcher,
}

/// Captured HTTP response returned by [`TestClient`].
#[derive(Debug, Clone)]
pub struct TestResponse {
    /// HTTP status code.
    pub status: u16,
    /// Response headers.
    pub headers: HeaderMap,
    /// Collected response body bytes.
    pub body: Bytes,
}

impl TestResponse {
    /// Returns the first header value by case-insensitive name.
    pub fn header(&self, name: &str) -> Option<&str> {
        self.headers.get(name).and_then(|v| v.to_str().ok())
    }

    /// Returns the response body as UTF-8 text.
    pub fn text(&self) -> String {
        String::from_utf8_lossy(&self.body).into_owned()
    }

    /// Parses the response body as JSON.
    pub fn json<T: DeserializeOwned>(&self) -> Result<T, serde_json::Error> {
        serde_json::from_slice(&self.body)
    }
}

impl TestClient {
    /// Wraps a compiled [`Dispatcher`].
    pub const fn new(dispatcher: Dispatcher) -> Self {
        Self { dispatcher }
    }

    /// Sends a [`Request`] through the dispatcher and collects the full response body.
    pub async fn send(&self, req: Request) -> TestResponse {
        let resp = self.dispatcher.dispatch(req).await;
        let status = resp.status().as_u16();
        let headers = resp.headers().clone();
        let body = resp
            .into_body()
            .collect()
            .await
            .map(|c| c.to_bytes())
            .unwrap_or_default();
        TestResponse {
            status,
            headers,
            body,
        }
    }

    /// Convenience `GET` request.
    pub async fn get(&self, uri: &str) -> TestResponse {
        self.send(Request::new(Method::GET, uri)).await
    }

    /// Convenience `POST` request with a JSON body.
    pub async fn post_json<T: serde::Serialize>(&self, uri: &str, body: &T) -> TestResponse {
        let mut req = Request::new(Method::POST, uri);
        req.headers
            .insert(CONTENT_TYPE, HeaderValue::from_static("application/json"));
        req.body = Bytes::from(serde_json::to_vec(body).unwrap_or_default());
        self.send(req).await
    }
}

/// Converts an `HttpError` into raw JSON envelope bytes (re-exported helper for tests).
pub fn envelope_json(code: &str, message: &str) -> Vec<u8> {
    error_envelope_bytes(code, message, &[])
}

/// Helper converting any [`ServiceError`] into an [`HttpError`] inside handlers.
pub fn map_service_error<E: ServiceError>(err: E) -> HttpError {
    HttpError::from_service_error(&err)
}

/// Standard HTTP server defaults for module registration.
pub const DEFAULT_HOST: &str = "0.0.0.0";
/// Default HTTP listen port.
pub const DEFAULT_PORT: u16 = 8080;
/// Default request timeout.
pub const DEFAULT_REQUEST_TIMEOUT: Duration = Duration::from_secs(30);
