//! Page rendering (`Views`), Content-Security-Policy generation, flash cookies (`fw_flash`),
//! and Datastar `#fw-page` fragment morphing (`docs/contracts/server-rendered-ui.md` sections 5–10).

use std::collections::BTreeMap;
use std::sync::Arc;

use axum::body::Body;
use fw_i18n::{LocaleConfig, LocaleResolver};
use http::header::{CONTENT_TYPE, COOKIE, LOCATION, SET_COOKIE};
use http::{HeaderMap, HeaderValue, Response, StatusCode};
use thiserror::Error;

use crate::assets::Assets;
use crate::ds::{
    DatastarError, PatchOptions, SignalsOptions, format_patch_elements, format_patch_signals,
    format_redirect, is_datastar, is_local_path, sse_response,
};
use crate::html::{Html, HtmlBuf, RenderCtx, escape_html};

/// Cookie carrying a flash message key across a 303 redirect (contract section 9).
pub const FLASH_COOKIE: &str = "fw_flash";

/// Default query parameter name carrying the return URL on login redirect.
pub const DEFAULT_LOGIN_PARAM: &str = "returnTo";

const FLASH_MAX_AGE_SECS: i64 = 60;

/// Errors returned by [`Views`] configuration or rendering.
#[derive(Debug, Error)]
pub enum ViewsError {
    /// Invalid CSP script hash or image source.
    #[error("views: {0}")]
    InvalidCsp(String),
    /// Invalid or unregistered flash key.
    #[error("views: {0}")]
    InvalidFlash(String),
    /// Invalid stylesheet asset name or login path/parameter.
    #[error("views: {0}")]
    Config(String),
    /// Datastar SSE formatting or redirect error.
    #[error(transparent)]
    Datastar(#[from] DatastarError),
}

/// Visual kind of a flash message.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub enum FlashKind {
    /// Neutral informational flash.
    #[default]
    Info,
    /// Success confirmation flash.
    Success,
    /// Warning flash.
    Warn,
    /// Error flash.
    Error,
}

impl FlashKind {
    /// Wire / kit variant string.
    #[must_use]
    pub const fn as_str(self) -> &'static str {
        match self {
            Self::Info => "info",
            Self::Success => "success",
            Self::Warn => "warn",
            Self::Error => "error",
        }
    }
}

/// One registered flash message (referenced by key in `fw_flash` cookie).
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Flash {
    /// Visual severity (`info`, `success`, `warn`, `error`).
    pub kind: FlashKind,
    /// Short summary line.
    pub summary: String,
    /// Optional detail text.
    pub detail: String,
}

impl Flash {
    /// Creates a new flash message.
    #[must_use]
    pub fn new(kind: FlashKind, summary: impl Into<String>, detail: impl Into<String>) -> Self {
        Self {
            kind,
            summary: summary.into(),
            detail: detail.into(),
        }
    }
}

/// Generates the server-rendered UI Content-Security-Policy (contract section 6 rule 1).
///
/// # Errors
///
/// Returns [`ViewsError::InvalidCsp`] if any script hash is malformed.
pub fn csp(script_hashes: &[&str]) -> Result<String, ViewsError> {
    csp_with_image_sources(script_hashes, &[])
}

/// Generates the server-rendered UI Content-Security-Policy with optional extra HTTPS image
/// origins (contract section 6 rule 1, amended 2026-11-12).
///
/// # Errors
///
/// Returns [`ViewsError::InvalidCsp`] if any script hash or image source is invalid.
pub fn csp_with_image_sources(
    script_hashes: &[&str],
    image_sources: &[&str],
) -> Result<String, ViewsError> {
    let mut script = String::from("script-src 'self' 'unsafe-eval'");
    for hash in script_hashes {
        if !is_valid_script_hash(hash) {
            return Err(ViewsError::InvalidCsp(
                "a script hash must be sha256-, sha384- or sha512- followed by base64, without quotes"
                    .to_owned(),
            ));
        }
        script.push_str(" '");
        script.push_str(hash);
        script.push('\'');
    }

    let mut img = String::from("img-src 'self' data:");
    let mut seen: Vec<String> = Vec::new();
    for raw in image_sources {
        let norm = validate_image_source(raw)?;
        if !seen.contains(&norm) {
            img.push(' ');
            img.push_str(&norm);
            seen.push(norm);
        }
    }

    Ok(format!(
        "default-src 'self'; {script}; style-src 'self'; style-src-attr 'unsafe-inline'; {img}; \
         font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; \
         form-action 'self'; object-src 'none'"
    ))
}

