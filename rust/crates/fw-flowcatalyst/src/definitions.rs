//! Application definitions (event types, roles, subscriptions, scheduled jobs) and target URL resolution.

use std::collections::BTreeSet;

use fw_admin::{AdminSection, operators_only_conflicts};
use serde::{Deserialize, Serialize};
use serde_json::Value;
use url::Url;

/// Declared scheduled job for FlowCatalyst platform definition sync.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ScheduledJobDef {
    /// Unique job code (`[a-z0-9][a-z0-9._-]*`).
    pub code: String,
    /// Human-readable display name.
    pub name: String,
    /// Cron expression.
    pub cron_expression: String,
    /// Optional target URL (absolute `http(s)://...` or path `/...`).
    #[serde(skip_serializing_if = "Option::is_none")]
    pub target_url: Option<String>,
    /// Whether overlapping executions are permitted.
    #[serde(default)]
    pub concurrent: bool,
    /// Whether the platform tracks completion callbacks.
    #[serde(default = "default_true")]
    pub tracks_completion: bool,
    /// Further cron expressions (six fields, seconds first); the job fires on each.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub additional_crons: Vec<String>,
    /// Optional description.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub description: String,
    /// IANA time zone the crons are evaluated in; empty is the platform's default (UTC).
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub timezone: String,
    /// JSON value sent with every firing.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub payload: Option<Value>,
    /// Per-firing timeout in seconds; 0 is the platform's default.
    #[serde(default)]
    pub timeout_seconds: u32,
    /// Delivery attempts per firing; 0 is the platform's default.
    #[serde(default)]
    pub delivery_max_attempts: u32,
}

const fn default_true() -> bool {
    true
}

impl ScheduledJobDef {
    /// Creates a new scheduled job definition.
    #[must_use]
    pub fn new(
        code: impl Into<String>,
        name: impl Into<String>,
        cron_expression: impl Into<String>,
    ) -> Self {
        Self {
            code: code.into(),
            name: name.into(),
            cron_expression: cron_expression.into(),
            target_url: None,
            concurrent: false,
            tracks_completion: true,
            additional_crons: Vec::new(),
            description: String::new(),
            timezone: String::new(),
            payload: None,
            timeout_seconds: 0,
            delivery_max_attempts: 0,
        }
    }

    /// Adds a further cron expression.
    #[must_use]
    pub fn with_cron(mut self, cron_expression: impl Into<String>) -> Self {
        self.additional_crons.push(cron_expression.into());
        self
    }

    /// Sets the description.
    #[must_use]
    pub fn with_description(mut self, description: impl Into<String>) -> Self {
        self.description = description.into();
        self
    }

    /// Evaluates the crons in an IANA time zone.
    #[must_use]
    pub fn in_zone(mut self, timezone: impl Into<String>) -> Self {
        self.timezone = timezone.into();
        self
    }

    /// Sends `payload` with every firing.
    #[must_use]
    pub fn with_payload(mut self, payload: Value) -> Self {
        self.payload = Some(payload);
        self
    }

    /// Lets a new firing start while the previous one runs.
    #[must_use]
    pub const fn allowing_concurrent(mut self, concurrent: bool) -> Self {
        self.concurrent = concurrent;
        self
    }

    /// Sets whether the platform waits for the completion report.
    #[must_use]
    pub const fn tracking(mut self, tracks_completion: bool) -> Self {
        self.tracks_completion = tracks_completion;
        self
    }

    /// Sets the per-firing timeout in seconds (0 is the platform's default).
    #[must_use]
    pub const fn with_timeout_seconds(mut self, seconds: u32) -> Self {
        self.timeout_seconds = seconds;
        self
    }

    /// Sets the delivery attempts per firing (0 is the platform's default).
    #[must_use]
    pub const fn with_delivery_attempts(mut self, attempts: u32) -> Self {
        self.delivery_max_attempts = attempts;
        self
    }

    /// Every cron expression of the job, the first one first.
    #[must_use]
    pub fn crons(&self) -> Vec<String> {
        let mut out = Vec::with_capacity(1 + self.additional_crons.len());
        out.push(self.cron_expression.clone());
        out.extend(self.additional_crons.iter().cloned());
        out
    }

