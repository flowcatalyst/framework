//! FlowCatalyst named dispatch receiver (`client-lifecycle`), definition sync metadata, and
//! dispatch delivery gating (`docs/contracts/tenant-lifecycle.md` §§4.2, 8, 12, 18a).

use std::sync::Arc;

use fw_core::{Problem, StartupError};
use fw_flowcatalyst::{DispatchHandler, DispatchResult, PlatformClient, Receivers};
use serde::{Deserialize, Serialize};

use crate::deliver::Disposition;
use crate::gate::Admission;
use crate::module::{ClientRegistry, MODULE_ID};
use crate::runs::{EXPORT_KIND_NAME, LifecycleJob, TRANSITION_KIND_NAME};
use crate::source::{PlatformLifecycleSource, PlatformSource};
use crate::state::{EVENT_NAMES, event_type};

/// Named dispatch endpoint dedicated to client lifecycle announcements and timers:
/// `POST {flowcatalyst.receivers.path}/dispatch/client-lifecycle`.
pub const ENDPOINT_NAME: &str = "client-lifecycle";

/// Platform announcement event type (`platform:lifecycle:client:changed`).
pub const ANNOUNCEMENT_TYPE: &str = "platform:lifecycle:client:changed";

/// Platform subscription code declared for client lifecycle announcements.
pub const LIFECYCLE_SUBSCRIPTION: &str = "client-lifecycle";

/// Returns the dispatch-code pattern handled by the `client-lifecycle` endpoint:
/// `{application}:client-lifecycle:*`.
#[must_use]
pub fn job_code_pattern(application: &str) -> String {
    format!("{application}:client-lifecycle:*")
}

/// Returns the long-run kinds belonging to this module whose deliveries bypass the client gate.
#[must_use]
pub fn run_kinds() -> [&'static str; 2] {
    [TRANSITION_KIND_NAME, EXPORT_KIND_NAME]
}

/// Platform event-type definition contributed by `fw-client-lifecycle`.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct LifecycleEventTypeDef {
    /// Qualified event type code (`{application}:lifecycle:client:{what}`).
    pub code: String,
    /// Human-readable display name.
    pub name: String,
    /// Description shown in the FlowCatalyst platform catalog.
    pub description: String,
}

/// Platform subscription definition contributed by `fw-client-lifecycle`.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct LifecycleSubscriptionDef {
    /// Subscription code (`client-lifecycle`).
    pub code: String,
    /// Display name.
    pub name: String,
    /// Description.
    pub description: String,
    /// Target path (`{receivers_path}/dispatch/client-lifecycle`).
    pub target: String,
    /// Subscribed event types (`["platform:lifecycle:client:changed"]`).
    pub event_types: Vec<String>,
}

/// Sync definitions contributed by `fw-client-lifecycle` (contract §10 & §18a).
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct LifecycleDefinitions {
    /// Subscription for `platform:lifecycle:client:changed`.
    pub subscription: LifecycleSubscriptionDef,
    /// All 14 `{application}:lifecycle:client:*` event types.
    pub event_types: Vec<LifecycleEventTypeDef>,
}

