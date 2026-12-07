//! Application shell, collapsible navy sidebar, user-menu popover, branding, and collapsible
//! navigation group signal helpers (`ui-kit/components/app-shell.md`).

use std::collections::BTreeMap;

use base64::Engine as _;
use base64::engine::general_purpose::STANDARD;
use http::HeaderMap;
use serde::Deserialize;

use crate::html::{Attrs, Html, HtmlBuf, RenderCtx, check_url};
use crate::kit::common::or_default;
use crate::kit::icon::icon_named;
use crate::kit::theme::{Theme, cookie_value, theme_choices};

/// Datastar signal on `<html>` holding the desktop sidebar's collapsed state.
pub const SIDEBAR_COLLAPSED_SIGNAL: &str = "sidebarCollapsed";

/// Cookie written by the sidebar collapse button so the server can render the next page collapsed.
pub const SIDEBAR_COOKIE: &str = "fc_sidebar";

/// Datastar signal on `<html>` holding the narrow-screen sidebar's open state.
pub const SIDEBAR_MOBILE_OPEN_SIGNAL: &str = "sidebarMobileOpen";

/// `localStorage` key holding the JSON array of collapsed sidebar section keys.
pub const NAV_CLOSED_STORAGE_KEY: &str = "fc:nav-closed";

const DEFAULT_LOGO_HEIGHT: i32 = 32;

const COLLAPSE_CLICK_EXPR: &str = "$sidebarCollapsed = !$sidebarCollapsed; document.cookie = 'fc_sidebar=' + ($sidebarCollapsed ? 'collapsed' : '') + ';path=/;max-age=31536000;samesite=lax'";

const MOBILE_OPEN_EXPR: &str = "$sidebarMobileOpen = true; setTimeout(() => document.getElementById('fc-sidebar-close').focus())";
const MOBILE_CLOSE_EXPR: &str =
    "$sidebarMobileOpen = false; document.getElementById('fc-topbar-menu').focus()";
const MOBILE_ESCAPE_EXPR: &str = "evt.key === 'Escape' && $sidebarMobileOpen && !document.querySelector('dialog[open], [popover]:popover-open') && ($sidebarMobileOpen = false, document.getElementById('fc-topbar-menu').focus())";

/// Application brand logo configuration for [`app_shell`] and [`app_sidebar`]
/// (`app-shell.md`, Brand). The default value renders the FlowCatalyst bolt at 32px.
#[derive(Debug, Clone, Default, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Brand {
    /// Accessible name (`alt` on an image logo; `aria-label` on the default bolt).
    #[serde(default)]
    pub name: String,
    /// Logo image URL (`http(s)` or relative path; checked by [`check_url`]).
    #[serde(default)]
    pub logo_url: String,
    /// Raw SVG markup rendered safely as a `data:image/svg+xml;base64,...` `<img>` when `logo_url` is empty.
    #[serde(default)]
    pub logo_svg: String,
    /// Sidebar header logo height in CSS pixels (`<= 0` defaults to `32`).
    #[serde(default)]
    pub logo_height: i32,
}

impl Brand {
    const fn height(&self) -> i32 {
        if self.logo_height > 0 {
            self.logo_height
        } else {
            DEFAULT_LOGO_HEIGHT
        }
    }

    fn has_image(&self) -> bool {
        !self.logo_url.is_empty() || !self.logo_svg.is_empty()
    }

    fn image_src(&self) -> String {
        if !self.logo_url.is_empty() {
            check_url(&self.logo_url).to_owned()
        } else {
            format!(
                "data:image/svg+xml;base64,{}",
                STANDARD.encode(self.logo_svg.as_bytes())
            )
        }
    }

    fn image_alt(&self) -> &str {
        or_default(&self.name, "Logo")
    }

    fn bolt_label(&self) -> &str {
        or_default(&self.name, "FlowCatalyst")
    }

    fn sidebar_image_style(&self) -> String {
        if !self.logo_url.is_empty() {
            format!("height: auto; max-height: {}px", self.height())
        } else {
            String::new()
        }
    }

    fn topbar_class(&self) -> &'static str {
        if self.has_image() {
            "fc-topbar-logo fc-topbar-logo-image"
        } else {
            "fc-topbar-logo"
        }
    }
}