    /// Sets an explicit target URL or same-service path.
    #[must_use]
    pub fn with_target_url(mut self, target: impl Into<String>) -> Self {
        self.target_url = Some(target.into());
        self
    }
}

/// Declared platform role for definition sync.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct RoleDef {
    /// The role's name: as the platform holds it and a sign-in carries it (`"{app}:{role}"`), or
    /// without the application's prefix (`"{role}"`). The sync sends the name without the prefix;
    /// the platform adds it.
    pub name: String,
    /// Display name.
    pub display_name: String,
    /// Optional description.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub description: Option<String>,
    /// Whether client administrators may assign this role.
    pub client_managed: bool,
    /// Permissions granted by this role.
    pub permissions: Vec<String>,
}

impl RoleDef {
    /// Starts a role that grants `permissions`, not client-managed.
    #[must_use]
    pub fn new<I, S>(name: impl Into<String>, permissions: I) -> Self
    where
        I: IntoIterator<Item = S>,
        S: Into<String>,
    {
        Self {
            name: name.into(),
            display_name: String::new(),
            description: None,
            client_managed: false,
            permissions: permissions.into_iter().map(Into::into).collect(),
        }
    }

    /// Sets the display name.
    #[must_use]
    pub fn with_display_name(mut self, display_name: impl Into<String>) -> Self {
        self.display_name = display_name.into();
        self
    }

    /// Sets the description.
    #[must_use]
    pub fn with_description(mut self, description: impl Into<String>) -> Self {
        self.description = Some(description.into());
        self
    }

    /// Marks the role client-managed: a client's own administrators may assign it. The sync
    /// sends `clientManaged: true`; a role not marked is sent without the flag, which the
    /// platform stores as false.
    #[must_use]
    pub const fn with_client_managed(mut self) -> Self {
        self.client_managed = true;
        self
    }
}

/// An event type the application publishes: `{application}:{domain}:{aggregate}:{action}`.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct EventTypeDef {
    /// The four-segment code.
    pub code: String,
    /// Display name.
    pub name: String,
    /// Description; empty is not sent.
    pub description: String,
}

/// A permission of the application. Permissions reach the platform only inside the roles that
/// grant them; one no role grants is a warning at sync.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct PermissionDef {
    /// The four-segment code.
    pub code: String,
    /// Description.
    pub description: String,
}

/// A connection of the application, so a subscription's connection code resolves.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ConnectionDef {
    /// Code (`[a-z][a-z0-9_-]*`).
    pub code: String,
    /// Display name.
    pub name: String,
    /// Description; empty is not sent.
    pub description: String,
}

/// A dispatch pool.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct DispatchPoolDef {
    /// Code (`[a-z][a-z0-9_-]*`).
    pub code: String,
    /// Display name.
    pub name: String,
    /// Description; empty is not sent.
    pub description: String,
    /// Messages per minute; 0 is no rate limit.
    pub rate_limit: u32,
    /// Deliveries at once; 0 is the platform's default.
    pub concurrency: u32,
}

impl DispatchPoolDef {
    /// Starts a pool with no rate limit and the platform's default concurrency.
    #[must_use]
    pub fn new(code: impl Into<String>, name: impl Into<String>) -> Self {
        Self {
            code: code.into(),
            name: name.into(),
            description: String::new(),
            rate_limit: 0,
            concurrency: 0,
        }
    }

    /// Sets the description.
    #[must_use]
    pub fn with_description(mut self, description: impl Into<String>) -> Self {
        self.description = description.into();
        self
    }

    /// Caps the pool at `per_minute` messages per minute.
    #[must_use]
    pub const fn with_rate_limit(mut self, per_minute: u32) -> Self {
        self.rate_limit = per_minute;
        self
    }

    /// Sets how many deliveries run at once.
    #[must_use]
    pub const fn with_concurrency(mut self, concurrency: u32) -> Self {
        self.concurrency = concurrency;
        self
    }
}

/// How a subscription delivers.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum DeliveryMode {
    /// Delivers each message at once.
    Immediate,
    /// Holds a message group's later messages while one fails.
    BlockOnError,
}