fn is_valid_script_hash(h: &str) -> bool {
    let Some(rest) = h
        .strip_prefix("sha256-")
        .or_else(|| h.strip_prefix("sha384-"))
        .or_else(|| h.strip_prefix("sha512-"))
    else {
        return false;
    };
    let trimmed = rest.trim_end_matches('=');
    let pad = rest.len() - trimmed.len();
    pad <= 2
        && !trimmed.is_empty()
        && trimmed
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || matches!(b, b'+' | b'/'))
}

fn validate_image_source(raw: &str) -> Result<String, ViewsError> {
    let lower: String = raw
        .chars()
        .map(|c| {
            if c.is_ascii_uppercase() {
                c.to_ascii_lowercase()
            } else {
                c
            }
        })
        .collect();
    let Some(rest) = lower.strip_prefix("https://") else {
        return Err(ViewsError::InvalidCsp(format!(
            "image source {raw:?} must be an https origin (https://host or https://host:port)"
        )));
    };
    let (host_part, port_part) = match rest.rsplit_once(':') {
        Some((h, p)) => (h, Some(p)),
        None => (rest, None),
    };
    if let Some(p) = port_part
        && (p.is_empty()
            || p.starts_with('0')
            || p.len() > 5
            || !p.bytes().all(|b| b.is_ascii_digit())
            || p.parse::<u32>().ok().is_none_or(|n| n == 0 || n > 65535))
    {
        return Err(ViewsError::InvalidCsp(format!(
            "image source {raw:?} has invalid port"
        )));
    }
    let host = host_part.strip_prefix("*.").unwrap_or(host_part);
    let valid_host = !host.is_empty()
        && host.split('.').all(|label| {
            !label.is_empty()
                && label
                    .bytes()
                    .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-')
        });
    if !valid_host {
        return Err(ViewsError::InvalidCsp(format!(
            "image source {raw:?} must be an https origin, optionally with one leading wildcard label"
        )));
    }
    Ok(lower)
}

/// Validates a flash cookie key (`[a-z0-9-]{1,64}`).
#[must_use]
pub fn is_valid_flash_key(key: &str) -> bool {
    !key.is_empty()
        && key.len() <= 64
        && key
            .bytes()
            .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-')
}

/// Builder for collecting Datastar SSE patches in a single handler response.
#[derive(Debug, Default)]
pub struct Patches {
    frames: String,
}

impl Patches {
    /// Creates an empty patch collector.
    #[must_use]
    pub const fn new() -> Self {
        Self {
            frames: String::new(),
        }
    }

    /// Appends a `datastar-patch-elements` morph patch with custom options.
    ///
    /// # Errors
    ///
    /// Returns [`DatastarError`] if patch options or markup are invalid.
    pub fn patch(&mut self, html: &Html, opts: &PatchOptions) -> Result<&mut Self, DatastarError> {
        let frame = format_patch_elements(html.as_str(), opts)?;
        self.frames.push_str(&frame);
        Ok(self)
    }

    /// Morphs an element by id (`mode: outer`).
    ///
    /// # Errors
    ///
    /// Returns [`DatastarError`] if `html` is blank.
    pub fn outer(&mut self, html: &Html) -> Result<&mut Self, DatastarError> {
        self.patch(html, &PatchOptions::default())
    }

    /// Replaces children of `selector` (`mode: inner`).
    ///
    /// # Errors
    ///
    /// Returns [`DatastarError`] if `selector` or `html` is invalid.
    pub fn inner(&mut self, selector: &str, html: &Html) -> Result<&mut Self, DatastarError> {
        self.patch(html, &PatchOptions::inner(selector))
    }

    /// Appends `html` inside `selector` (`mode: append`).
    ///
    /// # Errors
    ///
    /// Returns [`DatastarError`] if `selector` or `html` is invalid.
    pub fn append(&mut self, selector: &str, html: &Html) -> Result<&mut Self, DatastarError> {
        self.patch(html, &PatchOptions::append(selector))
    }

    /// Replaces `selector` without morphing (`mode: replace`).
    ///
    /// # Errors
    ///
    /// Returns [`DatastarError`] if `selector` or `html` is invalid.
    pub fn replace(&mut self, selector: &str, html: &Html) -> Result<&mut Self, DatastarError> {
        self.patch(html, &PatchOptions::replace(selector))
    }

    /// Removes elements matching `selector`.
    ///
    /// # Errors
    ///
    /// Returns [`DatastarError`] if `selector` is invalid.
    pub fn remove(&mut self, selector: &str) -> Result<&mut Self, DatastarError> {
        let frame = format_patch_elements("", &PatchOptions::remove(selector))?;
        self.frames.push_str(&frame);
        Ok(self)
    }

