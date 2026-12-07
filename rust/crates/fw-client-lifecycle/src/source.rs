//! Platform source abstraction and HTTP wire client (`docs/contracts/tenant-lifecycle.md` §§12, 18a).

use std::fmt;
use std::sync::Arc;

use fw_core::{BoxFuture, ClientId, instant_text, parse_instant};
use fw_flowcatalyst::{PlatformClient, PlatformError, PlatformErrorKind};
use jiff::Timestamp;
use percent_encoding::{NON_ALPHANUMERIC, utf8_percent_encode};
use reqwest::Method;
use serde::{Deserialize, Serialize};
use serde_json::{Map, Value};

/// Platform client status: active.
pub const PLATFORM_ACTIVE: &str = "ACTIVE";
/// Platform client status: suspended.
pub const PLATFORM_SUSPENDED: &str = "SUSPENDED";
/// Platform client status: inactive (deactivated).
pub const PLATFORM_INACTIVE: &str = "INACTIVE";
/// Local status recorded when the platform no longer knows the client or its entitlement.
pub const PLATFORM_GONE: &str = "GONE";

/// An offboarding announced by the platform: the instant by which this application must have
/// destroyed the client's data and its key.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct PlatformOffboarding {
    /// Platform offboarding id (`cof_...`).
    pub id: String,
    /// When the operator announced the offboarding.
    #[serde(with = "fw_core::instant_serde")]
    pub announced_at: Timestamp,
    /// Instant by which the application must have destroyed the client's data and key.
    #[serde(with = "fw_core::instant_serde")]
    pub offboard_date: Timestamp,
    /// When this application claimed the offboarding, if claimed.
    #[serde(
        default,
        skip_serializing_if = "Option::is_none",
        with = "fw_core::instant_serde::option"
    )]
    pub claimed_at: Option<Timestamp>,
}

/// What the platform says about one client for this application (`GET /api/applications/{app}/client-states/{clientId}`).
///
/// Never carries a client name, a status reason, or a note.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct PlatformState {
    /// Platform client id (`clt_...`).
    pub platform_id: String,
    /// Client identifier code (absent when `found == false`).
    pub client: Option<ClientId>,
    /// Platform status (`ACTIVE`, `SUSPENDED`, or `INACTIVE`).
    pub status: String,
    /// Whether this application is enabled for the client (the entitlement).
    pub enabled: bool,
    /// When the entitlement row was created.
    pub entitled_at: Option<Timestamp>,
    /// Open offboarding for this application, if any.
    pub offboarding: Option<PlatformOffboarding>,
    /// Monotonically increasing revision raised on every change for this application.
    pub revision: i64,
}

impl PlatformState {
    /// Builds a `PlatformState` placeholder representing a client the platform no longer knows.
    #[must_use]
    pub fn gone(platform_id: impl Into<String>, client: Option<ClientId>) -> Self {
        Self {
            platform_id: platform_id.into(),
            client,
            status: String::new(),
            enabled: false,
            entitled_at: None,
            offboarding: None,
            revision: 0,
        }
    }
}

/// Platform answer to a purge claim (`POST /api/applications/{app}/client-offboardings/{id}/claim`).
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
#[serde(rename_all = "SCREAMING_SNAKE_CASE")]
pub enum ClaimAnswer {
    /// Purge accepted; the platform will no longer allow cancellation.
    Accepted,
    /// The offboarding was cancelled; do not purge.
    Cancelled,
    /// The platform knows no such offboarding for this application; do not purge.
    Unknown,
}

impl ClaimAnswer {
    /// Wire string representation.
    #[must_use]
    pub const fn as_str(self) -> &'static str {
        match self {
            Self::Accepted => "ACCEPTED",
            Self::Cancelled => "CANCELLED",
            Self::Unknown => "UNKNOWN",
        }
    }
}

/// Purge instants reported to the platform after a completed purge (contract §18a).
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct PurgeProof {
    /// When the purge started (`PURGING` written).
    pub purge_started_at: Timestamp,
    /// When the data key was destroyed, if the application held one.
    pub key_destroyed_at: Option<Timestamp>,
    /// When the purge completed (`PURGED` written).
    pub purged_at: Timestamp,
    /// Date after which no backup holds the client's rows or key.
    pub no_copy_after: Timestamp,
}

/// Error returned by a [`PlatformSource`] call.
#[derive(Debug, Clone, PartialEq, Eq, thiserror::Error)]
#[error("{message}")]
pub struct SourceError {
    /// Diagnostic message (never contains tokens or customer data).
    pub message: String,
    /// Whether this failure represents a transient/unreachable platform condition.
    pub unavailable: bool,
}

impl SourceError {
    /// Creates an unreachable/transient source error.
    #[must_use]
    pub fn unavailable(message: impl Into<String>) -> Self {
        Self {
            message: message.into(),
            unavailable: true,
        }
    }

