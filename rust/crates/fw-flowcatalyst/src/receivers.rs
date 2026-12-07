//! Signed webhook receivers for FlowCatalyst dispatch jobs and scheduled jobs (contract sections 4, 4a, 4b).

use std::collections::HashMap;
use std::fmt;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex, OnceLock};
use std::time::Duration;

use axum::body::Body;
use chrono::{DateTime, Utc};
use fw_core::{
    ApplicationCode, BoxFuture, CausationId, ClientId, Context, CorrelationId, ExecutionId,
    PrincipalId, PrincipalKind,
};
use fw_http::{HttpError, Request, RouteOptions, Router};
use fw_locks::{Acquire, LeaseLength, Lock, LockKey, LockName};
use http::{HeaderMap, HeaderValue, Method, Response, StatusCode, header};
use regex::Regex;
use serde::de::{Error as DeError, MapAccess, Visitor};
use serde::{Deserialize, Deserializer};
use serde_json::{Map, Value};
use tokio::sync::Notify;
use tokio::time::{sleep, timeout};
use tokio_util::sync::CancellationToken;

use crate::client::PlatformClient;
use crate::gate::SignatureGate;

const JOB_ID_HEADER: &str = "x-dispatch-job-id";
const EVENT_TYPE_HEADER: &str = "x-event-type";
const CLIENT_HEADER: &str = "x-flowcatalyst-client";
const OUTCOME_HEADER: &str = "FlowCatalyst-Outcome";
const LOCK_PREFIX: &str = "scheduled-job:";
const MAX_REASON_CHARS: usize = 500;
const MAX_RESULT_CHARS: usize = 10_000;
const MAX_DEFER_SECS: u64 = u32::MAX as u64;
const COMPLETION_RETRIES: usize = 3;

fn job_id_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        #[expect(clippy::expect_used, reason = "constant regex")]
        Regex::new(r"^[A-Za-z0-9._:-]{1,128}$").expect("valid regex")
    })
}

fn event_type_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        #[expect(clippy::expect_used, reason = "constant regex")]
        Regex::new(r"^[A-Za-z0-9._:-]{1,255}$").expect("valid regex")
    })
}

fn client_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        #[expect(clippy::expect_used, reason = "constant regex")]
        Regex::new(r"^([A-Za-z0-9._-]{1,100}):([A-Za-z0-9._-]{1,100})$").expect("valid regex")
    })
}

fn correlation_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        #[expect(clippy::expect_used, reason = "constant regex")]
        Regex::new(r"^[\x21-\x7E]{1,200}$").expect("valid regex")
    })
}

fn endpoint_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        #[expect(clippy::expect_used, reason = "constant regex")]
        Regex::new(r"^[a-z0-9][a-z0-9._-]{0,63}$").expect("valid regex")
    })
}

fn job_code_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        #[expect(clippy::expect_used, reason = "constant regex")]
        Regex::new(r"^[a-z0-9][a-z0-9._-]{0,127}$").expect("valid regex")
    })
}

/// Client parsed from `X-FlowCatalyst-Client: {id}:{code}`.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct DeliveryClient {
    /// Platform client id (`clt_...`).
    pub id: String,
    /// Validated client identifier code.
    pub code: ClientId,
}

/// Metadata extracted from a dispatch delivery.
#[derive(Debug, Clone)]
pub struct DeliveryMeta {
    /// Dispatch job id (`X-Dispatch-Job-Id`).
    pub job_id: String,
    /// Event type (`X-Event-Type`).
    pub event_type: String,
    /// Optional delivery client.
    pub client: Option<DeliveryClient>,
    /// 1-based attempt number (`0` for data-only).
    pub attempt: u32,
    /// Optional event source.
    pub source: String,
    /// Optional event subject.
    pub subject: String,
    /// Optional message group.
    pub message_group: String,
    /// Correlation id (from envelope when well-formed, else generated).
    pub correlation_id: CorrelationId,
    /// Whether the body was raw data rather than a platform envelope.
    pub data_only: bool,
    /// Raw request body bytes.
    pub raw: Vec<u8>,
}

/// Dispatch delivery passed to handlers.
#[derive(Debug, Clone)]
pub struct Delivery {
    /// Delivery metadata.
    pub meta: DeliveryMeta,
    /// Parsed `data` field (or parsed raw body for data-only), if present.
    pub data: Option<Value>,
}

/// Outcome returned by a dispatch handler.
#[derive(Debug, Clone)]
pub enum DispatchResult {
    /// Delivery processed (`200 {"ack":true}`).
    Ack,
    /// Ask the platform to retry after `delay` (`200 {"ack":false,"delaySeconds":N}`).
    Defer(Duration),
    /// Permanently reject delivery (`422 REJECTED` + `FlowCatalyst-Outcome: reject`).
    Reject(String),
}

/// Async dispatch handler function.
pub type DispatchHandler = Arc<
    dyn Fn(Context, Delivery) -> BoxFuture<'static, Result<DispatchResult, String>> + Send + Sync,
>;

