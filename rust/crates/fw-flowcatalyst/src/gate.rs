//! Webhook signature and bearer verification gate (flowcatalyst contract sections 4 & 4a).

use std::sync::{Arc, OnceLock};

use chrono::DateTime;
use fw_core::{Clock, Secret};
use hmac::{Hmac, Mac};
use http::{HeaderMap, header};
use regex::Regex;
use sha2::{Digest, Sha256};
use subtle::ConstantTimeEq;

/// Webhook HMAC signature header name.
pub const SIGNATURE_HEADER: &str = "x-flowcatalyst-signature";
/// Webhook timestamp header name.
pub const TIMESTAMP_HEADER: &str = "x-flowcatalyst-timestamp";

const PAST_TOLERANCE_SECS: i64 = 300;
const FUTURE_TOLERANCE_SECS: i64 = 60;
const MAX_TIMESTAMP_LEN: usize = 64;
const SIGNATURE_HEX_LEN: usize = 64;

fn unix_secs_regex() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        #[expect(clippy::expect_used, reason = "constant regex")]
        Regex::new(r"^[0-9]{1,18}$").expect("valid regex")
    })
}

/// Refusal reason returned in `401 UNAUTHENTICATED` `details.reason`.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum SignatureFailure {
    /// No signing secret configured while signatures are required.
    MissingSecret,
    /// `X-FlowCatalyst-Signature` header missing or empty.
    MissingSignature,
    /// `X-FlowCatalyst-Timestamp` header missing or empty.
    MissingTimestamp,
    /// `X-FlowCatalyst-Timestamp` is neither Unix seconds nor RFC 3339.
    InvalidTimestamp,
    /// Timestamp is older than 300 seconds.
    TimestampExpired,
    /// Timestamp is more than 60 seconds in the future.
    TimestampInFuture,
    /// Signature hex length or constant-time HMAC comparison failed.
    InvalidSignature,
    /// Optional bearer token configured, `Authorization: Bearer ...` absent.
    MissingBearer,
    /// Optional bearer token mismatch.
    InvalidBearer,
    /// More than one signature, timestamp, or Authorization header present.
    DuplicateHeader,
}

impl SignatureFailure {
    /// Wire reason string placed in `details.reason`.
    #[must_use]
    pub const fn as_str(self) -> &'static str {
        match self {
            Self::MissingSecret => "MISSING_SECRET",
            Self::MissingSignature => "MISSING_SIGNATURE",
            Self::MissingTimestamp => "MISSING_TIMESTAMP",
            Self::InvalidTimestamp => "INVALID_TIMESTAMP",
            Self::TimestampExpired => "TIMESTAMP_EXPIRED",
            Self::TimestampInFuture => "TIMESTAMP_IN_FUTURE",
            Self::InvalidSignature => "INVALID_SIGNATURE",
            Self::MissingBearer => "MISSING_BEARER",
            Self::InvalidBearer => "INVALID_BEARER",
            Self::DuplicateHeader => "DUPLICATE_HEADER",
        }
    }
}

/// Computes lowercase hex `HMAC-SHA256(secret, timestamp || body)`.
#[must_use]
pub fn hmac_hex(secret: &str, timestamp: &str, body: &[u8]) -> String {
    #[expect(clippy::expect_used, reason = "HMAC-SHA256 accepts any key length")]
    let mut mac = Hmac::<Sha256>::new_from_slice(secret.as_bytes()).expect("valid HMAC key");
    mac.update(timestamp.as_bytes());
    mac.update(body);
    hex::encode(mac.finalize().into_bytes())
}

/// Parses Unix seconds (1–18 ASCII digits) or an RFC 3339 instant into whole Unix seconds.
#[must_use]
pub fn parse_timestamp(ts: &str) -> Option<i64> {
    if ts.len() > MAX_TIMESTAMP_LEN {
        return None;
    }
    if unix_secs_regex().is_match(ts) {
        return ts.parse::<i64>().ok();
    }
    DateTime::parse_from_rfc3339(ts)
        .ok()
        .map(|dt| dt.timestamp())
}