    /// Creates a protocol/decode source error.
    #[must_use]
    pub fn protocol(message: impl Into<String>) -> Self {
        Self {
            message: message.into(),
            unavailable: false,
        }
    }
}

impl From<PlatformError> for SourceError {
    fn from(err: PlatformError) -> Self {
        Self {
            unavailable: matches!(err.kind, PlatformErrorKind::Other),
            message: err.message,
        }
    }
}

/// What the lifecycle module asks of the platform (contract §12).
pub trait PlatformSource: Send + Sync {
    /// Lists every client that has an entitlement row for this application.
    fn list(&self) -> BoxFuture<'_, Result<Vec<PlatformState>, SourceError>>;

    /// Reads one client by its platform id (`clt_...`). Returns `Ok(None)` on `404 CLIENT_STATE_NOT_FOUND`.
    fn one<'a>(
        &'a self,
        platform_id: &'a str,
    ) -> BoxFuture<'a, Result<Option<PlatformState>, SourceError>>;

    /// Claims an offboarding before starting a purge.
    fn claim<'a>(
        &'a self,
        offboarding_id: &'a str,
    ) -> BoxFuture<'a, Result<ClaimAnswer, SourceError>>;

    /// Reports a completed purge to the platform, returning when the platform recorded it.
    fn report<'a>(
        &'a self,
        offboarding_id: &'a str,
        proof: &'a PurgeProof,
    ) -> BoxFuture<'a, Result<Timestamp, SourceError>>;
}

/// Production [`PlatformSource`] backed by [`PlatformClient`] over the section 18a HTTP wire contract.
#[derive(Clone)]
pub struct PlatformLifecycleSource {
    client: Arc<PlatformClient>,
}

impl fmt::Debug for PlatformLifecycleSource {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("PlatformLifecycleSource")
            .field("application", self.client.application())
            .field("enabled", &self.client.enabled())
            .finish()
    }
}

impl PlatformLifecycleSource {
    /// Wraps `client` as a [`PlatformSource`].
    #[must_use]
    pub const fn new(client: Arc<PlatformClient>) -> Self {
        Self { client }
    }

    /// Returns the underlying [`PlatformClient`].
    #[must_use]
    pub const fn client(&self) -> &Arc<PlatformClient> {
        &self.client
    }

    fn app_path(&self) -> String {
        format!("/api/applications/{}", self.client.application().as_str())
    }
}

fn encode_segment(segment: &str) -> String {
    utf8_percent_encode(segment, NON_ALPHANUMERIC).to_string()
}

