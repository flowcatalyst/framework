//! Server-rendered UI kit, Datastar 1.0 SSE adapter, GFM Markdown sanitization, CSP,
//! flash cookies, embedded assets, HTML5 fragment normalizer, and `PushLive` bridge
//! (`docs/contracts/server-rendered-ui.md`).

pub mod assets;
pub mod ds;
pub mod html;
pub mod htmlnorm;
pub mod kit;
#[cfg(feature = "push")]
pub mod live;
pub mod md;
pub mod views;

pub use assets::Assets;
pub use ds::{
    DEFAULT_RETRY, DatastarError, MAX_SIGNAL_BYTES, PatchMode, PatchNamespace, PatchOptions,
    REQUEST_HEADER, SignalsOptions, format_patch_elements, format_patch_signals, format_redirect,
    is_datastar, is_local_path, read_signals, sse_response,
};
pub use html::{
    AttrValue, Attrs, BLOCKED_URL, CLOSE_DIALOG, DEFAULT_SPRITE_URL, Html, HtmlBuf, LIGHT_DISMISS,
    RenderCtx, SUBMIT_CONFIRM, SUBMIT_FORM, check_url, cx, escape_html, jsq, one_of, open_confirm,
    open_modal, pick, show_modal, signal_attr, valid_id, valid_record_id, validate_id,
    validate_path, validate_signal,
};
pub use htmlnorm::{diff, normalize};
#[cfg(feature = "push")]
pub use live::{DEFAULT_LIVE_DEBOUNCE, DEFAULT_LIVE_FALLBACK_POLL, LiveOptions, live_stream};
pub use md::render_markdown;
pub use views::{
    DEFAULT_LOGIN_PARAM, FLASH_COOKIE, Flash, FlashKind, Patches, Views, ViewsConfig, ViewsError,
    csp, csp_with_image_sources, is_valid_flash_key,
};