/// One sidebar navigation entry: either a link or (when `children` is non-empty) an expandable
/// `<details>` group.
#[derive(Debug, Clone, Default, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct NavItem {
    /// Visible label and tooltip (`title`).
    #[serde(default)]
    pub label: String,
    /// Link destination URL (URL-checked).
    #[serde(default)]
    pub href: String,
    /// Lucide icon name.
    #[serde(default)]
    pub icon: String,
    /// Marks the active page entry (`aria-current="page"`).
    #[serde(default)]
    pub current: bool,
    /// Starts an expandable `<details>` group open.
    #[serde(default)]
    pub open: bool,
    /// Nested child navigation items.
    #[serde(default)]
    pub children: Vec<NavItem>,
}

/// Labelled group of sidebar navigation items.
#[derive(Debug, Clone, Default, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct NavGroup {
    /// Section heading text.
    #[serde(default)]
    pub label: String,
    /// Optional slug that makes the section collapsible; empty renders a plain static label.
    #[serde(default)]
    pub key: String,
    /// Navigation entries in this group.
    #[serde(default)]
    pub items: Vec<NavItem>,
}

/// Signed-in user details displayed in the sidebar footer and user menu.
#[derive(Debug, Clone, Default, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct ShellUser {
    /// User display name.
    #[serde(default)]
    pub name: String,
    /// User email address.
    #[serde(default)]
    pub email: String,
    /// Short initials rendered inside `.fc-avatar`.
    #[serde(default)]
    pub initials: String,
}

/// Props for [`app_shell`], [`app_sidebar`], and [`user_menu`] (`app-shell.md`).
#[derive(Debug, Clone, Default, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct AppShellProps {
    /// Link target of the sidebar and topbar logo.
    #[serde(default)]
    pub logo_href: String,
    /// Sidebar navigation groups.
    #[serde(default)]
    pub nav: Vec<NavGroup>,
    /// Signed-in user details.
    #[serde(default)]
    pub user: ShellUser,
    /// Application version shown in the user menu footer.
    #[serde(default)]
    pub version: String,
    /// Link target for the Profile menu item.
    #[serde(default)]
    pub profile_href: String,
    /// Link target for the Reset Password menu item (empty hides the item for IdP-managed users).
    #[serde(default)]
    pub reset_password_href: String,
    /// POST target of the Sign Out form.
    #[serde(default)]
    pub sign_out_action: String,
    /// Extra HTML attributes spread onto the Sign Out `<form>`.
    #[serde(default)]
    pub sign_out_attrs: Attrs,
    /// Theme choice (`"system"`, `"light"`, `"dark"`); non-empty renders the theme picker in the user menu.
    #[serde(default)]
    pub theme: String,
    /// Optional application brand logo overriding the default FlowCatalyst bolt.
    #[serde(default)]
    pub brand: Brand,
}

/// Props type alias for [`user_menu`] (identical to [`AppShellProps`]).
pub type UserMenuProps = AppShellProps;

/// Props type alias for [`app_sidebar`] (identical to [`AppShellProps`]).
pub type AppSidebarProps = AppShellProps;

/// Returns the `<html>` attributes that wire desktop collapse and mobile drawer signals
/// (`app-shell.md`).
#[must_use]
pub fn shell_html_attrs(collapsed: bool) -> Attrs {
    Attrs::new()
        .set(
            "data-signals:sidebar-collapsed",
            if collapsed { "true" } else { "false" },
        )
        .set("data-class:fc-collapsed", "$sidebarCollapsed")
        .set("data-signals:sidebar-mobile-open", "false")
        .set("data-class:fc-mobile-open", "$sidebarMobileOpen")
}

/// Reports whether the `fc_sidebar` request cookie is set to `"collapsed"`.
#[must_use]
pub fn sidebar_collapsed_from_headers(headers: &HeaderMap) -> bool {
    cookie_value(headers, SIDEBAR_COOKIE).as_deref() == Some("collapsed")
}