/// Scheduled-job firing passed to handlers.
#[derive(Debug, Clone)]
pub struct Firing {
    /// Job definition id.
    pub job_id: String,
    /// Job code.
    pub job_code: String,
    /// Firing instance id.
    pub instance_id: String,
    /// Scheduled firing time if present.
    pub scheduled_for: Option<DateTime<Utc>>,
    /// Actual firing time.
    pub fired_at: DateTime<Utc>,
    /// Trigger kind (`CRON` or `MANUAL`).
    pub trigger: String,
    /// Correlation id.
    pub correlation_id: CorrelationId,
    /// Optional JSON payload.
    pub payload: Option<Value>,
    /// Whether the platform expects a completion callback.
    pub tracks_completion: bool,
    /// Optional per-firing timeout override.
    pub timeout: Option<Duration>,
    /// Whether concurrent runs are permitted.
    pub concurrent: bool,
    /// Overlap lock fencing token (present for exclusive runs).
    pub fencing_token: Option<i64>,
}

/// Outcome returned by a scheduled-job handler.
#[derive(Debug, Clone)]
pub enum JobResult {
    /// Succeeded with optional JSON summary payload.
    Success(Option<Value>),
    /// Failed with caller-safe message.
    Failure(String),
}

/// Registration options for a scheduled-job handler.
#[derive(Debug, Clone, Copy, Default)]
pub struct JobOptions {
    /// When `true`, refuses any firing that requests exclusive (`concurrent=false`) execution.
    pub always_concurrent: bool,
}

/// Async scheduled-job handler function.
pub type JobHandler = Arc<
    dyn Fn(Context, Firing, CancellationToken) -> BoxFuture<'static, Result<JobResult, String>>
        + Send
        + Sync,
>;

/// Provider resolving the application's service principal id (or returning an error -> 503).
pub type ServicePrincipalProvider =
    Arc<dyn Fn() -> BoxFuture<'static, Result<PrincipalId, String>> + Send + Sync>;

/// Callback reporting scheduled-job completion (`(instance_id, status, result_json)`).
pub type CompletionReporter = Arc<
    dyn Fn(String, String, Option<String>) -> BoxFuture<'static, Result<(), String>> + Send + Sync,
>;

#[derive(Default)]
struct DispatchTable {
    exact: HashMap<String, DispatchHandler>,
    family: HashMap<String, DispatchHandler>,
}

impl DispatchTable {
    fn register(&mut self, pattern: &str, handler: DispatchHandler) -> Result<(), String> {
        let is_family = pattern == "*" || pattern.ends_with(":*");
        let key = if pattern == "*" {
            ""
        } else if let Some(prefix) = pattern.strip_suffix(":*") {
            prefix
        } else {
            pattern
        };
        if pattern != "*" {
            for seg in key.split(':') {
                if seg.is_empty()
                    || seg == "*"
                    || !seg
                        .chars()
                        .all(|c| c.is_ascii_alphanumeric() || matches!(c, '.' | '_' | '-'))
                {
                    return Err(format!("invalid dispatch pattern '{pattern}'"));
                }
            }
        }
        if is_family {
            if self.family.contains_key(key) {
                return Err(format!("duplicate dispatch pattern '{pattern}'"));
            }
            self.family.insert(key.to_owned(), handler);
        } else {
            if self.exact.contains_key(key) {
                return Err(format!("duplicate dispatch pattern '{pattern}'"));
            }
            self.exact.insert(key.to_owned(), handler);
        }
        Ok(())
    }

    fn match_handler(&self, event_type: &str) -> Option<DispatchHandler> {
        if let Some(h) = self.exact.get(event_type) {
            return Some(Arc::clone(h));
        }
        let mut cur = event_type;
        while let Some((prefix, _)) = cur.rsplit_once(':') {
            if let Some(h) = self.family.get(prefix) {
                return Some(Arc::clone(h));
            }
            cur = prefix;
        }
        self.family.get("").cloned()
    }

    fn is_empty(&self) -> bool {
        self.exact.is_empty() && self.family.is_empty()
    }
}

struct RegisteredJob {
    opts: JobOptions,
    handler: JobHandler,
}

/// Configuration for mounting FlowCatalyst receivers.
#[derive(Clone)]
pub struct ReceiverConfig {
    /// Route prefix (`"/fc"` by default).
    pub prefix: String,
    /// Owning application code.
    pub application: ApplicationCode,
    /// Signature + optional bearer gate.
    pub gate: SignatureGate,
    /// Service principal provider.
    pub principal: ServicePrincipalProvider,
    /// Dispatch handler timeout (default 25s).
    pub dispatch_timeout: Duration,
    /// Default scheduled-job timeout (default 5m).
    pub job_default_timeout: Duration,
    /// Overlap lock lease duration for exclusive scheduled jobs (default 30s).
    pub job_lock_lease: Duration,
    /// Initial completion retry delay (default 100ms).
    pub completion_retry_delay: Duration,
    /// Optional overlap lock instance for exclusive scheduled jobs.
    pub lock: Option<Lock>,
    /// Completion reporter (defaults to platform client callback).
    pub completion_reporter: Option<CompletionReporter>,
}

/// Registry and runtime for FlowCatalyst dispatch and scheduled-job receivers.
pub struct Receivers {
    cfg: ReceiverConfig,
    ready: Arc<AtomicBool>,
    stopping: Arc<AtomicBool>,
    cancel: CancellationToken,
    done_notify: Arc<Notify>,
    in_flight: Arc<Mutex<usize>>,
    dispatch: Mutex<DispatchTable>,
    named: Mutex<HashMap<String, DispatchTable>>,
    jobs: Mutex<HashMap<String, RegisteredJob>>,
}

