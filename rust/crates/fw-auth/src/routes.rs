//! OIDC login/callback/session/logout routes and request authentication resolution.

use std::collections::BTreeMap;
use std::sync::{Arc, OnceLock};
use std::time::Duration;

use axum::body::Body;
use base64::Engine;
use base64::engine::general_purpose::URL_SAFE_NO_PAD;
use fw_core::{ClientId, Clock, Context, Permission, PrincipalId, PrincipalKind};
use fw_http::csrf::CsrfGuard;
use fw_http::{HttpError, Request, RouteOptions, Router};
use fw_ratelimit::{Decision, RateLimitPolicy, RateLimiter};
use http::{HeaderMap, HeaderValue, Method, Response, StatusCode, header};
use jiff::{SignedDuration, Timestamp};
use percent_encoding::{NON_ALPHANUMERIC, utf8_percent_encode};
use regex::Regex;
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use url::{Url, form_urlencoded};

use crate::cookie_keys::random_token;
use crate::failure::{
    LoginFailure, LoginFailureHandler, ReturnToPolicy, is_navigation, is_same_origin_path,
    json_failures, same_origin_return_to,
};
use crate::field::{FieldPermissionResolver, FieldPrincipal, FieldResult, FieldTokens};
use crate::jwt::{
    CheckedJwt, PlatformError, PlatformJwks, check_id_token, constant_time_eq, principal_of,
    seconds_to_datetime, verify_jwt,
};
use crate::openapi::{
    AuthCsrf, AuthLogout, AuthPrincipal, AuthPrincipalKind, AuthSession, AuthSessionAnonymous,
    AuthSessionAuthenticated, AuthTier, SESSION_COOKIE_NAME, auth_security_schemes,
    get_auth_session_spec, logout_spec,
};
use crate::principal::{AuthSource, AuthenticatedSession, Principal};
use crate::store::{RecordKind, SessionStore};
use crate::tokens::{PlatformTokens, TokenResult};

const LOGIN_LIFETIME_SECS: i64 = 10 * 60;
const DEFAULT_ABSOLUTE_SECS: i64 = 8 * 60 * 60;
const DEFAULT_IDLE_SECS: i64 = 60 * 60;

fn state_regex() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        #[expect(clippy::expect_used, reason = "constant regex")]
        Regex::new(r"^[A-Za-z0-9_-]{43}$").expect("valid regex")
    })
}

fn error_code_regex() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        #[expect(clippy::expect_used, reason = "constant regex")]
        Regex::new(r"^[A-Za-z0-9_.-]{1,64}$").expect("valid regex")
    })
}

/// Role-to-permission mapper for browser sessions and bearer principals.
pub type PermissionMapper = Arc<dyn Fn(&Principal) -> Vec<String> + Send + Sync>;

/// Configuration for [`AuthService`].
#[derive(Clone)]
pub struct AuthConfig {
    /// OAuth2 client id for OIDC login.
    pub client_id: String,
    /// Optional OAuth2 client secret (confidential client); empty for PKCE public client.
    pub client_secret: Option<String>,
    /// Public base URL of this application (for callback URI and DPoP `htu`).
    pub public_base_url: String,
    /// Default post-login path (same-origin, default `"/"`).
    pub default_landing: String,
    /// Optional post-logout redirect URL.
    pub post_logout_url: Option<String>,
    /// Default client identifier when a principal has no single home client.
    pub default_client: Option<ClientId>,
    /// Whether cookies set the `Secure` attribute (true in production, false for plain HTTP local).
    pub secure_cookies: bool,
    /// Absolute session lifetime (default 8h).
    pub absolute_lifetime: Duration,
    /// Idle session lifetime (default 1h).
    pub idle_lifetime: Duration,
    /// Failure handler for `/auth/callback` and browser-navigation failures on `/auth/login`.
    pub failure_handler: LoginFailureHandler,
    /// `returnTo` policy.
    pub return_to_policy: ReturnToPolicy,
    /// Role -> permission mapper.
    pub permission_mapper: PermissionMapper,
    /// Optional rate limiter + policy protecting `/auth/login` and `/auth/callback`.
    pub login_rate_limit: Option<(Arc<dyn RateLimiter>, RateLimitPolicy)>,
}