/// Derives the camelCase Datastar signal name for a collapsible nav section key
/// (e.g. `"identity-access"` -> `"navClosedIdentityAccess"`).
#[must_use]
pub fn nav_signal(key: &str) -> String {
    let mut out = String::from("navClosed");
    for part in key.split(|c: char| !c.is_ascii_alphanumeric()) {
        if let Some(first) = part.as_bytes().first() {
            out.push(first.to_ascii_uppercase() as char);
            out.push_str(&part[1..]);
        }
    }
    out
}

/// Returns the DOM `id` of a collapsible nav section's items container (`fc-nav-sec-{key}`).
#[must_use]
pub fn nav_section_id(key: &str) -> String {
    format!("fc-nav-sec-{key}")
}

/// Reports whether `group` contains the current page entry (at top level or inside children).
#[must_use]
pub fn nav_group_has_current(group: &NavGroup) -> bool {
    group
        .items
        .iter()
        .any(|it| it.current || it.children.iter().any(|c| c.current))
}

/// Serializes the initial `data-signals` JSON object for all collapsible nav groups
/// (every keyed group starts open, i.e. `false`).
#[must_use]
pub fn nav_signals_json(groups: &[NavGroup]) -> String {
    let mut map = BTreeMap::new();
    for g in groups.iter().filter(|g| !g.key.is_empty()) {
        map.insert(nav_signal(&g.key), false);
    }
    serde_json::to_string(&map).unwrap_or_else(|_| "{}".to_owned())
}

fn js_string(s: &str) -> String {
    serde_json::to_string(s).unwrap_or_else(|_| "\"\"".to_owned())
}

/// Builds the `data-init` expression restoring collapsed nav sections from `localStorage`,
/// skipping any section containing the current page. Returns an empty string when nothing
/// needs restoring.
#[must_use]
pub fn nav_init_expr(groups: &[NavGroup]) -> String {
    let mut sets = String::new();
    for g in groups.iter().filter(|g| !g.key.is_empty()) {
        if nav_group_has_current(g) {
            continue;
        }
        sets.push('$');
        sets.push_str(&nav_signal(&g.key));
        sets.push_str(" = c.includes(");
        sets.push_str(&js_string(&g.key));
        sets.push_str("); ");
    }
    if sets.is_empty() {
        return String::new();
    }
    format!(
        "try {{ const c = JSON.parse(localStorage.getItem({}) || '[]'); if (Array.isArray(c)) {{ {sets}}} }} catch (e) {{}}",
        js_string(NAV_CLOSED_STORAGE_KEY)
    )
}

/// Builds the `data-on:click` expression that toggles one collapsible nav section and persists
/// the collapsed keys set in `localStorage`.
#[must_use]
pub fn nav_toggle_expr(key: &str) -> String {
    let sig = format!("${}", nav_signal(key));
    let storage_key = js_string(NAV_CLOSED_STORAGE_KEY);
    let key_js = js_string(key);
    format!(
        "{sig} = !{sig}; try {{ const c = new Set(JSON.parse(localStorage.getItem({storage_key}) || '[]')); {sig} ? c.add({key_js}) : c.delete({key_js}); localStorage.setItem({storage_key}, JSON.stringify([...c])) }} catch (e) {{}}"
    )
}

/// Builds the `data-show` expression for a collapsible nav section's items container.
#[must_use]
pub fn nav_open_expr(key: &str) -> String {
    format!("$sidebarCollapsed || !${}", nav_signal(key))
}

/// Builds the `data-show` expression for a collapsible nav section's closed chevron.
#[must_use]
pub fn nav_closed_expr(key: &str) -> String {
    format!("!$sidebarCollapsed && ${}", nav_signal(key))
}