    /// Patches Datastar client signals.
    ///
    /// # Errors
    ///
    /// Returns [`DatastarError`] if signal encoding fails.
    pub fn signals(
        &mut self,
        signals: &serde_json::Value,
        opts: &SignalsOptions,
    ) -> Result<&mut Self, DatastarError> {
        let frame = format_patch_signals(signals, opts)?;
        self.frames.push_str(&frame);
        Ok(self)
    }

    /// Appends a Datastar client redirect to a validated local `path`.
    ///
    /// # Errors
    ///
    /// Returns [`DatastarError::UnsafeRedirect`] if `path` is not local.
    pub fn redirect(&mut self, path: &str) -> Result<&mut Self, DatastarError> {
        let frame = format_redirect(path)?;
        self.frames.push_str(&frame);
        Ok(self)
    }

    /// Appends a flash message into `#fw-flash-stack`.
    ///
    /// # Errors
    ///
    /// Returns [`DatastarError`] if formatting fails.
    pub fn flash(&mut self, flash: &Flash) -> Result<&mut Self, DatastarError> {
        let html = render_flash_item(flash);
        self.append("#fw-flash-stack", &html)
    }

    /// Consumes collected patches and returns the buffered SSE frames.
    #[must_use]
    pub fn into_string(self) -> String {
        self.frames
    }
}

/// Configuration for [`Views`].
pub struct ViewsConfig {
    /// Suffix appended to every page title (e.g. `" - Orders"`).
    pub title_suffix: String,
    /// Additional CSS asset names linked after `kit.css`.
    pub stylesheets: Vec<String>,
    /// Optional login path for 401 session-expired redirects.
    pub login_path: Option<String>,
    /// Query parameter carrying the return URL (defaults to `"returnTo"`).
    pub login_param: String,
    /// Optional CSP inline script hashes (`sha256-...`).
    pub script_hashes: Vec<String>,
    /// Optional extra HTTPS image origins for CSP `img-src`.
    pub image_sources: Vec<String>,
    /// Registered flash messages keyed by `[a-z0-9-]{1,64}`.
    pub flashes: BTreeMap<String, Flash>,
    /// Allow non-`Secure` flash cookies on plain HTTP (local/test only).
    pub plain_http_cookies: bool,
    /// Optional locale resolution configuration.
    pub locales: Option<LocaleConfig>,
}

impl Default for ViewsConfig {
    fn default() -> Self {
        Self {
            title_suffix: String::new(),
            stylesheets: Vec::new(),
            login_path: None,
            login_param: DEFAULT_LOGIN_PARAM.to_owned(),
            script_hashes: Vec::new(),
            image_sources: Vec::new(),
            flashes: BTreeMap::new(),
            plain_http_cookies: false,
            locales: None,
        }
    }
}

/// Page renderer answering browser navigations with full HTML5 documents (with CSP & flash stack)
/// and Datastar requests with `#fw-page` morph patches.
pub struct Views {
    assets: Arc<Assets>,
    title_suffix: String,
    stylesheets: Vec<String>,
    csp: String,
    flashes: BTreeMap<String, Flash>,
    plain_http_cookies: bool,
    locales: Option<LocaleResolver>,
}

impl Views {
    /// Builds a [`Views`] renderer validating CSP, stylesheets, flashes, and login config.
    ///
    /// # Errors
    ///
    /// Returns [`ViewsError`] on invalid configuration.
    pub fn new(assets: Arc<Assets>, cfg: ViewsConfig) -> Result<Self, ViewsError> {
        let hashes: Vec<&str> = cfg.script_hashes.iter().map(String::as_str).collect();
        let imgs: Vec<&str> = cfg.image_sources.iter().map(String::as_str).collect();
        let csp = csp_with_image_sources(&hashes, &imgs)?;

        for key in cfg.flashes.keys() {
            if !is_valid_flash_key(key) {
                return Err(ViewsError::InvalidFlash(format!(
                    "flash key {key:?} must match [a-z0-9-]{{1,64}}"
                )));
            }
        }

        let mut sheets = vec!["kit.css".to_owned()];
        for s in cfg.stylesheets {
            if !s.ends_with(".css") || assets.url(&s).is_none() {
                return Err(ViewsError::Config(format!(
                    "stylesheet {s:?} is not a registered CSS asset"
                )));
            }
            if !sheets.contains(&s) {
                sheets.push(s);
            }
        }

        if let Some(lp) = &cfg.login_path
            && !is_local_path(lp)
        {
            return Err(ViewsError::Config(format!(
                "login path {lp:?} must be a local path"
            )));
        }

        let locales = cfg.locales.map(LocaleResolver::new);

        Ok(Self {
            assets,
            title_suffix: cfg.title_suffix,
            stylesheets: sheets,
            csp,
            flashes: cfg.flashes,
            plain_http_cookies: cfg.plain_http_cookies,
            locales,
        })
    }