impl Receivers {
    /// Creates a new [`Receivers`] registry (ready by default).
    #[must_use]
    pub fn new(cfg: ReceiverConfig) -> Self {
        Self {
            cfg,
            ready: Arc::new(AtomicBool::new(true)),
            stopping: Arc::new(AtomicBool::new(false)),
            cancel: CancellationToken::new(),
            done_notify: Arc::new(Notify::new()),
            in_flight: Arc::new(Mutex::new(0)),
            dispatch: Mutex::new(DispatchTable::default()),
            named: Mutex::new(HashMap::new()),
            jobs: Mutex::new(HashMap::new()),
        }
    }

    /// Creates a [`ServicePrincipalProvider`] backed by [`PlatformClient`].
    #[must_use]
    pub fn principal_from_client(client: Arc<PlatformClient>) -> ServicePrincipalProvider {
        Arc::new(move || {
            let client = Arc::clone(&client);
            Box::pin(async move { client.service_principal().await.map_err(|e| e.to_string()) })
        })
    }

    /// Creates a [`CompletionReporter`] backed by [`PlatformClient`].
    #[must_use]
    pub fn reporter_from_client(client: Arc<PlatformClient>) -> CompletionReporter {
        Arc::new(move |instance_id, status, result| {
            let client = Arc::clone(&client);
            Box::pin(async move {
                client
                    .complete_job_instance(&instance_id, &status, result.as_deref())
                    .await
                    .map_err(|e| e.to_string())
            })
        })
    }

    /// Sets receiver readiness (`false` answers 503 UNAVAILABLE).
    pub fn set_ready(&self, ready: bool) {
        self.ready.store(ready, Ordering::Release);
    }

    /// Registers a dispatch handler on the default endpoint (`POST {prefix}/dispatch`).
    ///
    /// # Errors
    ///
    /// Returns an error on malformed or duplicate pattern.
    pub fn on_dispatch(&self, pattern: &str, handler: DispatchHandler) -> Result<(), String> {
        let mut tbl = self
            .dispatch
            .lock()
            .map_err(|_| "dispatch lock poisoned".to_owned())?;
        tbl.register(pattern, handler)
    }

    /// Registers a dispatch handler on a named endpoint (`POST {prefix}/dispatch/{endpoint}`).
    ///
    /// # Errors
    ///
    /// Returns an error on malformed endpoint name or duplicate pattern.
    pub fn on_dispatch_named(
        &self,
        endpoint: &str,
        pattern: &str,
        handler: DispatchHandler,
    ) -> Result<(), String> {
        if !endpoint_re().is_match(endpoint) {
            return Err(format!(
                "dispatch endpoint '{endpoint}' is malformed: use [a-z0-9][a-z0-9._-]{{0,63}}"
            ));
        }
        let mut named = self
            .named
            .lock()
            .map_err(|_| "named dispatch lock poisoned".to_owned())?;
        named
            .entry(endpoint.to_owned())
            .or_default()
            .register(pattern, handler)
    }

    /// Registers a scheduled-job handler (`POST {prefix}/scheduled-jobs`).
    ///
    /// # Errors
    ///
    /// Returns an error on malformed or duplicate job code.
    pub fn on_scheduled_job(
        &self,
        code: &str,
        opts: JobOptions,
        handler: JobHandler,
    ) -> Result<(), String> {
        if !job_code_re().is_match(code) {
            return Err(format!("invalid scheduled job code '{code}'"));
        }
        let mut jobs = self
            .jobs
            .lock()
            .map_err(|_| "jobs lock poisoned".to_owned())?;
        if jobs.contains_key(code) {
            return Err(format!("duplicate scheduled job handler '{code}'"));
        }
        jobs.insert(code.to_owned(), RegisteredJob { opts, handler });
        Ok(())
    }

    /// Registers a handler for field-worker revocation events (`platform:field:session:revoked`).
    ///
    /// # Errors
    ///
    /// Returns an error if already registered.
    pub fn on_field_revocation(&self, handler: DispatchHandler) -> Result<(), String> {
        self.on_dispatch("platform:field:session:revoked", handler)
    }

    /// Stops accepting new scheduled jobs, cancels running jobs, and waits up to `drain`.
    pub async fn stop(&self, drain: Duration) {
        self.stopping.store(true, Ordering::Release);
        self.cancel.cancel();
        if timeout(drain, async {
            loop {
                let remaining = self.in_flight.lock().map(|g| *g).unwrap_or(0);
                if remaining == 0 {
                    break;
                }
                self.done_notify.notified().await;
            }
        })
        .await
        .is_err()
        {
            tracing::warn!("scheduled jobs still running after drain timeout");
        }
    }