/// Renders the full application shell: sidebar, user-menu popover, mobile backdrop, top bar,
/// and `<main class="p-[24px]">` wrapping `slot` (`app-shell.md`).
#[must_use]
pub fn app_shell(ctx: &RenderCtx, p: &AppShellProps, slot: &Html) -> Html {
    let mut b = HtmlBuf::new();
    b.push(&app_sidebar(ctx, p));
    b.push(&user_menu(ctx, p));

    b.open("div")
        .attr("class", "fc-sidebar-backdrop")
        .attr("aria-hidden", "true")
        .attr("data-on:click", MOBILE_CLOSE_EXPR)
        .attr("data-on:keydown__window", MOBILE_ESCAPE_EXPR)
        .gt()
        .close("div");

    b.open("div").attr("class", "fc-main").gt();
    b.open("header").attr("class", "fc-topbar").gt();
    b.open("button")
        .attr("type", "button")
        .attr("id", "fc-topbar-menu")
        .attr("class", "fc-topbar-menu")
        .attr("aria-label", &ctx.t("kit.appshell.open_nav"))
        .attr("aria-controls", "fc-sidebar")
        .attr("aria-expanded", "false")
        .attr(
            "data-attr:aria-expanded",
            "$sidebarMobileOpen ? 'true' : 'false'",
        )
        .attr("data-on:click", MOBILE_OPEN_EXPR)
        .gt();
    b.push(&icon_named(ctx, "menu", "size-[1.25rem]"));
    b.close("button");

    b.open("a")
        .url_attr("href", &p.logo_href)
        .attr("class", p.brand.topbar_class())
        .gt();
    write_topbar_logo(&mut b, &p.brand);
    b.close("a");
    b.close("header");

    b.open("main").attr("class", "p-[24px]").gt();
    b.push(slot);
    b.close("main");
    b.close("div");

    b.finish()
}

/// Renders `<aside id="fc-sidebar" class="fc-sidebar">` (`app-shell.md`).
#[must_use]
pub fn app_sidebar(ctx: &RenderCtx, p: &AppSidebarProps) -> Html {
    let has_collapsible = p.nav.iter().any(|g| !g.key.is_empty());
    let init_expr = nav_init_expr(&p.nav);
    let logo_style = format!("height: {}px", p.brand.height());

    let mut b = HtmlBuf::new();
    b.open("aside")
        .attr("id", "fc-sidebar")
        .attr("class", "fc-sidebar")
        .gt();

    b.open("div").attr("class", "fc-sidebar-header").gt();
    b.open("a")
        .url_attr("href", &p.logo_href)
        .attr("class", "fc-sidebar-logo")
        .attr("style", &logo_style)
        .gt();
    write_sidebar_logo(&mut b, &p.brand);
    b.close("a");

    b.open("button")
        .attr("type", "button")
        .attr("id", "fc-sidebar-close")
        .attr("class", "fc-sidebar-close")
        .attr("aria-label", &ctx.t("kit.appshell.close_nav"))
        .attr("data-on:click", MOBILE_CLOSE_EXPR)
        .gt();
    b.push(&icon_named(ctx, "x", "size-[1.25rem]"));
    b.close("button");

    b.open("button")
        .attr("type", "button")
        .attr("class", "fc-collapse-btn")
        .attr("aria-label", &ctx.t("kit.appshell.collapse"))
        .attr("aria-expanded", "true")
        .attr(
            "data-attr:aria-expanded",
            "$sidebarCollapsed ? 'false' : 'true'",
        )
        .attr("data-on:click", COLLAPSE_CLICK_EXPR)
        .gt();
    b.push(&icon_named(ctx, "chevron-left", "size-[1rem]"));
    b.close("button");
    b.close("div");

    b.open("nav")
        .attr("class", "fc-sidebar-nav")
        .attr("aria-label", &ctx.t("kit.appshell.main"));
    if has_collapsible {
        b.attr("data-signals", &nav_signals_json(&p.nav));
    }
    if !init_expr.is_empty() {
        b.attr("data-init", &init_expr);
    }
    b.gt();

    for g in &p.nav {
        b.open("div").attr("class", "fc-nav-group").gt();
        if !g.key.is_empty() {
            let sec_id = nav_section_id(&g.key);
            let sig = nav_signal(&g.key);
            b.open("button")
                .attr("type", "button")
                .attr("class", "fc-nav-group-label")
                .attr("style", "width:100%;text-align:left;cursor:pointer")
                .attr("aria-controls", &sec_id)
                .attr("aria-expanded", "true");
            if nav_group_has_current(g) {
                b.attr("aria-disabled", "true")
                    .attr("title", &ctx.t("kit.appshell.contains_current"));
            } else {
                let expanded_expr = format!("${sig} ? 'false' : 'true'");
                let toggle_expr = nav_toggle_expr(&g.key);
                b.attr("data-attr:aria-expanded", &expanded_expr)
                    .attr("data-on:click", &toggle_expr);
            }
            b.gt();
            b.text(&g.label);
            let open_chev_expr = format!("!${sig}");
            b.open("span")
                .attr("style", "float:right")
                .attr("data-show", &open_chev_expr)
                .gt();
            b.push(&icon_named(ctx, "chevron-down", "size-[11px]"));
            b.close("span");
            let closed_chev_expr = nav_closed_expr(&g.key);
            b.open("span")
                .attr("style", "float:right;display:none")
                .attr("data-show", &closed_chev_expr)
                .gt();
            b.push(&icon_named(ctx, "chevron-right", "size-[11px]"));
            b.close("span");
            b.close("button");

            let open_expr = nav_open_expr(&g.key);
            b.open("div")
                .attr("id", &sec_id)
                .attr("data-show", &open_expr)
                .gt();
            write_nav_items(ctx, &mut b, &g.items);
            b.close("div");
        } else {
            b.open("span")
                .attr("class", "fc-nav-group-label")
                .gt()
                .text(&g.label)
                .close("span");
            write_nav_items(ctx, &mut b, &g.items);
        }
        b.close("div");
    }

    b.close("nav");

    b.open("div").attr("class", "fc-sidebar-footer").gt();
    b.open("button")
        .attr("type", "button")
        .attr("class", "fc-user-trigger")
        .attr("popovertarget", "fc-user-menu")
        .attr("aria-label", &ctx.t("kit.appshell.account_menu"))
        .gt();
    b.open("span")
        .attr("class", "fc-avatar")
        .gt()
        .text(&p.user.initials)
        .close("span");
    b.open("span")
        .attr("class", "fc-user-text min-w-0 flex-1")
        .gt()
        .open("span")
        .attr("class", "fc-user-name")
        .gt()
        .text(&p.user.name)
        .close("span")
        .open("span")
        .attr("class", "fc-user-email")
        .gt()
        .text(&p.user.email)
        .close("span")
        .close("span");
    b.push(&icon_named(
        ctx,
        "chevron-up",
        "shrink-0 text-white/50 fc-user-text size-[11px]",
    ));
    b.close("button");
    b.close("div");

    b.close("aside");
    b.finish()
}