    /// Returns the computed Content-Security-Policy header value.
    #[must_use]
    pub fn csp_header(&self) -> &str {
        &self.csp
    }

    /// Returns the underlying static assets.
    #[must_use]
    pub fn assets(&self) -> &Assets {
        &self.assets
    }

    /// Resolves a [`RenderCtx`] for a request's headers and optional user/tenant locale hints.
    #[must_use]
    pub fn render_ctx(
        &self,
        headers: &HeaderMap,
        user_locale: Option<&str>,
        tenant_locale: Option<&str>,
    ) -> RenderCtx {
        let loc = match &self.locales {
            Some(r) => r.resolve_localizer(user_locale, tenant_locale, headers),
            None => fw_i18n::Localizer::default(),
        };
        RenderCtx::with_localizer(loc).with_sprite_url(self.assets.sprite_url())
    }

    /// Formats a `Set-Cookie` header value for a registered flash key.
    ///
    /// # Errors
    ///
    /// Returns [`ViewsError::InvalidFlash`] if the key is malformed or unregistered.
    pub fn flash_cookie_header(&self, key: &str, is_https: bool) -> Result<String, ViewsError> {
        if !is_valid_flash_key(key) {
            return Err(ViewsError::InvalidFlash(
                "flash key must match [a-z0-9-]{1,64}".to_owned(),
            ));
        }
        if !self.flashes.contains_key(key) {
            return Err(ViewsError::InvalidFlash(format!(
                "flash key {key:?} is not registered"
            )));
        }
        Ok(format_flash_cookie(
            key,
            FLASH_MAX_AGE_SECS,
            !self.plain_http_cookies || is_https,
        ))
    }

    /// Renders a page response:
    /// - For Datastar requests (`Datastar-Request: true`), answers with 200 `text/event-stream`
    ///   morphing `#fw-page`.
    /// - For browser navigations, answers with 200 `text/html; charset=utf-8`, CSP header,
    ///   full HTML5 document, and consumes any `fw_flash` cookie.
    ///
    /// # Errors
    ///
    /// Returns [`ViewsError`] on SSE formatting errors.
    pub fn page(
        &self,
        headers: &HeaderMap,
        title: &str,
        body: &Html,
        ctx: &RenderCtx,
    ) -> Result<Response<Body>, ViewsError> {
        let wrapped = format!("<div id=\"fw-page\">{}</div>", body.as_str());
        if is_datastar(headers) {
            let mut patches = Patches::new();
            patches.outer(&Html::raw(wrapped))?;
            return Ok(sse_response(patches.into_string())
                .unwrap_or_else(|_| Response::new(Body::empty())));
        }

        let (flashes, had_cookie) = self.take_flash(headers, ctx);
        let full_title = format!("{title}{}", self.title_suffix);
        let doc = self.render_document(&full_title, &wrapped, &flashes, ctx);

        let mut builder = Response::builder()
            .status(StatusCode::OK)
            .header(
                CONTENT_TYPE,
                HeaderValue::from_static("text/html; charset=utf-8"),
            )
            .header("Content-Security-Policy", &self.csp)
            .header("X-Content-Type-Options", "nosniff")
            .header("Referrer-Policy", "strict-origin-when-cross-origin");
        if had_cookie {
            builder = builder.header(
                SET_COOKIE,
                format_flash_cookie("", 0, !self.plain_http_cookies),
            );
        }
        Ok(builder
            .body(Body::from(doc.into_string()))
            .unwrap_or_else(|_| Response::new(Body::empty())))
    }

    /// Answers a successful form POST: 303 See Other to a local `path` (or a Datastar redirect
    /// stream when `Datastar-Request: true`), optionally setting a registered flash key.
    ///
    /// # Errors
    ///
    /// Returns [`ViewsError`] if `path` is not local or `flash_key` is invalid/unregistered.
    pub fn see_other(
        &self,
        headers: &HeaderMap,
        path: &str,
        flash_key: Option<&str>,
        is_https: bool,
    ) -> Result<Response<Body>, ViewsError> {
        if !is_local_path(path) {
            return Err(ViewsError::Datastar(DatastarError::UnsafeRedirect));
        }
        let cookie = match flash_key {
            Some(k) if !k.is_empty() => Some(self.flash_cookie_header(k, is_https)?),
            _ => None,
        };
        if is_datastar(headers) {
            let mut patches = Patches::new();
            patches.redirect(path)?;
            let mut resp = sse_response(patches.into_string())
                .unwrap_or_else(|_| Response::new(Body::empty()));
            if let Some(c) = cookie
                && let Ok(val) = HeaderValue::from_str(&c)
            {
                resp.headers_mut().append(SET_COOKIE, val);
            }
            return Ok(resp);
        }
        let mut builder = Response::builder()
            .status(StatusCode::SEE_OTHER)
            .header(LOCATION, path);
        if let Some(c) = cookie {
            builder = builder.header(SET_COOKIE, c);
        }
        Ok(builder
            .body(Body::empty())
            .unwrap_or_else(|_| Response::new(Body::empty())))
    }