impl DeliveryMode {
    /// The mode as the platform spells it.
    #[must_use]
    pub const fn as_str(self) -> &'static str {
        match self {
            Self::Immediate => "IMMEDIATE",
            Self::BlockOnError => "BLOCK_ON_ERROR",
        }
    }
}

/// A subscription: delivers event types to a target, an absolute `http(s)` URL or a path that
/// resolves against `flowcatalyst.subscription-target-base-url` (for one of the service's own
/// dispatch endpoints, the value of [`crate::Receivers::dispatch_target`]).
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct SubscriptionDef {
    /// Code (`[a-z][a-z0-9_-]*`).
    pub code: String,
    /// Display name.
    pub name: String,
    /// Description; empty is not sent.
    pub description: String,
    /// Absolute `http(s)` URL, or a path starting with `/`.
    pub target: String,
    /// The event type codes delivered; at least one.
    pub event_types: Vec<String>,
    /// Code of the delivering connection; empty is the platform's default.
    pub connection_code: String,
    /// Whether `connection_code` names a shared (application-less) connection.
    pub shared_connection: bool,
    /// Code of the dispatch pool; empty is the platform's default.
    pub dispatch_pool_code: String,
    /// Delivery mode; `None` is the platform's default.
    pub mode: Option<DeliveryMode>,
    /// Retries; 0 is the platform's default.
    pub max_retries: u32,
    /// Per-delivery timeout in seconds; 0 is the platform's default.
    pub timeout_seconds: u32,
    /// Whether only the event's data is delivered, without the envelope.
    pub data_only: bool,
}

impl SubscriptionDef {
    /// Starts a subscription to `event_types`.
    #[must_use]
    pub fn new<I, S>(
        code: impl Into<String>,
        name: impl Into<String>,
        target: impl Into<String>,
        event_types: I,
    ) -> Self
    where
        I: IntoIterator<Item = S>,
        S: Into<String>,
    {
        Self {
            code: code.into(),
            name: name.into(),
            description: String::new(),
            target: target.into(),
            event_types: event_types.into_iter().map(Into::into).collect(),
            connection_code: String::new(),
            shared_connection: false,
            dispatch_pool_code: String::new(),
            mode: None,
            max_retries: 0,
            timeout_seconds: 0,
            data_only: false,
        }
    }

    /// Sets the description.
    #[must_use]
    pub fn with_description(mut self, description: impl Into<String>) -> Self {
        self.description = description.into();
        self
    }

    /// Delivers through one of this application's connections.
    #[must_use]
    pub fn via_connection(mut self, code: impl Into<String>) -> Self {
        self.connection_code = code.into();
        self.shared_connection = false;
        self
    }

    /// Delivers through a shared (application-less) connection.
    #[must_use]
    pub fn via_shared_connection(mut self, code: impl Into<String>) -> Self {
        self.connection_code = code.into();
        self.shared_connection = true;
        self
    }

    /// Dispatches in a pool.
    #[must_use]
    pub fn in_pool(mut self, code: impl Into<String>) -> Self {
        self.dispatch_pool_code = code.into();
        self
    }

    /// Sets the delivery mode.
    #[must_use]
    pub const fn with_mode(mut self, mode: DeliveryMode) -> Self {
        self.mode = Some(mode);
        self
    }

    /// Sets the retries (0 is the platform's default).
    #[must_use]
    pub const fn with_max_retries(mut self, retries: u32) -> Self {
        self.max_retries = retries;
        self
    }

    /// Sets the per-delivery timeout in seconds (0 is the platform's default).
    #[must_use]
    pub const fn with_timeout_seconds(mut self, seconds: u32) -> Self {
        self.timeout_seconds = seconds;
        self
    }

    /// Delivers only the event's data, without the envelope.
    #[must_use]
    pub const fn data_only(mut self) -> Self {
        self.data_only = true;
        self
    }
}

/// A documented process: `{application}:{subdomain}:{process}`.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ProcessDef {
    /// The three-segment code.
    pub code: String,
    /// Display name.
    pub name: String,
    /// Description; empty is not sent.
    pub description: String,
    /// The diagram source, stored as written.
    pub body: String,
    /// The diagram language; empty is the platform's default (`mermaid`).
    pub diagram_type: String,
    /// Tags.
    pub tags: Vec<String>,
}