/// Renders the user-menu popover `<div id="fc-user-menu" popover class="fc-user-menu">`
/// (`app-shell.md`).
#[must_use]
pub fn user_menu(ctx: &RenderCtx, p: &UserMenuProps) -> Html {
    let mut b = HtmlBuf::new();
    b.open("div")
        .attr("id", "fc-user-menu")
        .bool_attr("popover", true)
        .attr("class", "fc-user-menu")
        .gt();

    b.open("div")
        .attr("class", "flex items-center gap-3 p-4")
        .gt();
    b.open("span")
        .attr("class", "fc-avatar fc-avatar-lg")
        .gt()
        .text(&p.user.initials)
        .close("span");
    b.open("div")
        .attr("class", "min-w-0")
        .gt()
        .open("p")
        .attr("class", "truncate text-[15px] font-semibold")
        .gt()
        .text(&p.user.name)
        .close("p")
        .open("p")
        .attr("class", "truncate text-[13px] text-muted-foreground")
        .gt()
        .text(&p.user.email)
        .close("p")
        .close("div");
    b.close("div");

    b.open("div")
        .attr("class", "border-t border-border p-2")
        .gt();
    b.open("a")
        .url_attr("href", &p.profile_href)
        .attr("class", "fc-menu-item")
        .gt();
    b.push(&icon_named(ctx, "user", "size-[1.1rem]"));
    b.text(&ctx.t("kit.appshell.profile"));
    b.close("a");
    if !p.reset_password_href.is_empty() {
        b.open("a")
            .url_attr("href", &p.reset_password_href)
            .attr("class", "fc-menu-item")
            .gt();
        b.push(&icon_named(ctx, "key-round", "size-[1.1rem]"));
        b.text(&ctx.t("kit.appshell.reset_password"));
        b.close("a");
    }
    b.close("div");

    if !p.theme.is_empty() {
        b.open("div")
            .attr("class", "border-t border-border p-2")
            .gt();
        b.push(&theme_choices(ctx, Theme::from_str_or_system(&p.theme)));
        b.close("div");
    }

    b.open("div")
        .attr("class", "border-t border-border p-2")
        .gt();
    b.open("form")
        .attr("method", "post")
        .url_attr("action", &p.sign_out_action)
        .spread_attrs(&p.sign_out_attrs)
        .gt();
    b.open("button")
        .attr("type", "submit")
        .attr("class", "fc-menu-item danger")
        .gt();
    b.push(&icon_named(ctx, "log-out", "size-[1.1rem]"));
    b.text(&ctx.t("kit.appshell.sign_out"));
    b.close("button");
    b.close("form");
    b.close("div");

    b.open("div")
        .attr(
            "class",
            "flex justify-between border-t border-border px-4 py-2.5 text-xs text-muted-foreground",
        )
        .gt()
        .open("span")
        .gt()
        .text(&ctx.t("kit.appshell.version"))
        .close("span")
        .open("span")
        .gt()
        .text(&p.version)
        .close("span")
        .close("div");

    b.close("div");
    b.finish()
}