impl AuthConfig {
    /// Creates a minimal configuration with safe defaults.
    #[must_use]
    pub fn new(client_id: impl Into<String>, public_base_url: impl Into<String>) -> Self {
        let base = public_base_url.into().trim_end_matches('/').to_owned();
        let secure = base.starts_with("https://");
        Self {
            client_id: client_id.into(),
            client_secret: None,
            public_base_url: base,
            default_landing: "/".to_owned(),
            post_logout_url: None,
            default_client: None,
            secure_cookies: secure,
            absolute_lifetime: Duration::from_secs(DEFAULT_ABSOLUTE_SECS.cast_unsigned()),
            idle_lifetime: Duration::from_secs(DEFAULT_IDLE_SECS.cast_unsigned()),
            failure_handler: json_failures(),
            return_to_policy: same_origin_return_to(),
            permission_mapper: Arc::new(|p| p.scopes.clone()),
            login_rate_limit: None,
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
struct LoginRecord {
    state: String,
    nonce: String,
    code_verifier: String,
    return_to: String,
    #[serde(with = "fw_core::instant_serde")]
    created_at: Timestamp,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
struct SessionRecord {
    principal: Principal,
    #[serde(with = "fw_core::instant_serde")]
    auth_time: Timestamp,
    #[serde(with = "fw_core::instant_serde")]
    expires_at: Timestamp,
    #[serde(with = "fw_core::instant_serde")]
    idle_expires_at: Timestamp,
}

/// Resolved request identity (used by HTTP routes and middleware).
#[derive(Debug, Clone)]
pub struct ResolvedAuth {
    /// Authenticated framework [`Context`].
    pub context: Context,
    /// Which credential authenticated this request.
    pub source: AuthSource,
    /// Field principal when `source == AuthSource::Field`.
    pub field: Option<FieldPrincipal>,
    /// Platform principal when `source` is `Session` or `Bearer`.
    pub principal: Option<Principal>,
}

/// Complete authentication service: OIDC browser sessions, bearer tokens, and optional DPoP field workers.
pub struct AuthService {
    cfg: AuthConfig,
    platform: Arc<PlatformJwks>,
    tokens: PlatformTokens,
    store: Arc<dyn SessionStore>,
    clock: Arc<dyn Clock>,
    csrf: CsrfGuard,
    field: Option<(Arc<FieldTokens>, Arc<dyn FieldPermissionResolver>)>,
}

impl AuthService {
    /// Constructs an [`AuthService`].
    #[must_use]
    pub fn new(
        cfg: AuthConfig,
        platform: Arc<PlatformJwks>,
        store: Arc<dyn SessionStore>,
        clock: Arc<dyn Clock>,
    ) -> Self {
        let base_url = Url::parse(&cfg.public_base_url).unwrap_or_else(|_| {
            #[expect(clippy::expect_used, reason = "constant fallback URL")]
            Url::parse("https://localhost").expect("valid URL")
        });
        let csrf = CsrfGuard::sessions_guard(&base_url);
        let tokens = PlatformTokens::from_jwks(Arc::clone(&platform), Arc::clone(&clock));
        Self {
            cfg,
            platform,
            tokens,
            store,
            clock,
            csrf,
            field: None,
        }
    }

    /// Enables field-worker DPoP authentication with `tokens` and `permissions`.
    #[must_use]
    pub fn with_field_workers(
        mut self,
        tokens: Arc<FieldTokens>,
        permissions: Arc<dyn FieldPermissionResolver>,
    ) -> Self {
        self.field = Some((tokens, permissions));
        self
    }

    /// Returns the bearer token verifier.
    #[must_use]
    pub const fn platform_tokens(&self) -> &PlatformTokens {
        &self.tokens
    }

    /// Returns the field-worker DPoP verifier if enabled.
    #[must_use]
    pub fn field_tokens(&self) -> Option<&Arc<FieldTokens>> {
        self.field.as_ref().map(|(t, _)| t)
    }

    /// Registers `/auth/login`, `/auth/callback`, `/auth/session`, `/auth/logout`, and OpenAPI
    /// security schemes on `router`.
    pub fn mount(self: &Arc<Self>, router: &mut Router) {
        for scheme in auth_security_schemes(self.field.is_some()) {
            router.security_scheme(scheme);
        }

        let auth_opts = RouteOptions {
            registrant: "auth".to_owned(),
            ..RouteOptions::default()
        };

        let svc = Arc::clone(self);
        router.route(
            Method::GET,
            "/auth/login",
            Arc::new(move |req| {
                let svc = Arc::clone(&svc);
                Box::pin(async move { Ok(svc.handle_login(&req).await) })
            }),
            auth_opts.clone(),
        );

        let svc = Arc::clone(self);
        router.route(
            Method::GET,
            "/auth/callback",
            Arc::new(move |req| {
                let svc = Arc::clone(&svc);
                Box::pin(async move { Ok(svc.handle_callback(&req).await) })
            }),
            auth_opts.clone(),
        );

        router.add_operation_spec(get_auth_session_spec());
        let svc = Arc::clone(self);
        router.route(
            Method::GET,
            "/auth/session",
            Arc::new(move |req| {
                let svc = Arc::clone(&svc);
                Box::pin(async move { Ok(svc.handle_session(&req).await) })
            }),
            auth_opts.clone(),
        );

        router.add_operation_spec(logout_spec());
        let svc = Arc::clone(self);
        router.route(
            Method::POST,
            "/auth/logout",
            Arc::new(move |req| {
                let svc = Arc::clone(&svc);
                Box::pin(async move { Ok(svc.handle_logout(&req).await) })
            }),
            auth_opts,
        );
    }

    fn session_cookie_name(&self) -> &'static str {
        if self.cfg.secure_cookies {
            SESSION_COOKIE_NAME
        } else {
            "fw_session"
        }
    }

    fn login_cookie_name(&self, state: &str) -> String {
        let prefix = state.get(..8).unwrap_or(state);
        if self.cfg.secure_cookies {
            format!("__Host-fw_login_{prefix}")
        } else {
            format!("fw_login_{prefix}")
        }
    }

    fn format_set_cookie(&self, name: &str, value: &str, max_age_secs: i64) -> String {
        let secure = if self.cfg.secure_cookies {
            "; Secure"
        } else {
            ""
        };
        format!("{name}={value}; Path=/; HttpOnly{secure}; SameSite=Lax; Max-Age={max_age_secs}")
    }

    fn format_clear_cookie(&self, name: &str) -> String {
        let secure = if self.cfg.secure_cookies {
            "; Secure"
        } else {
            ""
        };
        format!("{name}=; Path=/; HttpOnly{secure}; SameSite=Lax; Max-Age=0")
    }

    fn choose_landing(&self, requested: &str) -> String {
        if let Some(chosen) = (self.cfg.return_to_policy)(requested)
            && is_same_origin_path(&chosen)
        {
            return chosen;
        }
        self.cfg.default_landing.clone()
    }

    async fn check_login_rate_limit(&self, req: &Request) -> Option<Response<Body>> {
        let (limiter, policy) = self.cfg.login_rate_limit.as_ref()?;
        let key = req
            .headers
            .get("x-forwarded-for")
            .and_then(|v| v.to_str().ok())
            .and_then(|s| s.split(',').next())
            .map(str::trim)
            .or(req.remote_addr.as_deref())
            .unwrap_or("unknown");
        match limiter.acquire_with(key, 1, *policy).await {
            Ok(Decision::Allowed { .. }) => None,
            Ok(Decision::Limited { .. }) => {
                let failure = LoginFailure {
                    status: 429,
                    code: "RATE_LIMITED".to_owned(),
                    message: "too many sign-in attempts; wait a minute and try again".to_owned(),
                    details: BTreeMap::new(),
                };
                if is_navigation(&req.method, &req.headers) {
                    Some((self.cfg.failure_handler)(&failure))
                } else {
                    Some(HttpError::new(429, failure.code, failure.message).into_response())
                }
            }
            Err(_) => None,
        }
    }

    /// Handles `GET /auth/login`.
    pub async fn handle_login(&self, req: &Request) -> Response<Body> {
        if let Some(limited) = self.check_login_rate_limit(req).await {
            return limited;
        }
        let requested = query_param(req.query.as_deref(), "returnTo").unwrap_or_default();
        let state = random_token(32);
        let nonce = random_token(32);
        let code_verifier = random_token(32);
        let code_challenge = URL_SAFE_NO_PAD.encode(Sha256::digest(code_verifier.as_bytes()));
        let return_to = self.choose_landing(&requested);

        let discovery = match self.platform.discovery().await {
            Ok(doc) => doc,
            Err(PlatformError::Unavailable(_) | PlatformError::InvalidIssuer(_)) => {
                let failure = LoginFailure {
                    status: 502,
                    code: "PLATFORM_UNAVAILABLE".to_owned(),
                    message: "the sign-in service cannot be reached; try again".to_owned(),
                    details: BTreeMap::new(),
                };
                return if is_navigation(&req.method, &req.headers) {
                    (self.cfg.failure_handler)(&failure)
                } else {
                    json_failures()(&failure)
                };
            }
        };

        let record = LoginRecord {
            state: state.clone(),
            nonce: nonce.clone(),
            code_verifier,
            return_to,
            created_at: self.clock.now(),
        };
        let Ok(bytes) = serde_json::to_vec(&record) else {
            return HttpError::internal().into_response();
        };
        let exp = self.clock.now() + SignedDuration::from_secs(LOGIN_LIFETIME_SECS);
        let handle = match self.store.create(RecordKind::Login, bytes, exp).await {
            Ok(h) => h,
            Err(_) => return HttpError::internal().into_response(),
        };

        let callback_uri = format!("{}/auth/callback", self.cfg.public_base_url);
        let query: String = form_urlencoded::Serializer::new(String::new())
            .append_pair("response_type", "code")
            .append_pair("client_id", &self.cfg.client_id)
            .append_pair("redirect_uri", &callback_uri)
            .append_pair("scope", "openid profile email")
            .append_pair("state", &state)
            .append_pair("nonce", &nonce)
            .append_pair("code_challenge", &code_challenge)
            .append_pair("code_challenge_method", "S256")
            .finish();
        let sep = if discovery.authorization_endpoint.contains('?') {
            '&'
        } else {
            '?'
        };
        let location = format!("{}{sep}{query}", discovery.authorization_endpoint);

        let mut resp = Response::new(Body::empty());
        *resp.status_mut() = StatusCode::FOUND;
        if let Ok(val) = HeaderValue::from_str(&location) {
            resp.headers_mut().insert(header::LOCATION, val);
        }
        resp.headers_mut()
            .insert(header::CACHE_CONTROL, HeaderValue::from_static("no-store"));
        let cookie = self.format_set_cookie(
            &self.login_cookie_name(&state),
            &handle,
            LOGIN_LIFETIME_SECS,
        );
        if let Ok(val) = HeaderValue::from_str(&cookie) {
            resp.headers_mut().append(header::SET_COOKIE, val);
        }
        resp
    }

    /// Handles `GET /auth/callback`.
    pub async fn handle_callback(&self, req: &Request) -> Response<Body> {
        if let Some(limited) = self.check_login_rate_limit(req).await {
            return limited;
        }
        let state = query_param(req.query.as_deref(), "state").unwrap_or_default();
        if !state_regex().is_match(&state) {
            return self.fail_callback(
                None,
                400,
                "INVALID_CALLBACK",
                "the sign-in answer is incomplete",
                BTreeMap::new(),
            );
        }
        let binding = self.login_cookie_name(&state);
        let Some(handle) = read_cookie(&req.headers, &binding) else {
            return self.fail_callback(
                Some(&binding),
                400,
                "LOGIN_NOT_STARTED_HERE",
                "This sign-in was not started in this browser. Start the sign-in again.",
                BTreeMap::new(),
            );
        };
        let raw = match self.store.take(RecordKind::Login, &handle).await {
            Ok(Some(b)) => b,
            Ok(None) => {
                return self.fail_callback(
                    Some(&binding),
                    400,
                    "INVALID_STATE",
                    "this sign-in has expired or was already used; start again",
                    BTreeMap::new(),
                );
            }
            Err(_) => {
                let mut resp = HttpError::internal().into_response();
                self.append_clear(&mut resp, &binding);
                return resp;
            }
        };
        let Ok(login) = serde_json::from_slice::<LoginRecord>(&raw) else {
            return self.fail_callback(
                Some(&binding),
                400,
                "INVALID_STATE",
                "this sign-in has expired or was already used; start again",
                BTreeMap::new(),
            );
        };
        if !constant_time_eq(&login.state, &state) {
            return self.fail_callback(
                Some(&binding),
                400,
                "INVALID_STATE",
                "this sign-in has expired or was already used; start again",
                BTreeMap::new(),
            );
        }
        if let Some(platform_err) = query_param(req.query.as_deref(), "error") {
            let code = if error_code_regex().is_match(&platform_err) {
                platform_err
            } else {
                "invalid".to_owned()
            };
            let mut details = BTreeMap::new();
            details.insert("error".to_owned(), code);
            return self.fail_callback(
                Some(&binding),
                400,
                "LOGIN_REFUSED",
                "the sign-in was not completed",
                details,
            );
        }
        let code = query_param(req.query.as_deref(), "code").unwrap_or_default();
        if code.is_empty() || code.len() > 512 {
            return self.fail_callback(
                Some(&binding),
                400,
                "INVALID_CALLBACK",
                "the sign-in answer is incomplete",
                BTreeMap::new(),
            );
        }

        let discovery = match self.platform.discovery().await {
            Ok(d) => d,
            Err(_) => {
                return self.fail_callback(
                    Some(&binding),
                    502,
                    "PLATFORM_UNAVAILABLE",
                    "the sign-in service cannot be reached; try again",
                    BTreeMap::new(),
                );
            }
        };

        let callback_uri = format!("{}/auth/callback", self.cfg.public_base_url);
        let mut form = vec![
            ("grant_type", "authorization_code"),
            ("code", code.as_str()),
            ("redirect_uri", callback_uri.as_str()),
            ("client_id", self.cfg.client_id.as_str()),
            ("code_verifier", login.code_verifier.as_str()),
        ];
        if let Some(secret) = &self.cfg.client_secret {
            form.push(("client_secret", secret.as_str()));
        }
        let token_resp = match self
            .platform
            .http()
            .post(&discovery.token_endpoint)
            .form(&form)
            .send()
            .await
        {
            Ok(r) => r,
            Err(_) => {
                return self.fail_callback(
                    Some(&binding),
                    502,
                    "PLATFORM_UNAVAILABLE",
                    "the sign-in service cannot be reached; try again",
                    BTreeMap::new(),
                );
            }
        };
        let status = token_resp.status();
        let body: serde_json::Value = match token_resp.json().await {
            Ok(v) => v,
            Err(_) => {
                return self.fail_callback(
                    Some(&binding),
                    502,
                    "PLATFORM_UNAVAILABLE",
                    "the sign-in service cannot be reached; try again",
                    BTreeMap::new(),
                );
            }
        };
        if !status.is_success() {
            let err_code = body
                .get("error")
                .and_then(serde_json::Value::as_str)
                .filter(|s| error_code_regex().is_match(s))
                .unwrap_or("token_error")
                .to_owned();
            let mut details = BTreeMap::new();
            details.insert("error".to_owned(), err_code);
            return self.fail_callback(
                Some(&binding),
                400,
                "LOGIN_FAILED",
                "the sign-in could not be completed",
                details,
            );
        }
        let Some(id_token) = body.get("id_token").and_then(serde_json::Value::as_str) else {
            let mut details = BTreeMap::new();
            details.insert("reason".to_owned(), "malformed".to_owned());
            return self.fail_callback(
                Some(&binding),
                400,
                "INVALID_ID_TOKEN",
                "the sign-in answer could not be trusted",
                details,
            );
        };

        let checked = match verify_jwt(id_token, &self.platform).await {
            Ok(c) => c,
            Err(_) => {
                return self.fail_callback(
                    Some(&binding),
                    502,
                    "PLATFORM_UNAVAILABLE",
                    "the sign-in service cannot be reached; try again",
                    BTreeMap::new(),
                );
            }
        };
        let claims = match checked {
            CheckedJwt::Valid { claims, .. } => claims,
            CheckedJwt::Invalid(reason) => {
                let mut details = BTreeMap::new();
                details.insert("reason".to_owned(), reason.to_owned());
                return self.fail_callback(
                    Some(&binding),
                    400,
                    "INVALID_ID_TOKEN",
                    "the sign-in answer could not be trusted",
                    details,
                );
            }
        };
        if let Some(reason) = check_id_token(
            &claims,
            self.platform.issuer(),
            &self.cfg.client_id,
            &login.nonce,
            self.clock.now(),
        ) {
            let mut details = BTreeMap::new();
            details.insert("reason".to_owned(), reason.to_owned());
            return self.fail_callback(
                Some(&binding),
                400,
                "INVALID_ID_TOKEN",
                "the sign-in answer could not be trusted",
                details,
            );
        }
        let Some(principal) = principal_of(&claims, false) else {
            let mut details = BTreeMap::new();
            details.insert("reason".to_owned(), "sub".to_owned());
            return self.fail_callback(
                Some(&binding),
                400,
                "INVALID_ID_TOKEN",
                "the sign-in answer could not be trusted",
                details,
            );
        };
        let now = self.clock.now();
        let auth_time = claims
            .get("auth_time")
            .and_then(serde_json::Value::as_f64)
            .map_or(now, seconds_to_datetime);

        if let Some(prev) = read_cookie(&req.headers, self.session_cookie_name())
            && let Err(e) = self.store.delete(RecordKind::Session, &prev).await
        {
            tracing::warn!(error = %e, "failed to delete prior session during rotation");
        }
        let abs = SignedDuration::try_from(self.cfg.absolute_lifetime)
            .unwrap_or_else(|_| SignedDuration::from_secs(DEFAULT_ABSOLUTE_SECS));
        let idle = SignedDuration::try_from(self.cfg.idle_lifetime)
            .unwrap_or_else(|_| SignedDuration::from_secs(DEFAULT_IDLE_SECS));
        let sess_record = SessionRecord {
            principal,
            auth_time,
            expires_at: now + abs,
            idle_expires_at: (now + idle).min(now + abs),
        };
        let Ok(sess_bytes) = serde_json::to_vec(&sess_record) else {
            let mut resp = HttpError::internal().into_response();
            self.append_clear(&mut resp, &binding);
            return resp;
        };
        let sess_handle = match self
            .store
            .create(RecordKind::Session, sess_bytes, sess_record.expires_at)
            .await
        {
            Ok(h) => h,
            Err(_) => {
                let mut resp = HttpError::internal().into_response();
                self.append_clear(&mut resp, &binding);
                return resp;
            }
        };

        let mut resp = Response::new(Body::empty());
        *resp.status_mut() = StatusCode::FOUND;
        if let Ok(val) = HeaderValue::from_str(&login.return_to) {
            resp.headers_mut().insert(header::LOCATION, val);
        }
        resp.headers_mut()
            .insert(header::CACHE_CONTROL, HeaderValue::from_static("no-store"));
        let sess_cookie =
            self.format_set_cookie(self.session_cookie_name(), &sess_handle, abs.as_secs());
        if let Ok(val) = HeaderValue::from_str(&sess_cookie) {
            resp.headers_mut().append(header::SET_COOKIE, val);
        }
        self.append_clear(&mut resp, &binding);
        resp
    }

    fn fail_callback(
        &self,
        binding: Option<&str>,
        status: u16,
        code: &str,
        message: &str,
        details: BTreeMap<String, String>,
    ) -> Response<Body> {
        let failure = LoginFailure {
            status,
            code: code.to_owned(),
            message: message.to_owned(),
            details,
        };
        let mut resp = (self.cfg.failure_handler)(&failure);
        resp.headers_mut()
            .insert(header::CACHE_CONTROL, HeaderValue::from_static("no-store"));
        if let Some(name) = binding {
            self.append_clear(&mut resp, name);
        }
        resp
    }

    fn append_clear(&self, resp: &mut Response<Body>, cookie_name: &str) {
        let cleared = self.format_clear_cookie(cookie_name);
        if let Ok(val) = HeaderValue::from_str(&cleared) {
            resp.headers_mut().append(header::SET_COOKIE, val);
        }
    }

    /// Reads the current browser session from request cookies, if valid and unexpired.
    pub async fn current_session(&self, headers: &HeaderMap) -> Option<AuthenticatedSession> {
        let handle = read_cookie(headers, self.session_cookie_name())?;
        let raw = self.store.read(RecordKind::Session, &handle).await.ok()??;
        let rec: SessionRecord = serde_json::from_slice(&raw).ok()?;
        let now = self.clock.now();
        if now >= rec.expires_at || now >= rec.idle_expires_at {
            return None;
        }
        let client = self.resolve_client(&rec.principal, headers)?;
        let mut permissions = (self.cfg.permission_mapper)(&rec.principal);
        permissions.sort();
        permissions.dedup();
        Some(AuthenticatedSession {
            principal: rec.principal,
            client,
            permissions,
            auth_time: rec.auth_time,
            expires_at: rec.expires_at,
            idle_expires_at: rec.idle_expires_at,
        })
    }

    fn resolve_client(&self, principal: &Principal, headers: &HeaderMap) -> Option<ClientId> {
        if let Some(requested) = headers.get("x-client-id").and_then(|v| v.to_str().ok())
            && principal.may_act_for(requested)
            && let Ok(cid) = ClientId::try_from(requested)
        {
            return Some(cid);
        }
        if let Some(home) = principal.home_client_identifier()
            && let Ok(cid) = ClientId::try_from(home)
        {
            return Some(cid);
        }
        self.cfg.default_client.clone()
    }

    /// Handles `GET /auth/session` (`getAuthSession`).
    pub async fn handle_session(&self, req: &Request) -> Response<Body> {
        let payload = match self.current_session(&req.headers).await {
            None => AuthSession::Anonymous(AuthSessionAnonymous {
                authenticated: false,
                login_url: "/auth/login".to_owned(),
            }),
            Some(sess) => {
                let p = sess.principal;
                AuthSession::Authenticated(Box::new(AuthSessionAuthenticated {
                    authenticated: true,
                    principal: AuthPrincipal {
                        id: p.id,
                        kind: match p.kind {
                            PrincipalKind::Service => AuthPrincipalKind::Service,
                            PrincipalKind::User => AuthPrincipalKind::User,
                            _ => AuthPrincipalKind::User,
                        },
                        name: (!p.name.is_empty()).then_some(p.name),
                        email: (!p.email.is_empty()).then_some(p.email),
                    },
                    tier: AuthTier::parse(&p.tier),
                    client: sess.client.as_str().to_owned(),
                    clients: p.clients,
                    applications: p.applications,
                    roles: p.roles,
                    permissions: sess.permissions,
                    auth_time: sess.auth_time,
                    expires_at: sess.expires_at,
                    idle_expires_at: sess.idle_expires_at,
                    csrf: AuthCsrf::default(),
                }))
            }
        };
        let bytes = serde_json::to_vec(&payload).unwrap_or_default();
        let mut resp = Response::new(Body::from(bytes));
        resp.headers_mut().insert(
            header::CONTENT_TYPE,
            HeaderValue::from_static("application/json"),
        );
        resp.headers_mut()
            .insert(header::CACHE_CONTROL, HeaderValue::from_static("no-store"));
        resp
    }

    /// Handles `POST /auth/logout` (`logout`).
    pub async fn handle_logout(&self, req: &Request) -> Response<Body> {
        let mut clear_session = false;
        if let Some(handle) = read_cookie(&req.headers, self.session_cookie_name()) {
            if let Err(err) = self.csrf.check(
                &req.method,
                &req.raw_path,
                &req.headers,
                req.body.len(),
                false,
            ) {
                return err.into_response();
            }
            if let Err(e) = self.store.delete(RecordKind::Session, &handle).await {
                tracing::warn!(error = %e, "failed to delete session on logout");
            }
            clear_session = true;
        }
        let end_session_url = match self.platform.discovery().await {
            Ok(doc) => doc.end_session_endpoint.map(|ep| {
                if let Some(post) = &self.cfg.post_logout_url {
                    let enc = utf8_percent_encode(post, NON_ALPHANUMERIC).to_string();
                    let sep = if ep.contains('?') { '&' } else { '?' };
                    format!("{ep}{sep}post_logout_redirect_uri={enc}")
                } else {
                    ep
                }
            }),
            Err(_) => None,
        };
        let out = AuthLogout {
            logged_out: true,
            end_session_url,
        };
        let bytes = serde_json::to_vec(&out).unwrap_or_default();
        let mut resp = Response::new(Body::from(bytes));
        resp.headers_mut().insert(
            header::CONTENT_TYPE,
            HeaderValue::from_static("application/json"),
        );
        resp.headers_mut()
            .insert(header::CACHE_CONTROL, HeaderValue::from_static("no-store"));
        if clear_session {
            self.append_clear(&mut resp, self.session_cookie_name());
        }
        resp
    }

    /// Resolves authentication for an API/page request (DPoP -> Bearer -> Session).
    ///
    /// # Errors
    ///
    /// Returns an HTTP response (401, 403 `PIN_CHANGE_REQUIRED`, 503, or 302 login redirect for
    /// browser navigations) when credentials are missing, invalid, or require a fresh DPoP nonce.
    pub async fn authenticate(&self, req: &Request) -> Result<ResolvedAuth, Box<Response<Body>>> {
        if let Some(auth_hdr) = req
            .headers
            .get(header::AUTHORIZATION)
            .and_then(|v| v.to_str().ok())
        {
            if let Some(token) = strip_scheme(auth_hdr, "DPoP") {
                return self.authenticate_field(req, token).await;
            }
            if let Some(token) = strip_scheme(auth_hdr, "Bearer") {
                return self.authenticate_bearer(&req.headers, token).await;
            }
            return Err(Box::new(
                HttpError::unauthenticated("unsupported authorization scheme").into_response(),
            ));
        }

        if let Some(sess) = self.current_session(&req.headers).await {
            let mut ctx = Context::new(sess.client);
            if let Ok(pid) = PrincipalId::try_from(sess.principal.id.as_str()) {
                ctx = ctx.with_principal(pid);
            }
            ctx = ctx.with_permissions(parse_permissions(&sess.permissions));
            return Ok(ResolvedAuth {
                context: ctx,
                source: AuthSource::Session,
                field: None,
                principal: Some(sess.principal),
            });
        }

        if is_navigation(&req.method, &req.headers) {
            let target = match &req.query {
                Some(q) if !q.is_empty() => format!("{}?{q}", req.raw_path),
                _ => req.raw_path.clone(),
            };
            let encoded = utf8_percent_encode(&target, NON_ALPHANUMERIC).to_string();
            let loc = format!("/auth/login?returnTo={encoded}");
            let mut resp = Response::new(Body::empty());
            *resp.status_mut() = StatusCode::FOUND;
            if let Ok(val) = HeaderValue::from_str(&loc) {
                resp.headers_mut().insert(header::LOCATION, val);
            }
            resp.headers_mut()
                .insert(header::CACHE_CONTROL, HeaderValue::from_static("no-store"));
            return Err(Box::new(resp));
        }

        Err(Box::new(
            HttpError::unauthenticated("authentication required").into_response(),
        ))
    }

    async fn authenticate_bearer(
        &self,
        headers: &HeaderMap,
        token: &str,
    ) -> Result<ResolvedAuth, Box<Response<Body>>> {
        match self.tokens.verify(token).await {
            TokenResult::Valid(at) => {
                let Some(client) = self.resolve_client(&at.principal, headers) else {
                    return Err(Box::new(
                        HttpError::forbidden("FORBIDDEN", "no accessible client").into_response(),
                    ));
                };
                let mut ctx = Context::new(client);
                if let Ok(pid) = PrincipalId::try_from(at.principal.id.as_str()) {
                    ctx = ctx.with_principal(pid);
                }
                let perms = (self.cfg.permission_mapper)(&at.principal);
                ctx = ctx.with_permissions(parse_permissions(&perms));
                Ok(ResolvedAuth {
                    context: ctx,
                    source: AuthSource::Bearer,
                    field: None,
                    principal: Some(at.principal),
                })
            }
            TokenResult::Invalid(_) => Err(Box::new(
                HttpError::unauthenticated("invalid bearer token").into_response(),
            )),
            TokenResult::Unavailable(_) => Err(Box::new(
                HttpError::unavailable("authentication service unavailable", 5).into_response(),
            )),
        }
    }

    async fn authenticate_field(
        &self,
        req: &Request,
        token: &str,
    ) -> Result<ResolvedAuth, Box<Response<Body>>> {
        let Some((field_tokens, perm_resolver)) = &self.field else {
            return Err(Box::new(
                HttpError::unauthenticated("DPoP authentication is not enabled").into_response(),
            ));
        };
        let proof = req
            .headers
            .get("dpop")
            .and_then(|v| v.to_str().ok())
            .unwrap_or("");
        let fresh_nonce = field_tokens.nonce();
        let attach_nonce = |mut resp: Response<Body>| {
            if let Ok(val) = HeaderValue::from_str(&fresh_nonce) {
                resp.headers_mut().insert("dpop-nonce", val);
            }
            Box::new(resp)
        };
        match field_tokens
            .verify(token, proof, req.method.as_str(), &req.raw_path)
            .await
        {
            FieldResult::Valid(fp) => {
                let perms = match perm_resolver.resolve(&fp).await {
                    Ok(ps) => ps,
                    Err(_) => {
                        return Err(attach_nonce(
                            HttpError::unavailable("permissions unavailable", 5).into_response(),
                        ));
                    }
                };
                let Ok(client) = ClientId::try_from(fp.client_identifier.as_str()) else {
                    return Err(attach_nonce(
                        HttpError::unauthenticated("invalid client identifier").into_response(),
                    ));
                };
                let mut ctx = Context::new(client);
                if let Ok(pid) = PrincipalId::try_from(fp.worker_id.as_str()) {
                    ctx = ctx.with_principal(pid);
                }
                ctx = ctx.with_permissions(parse_permissions(&perms));
                Ok(ResolvedAuth {
                    context: ctx,
                    source: AuthSource::Field,
                    field: Some(*fp),
                    principal: None,
                })
            }
            FieldResult::Invalid("pcr") => Err(attach_nonce(
                HttpError::forbidden("PIN_CHANGE_REQUIRED", "worker must change PIN")
                    .into_response(),
            )),
            FieldResult::Invalid(_) => Err(attach_nonce(
                HttpError::unauthenticated("invalid DPoP credential").into_response(),
            )),
            FieldResult::NonceRequired => {
                let mut resp = HttpError::new(401, "USE_DPOP_NONCE", "fresh DPoP nonce required")
                    .into_response();
                resp.headers_mut().insert(
                    header::WWW_AUTHENTICATE,
                    HeaderValue::from_static(r#"DPoP error="use_dpop_nonce""#),
                );
                Err(attach_nonce(resp))
            }
            FieldResult::Unavailable(_) => Err(attach_nonce(
                HttpError::unavailable("authentication service unavailable", 5).into_response(),
            )),
        }
    }
}

fn parse_permissions(raw: &[String]) -> Vec<Permission> {
    raw.iter()
        .filter_map(|p| Permission::try_from(p.as_str()).ok())
        .collect()
}

fn strip_scheme<'a>(header: &'a str, scheme: &str) -> Option<&'a str> {
    let (prefix, rest) = header.split_once(' ')?;
    if prefix.eq_ignore_ascii_case(scheme) {
        Some(rest.trim())
    } else {
        None
    }
}

fn read_cookie(headers: &HeaderMap, name: &str) -> Option<String> {
    for val in headers.get_all(header::COOKIE) {
        let Ok(s) = val.to_str() else { continue };
        for pair in s.split(';') {
            let pair = pair.trim();
            if let Some((k, v)) = pair.split_once('=')
                && k.trim() == name
                && !v.trim().is_empty()
            {
                return Some(v.trim().to_owned());
            }
        }
    }
    None
}

fn query_param(query: Option<&str>, name: &str) -> Option<String> {
    let q = query?;
    for (k, v) in form_urlencoded::parse(q.as_bytes()) {
        if k == name {
            return Some(v.into_owned());
        }
    }
    None
}