    /// Renders a Datastar SSE response from a closure populating [`Patches`].
    ///
    /// # Errors
    ///
    /// Returns [`ViewsError`] if any patch fails.
    pub fn stream(
        &self,
        build: impl FnOnce(&mut Patches) -> Result<(), DatastarError>,
    ) -> Result<Response<Body>, ViewsError> {
        let mut patches = Patches::new();
        build(&mut patches)?;
        Ok(sse_response(patches.into_string()).unwrap_or_else(|_| Response::new(Body::empty())))
    }

    fn take_flash(&self, headers: &HeaderMap, ctx: &RenderCtx) -> (Vec<Flash>, bool) {
        let Some(raw) = headers.get(COOKIE).and_then(|v| v.to_str().ok()) else {
            return (Vec::new(), false);
        };
        for pair in raw.split(';') {
            if let Some((k, v)) = pair.trim().split_once('=')
                && k.trim() == FLASH_COOKIE
            {
                let key = v.trim();
                if is_valid_flash_key(key)
                    && let Some(flash) = self.flashes.get(key)
                {
                    let mut localized = flash.clone();
                    let sum_key = format!("flash.{key}");
                    if ctx.has(&sum_key) {
                        localized.summary = ctx.t(&sum_key);
                    }
                    let det_key = format!("flash.{key}.detail");
                    if ctx.has(&det_key) {
                        localized.detail = ctx.t(&det_key);
                    }
                    return (vec![localized], true);
                }
                return (Vec::new(), true);
            }
        }
        (Vec::new(), false)
    }

    fn render_document(
        &self,
        title: &str,
        page_html: &str,
        flashes: &[Flash],
        ctx: &RenderCtx,
    ) -> Html {
        let mut b = HtmlBuf::with_capacity(page_html.len() + 512);
        b.raw("<!doctype html><html");
        b.attr("lang", ctx.locale());
        b.raw("><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width, initial-scale=1\"><title>");
        b.text(title);
        b.raw("</title>");
        for sheet in &self.stylesheets {
            if let Some(url) = self.assets.url(sheet) {
                b.raw("<link rel=\"stylesheet\"");
                b.attr("href", &url);
                b.raw(">");
            }
        }
        if let Some(ds_url) = self.assets.url("datastar.js") {
            b.raw("<script type=\"module\"");
            b.attr("src", &ds_url);
            b.raw("></script>");
        }
        b.raw("</head><body class=\"min-h-screen bg-background text-foreground antialiased\">");
        b.raw("<div id=\"fw-flash-stack\" class=\"fixed top-4 right-4 z-50 flex flex-col gap-2\" aria-live=\"polite\">");
        for f in flashes {
            b.push(&render_flash_item(f));
        }
        b.raw("</div>");
        b.raw("<main>");
        b.raw(page_html);
        b.raw("</main></body></html>");
        b.finish()
    }
}

fn format_flash_cookie(value: &str, max_age: i64, secure: bool) -> String {
    let base = format!("{FLASH_COOKIE}={value}; Path=/; Max-Age={max_age}; HttpOnly; SameSite=Lax");
    if secure {
        format!("{base}; Secure")
    } else {
        base
    }
}

fn render_flash_item(flash: &Flash) -> Html {
    let mut b = HtmlBuf::new();
    b.open("div")
        .attr("role", "status")
        .attr("data-flash-kind", flash.kind.as_str())
        .attr(
            "class",
            "rounded-md border px-4 py-3 text-sm shadow-sm bg-card text-card-foreground",
        )
        .gt();
    b.raw("<p class=\"font-medium\">");
    b.text(&flash.summary);
    b.raw("</p>");
    if !flash.detail.is_empty() {
        b.raw("<p class=\"mt-1 text-xs text-muted-foreground\">");
        b.raw(&escape_html(&flash.detail));
        b.raw("</p>");
    }
    b.close("div");
    b.finish()
}