/// Checks the optional bearer token gate using SHA-256 constant-time comparison.
#[must_use]
pub fn check_bearer(expected: &str, authorization: &str) -> Option<SignatureFailure> {
    if expected.is_empty() {
        return None;
    }
    let Some(presented) = authorization.strip_prefix("Bearer ") else {
        return Some(SignatureFailure::MissingBearer);
    };
    let a = Sha256::digest(presented.as_bytes());
    let b = Sha256::digest(expected.as_bytes());
    if bool::from(a.ct_eq(&b)) {
        None
    } else {
        Some(SignatureFailure::InvalidBearer)
    }
}

/// Receiver signature + optional bearer verification gate.
#[derive(Clone)]
pub struct SignatureGate {
    signing_secret: Option<Secret>,
    bearer_token: Option<Secret>,
    require_signature: bool,
    clock: Arc<dyn Clock>,
}

impl SignatureGate {
    /// Creates a gate with optional signing secret, optional bearer token, and `require_signature`.
    #[must_use]
    pub fn new(
        signing_secret: Option<Secret>,
        bearer_token: Option<Secret>,
        require_signature: bool,
        clock: Arc<dyn Clock>,
    ) -> Self {
        Self {
            signing_secret,
            bearer_token,
            require_signature,
            clock,
        }
    }

    /// Verifies headers and raw `body` bytes. Returns `Ok(())` when authentic or `Err(failure)`.
    ///
    /// # Errors
    ///
    /// Returns [`SignatureFailure`] on any authentication violation.
    pub fn verify(&self, headers: &HeaderMap, body: &[u8]) -> Result<(), SignatureFailure> {
        for name in [SIGNATURE_HEADER, TIMESTAMP_HEADER, "authorization"] {
            if headers.get_all(name).iter().count() > 1 {
                return Err(SignatureFailure::DuplicateHeader);
            }
        }
        let signature = header_lossy(headers, SIGNATURE_HEADER);
        let timestamp = header_lossy(headers, TIMESTAMP_HEADER);
        let authorization = headers
            .get(header::AUTHORIZATION)
            .map(|v| String::from_utf8_lossy(v.as_bytes()).into_owned())
            .unwrap_or_default();
        let secret = self
            .signing_secret
            .as_ref()
            .map(Secret::reveal)
            .unwrap_or("");
        let bearer = self.bearer_token.as_ref().map(Secret::reveal).unwrap_or("");

        let unsigned = signature.is_empty() && timestamp.is_empty();
        if !self.require_signature && (unsigned || secret.is_empty()) {
            return match check_bearer(bearer, &authorization) {
                None => Ok(()),
                Some(f) => Err(f),
            };
        }

        if secret.is_empty() {
            return Err(SignatureFailure::MissingSecret);
        }
        if signature.is_empty() {
            return Err(SignatureFailure::MissingSignature);
        }
        if timestamp.is_empty() {
            return Err(SignatureFailure::MissingTimestamp);
        }
        let Some(ts_secs) = parse_timestamp(&timestamp) else {
            return Err(SignatureFailure::InvalidTimestamp);
        };
        let now_secs = self.clock.now().timestamp();
        if ts_secs < now_secs - PAST_TOLERANCE_SECS {
            return Err(SignatureFailure::TimestampExpired);
        }
        if ts_secs > now_secs + FUTURE_TOLERANCE_SECS {
            return Err(SignatureFailure::TimestampInFuture);
        }
        if signature.len() != SIGNATURE_HEX_LEN {
            return Err(SignatureFailure::InvalidSignature);
        }
        let expected = hmac_hex(secret, &timestamp, body);
        let presented = signature.to_ascii_lowercase();
        if !bool::from(expected.as_bytes().ct_eq(presented.as_bytes())) {
            return Err(SignatureFailure::InvalidSignature);
        }
        match check_bearer(bearer, &authorization) {
            None => Ok(()),
            Some(f) => Err(f),
        }
    }
}

fn header_lossy(headers: &HeaderMap, name: &str) -> String {
    headers
        .get(name)
        .map(|v| String::from_utf8_lossy(v.as_bytes()).into_owned())
        .unwrap_or_default()
}
