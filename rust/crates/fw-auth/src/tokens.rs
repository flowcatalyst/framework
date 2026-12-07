//! Stateless platform bearer access token verifier (`PlatformTokens`, sessions contract 5.6).

use std::sync::Arc;
use std::time::Duration;

use chrono::{DateTime, Utc};
use fw_core::Clock;
use serde_json::Value;

use crate::jwt::{
    CheckedJwt, PlatformError, PlatformJwks, check_access_token, claim_str, principal_of,
    seconds_to_datetime, verify_jwt,
};
use crate::principal::Principal;

/// Verified FlowCatalyst platform access token (`token_use = "api"`).
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct AccessToken {
    /// Authenticated principal (including scopes).
    pub principal: Principal,
    /// OAuth authorized party (`azp`), empty when absent.
    pub authorized_party: String,
    /// Expiration timestamp.
    pub expires_at: DateTime<Utc>,
}

impl AccessToken {
    /// Reports whether the principal may act for `client`.
    #[must_use]
    pub fn may_act_for(&self, client: &str) -> bool {
        self.principal.may_act_for(client)
    }

    /// Reports whether the principal may use `application_code`.
    #[must_use]
    pub fn may_use(&self, application_code: &str) -> bool {
        self.principal.may_use(application_code)
    }
}

/// Closed set of outcomes returned by [`PlatformTokens::verify`].
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum TokenResult {
    /// Signature and claims are valid.
    Valid(Box<AccessToken>),
    /// Token refused with a contract reason (`malformed`, `alg`, `crit`, `kid`, `unknown_kid`,
    /// `signature`, `iss`, `aud`, `expired`, `not_yet_valid`, `iat`, `token_use`, `sub`).
    Invalid(&'static str),
    /// Platform JWKS could not be fetched (answer HTTP 503, not 401).
    Unavailable(String),
}

/// Verifies FlowCatalyst platform bearer access tokens (`RS256`, `token_use=api`).
pub struct PlatformTokens {
    platform: Arc<PlatformJwks>,
    clock: Arc<dyn Clock>,
}

impl PlatformTokens {
    /// Creates a verifier for `issuer` (base URL).
    ///
    /// # Errors
    ///
    /// Returns [`PlatformError`] if `issuer` is malformed or uses plain `http://` when
    /// `allow_plain_http` is `false`.
    pub fn new(
        issuer: impl Into<String>,
        timeout: Duration,
        clock: Arc<dyn Clock>,
        allow_plain_http: bool,
    ) -> Result<Self, PlatformError> {
        let platform = Arc::new(PlatformJwks::new(
            issuer,
            timeout,
            Arc::clone(&clock),
            allow_plain_http,
        )?);
        Ok(Self { platform, clock })
    }

    /// Creates a verifier sharing an existing [`PlatformJwks`] cache.
    #[must_use]
    pub fn from_jwks(platform: Arc<PlatformJwks>, clock: Arc<dyn Clock>) -> Self {
        Self { platform, clock }
    }

    /// Returns the underlying shared JWKS cache.
    #[must_use]
    pub fn jwks(&self) -> &Arc<PlatformJwks> {
        &self.platform
    }

    /// Verifies a compact bearer access token (without the `"Bearer "` prefix).
    pub async fn verify(&self, token: &str) -> TokenResult {
        let checked = match verify_jwt(token, &self.platform).await {
            Ok(c) => c,
            Err(e) => return TokenResult::Unavailable(e.to_string()),
        };
        let claims = match checked {
            CheckedJwt::Valid { claims, .. } => claims,
            CheckedJwt::Invalid(reason) => return TokenResult::Invalid(reason),
        };
        if let Some(reason) = check_access_token(&claims, self.platform.issuer(), self.clock.now())
        {
            return TokenResult::Invalid(reason);
        }
        let Some(principal) = principal_of(&claims, true) else {
            return TokenResult::Invalid("sub");
        };
        let exp = claims.get("exp").and_then(Value::as_f64).unwrap_or(0.0);
        TokenResult::Valid(Box::new(AccessToken {
            principal,
            authorized_party: claim_str(&claims, "azp").to_owned(),
            expires_at: seconds_to_datetime(exp),
        }))
    }
}
