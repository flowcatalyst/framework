//! Application definitions (event types, roles, subscriptions, scheduled jobs) and target URL resolution.

use std::collections::BTreeSet;

use fw_admin::{AdminSection, operators_only_conflicts};
use serde::{Deserialize, Serialize};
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
        }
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
    /// Full role name (`"{app}:{role}"`).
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