/// A documentation page: a kebab-case slug and its Markdown content.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct DocDef {
    /// Kebab-case slug, unique in the application.
    pub slug: String,
    /// Markdown content.
    pub content: String,
    /// Title; empty lets the platform take the content's first heading.
    pub title: String,
}

/// Configuration inputs controlling scheduled-job target URL resolution (contract section 4c).
#[derive(Debug, Clone)]
pub struct JobTargetConfig {
    /// `flowcatalyst.subscription-target-base-url` (optional).
    pub subscription_target_base_url: Option<String>,
    /// `flowcatalyst.receivers.path` (default `"/fc"`).
    pub receivers_path: String,
    /// `flowcatalyst.receivers.enabled` (default `true`).
    pub receivers_enabled: bool,
    /// Whether at least one scheduled-job handler is registered on this service.
    pub has_scheduled_job_handler: bool,
}

impl Default for JobTargetConfig {
    fn default() -> Self {
        Self {
            subscription_target_base_url: None,
            receivers_path: "/fc".to_owned(),
            receivers_enabled: true,
            has_scheduled_job_handler: false,
        }
    }
}

/// Resolves the `targetUrl` for every declared scheduled job or returns startup validation problems
/// (flowcatalyst contract section 4c, `conformance/flowcatalyst/job-targets.json`).
///
/// # Errors
///
/// Returns startup validation problem messages when any target URL is invalid or uses a relative
/// path without `flowcatalyst.subscription-target-base-url`.
pub fn resolve_job_targets(
    jobs: &[ScheduledJobDef],
    cfg: &JobTargetConfig,
) -> Result<Vec<Option<String>>, Vec<String>> {
    let base = cfg
        .subscription_target_base_url
        .as_deref()
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(|s| s.trim_end_matches('/'));
    let recv_path = cfg.receivers_path.trim().trim_end_matches('/');

    let mut problems = Vec::new();
    let mut resolved = Vec::with_capacity(jobs.len());

    for job in jobs {
        let raw = job
            .target_url
            .as_deref()
            .map(str::trim)
            .filter(|s| !s.is_empty());

        match raw {
            None => {
                if let Some(b) = base
                    && cfg.receivers_enabled
                    && cfg.has_scheduled_job_handler
                {
                    resolved.push(Some(format!("{b}{recv_path}/scheduled-jobs")));
                } else {
                    resolved.push(None);
                }
            }
            Some(target) if target.starts_with('/') => {
                if let Some(b) = base {
                    resolved.push(Some(format!("{b}{target}")));
                } else {
                    problems.push(format!(
                        "scheduled job '{}': targetUrl '{target}' is a path; set flowcatalyst.subscription-target-base-url",
                        job.code
                    ));
                }
            }
            Some(target) => {
                let valid_http = Url::parse(target)
                    .is_ok_and(|u| (u.scheme() == "http" || u.scheme() == "https") && u.has_host());
                if valid_http {
                    resolved.push(Some(target.to_owned()));
                } else {
                    problems.push(format!(
                        "scheduled job '{}': targetUrl must be an absolute http(s) URL or a path starting with '/' (was '{target}')",
                        job.code
                    ));
                }
            }
        }
    }

    if problems.is_empty() {
        Ok(resolved)
    } else {
        Err(problems)
    }
}

/// Checks that no `client_managed` role grants any operators-only admin permission
/// (admin contract section 3a).
#[must_use]
pub fn check_client_managed_role_conflicts(
    roles: &[RoleDef],
    sections: &[AdminSection],
) -> Vec<String> {
    let mut problems = Vec::new();
    let mut seen = BTreeSet::new();
    for role in roles {
        if !role.client_managed {
            continue;
        }
        let conflicts = operators_only_conflicts(sections, &role.permissions);
        for perm in conflicts {
            let key = (role.name.clone(), perm.as_str().to_owned());
            if seen.insert(key) {
                problems.push(format!(
                    "client-managed role '{}' must not grant operators-only permission '{}'",
                    role.name,
                    perm.as_str()
                ));
            }
        }
    }
    problems
}