/// Builds the platform sync definitions for `application` and `receivers_path` (e.g. `"/fc"`).
#[must_use]
pub fn lifecycle_definitions(application: &str, receivers_path: &str) -> LifecycleDefinitions {
    let prefix = receivers_path.trim().trim_end_matches('/');
    let subscription = LifecycleSubscriptionDef {
        code: LIFECYCLE_SUBSCRIPTION.to_owned(),
        name: "Client lifecycle".to_owned(),
        description: "The platform's announcements that this application's answer about a client \
            changed, delivered to the named dispatch endpoint 'client-lifecycle'."
            .to_owned(),
        target: format!("{prefix}/dispatch/{ENDPOINT_NAME}"),
        event_types: vec![ANNOUNCEMENT_TYPE.to_owned()],
    };
    let event_types = EVENT_NAMES
        .iter()
        .map(|what| LifecycleEventTypeDef {
            code: event_type(application, what),
            name: format!("Client {}", what.replace('-', " ")),
            description: format!(
                "The client lifecycle of this application: {what}. The data names the client, \
                 its states, the offboarding and the runs by id; never a reason, a name or \
                 customer data."
            ),
        })
        .collect();
    LifecycleDefinitions {
        subscription,
        event_types,
    }
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct AnnouncementPayload {
    #[serde(default)]
    client_id: String,
}

fn map_disposition(d: Disposition) -> DispatchResult {
    match d.retry_in {
        Some(delay) => DispatchResult::Defer(delay),
        None => DispatchResult::Ack,
    }
}

/// Mounts the `client-lifecycle` named dispatch endpoint (`POST {prefix}/dispatch/client-lifecycle`)
/// on `receivers` using `source` and connects `registry` to the platform (contract §§4.2, 12, 18a).
///
/// Registers handlers for:
/// - `platform:lifecycle:client:changed` (validating `clt_` prefix and calling [`ClientRegistry::announced`])
/// - `{application}:client-lifecycle:*` (rejecting `_platform` and calling [`ClientRegistry::deliver`])
///
/// Refuses if `registry` was configured with `static_clients` or if `receivers` lacks
/// `flowcatalyst.subscription-target-base-url`.
///
/// # Errors
///
/// Returns [`StartupError`] on static-clients conflict, missing `subscription-target-base-url`,
/// invalid application/target, or duplicate handler registration.
pub fn serve_client_lifecycle(
    receivers: &Receivers,
    application: &str,
    source: Arc<dyn PlatformSource>,
    registry: &ClientRegistry,
) -> Result<LifecycleDefinitions, StartupError> {
    if registry.is_static() {
        return Err(StartupError::new(vec![Problem::new(
            Some(MODULE_ID.as_str()),
            Some("serve_client_lifecycle"),
            "the client lifecycle names its clients in code (static_clients); it cannot also take \
             them from the platform",
        )]));
    }

    let target = receivers.dispatch_target(ENDPOINT_NAME).map_err(|msg| {
        StartupError::new(vec![Problem::new(
            Some(MODULE_ID.as_str()),
            Some("flowcatalyst.subscription-target-base-url"),
            msg,
        )])
    })?;

    registry.connect_platform(source, application, &target)?;

    let reg_ann = registry.clone();
    receivers
        .on_dispatch_named(
            ENDPOINT_NAME,
            ANNOUNCEMENT_TYPE,
            Arc::new(move |cx, delivery| {
                let reg = reg_ann.clone();
                Box::pin(async move {
                    let payload: AnnouncementPayload = match delivery.data {
                        Some(val) => serde_json::from_value(val)
                            .map_err(|e| format!("invalid announcement payload: {e}"))?,
                        None => serde_json::from_slice(&delivery.meta.raw)
                            .map_err(|e| format!("invalid raw announcement payload: {e}"))?,
                    };
                    if !payload.client_id.starts_with("clt_") {
                        return Ok(DispatchResult::Reject(
                            "the announcement names no client id".to_owned(),
                        ));
                    }
                    let disp = reg
                        .announced(&cx, &payload.client_id)
                        .await
                        .map_err(|e| e.to_string())?;
                    Ok(map_disposition(disp))
                })
            }),
        )
        .map_err(|msg| {
            StartupError::new(vec![Problem::new(
                Some(MODULE_ID.as_str()),
                Some("serve_client_lifecycle"),
                msg,
            )])
        })?;

    let pattern = job_code_pattern(application);
    let reg_job = registry.clone();
    receivers
        .on_dispatch_named(
            ENDPOINT_NAME,
            &pattern,
            Arc::new(move |cx, delivery| {
                let reg = reg_job.clone();
                Box::pin(async move {
                    if cx.client().is_platform() {
                        return Ok(DispatchResult::Reject(
                            "a job of the client lifecycle names no client".to_owned(),
                        ));
                    }
                    let job: LifecycleJob = match delivery.data {
                        Some(val) => serde_json::from_value(val)
                            .map_err(|e| format!("invalid lifecycle job payload: {e}"))?,
                        None => serde_json::from_slice(&delivery.meta.raw)
                            .map_err(|e| format!("invalid raw lifecycle job payload: {e}"))?,
                    };
                    let disp = reg.deliver(&cx, &job).await.map_err(|e| e.to_string())?;
                    Ok(map_disposition(disp))
                })
            }),
        )
        .map_err(|msg| {
            StartupError::new(vec![Problem::new(
                Some(MODULE_ID.as_str()),
                Some("serve_client_lifecycle"),
                msg,
            )])
        })?;

    let prefix = target
        .rsplit_once("/dispatch/")
        .and_then(|(head, _)| {
            // Extract path prefix if target has a host URL; fallback to "/fc".
            url_path_of(head)
        })
        .unwrap_or("/fc");

    Ok(lifecycle_definitions(application, prefix))
}

/// Convenience wrapper over [`serve_client_lifecycle`] taking a FlowCatalyst [`PlatformClient`].
///
/// Refuses with [`StartupError`] when `platform.enabled()` is `false` or `registry.is_static()`
/// is `true`.
///
/// # Errors
///
/// Returns [`StartupError`] when the platform is disabled, static clients are configured, or
/// receiver registration fails.
pub fn serve_client_lifecycle_with_client(
    receivers: &Receivers,
    platform: Arc<PlatformClient>,
    registry: &ClientRegistry,
) -> Result<LifecycleDefinitions, StartupError> {
    if registry.is_static() {
        return Err(StartupError::new(vec![Problem::new(
            Some(MODULE_ID.as_str()),
            Some("serve_client_lifecycle"),
            "the client lifecycle names its clients in code (static_clients); it cannot also take \
             them from the platform",
        )]));
    }
    if !platform.enabled() {
        return Err(StartupError::new(vec![Problem::new(
            Some(MODULE_ID.as_str()),
            Some("flowcatalyst.enabled"),
            "must be true for the client lifecycle to take its clients from the platform; \
             without the platform, build it with static_clients",
        )]));
    }
    let app = platform.application().as_str().to_owned();
    let source = Arc::new(PlatformLifecycleSource::new(platform));
    serve_client_lifecycle(receivers, &app, source, registry)
}

fn url_path_of(url: &str) -> Option<&str> {
    let after_scheme = url.split_once("://").map_or(url, |(_, rest)| rest);
    let idx = after_scheme.find('/')?;
    Some(&after_scheme[idx..])
}

impl ClientRegistry {
    /// Reports whether a delivery on `endpoint` with `event_type` is exempt from the client gate
    /// (the `client-lifecycle` endpoint itself and this module's long-run kinds on `long-runs`).
    #[must_use]
    pub fn is_exempt_delivery(&self, endpoint: &str, event_type: &str) -> bool {
        if endpoint == ENDPOINT_NAME {
            return true;
        }
        if endpoint == fw_longrun::ENDPOINT_NAME {
            let app = self.inner.application_code();
            return run_kinds()
                .iter()
                .any(|k| event_type == format!("{app}:long-run:{k}"));
        }
        false
    }

    /// Wraps a [`DispatchHandler`] for the default dispatch endpoint so deliveries for held,
    /// onboarding, closed, or unknown clients are gated via [`Self::admit`] before the handler
    /// runs (contract §8).
    #[must_use]
    pub fn gate_dispatch(&self, handler: DispatchHandler) -> DispatchHandler {
        self.gate_dispatch_for("", handler)
    }

    /// Wraps a [`DispatchHandler`] for `endpoint` (`""` for default) so non-exempt deliveries pass
    /// through [`Self::admit`] before invoking `handler`.
    #[must_use]
    pub fn gate_dispatch_for(
        &self,
        endpoint: impl Into<String>,
        handler: DispatchHandler,
    ) -> DispatchHandler {
        let reg = self.clone();
        let endpoint = endpoint.into();
        Arc::new(move |cx, delivery| {
            let reg = reg.clone();
            let handler = Arc::clone(&handler);
            let endpoint = endpoint.clone();
            Box::pin(async move {
                if !reg.is_exempt_delivery(&endpoint, &delivery.meta.event_type) {
                    match reg.admit(&cx).await.map_err(|e| e.to_string())? {
                        Admission::Admit => {}
                        Admission::Hold(delay) => return Ok(DispatchResult::Defer(delay)),
                        Admission::Drop => return Ok(DispatchResult::Ack),
                        Admission::Refuse(reason) => return Ok(DispatchResult::Reject(reason)),
                    }
                }
                handler(cx, delivery).await
            })
        })
    }

    /// Registers a client-gated handler on the default dispatch endpoint (`POST {prefix}/dispatch`).
    ///
    /// # Errors
    ///
    /// Returns an error on malformed or duplicate pattern.
    pub fn on_dispatch_gated(
        &self,
        receivers: &Receivers,
        pattern: &str,
        handler: DispatchHandler,
    ) -> Result<(), String> {
        receivers.on_dispatch(pattern, self.gate_dispatch(handler))
    }

    /// Registers a client-gated handler on a named dispatch endpoint
    /// (`POST {prefix}/dispatch/{endpoint}`).
    ///
    /// # Errors
    ///
    /// Returns an error on malformed endpoint name or duplicate pattern.
    pub fn on_dispatch_named_gated(
        &self,
        receivers: &Receivers,
        endpoint: &str,
        pattern: &str,
        handler: DispatchHandler,
    ) -> Result<(), String> {
        receivers.on_dispatch_named(endpoint, pattern, self.gate_dispatch_for(endpoint, handler))
    }
}