    /// Mounts all registered dispatch and scheduled-job endpoints on `router`.
    pub fn mount(self: &Arc<Self>, router: &mut Router) {
        let prefix = self.cfg.prefix.trim_end_matches('/');
        let opts = RouteOptions {
            registrant: "flowcatalyst".to_owned(),
            ..RouteOptions::default()
        };

        let has_default = self.dispatch.lock().is_ok_and(|g| !g.is_empty());
        if has_default {
            let r = Arc::clone(self);
            router.route(
                Method::POST,
                &format!("{prefix}/dispatch"),
                Arc::new(move |req| {
                    let r = Arc::clone(&r);
                    Box::pin(async move { r.handle_dispatch("", &req).await })
                }),
                opts.clone(),
            );
        }

        let named_names: Vec<String> = self
            .named
            .lock()
            .map(|g| g.keys().cloned().collect())
            .unwrap_or_default();
        for name in named_names {
            let r = Arc::clone(self);
            let ep = name.clone();
            router.route(
                Method::POST,
                &format!("{prefix}/dispatch/{name}"),
                Arc::new(move |req| {
                    let r = Arc::clone(&r);
                    let ep = ep.clone();
                    Box::pin(async move { r.handle_dispatch(&ep, &req).await })
                }),
                opts.clone(),
            );
        }

        let has_jobs = self.jobs.lock().is_ok_and(|g| !g.is_empty());
        if has_jobs {
            let r = Arc::clone(self);
            router.route(
                Method::POST,
                &format!("{prefix}/scheduled-jobs"),
                Arc::new(move |req| {
                    let r = Arc::clone(&r);
                    Box::pin(async move { r.handle_scheduled_job(&req).await })
                }),
                opts,
            );
        }
    }

