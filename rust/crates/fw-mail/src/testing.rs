//! Test helpers for asserting on committed `MAIL` outbox rows (matching `go/mail/mailtest`)
//! and delivering `MailOutcome` events to named dispatch endpoints.
//!
//! There is no recording driver (mail contract ruling 2): run tests with `mail.driver=platform`
//! and the outbox migrations, send through a use case or [`crate::Mails::send`], and inspect
//! the committed rows with [`written_mail`].

use std::collections::BTreeMap;

use fw_core::ClientId;
use fw_flowcatalyst::TestDelivery;
use serde::{Deserialize, Serialize};
use serde_json::Value;
#[cfg(feature = "postgres")]
use sqlx::{PgPool, Row};

use crate::outcomes::MailOutcome;

/// A recipient address as written in a `MAIL` outbox row's batch item.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct WrittenAddress {
    /// The recipient e-mail address.
    pub address: String,
    /// Optional display name.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub name: Option<String>,
}

/// Decoded batch item from a `MAIL` row of `outbox_messages` (mail contract section 5).
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct WrittenItem {
    /// Message id (TSID).
    pub id: String,
    /// Message type code.
    #[serde(rename = "type")]
    pub mail_type: String,
    /// `to` recipients.
    pub to: Vec<WrittenAddress>,
    /// `cc` recipients (empty when absent).
    #[serde(default)]
    pub cc: Vec<WrittenAddress>,
    /// `bcc` recipients (empty when absent).
    #[serde(default)]
    pub bcc: Vec<WrittenAddress>,
    /// Optional sender identity code.
    pub sender: Option<String>,
    /// Optional reply-to address.
    pub reply_to: Option<String>,
    /// Subject line.
    pub subject: String,
    /// Optional plain-text body.
    pub text: Option<String>,
    /// Optional HTML body.
    pub html: Option<String>,
    /// Optional application reference.
    pub reference: Option<String>,
    /// Correlation id from the context.
    pub correlation_id: String,
    /// Client code (`None` for `_platform`).
    pub client_code: Option<String>,
    /// Optional idempotency key.
    pub idempotency_key: Option<String>,
    /// Optional expiry instant as written (`Instant.toString()`).
    pub expires_at: Option<String>,
}

/// One committed `MAIL` row from `outbox_messages` with its decoded batch item.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct WrittenMail {
    /// Outbox row id (equals `item.id`).
    pub id: String,
    /// `outbox_messages.client_id` column value (empty if NULL).
    pub client_id: String,
    /// Raw JSON payload as stored in `outbox_messages.payload`.
    pub payload: String,
    /// Decoded batch item.
    pub item: WrittenItem,
}

/// Error returned by [`written_mail`].
#[cfg(feature = "postgres")]
#[derive(Debug, thiserror::Error)]
pub enum WrittenMailError {
    /// Database query failure.
    #[error("written_mail: database query failed: {0}")]
    Database(#[from] sqlx::Error),
    /// Stored payload failed to decode as a [`WrittenItem`].
    #[error("written_mail: the payload of MAIL row {id} failed to decode: {source}")]
    Decode {
        /// Row id.
        id: String,
        /// JSON error.
        #[source]
        source: serde_json::Error,
    },
}

/// Reads all committed `MAIL` rows from `outbox_messages` in write order (`created_at, id`).
///
/// # Errors
///
/// Returns [`WrittenMailError`] on database failure or malformed payload JSON.
#[cfg(feature = "postgres")]
pub async fn written_mail(pool: &PgPool) -> Result<Vec<WrittenMail>, WrittenMailError> {
    let rows = sqlx::query(
        "SELECT id, client_id, payload FROM outbox_messages WHERE type = 'MAIL' ORDER BY created_at, id",
    )
    .fetch_all(pool)
    .await?;

    let mut out = Vec::with_capacity(rows.len());
    for row in rows {
        let id: String = row.try_get("id")?;
        let client_id: Option<String> = row.try_get("client_id")?;
        let payload: String = row.try_get("payload")?;
        let item: WrittenItem =
            serde_json::from_str(&payload).map_err(|source| WrittenMailError::Decode {
                id: id.clone(),
                source,
            })?;
        out.push(WrittenMail {
            id,
            client_id: client_id.unwrap_or_default(),
            payload,
            item,
        });
    }
    Ok(out)
}

/// Builds a [`TestDelivery`] matching how the platform delivers a [`MailOutcome`] event to a
/// service's named dispatch endpoint (for use with `fw_flowcatalyst::deliver_to`).
///
/// # Errors
///
/// Returns an error when `job_id` is empty or the envelope cannot be serialized.
pub fn mail_outcome_delivery(
    job_id: &str,
    client_code: Option<&str>,
    outcome: &MailOutcome,
) -> Result<TestDelivery, String> {
    if job_id.is_empty() {
        return Err("mail_outcome_delivery requires a non-empty job_id".to_owned());
    }
    let event_type = outcome.event_type().to_owned();
    let effective_client =
        client_code.filter(|c| !c.is_empty() && *c != ClientId::platform().as_str());
    let client_id = effective_client.map(|c| format!("clt_{c}"));
    let client_header = match (&client_id, effective_client) {
        (Some(cid), Some(cc)) => Some(format!("{cid}:{cc}")),
        (Some(_) | None, None) | (None, Some(_)) => None,
    };

    let mut env: BTreeMap<&'static str, Value> = BTreeMap::new();
    env.insert("id", Value::String(job_id.to_owned()));
    env.insert("type", Value::String(event_type.clone()));
    env.insert("attemptNumber", Value::from(1_u32));
    env.insert(
        "dataContentType",
        Value::String("application/json".to_owned()),
    );
    if let Some(cid) = client_id {
        env.insert("clientId", Value::String(cid));
    }
    if let Some(cc) = effective_client {
        env.insert("clientCode", Value::String(cc.to_owned()));
    }
    env.insert("data", outcome.to_data_json());
    let body = serde_json::to_string(&env).map_err(|e| format!("marshal envelope: {e}"))?;
    Ok(TestDelivery {
        job_id: job_id.to_owned(),
        event_type,
        client_header,
        body,
    })
}