fn write_logo_svg(b: &mut HtmlBuf, label: &str) {
    b.open("svg")
        .attr("viewBox", "0 0 24 24")
        .attr("fill", "none")
        .attr("stroke", "currentColor")
        .attr("width", "100%")
        .attr("height", "100%")
        .attr("aria-label", label)
        .gt();
    b.open("path")
        .attr("stroke-linecap", "round")
        .attr("stroke-linejoin", "round")
        .attr("stroke-width", "1.5")
        .attr("d", "M13 10V3L4 14h7v7l9-11h-7z")
        .gt()
        .close("path");
    b.close("svg");
}

fn write_sidebar_logo(b: &mut HtmlBuf, brand: &Brand) {
    if brand.has_image() {
        let style = brand.sidebar_image_style();
        b.open("img")
            .attr("src", &brand.image_src())
            .attr("alt", brand.image_alt())
            .opt_attr("style", &style)
            .gt();
    } else {
        let h = brand.height();
        let style = format!("width: {h}px; height: {h}px");
        b.open("span").attr("style", &style).gt();
        write_logo_svg(b, brand.bolt_label());
        b.close("span");
    }
}

fn write_topbar_logo(b: &mut HtmlBuf, brand: &Brand) {
    if brand.has_image() {
        b.open("img")
            .attr("src", &brand.image_src())
            .attr("alt", brand.image_alt())
            .gt();
    } else {
        write_logo_svg(b, brand.bolt_label());
    }
}

fn write_nav_items(ctx: &RenderCtx, b: &mut HtmlBuf, items: &[NavItem]) {
    for it in items {
        if !it.children.is_empty() {
            b.open("details").bool_attr("open", it.open).gt();
            b.open("summary")
                .attr("class", "fc-nav-item")
                .attr("title", &it.label)
                .gt();
            b.push(&icon_named(ctx, &it.icon, ""));
            b.open("span")
                .attr("class", "fc-nav-label")
                .gt()
                .text(&it.label)
                .close("span");
            b.push(&icon_named(ctx, "chevron-right", "fc-nav-chevron"));
            b.close("summary");

            b.open("div").attr("class", "fc-nav-children").gt();
            for c in &it.children {
                b.open("a")
                    .url_attr("href", &c.href)
                    .attr("class", "fc-nav-child");
                if c.current {
                    b.attr("aria-current", "page");
                }
                b.gt();
                b.push(&icon_named(ctx, &c.icon, ""));
                b.open("span")
                    .attr("class", "fc-nav-label")
                    .gt()
                    .text(&c.label)
                    .close("span");
                b.close("a");
            }
            b.close("div");
            b.close("details");
        } else {
            b.open("a")
                .url_attr("href", &it.href)
                .attr("class", "fc-nav-item")
                .attr("title", &it.label);
            if it.current {
                b.attr("aria-current", "page");
            }
            b.gt();
            b.push(&icon_named(ctx, &it.icon, ""));
            b.open("span")
                .attr("class", "fc-nav-label")
                .gt()
                .text(&it.label)
                .close("span");
            b.close("a");
        }
    }
}
