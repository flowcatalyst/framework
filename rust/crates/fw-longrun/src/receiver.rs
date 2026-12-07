//! FlowCatalyst named dispatch receiver integration (`long-runs`) and definition sync
//! (`docs/contracts/long-running-operations.md` §§6.1, 10a, 14).

use std::sync::Arc;

use fw_core::{Problem, StartupError};
use fw_flowcatalyst::{DispatchResult, Receivers};
use serde::{Deserialize, Serialize};

use crate::event::{ENDED_EVENT_DESCRIPTION, ENDED_EVENT_NAME, ended_type};
use crate::module::{LongRuns, MODULE_ID};
use crate::start::Delivery;

/// Named dispatch endpoint dedicated to long-running operations:
/// `POST {flowcatalyst.receivers.path}/dispatch/long-runs`.
pub const ENDPOINT_NAME: &str = "long-runs";

/// Returns the dispatch-code pattern handled by the `long-runs` endpoint:
/// `{application}:long-run:*`.
#[must_use]
pub fn job_code_pattern(application: &str) -> String {
    format!("{application}:long-run:*")
}

/// Platform event-type definition synced for `{application}:long-run:run:ended`.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct LongRunEventTypeDef {
    /// Qualified event type code (`{application}:long-run:run:ended`).
    pub code: String,
    /// Human-readable display name.
    pub name: String,
    /// Description shown in the FlowCatalyst platform catalog.
    pub description: String,
}

/// Sync definitions contributed by the long-run module (contract §10a).
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct LongRunDefinitions {
    /// Event types contributed by `fw-longrun` (`{application}:long-run:run:ended`).
    pub event_types: Vec<LongRunEventTypeDef>,
}

/// Returns the platform definitions for `application`'s long-running operations, including the
/// `{application}:long-run:run:ended` event type for definition sync.
#[must_use]
pub fn long_runs_definitions(application: &str) -> LongRunDefinitions {
    LongRunDefinitions {
        event_types: vec![LongRunEventTypeDef {
            code: ended_type(application),
            name: ENDED_EVENT_NAME.to_owned(),
            description: ENDED_EVENT_DESCRIPTION.to_owned(),
        }],
    }
}

/// Wires the receiving half of long-running operations onto `receivers` (contract §6.1):
///
/// 1. Refuses if `runs` was built with local delivery (`with_local_delivery`).
/// 2. Resolves `receivers.dispatch_target("long-runs")` (requires
///    `flowcatalyst.subscription-target-base-url`).
/// 3. Calls `runs.deliver_to(application, &target)` so new runs emit jobs targeting this endpoint.
/// 4. Registers the single handler on the named dispatch endpoint `long-runs` for pattern
///    `{application}:long-run:*`, mapping `Disposition` to `DispatchResult::Ack` /
///    `DispatchResult::Defer` and database errors to `503`.
/// 5. Returns [`LongRunDefinitions`] carrying `{application}:long-run:run:ended` for sync.
///
/// # Errors
///
/// Returns [`StartupError`] when local delivery is enabled, `subscription_target_base_url` is
/// missing, the application code or target URL is invalid, or the handler registration fails.
pub fn serve_long_runs(
    receivers: &Receivers,
    application: &str,
    runs: &LongRuns,
) -> Result<LongRunDefinitions, StartupError> {
    if runs.delivers_locally() {
        return Err(StartupError::new(vec![Problem::new(
            Some(MODULE_ID.as_str()),
            Some("serve_long_runs"),
            "the long-run module was built with with_local_delivery, which delivers the runs' \
             dispatch jobs in this process; it cannot be used together with the platform's \
             receiver",
        )]));
    }

    let target = receivers.dispatch_target(ENDPOINT_NAME).map_err(|msg| {
        StartupError::new(vec![Problem::new(
            Some(MODULE_ID.as_str()),
            Some("flowcatalyst.subscription-target-base-url"),
            msg,
        )])
    })?;

    runs.deliver_to(application, &target)?;

    let pattern = job_code_pattern(application);
    let runs_cloned = runs.clone();
    receivers
        .on_dispatch_named(
            ENDPOINT_NAME,
            &pattern,
            Arc::new(move |cx, delivery| {
                let runs = runs_cloned.clone();
                Box::pin(async move {
                    let payload: Delivery = match delivery.data {
                        Some(val) => serde_json::from_value(val)
                            .map_err(|e| format!("invalid long-run delivery payload: {e}"))?,
                        None => serde_json::from_slice(&delivery.meta.raw)
                            .map_err(|e| format!("invalid long-run raw delivery payload: {e}"))?,
                    };
                    let disposition = runs
                        .deliver(&cx, payload)
                        .await
                        .map_err(|e| e.to_string())?;
                    Ok(match disposition.retry_in {
                        Some(delay) => DispatchResult::Defer(delay),
                        None => DispatchResult::Ack,
                    })
                })
            }),
        )
        .map_err(|msg| {
            StartupError::new(vec![Problem::new(
                Some(MODULE_ID.as_str()),
                Some("serve_long_runs"),
                msg,
            )])
        })?;

    Ok(long_runs_definitions(application))
}