fn clean_text(raw: &str, max_chars: usize) -> String {
    raw.chars()
        .filter(|c| !c.is_control())
        .take(max_chars)
        .collect()
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct WireOffboarding {
    #[serde(default)]
    id: String,
    #[serde(default)]
    announced_at: String,
    #[serde(default)]
    offboard_date: String,
    #[serde(default)]
    claimed_at: Option<String>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct WireClientState {
    #[serde(default)]
    client_id: String,
    #[serde(default)]
    identifier: String,
    #[serde(default)]
    status: String,
    #[serde(default)]
    enabled: bool,
    #[serde(default)]
    entitled_at: Option<String>,
    #[serde(default)]
    offboarding: Option<WireOffboarding>,
    #[serde(default)]
    revision: i64,
}

impl WireClientState {
    fn into_state(self) -> Result<PlatformState, SourceError> {
        let client = ClientId::new(&self.identifier).map_err(|e| {
            SourceError::protocol(format!(
                "the platform answered a client whose identifier is not a client code: {e}"
            ))
        })?;
        if self.client_id.is_empty() {
            return Err(SourceError::protocol(
                "the platform answered a client without its id",
            ));
        }
        match self.status.as_str() {
            PLATFORM_ACTIVE | PLATFORM_SUSPENDED | PLATFORM_INACTIVE => {}
            other => {
                return Err(SourceError::protocol(format!(
                    "the platform answered a client status '{}' this version does not know",
                    clean_text(other, 40)
                )));
            }
        }
        let entitled_at = match self.entitled_at.as_deref().filter(|s| !s.is_empty()) {
            Some(s) => Some(parse_instant(s).map_err(|e| {
                SourceError::protocol(format!("invalid entitledAt timestamp: {e}"))
            })?),
            None => None,
        };
        let offboarding = match self.offboarding {
            Some(o) => {
                if o.id.is_empty() || o.announced_at.is_empty() || o.offboard_date.is_empty() {
                    return Err(SourceError::protocol(
                        "the platform answered an offboarding without its id, announcement or date",
                    ));
                }
                let announced_at = parse_instant(&o.announced_at).map_err(|e| {
                    SourceError::protocol(format!("invalid offboarding announcedAt: {e}"))
                })?;
                let offboard_date = parse_instant(&o.offboard_date).map_err(|e| {
                    SourceError::protocol(format!("invalid offboarding offboardDate: {e}"))
                })?;
                let claimed_at = match o.claimed_at.as_deref().filter(|s| !s.is_empty()) {
                    Some(s) => Some(parse_instant(s).map_err(|e| {
                        SourceError::protocol(format!("invalid offboarding claimedAt: {e}"))
                    })?),
                    None => None,
                };
                Some(PlatformOffboarding {
                    id: o.id,
                    announced_at,
                    offboard_date,
                    claimed_at,
                })
            }
            None => None,
        };
        Ok(PlatformState {
            platform_id: self.client_id,
            client: Some(client),
            status: self.status,
            enabled: self.enabled,
            entitled_at,
            offboarding,
            revision: self.revision,
        })
    }
}

#[derive(Deserialize)]
struct WireList {
    #[serde(default)]
    items: Vec<WireClientState>,
}

#[derive(Deserialize)]
struct WireClaim {
    #[serde(default)]
    result: String,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct WireReport {
    #[serde(default)]
    reported_at: String,
}

impl PlatformSource for PlatformLifecycleSource {
    fn list(&self) -> BoxFuture<'_, Result<Vec<PlatformState>, SourceError>> {
        Box::pin(async move {
            let path = format!("{}/client-states", self.app_path());
            let val = self
                .client
                .exchange(Method::GET, &path, &[], None, false)
                .await?;
            let list: WireList = serde_json::from_value(val)
                .map_err(|e| SourceError::protocol(format!("invalid client-states list: {e}")))?;
            list.items
                .into_iter()
                .map(WireClientState::into_state)
                .collect()
        })
    }

    fn one<'a>(
        &'a self,
        platform_id: &'a str,
    ) -> BoxFuture<'a, Result<Option<PlatformState>, SourceError>> {
        Box::pin(async move {
            let path = format!(
                "{}/client-states/{}",
                self.app_path(),
                encode_segment(platform_id)
            );
            match self
                .client
                .exchange(Method::GET, &path, &[], None, false)
                .await
            {
                Ok(val) => {
                    let wire: WireClientState = serde_json::from_value(val).map_err(|e| {
                        SourceError::protocol(format!("invalid client-state payload: {e}"))
                    })?;
                    wire.into_state().map(Some)
                }
                Err(err) if err.status == 404 && err.code == "CLIENT_STATE_NOT_FOUND" => Ok(None),
                Err(err) => Err(err.into()),
            }
        })
    }

    fn claim<'a>(
        &'a self,
        offboarding_id: &'a str,
    ) -> BoxFuture<'a, Result<ClaimAnswer, SourceError>> {
        Box::pin(async move {
            let path = format!(
                "{}/client-offboardings/{}/claim",
                self.app_path(),
                encode_segment(offboarding_id)
            );
            let empty = Value::Object(Map::new());
            let val = self
                .client
                .exchange(Method::POST, &path, &[], Some(&empty), false)
                .await?;
            let wire: WireClaim = serde_json::from_value(val)
                .map_err(|e| SourceError::protocol(format!("invalid claim response: {e}")))?;
            match wire.result.as_str() {
                "ACCEPTED" => Ok(ClaimAnswer::Accepted),
                "CANCELLED" => Ok(ClaimAnswer::Cancelled),
                "UNKNOWN" => Ok(ClaimAnswer::Unknown),
                other => Err(SourceError::protocol(format!(
                    "the platform answered a claim with '{}', which this version does not know",
                    clean_text(other, 40)
                ))),
            }
        })
    }

    fn report<'a>(
        &'a self,
        offboarding_id: &'a str,
        proof: &'a PurgeProof,
    ) -> BoxFuture<'a, Result<Timestamp, SourceError>> {
        Box::pin(async move {
            let path = format!(
                "{}/client-offboardings/{}/report",
                self.app_path(),
                encode_segment(offboarding_id)
            );
            let mut body = Map::new();
            body.insert(
                "purgeStartedAt".to_owned(),
                Value::String(instant_text(proof.purge_started_at)),
            );
            if let Some(key_at) = proof.key_destroyed_at {
                body.insert(
                    "keyDestroyedAt".to_owned(),
                    Value::String(instant_text(key_at)),
                );
            }
            body.insert(
                "purgedAt".to_owned(),
                Value::String(instant_text(proof.purged_at)),
            );
            body.insert(
                "noCopyAfter".to_owned(),
                Value::String(instant_text(proof.no_copy_after)),
            );
            let val = self
                .client
                .exchange(Method::POST, &path, &[], Some(&Value::Object(body)), false)
                .await?;
            let wire: WireReport = serde_json::from_value(val)
                .map_err(|e| SourceError::protocol(format!("invalid report response: {e}")))?;
            parse_instant(&wire.reported_at)
                .map_err(|e| SourceError::protocol(format!("invalid reportedAt timestamp: {e}")))
        })
    }
}