    /// Handles a dispatch webhook request on `endpoint` (`""` for default).
    ///
    /// # Errors
    ///
    /// Returns [`HttpError`] for auth, validation, mismatch, rejection, or transient failure.
    pub async fn handle_dispatch(
        &self,
        endpoint: &str,
        req: &Request,
    ) -> Result<Response<Body>, HttpError> {
        if !self.ready.load(Ordering::Acquire) {
            return Err(HttpError::new(
                503,
                "UNAVAILABLE",
                "the receivers are not ready",
            ));
        }
        if let Err(failure) = self.cfg.gate.verify(&req.headers, &req.body) {
            return Err(HttpError::new(
                401,
                "UNAUTHENTICATED",
                "the delivery could not be authenticated",
            )
            .with_details(vec![("reason".to_owned(), failure.as_str().to_owned())]));
        }
        let Some(job_id) = single_header(&req.headers, JOB_ID_HEADER, job_id_re()) else {
            return Err(HttpError::validation(
                "the X-Dispatch-Job-Id and X-Event-Type headers are required and must be well formed",
            ));
        };
        let Some(event_type) = single_header(&req.headers, EVENT_TYPE_HEADER, event_type_re())
        else {
            return Err(HttpError::validation(
                "the X-Dispatch-Job-Id and X-Event-Type headers are required and must be well formed",
            ));
        };
        let client = parse_client_header(&req.headers)?;
        let (meta, data, envelope_client) =
            parse_delivery(&job_id, &event_type, client.clone(), &req.body)?;

        if let (Some(env_code), Some(hdr_client)) = (envelope_client.as_deref(), client.as_ref())
            && !env_code.is_empty()
            && env_code != hdr_client.code.as_str()
        {
            return Err(HttpError::new(
                400,
                "CLIENT_MISMATCH",
                "the X-FlowCatalyst-Client header and the envelope's clientCode name different clients",
            ));
        }

        let handler = self.lookup_dispatch(endpoint, &event_type);
        let Some(handler) = handler else {
            return Err(reject_error(&format!("no handler for {event_type}")));
        };

        let principal = (self.cfg.principal)().await.map_err(|_| {
            HttpError::new(
                503,
                "UNAVAILABLE",
                "the application's service principal is not available",
            )
        })?;
        let client_id = client
            .as_ref()
            .map_or_else(ClientId::platform, |c| c.code.clone());
        let ctx = build_delivery_context(
            client_id,
            principal,
            self.cfg.application.clone(),
            meta.correlation_id.clone(),
            &job_id,
        )
        .map_err(|_| HttpError::new(503, "UNAVAILABLE", "the handler failed"))?;

        let delivery = Delivery { meta, data };
        let run_fut = async move {
            let join = tokio::spawn(async move { handler(ctx, delivery).await });
            match join.await {
                Ok(res) => res,
                Err(_) => Err("the handler panicked".to_owned()),
            }
        };

        match timeout(self.cfg.dispatch_timeout, run_fut).await {
            Err(_) => Err(HttpError::new(
                503,
                "UNAVAILABLE",
                "the handler did not finish in time",
            )),
            Ok(Err(_)) => Err(HttpError::new(503, "UNAVAILABLE", "the handler failed")),
            Ok(Ok(DispatchResult::Ack)) => Ok(json_response(StatusCode::OK, r#"{"ack":true}"#)),
            Ok(Ok(DispatchResult::Defer(delay))) => {
                let secs = ceil_defer_seconds(delay)
                    .ok_or_else(|| HttpError::new(503, "UNAVAILABLE", "the handler failed"))?;
                Ok(json_response(
                    StatusCode::OK,
                    &format!(r#"{{"ack":false,"delaySeconds":{secs}}}"#),
                ))
            }
            Ok(Ok(DispatchResult::Reject(reason))) => {
                if is_java_blank(&reason) {
                    return Err(HttpError::new(503, "UNAVAILABLE", "the handler failed"));
                }
                Err(reject_error(&reason))
            }
        }
    }

    fn lookup_dispatch(&self, endpoint: &str, event_type: &str) -> Option<DispatchHandler> {
        if endpoint.is_empty() {
            self.dispatch
                .lock()
                .ok()
                .and_then(|g| g.match_handler(event_type))
        } else {
            self.named
                .lock()
                .ok()
                .and_then(|g| g.get(endpoint).and_then(|t| t.match_handler(event_type)))
        }
    }

    /// Handles `POST {prefix}/scheduled-jobs`.
    ///
    /// # Errors
    ///
    /// Returns [`HttpError`] for auth, validation, unknown job code (404), or unavailable (503).
    pub async fn handle_scheduled_job(
        self: &Arc<Self>,
        req: &Request,
    ) -> Result<Response<Body>, HttpError> {
        if !self.ready.load(Ordering::Acquire) {
            return Err(HttpError::new(
                503,
                "UNAVAILABLE",
                "the receivers are not ready",
            ));
        }
        if let Err(failure) = self.cfg.gate.verify(&req.headers, &req.body) {
            return Err(HttpError::new(
                401,
                "UNAUTHENTICATED",
                "the delivery could not be authenticated",
            )
            .with_details(vec![("reason".to_owned(), failure.as_str().to_owned())]));
        }
        let firing = parse_firing(&req.body)?;
        let job = self
            .jobs
            .lock()
            .ok()
            .and_then(|g| {
                g.get(&firing.job_code).map(|r| RegisteredJob {
                    opts: r.opts,
                    handler: Arc::clone(&r.handler),
                })
            })
            .ok_or_else(|| {
                HttpError::not_found(format!("no handler for scheduled job {}", firing.job_code))
            })?;

        let principal = (self.cfg.principal)().await.map_err(|_| {
            HttpError::new(
                503,
                "UNAVAILABLE",
                "the application's service principal is not available",
            )
        })?;
        if self.stopping.load(Ordering::Acquire) {
            return Err(HttpError::new(
                503,
                "UNAVAILABLE",
                "the application is stopping",
            ));
        }

        if let Ok(mut n) = self.in_flight.lock() {
            *n += 1;
        }
        let this = Arc::clone(self);
        tokio::spawn(async move {
            this.run_firing(firing, job, principal).await;
            if let Ok(mut n) = this.in_flight.lock() {
                *n = n.saturating_sub(1);
                if *n == 0 {
                    this.done_notify.notify_waiters();
                }
            }
        });

        Ok(json_response(StatusCode::ACCEPTED, r#"{"ok":true}"#))
    }

    async fn run_firing(&self, mut firing: Firing, job: RegisteredJob, principal: PrincipalId) {
        let Ok(ctx) = build_delivery_context(
            ClientId::platform(),
            principal,
            self.cfg.application.clone(),
            firing.correlation_id.clone(),
            &firing.instance_id,
        ) else {
            return;
        };
        let timeout = firing.timeout.unwrap_or(self.cfg.job_default_timeout);

        if firing.concurrent {
            let outcome = self
                .invoke_job(
                    ctx,
                    firing.clone(),
                    job.handler,
                    timeout,
                    self.cancel.child_token(),
                )
                .await;
            self.report_completion(&firing, outcome).await;
            return;
        }

        if job.opts.always_concurrent {
            self.report_completion(
                &firing,
                JobOutcome::Raw(
                    "FAILURE",
                    Some(
                        r#"{"skipped":true,"reason":"not-registered-for-exclusive-run"}"#
                            .to_owned(),
                    ),
                ),
            )
            .await;
            return;
        }

        let Some(lock) = &self.cfg.lock else {
            self.report_completion(
                &firing,
                JobOutcome::Failure(
                    "no lock instance is configured for the overlap lock".to_owned(),
                ),
            )
            .await;
            return;
        };
        let Ok(lock_name) = LockName::parse(&format!("{LOCK_PREFIX}{}", firing.job_code)) else {
            self.report_completion(
                &firing,
                JobOutcome::Failure(
                    "the overlap lock could not be taken; the job did not run".to_owned(),
                ),
            )
            .await;
            return;
        };
        let key = LockKey::service(&lock_name);
        let Ok(lease_len) = LeaseLength::new(self.cfg.job_lock_lease) else {
            self.report_completion(
                &firing,
                JobOutcome::Failure(
                    "the overlap lock could not be taken; the job did not run".to_owned(),
                ),
            )
            .await;
            return;
        };

        let lease = match lock.try_acquire(&key, lease_len).await {
            Ok(Acquire::Acquired(lease)) => lease,
            Ok(Acquire::Busy) => {
                self.report_completion(
                    &firing,
                    JobOutcome::Raw(
                        "FAILURE",
                        Some(r#"{"skipped":true,"reason":"lock-held"}"#.to_owned()),
                    ),
                )
                .await;
                return;
            }
            Err(_) => {
                self.report_completion(
                    &firing,
                    JobOutcome::Failure(
                        "the overlap lock could not be taken; the job did not run".to_owned(),
                    ),
                )
                .await;
                return;
            }
        };

        firing.fencing_token = Some(lease.fencing_token());
        let child = self.cancel.child_token();
        let outcome = self
            .invoke_job(ctx, firing.clone(), job.handler, timeout, child)
            .await;
        if let Err(e) = lock.release(&lease).await {
            tracing::warn!(error = %e, "failed to release scheduled-job overlap lock");
        }
        self.report_completion(&firing, outcome).await;
    }

    async fn invoke_job(
        &self,
        ctx: Context,
        firing: Firing,
        handler: JobHandler,
        job_timeout: Duration,
        cancel: CancellationToken,
    ) -> JobOutcome {
        let child = cancel.child_token();
        let fut = tokio::spawn(async move { handler(ctx, firing, child).await });
        tokio::select! {
            res = timeout(job_timeout, fut) => {
                match res {
                    Err(_) => {
                        cancel.cancel();
                        JobOutcome::Failure(format!("timed out after {}", format_human_duration(job_timeout)))
                    }
                    Ok(Err(_)) => JobOutcome::Failure("the handler panicked".to_owned()),
                    Ok(Ok(Err(msg))) => JobOutcome::Failure(msg),
                    Ok(Ok(Ok(JobResult::Success(val)))) => JobOutcome::Success(val),
                    Ok(Ok(Ok(JobResult::Failure(msg)))) => JobOutcome::Failure(msg),
                }
            }
            () = self.cancel.cancelled() => {
                cancel.cancel();
                JobOutcome::Failure("interrupted: the application is stopping".to_owned())
            }
        }
    }

    async fn report_completion(&self, firing: &Firing, outcome: JobOutcome) {
        if !firing.tracks_completion {
            return;
        }
        let Some(reporter) = &self.cfg.completion_reporter else {
            return;
        };
        let (status, payload) = match outcome {
            JobOutcome::Success(None) => ("SUCCESS", None),
            JobOutcome::Success(Some(val)) => {
                let text = serde_json::to_string(&val)
                    .unwrap_or_else(|_| r#"{"unserialisable":true}"#.to_owned());
                ("SUCCESS", Some(sanitise_json_result(&text)))
            }
            JobOutcome::Failure(msg) => {
                let encoded =
                    serde_json::to_string(&msg).unwrap_or_else(|_| "\"error\"".to_owned());
                let raw = format!(r#"{{"error":{encoded}}}"#);
                ("FAILURE", Some(sanitise_json_result(&raw)))
            }
            JobOutcome::Raw(st, body) => (st, body),
        };

        let mut delay = self
            .cfg
            .completion_retry_delay
            .max(Duration::from_millis(1));
        for attempt in 0..=COMPLETION_RETRIES {
            if reporter(
                firing.instance_id.clone(),
                status.to_owned(),
                payload.clone(),
            )
            .await
            .is_ok()
            {
                return;
            }
            if attempt < COMPLETION_RETRIES {
                sleep(delay).await;
                delay *= 2;
            }
        }
    }
}

enum JobOutcome {
    Success(Option<Value>),
    Failure(String),
    Raw(&'static str, Option<String>),
}

fn single_header(headers: &HeaderMap, name: &str, re: &Regex) -> Option<String> {
    let mut vals = headers.get_all(name).iter();
    let first = vals.next()?;
    if vals.next().is_some() {
        return None;
    }
    let s = first.to_str().ok()?;
    if re.is_match(s) {
        Some(s.to_owned())
    } else {
        None
    }
}

fn parse_client_header(headers: &HeaderMap) -> Result<Option<DeliveryClient>, HttpError> {
    let mut vals = headers.get_all(CLIENT_HEADER).iter();
    let Some(first) = vals.next() else {
        return Ok(None);
    };
    if vals.next().is_some() {
        return Err(HttpError::validation(
            "the X-FlowCatalyst-Client header must be {id}:{code}",
        ));
    }
    let s = first.to_str().map_err(|_| {
        HttpError::validation("the X-FlowCatalyst-Client header must be {id}:{code}")
    })?;
    let caps = client_re().captures(s).ok_or_else(|| {
        HttpError::validation("the X-FlowCatalyst-Client header must be {id}:{code}")
    })?;
    let id = caps.get(1).map_or("", |m| m.as_str()).to_owned();
    let code_str = caps.get(2).map_or("", |m| m.as_str());
    let code = ClientId::try_from(code_str).map_err(|_| {
        HttpError::validation("the X-FlowCatalyst-Client header must be {id}:{code}")
    })?;
    Ok(Some(DeliveryClient { id, code }))
}

struct UniqueObject(Map<String, Value>);

impl<'de> Deserialize<'de> for UniqueObject {
    fn deserialize<D: Deserializer<'de>>(deserializer: D) -> Result<Self, D::Error> {
        struct UniqueVisitor;
        impl<'de> Visitor<'de> for UniqueVisitor {
            type Value = UniqueObject;
            fn expecting(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
                f.write_str("a JSON object with unique keys")
            }
            fn visit_map<A: MapAccess<'de>>(self, mut map: A) -> Result<Self::Value, A::Error> {
                let mut out = Map::new();
                while let Some((k, v)) = map.next_entry::<String, Value>()? {
                    if out.contains_key(&k) {
                        return Err(DeError::custom(format!("duplicate key '{k}'")));
                    }
                    out.insert(k, v);
                }
                Ok(UniqueObject(out))
            }
        }
        deserializer.deserialize_map(UniqueVisitor)
    }
}

fn parse_delivery(
    job_id: &str,
    event_type: &str,
    client: Option<DeliveryClient>,
    body: &[u8],
) -> Result<(DeliveryMeta, Option<Value>, Option<String>), HttpError> {
    let lenient_obj = serde_json::from_slice::<Value>(body)
        .ok()
        .and_then(|v| match v {
            Value::Object(m) => Some(m),
            Value::Null
            | Value::Bool(_)
            | Value::Number(_)
            | Value::String(_)
            | Value::Array(_) => None,
        });
    let is_envelope = lenient_obj.as_ref().is_some_and(|m| {
        m.get("id").and_then(Value::as_str) == Some(job_id)
            && m.get("type").and_then(Value::as_str) == Some(event_type)
    });

    if !is_envelope {
        let data = serde_json::from_slice::<Value>(body).ok();
        let meta = DeliveryMeta {
            job_id: job_id.to_owned(),
            event_type: event_type.to_owned(),
            client,
            attempt: 0,
            source: String::new(),
            subject: String::new(),
            message_group: String::new(),
            correlation_id: CorrelationId::generate(),
            data_only: true,
            raw: body.to_vec(),
        };
        return Ok((meta, data, None));
    }

    let UniqueObject(root) = serde_json::from_slice::<UniqueObject>(body).map_err(|_| {
        HttpError::validation("the dispatch envelope is malformed: it has duplicate keys")
    })?;
    let attempt = positive_u32(root.get("attemptNumber")).ok_or_else(|| {
        HttpError::validation(
            "the dispatch envelope is malformed: attemptNumber must be a positive integer",
        )
    })?;
    let source = optional_string(&root, "source")?;
    let subject = optional_string(&root, "subject")?;
    let message_group = optional_string(&root, "messageGroup")?;
    let correlation_raw = optional_string(&root, "correlationId")?;
    let _ = optional_string(&root, "clientId")?;
    let client_code = optional_string(&root, "clientCode")?;
    let correlation_id = parse_correlation(&correlation_raw);
    let data = root.get("data").cloned();

    let meta = DeliveryMeta {
        job_id: job_id.to_owned(),
        event_type: event_type.to_owned(),
        client,
        attempt,
        source,
        subject,
        message_group,
        correlation_id,
        data_only: false,
        raw: body.to_vec(),
    };
    Ok((meta, data, (!client_code.is_empty()).then_some(client_code)))
}

fn parse_firing(body: &[u8]) -> Result<Firing, HttpError> {
    let UniqueObject(root) = serde_json::from_slice::<UniqueObject>(body).map_err(|_| {
        HttpError::validation(
            "the scheduled-job envelope is malformed: the body must be one JSON object with unique keys",
        )
    })?;
    let job_id = required_string(&root, "jobId", Some(job_id_re()))?;
    let job_code = required_string(&root, "jobCode", Some(job_code_re()))?;
    let instance_id = required_string(&root, "instanceId", Some(job_id_re()))?;
    let fired_str = required_string(&root, "firedAt", None)?;
    let fired_at = parse_rfc3339(&fired_str).ok_or_else(|| {
        HttpError::validation(
            "the scheduled-job envelope is malformed: firedAt must be an RFC 3339 time",
        )
    })?;
    let trigger = required_string(&root, "triggerKind", None)?;
    if trigger != "CRON" && trigger != "MANUAL" {
        return Err(HttpError::validation(
            "the scheduled-job envelope is malformed: triggerKind must be CRON or MANUAL",
        ));
    }
    let tracks_completion = root
        .get("tracksCompletion")
        .and_then(Value::as_bool)
        .ok_or_else(|| {
            HttpError::validation(
                "the scheduled-job envelope is malformed: tracksCompletion must be a boolean",
            )
        })?;
    let concurrent = match root.get("concurrent") {
        None | Some(Value::Null) => false,
        Some(Value::Bool(b)) => *b,
        Some(_) => {
            return Err(HttpError::validation(
                "the scheduled-job envelope is malformed: concurrent must be a boolean",
            ));
        }
    };
    let timeout = match root.get("timeoutSeconds") {
        None | Some(Value::Null) => None,
        Some(v) => {
            let secs = positive_u32(Some(v)).ok_or_else(|| {
                HttpError::validation(
                    "the scheduled-job envelope is malformed: timeoutSeconds must be a positive integer",
                )
            })?;
            Some(Duration::from_secs(u64::from(secs)))
        }
    };
    let sched_str = optional_string(&root, "scheduledFor")?;
    let scheduled_for = if sched_str.is_empty() {
        None
    } else {
        Some(parse_rfc3339(&sched_str).ok_or_else(|| {
            HttpError::validation(
                "the scheduled-job envelope is malformed: scheduledFor must be an RFC 3339 time",
            )
        })?)
    };
    let corr_str = optional_string(&root, "correlationId")?;
    let payload = root.get("payload").filter(|v| !v.is_null()).cloned();

    Ok(Firing {
        job_id,
        job_code,
        instance_id,
        scheduled_for,
        fired_at,
        trigger,
        correlation_id: parse_correlation(&corr_str),
        payload,
        tracks_completion,
        timeout,
        concurrent,
        fencing_token: None,
    })
}

fn required_string(
    root: &Map<String, Value>,
    field: &str,
    re: Option<&Regex>,
) -> Result<String, HttpError> {
    let Some(s) = root.get(field).and_then(Value::as_str) else {
        return Err(HttpError::validation(format!(
            "the scheduled-job envelope is malformed: {field} must be a string"
        )));
    };
    if let Some(regex) = re
        && !regex.is_match(s)
    {
        return Err(HttpError::validation(format!(
            "the scheduled-job envelope is malformed: {field} is not well formed"
        )));
    }
    Ok(s.to_owned())
}

fn optional_string(root: &Map<String, Value>, field: &str) -> Result<String, HttpError> {
    match root.get(field) {
        None | Some(Value::Null) => Ok(String::new()),
        Some(Value::String(s)) => Ok(s.clone()),
        Some(_) => Err(HttpError::validation(format!(
            "the envelope is malformed: {field} must be a string"
        ))),
    }
}

fn positive_u32(val: Option<&Value>) -> Option<u32> {
    let Value::Number(n) = val? else { return None };
    let s = n.to_string();
    if s.contains('.') || s.contains('e') || s.contains('E') {
        return None;
    }
    let parsed = s.parse::<i64>().ok()?;
    if (1..=i64::from(i32::MAX)).contains(&parsed) {
        u32::try_from(parsed).ok()
    } else {
        None
    }
}

fn parse_rfc3339(s: &str) -> Option<DateTime<Utc>> {
    if s.len() > 64 {
        return None;
    }
    DateTime::parse_from_rfc3339(s)
        .ok()
        .map(|dt| dt.with_timezone(&Utc))
}

fn parse_correlation(s: &str) -> CorrelationId {
    if correlation_re().is_match(s)
        && let Ok(id) = CorrelationId::try_from(s)
    {
        return id;
    }
    CorrelationId::generate()
}

fn build_delivery_context(
    client: ClientId,
    principal: PrincipalId,
    app: ApplicationCode,
    correlation: CorrelationId,
    causation: &str,
) -> Result<Context, String> {
    let cause = CausationId::try_from(causation).map_err(|e| e.to_string())?;
    let exec = ExecutionId::try_from(causation).map_err(|e| e.to_string())?;
    Ok(Context::new(client)
        .with_correlation(correlation)
        .with_principal_of_kind(principal, PrincipalKind::Service)
        .with_application(app)
        .with_causation(cause)
        .with_execution(exec))
}

fn ceil_defer_seconds(d: Duration) -> Option<u64> {
    let mut secs = d.as_secs();
    if d.subsec_nanos() > 0 {
        secs = secs.checked_add(1)?;
    }
    (secs <= MAX_DEFER_SECS).then_some(secs)
}

fn is_java_blank(s: &str) -> bool {
    for c in s.chars() {
        if matches!(c, '\u{00A0}' | '\u{2007}' | '\u{202F}') {
            return false;
        }
        let code = c as u32;
        if matches!(code, 0x1C..=0x1F | 0x09..=0x0D | 0x20) || c.is_whitespace() {
            continue;
        }
        return false;
    }
    true
}

fn clean_utf16(text: &str, max_units: usize) -> String {
    let mut units: Vec<u16> = text.encode_utf16().collect();
    if units.len() > max_units {
        let mut end = max_units;
        if end > 0 && (0xD800..=0xDBFF).contains(&units[end - 1]) {
            end -= 1;
        }
        units.truncate(end);
    }
    for u in &mut units {
        if !(0xD800..=0xDFFF).contains(u)
            && let Some(ch) = char::from_u32(u32::from(*u))
            && (ch.is_control() || matches!(ch, '\u{2028}' | '\u{2029}'))
        {
            *u = u16::from(b' ');
        }
    }
    String::from_utf16_lossy(&units)
}

fn sanitise_json_result(raw: &str) -> String {
    let units: Vec<u16> = raw.encode_utf16().collect();
    if units.len() <= MAX_RESULT_CHARS {
        return raw.to_owned();
    }
    let mut end = MAX_RESULT_CHARS;
    if (0xD800..=0xDBFF).contains(&units[end - 1]) {
        end -= 1;
    }
    let preview = String::from_utf16_lossy(&units[..end]);
    let quoted = serde_json::to_string(&preview).unwrap_or_else(|_| "\"\"".to_owned());
    format!(r#"{{"truncated":true,"preview":{quoted}}}"#)
}

fn format_human_duration(d: Duration) -> String {
    if d.as_nanos() > 0 && d.subsec_nanos() == 0 {
        format!("{}s", d.as_secs())
    } else {
        format!("{}ms", d.as_millis())
    }
}

fn reject_error(reason: &str) -> HttpError {
    HttpError::new(422, "REJECTED", clean_utf16(reason, MAX_REASON_CHARS))
        .with_header(OUTCOME_HEADER, "reject")
}

fn json_response(status: StatusCode, body: &str) -> Response<Body> {
    let mut resp = Response::new(Body::from(body.to_owned()));
    *resp.status_mut() = status;
    resp.headers_mut().insert(
        header::CONTENT_TYPE,
        HeaderValue::from_static("application/json"),
    );
    resp
}
