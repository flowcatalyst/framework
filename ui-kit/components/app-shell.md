# App shell (hand-built navy sidebar + user menu)

**Source:** hand-built (`app/shell.rs`, `.fc-sidebar*` in `styles.css`)  
**Mechanism:** (b) Datastar signals (`sidebarCollapsed` on `<html>`, `navOpen` on `<nav>`) + native `popover`; the state a page loads in is rendered by the server from three cookies  

## Purpose

FlowCatalyst's actual app chrome: a fixed navy sidebar (logo, collapse button, a navigation of pages and sections of pages, account button) with a user-menu popover, and a main region.

## Structure

```html
<html lang="en" data-signals:sidebar-collapsed="{server: true|false from the fc_sidebar cookie}" data-class:fc-collapsed="$sidebarCollapsed" {server: class="fc-collapsed" when collapsed}>
...
<aside class="fc-sidebar">
  <div class="fc-sidebar-header">
    <a href="#" class="fc-sidebar-logo" style="height: 32px">
      <span style="width: 32px; height: 32px"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" width="100%" height="100%" aria-label="FlowCatalyst"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M13 10V3L4 14h7v7l9-11h-7z"/></svg></span>
    </a>
    <button type="button" class="fc-collapse-btn" aria-label="Collapse sidebar" aria-expanded="true"
            data-attr:aria-expanded="$sidebarCollapsed ? 'false' : 'true'"
            data-on:click="$sidebarCollapsed = !$sidebarCollapsed; document.cookie = 'fc_sidebar=' + ($sidebarCollapsed ? 'collapsed' : '') + ';path=/;max-age=31536000;samesite=lax'">
      <svg width="1em" height="1em" class="size-[1rem]" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-chevron-left"/></svg>
    </button>
  </div>
  <nav class="fc-sidebar-nav" aria-label="Main" data-signals='{"navOpen":"authorization"}'
       data-init="{scroll: see Scroll}" data-on:click="{save the scroll offset}" data-on:scroll__debounce.100ms="{save the scroll offset}">
    <!-- a group without a label: pages at the top level -->
    <a href="#" class="fc-nav-item" title="Dashboard" aria-current="page"><svg width="1em" height="1em" class="fc-nav-icon" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-layout-dashboard"/></svg><span class="fc-nav-label">Dashboard</span></a>
    <a href="#" class="fc-nav-item" title="Event types"><svg width="1em" height="1em" class="fc-nav-icon" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-workflow"/></svg><span class="fc-nav-label">Event types</span></a>
    <!-- a group with a label: a section (open here) -->
    <div class="fc-nav-section">
      <button type="button" id="fc-nav-btn-authorization" class="fc-nav-section-btn" aria-controls="fc-nav-sec-authorization" aria-expanded="true"
              data-attr:aria-expanded="$navOpen === &quot;authorization&quot; ? 'true' : 'false'"
              data-on:click="$navOpen = $navOpen === &quot;authorization&quot; ? '' : &quot;authorization&quot;; document.cookie = 'fc_nav=' + ($navOpen || '-') + ';path=/;max-age=31536000;samesite=lax'">
        <svg width="1em" height="1em" class="fc-nav-icon" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-shield-check"/></svg><span class="fc-nav-label">Authorization</span>
        <svg width="1em" height="1em" class="fc-nav-chevron fc-nav-chevron-open" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-chevron-down"/></svg>
        <svg width="1em" height="1em" class="fc-nav-chevron fc-nav-chevron-closed" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-chevron-right"/></svg>
      </button>
      <button type="button" class="fc-nav-rail-btn" popovertarget="fc-nav-fly-authorization" title="Authorization"><svg width="1em" height="1em" class="fc-nav-icon" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-shield-check"/></svg><span class="fc-nav-label">Authorization</span></button>
      <div id="fc-nav-sec-authorization" class="fc-nav-section-items" role="group" aria-labelledby="fc-nav-btn-authorization" data-show="$navOpen === &quot;authorization&quot;">
        <a href="#" class="fc-nav-item" title="Roles"><svg width="1em" height="1em" class="fc-nav-icon" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-key-round"/></svg><span class="fc-nav-label">Roles</span></a>
        <a href="#" class="fc-nav-item" title="Users"><svg width="1em" height="1em" class="fc-nav-icon" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-users"/></svg><span class="fc-nav-label">Users</span></a>
      </div>
    </div>
    <!-- a closed section: aria-expanded="false" and style="display: none" are in the HTML -->
    <div class="fc-nav-section">
      <button type="button" id="fc-nav-btn-settings" class="fc-nav-section-btn" aria-controls="fc-nav-sec-settings" aria-expanded="false" ...>...</button>
      <button type="button" class="fc-nav-rail-btn" popovertarget="fc-nav-fly-settings" title="Settings">...</button>
      <div id="fc-nav-sec-settings" class="fc-nav-section-items" role="group" aria-labelledby="fc-nav-btn-settings" data-show="$navOpen === &quot;settings&quot;" style="display: none">
        <a href="#" class="fc-nav-item" title="General">...</a>
      </div>
    </div>
  </nav>
  <div class="fc-sidebar-footer">
    <button type="button" class="fc-user-trigger" popovertarget="fc-user-menu" aria-label="Account menu">
      <span class="fc-avatar">AL</span>
      <span class="fc-user-text min-w-0 flex-1"><span class="fc-user-name">Ada Lovelace</span><span class="fc-user-email">ada@example.com</span></span>
      <svg width="1em" height="1em" class="shrink-0 text-white/50 fc-user-text size-[11px]" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-chevron-up"/></svg>
    </button>
  </div>
</aside>
<!-- one fly-out per section, for the collapsed sidebar -->
<div id="fc-nav-fly-authorization" popover class="fc-nav-flyout" role="group" aria-label="Authorization" data-on:beforetoggle="{place it: see Collapsed}" data-on:toggle="{keep it in the window}">
  <div class="fc-nav-flyout-head" aria-hidden="true"><svg width="1em" height="1em" class="fc-nav-icon" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-shield-check"/></svg><span class="fc-nav-label">Authorization</span></div>
  <a href="#" class="fc-nav-flyout-item" title="Roles"><svg width="1em" height="1em" class="fc-nav-icon" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-key-round"/></svg><span class="fc-nav-label">Roles</span></a>
  <a href="#" class="fc-nav-flyout-item" title="Users">...</a>
</div>
<div id="fc-nav-fly-settings" popover class="fc-nav-flyout" role="group" aria-label="Settings" ...>...</div>
<div id="fc-user-menu" popover class="fc-user-menu">
  <div class="flex items-center gap-3 p-4">
    <span class="fc-avatar fc-avatar-lg">AL</span>
    <div class="min-w-0"><p class="truncate text-[15px] font-semibold">Ada Lovelace</p><p class="truncate text-[13px] text-muted-foreground">ada@example.com</p></div>
  </div>
  <div class="border-t border-border p-2"><a href="#" class="fc-menu-item"><svg width="1em" height="1em" class="size-[1.1rem]" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-user"/></svg> Profile</a><a href="#" class="fc-menu-item"><svg width="1em" height="1em" class="size-[1.1rem]" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-key-round"/></svg> Reset Password</a></div>
  <div class="border-t border-border p-2"><form method="post" action="#" data-on:submit="void 0"><button type="submit" class="fc-menu-item danger"><svg width="1em" height="1em" class="size-[1.1rem]" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-log-out"/></svg> Sign Out</button></form></div>
  <div class="flex justify-between border-t border-border px-4 py-2.5 text-xs text-muted-foreground"><span>Version</span><span>1.0.0</span></div>
</div>
<div class="fc-main">
  <main class="p-[24px]">
    <div role="status" class="fc-banner fc-banner-success mb-4">Saved.</div>
    <header class="fc-page-header"><div><h1 class="fc-page-title">Dashboard</h1><p class="fc-page-subtitle">App shell with the collapsible navy sidebar</p></div><div class="flex items-center gap-2"></div></header>
    <div class="fc-card">Collapse state is the <code>fc-collapsed</code> class on &lt;html&gt;, rendered by the server and driven by the <code>sidebarCollapsed</code> signal.</div>
  </main>
</div>
```

## Parts

| Part | Element | Classes / attributes | Role |
|---|---|---|---|
| Sidebar | `<aside class="fc-sidebar">` | `.fc-sidebar` (fixed, 260px, navy gradient) | 72px when `html.fc-collapsed` |
| Header | `.fc-sidebar-header` | - | Logo link `.fc-sidebar-logo` + `.fc-collapse-btn` |
| Collapse button | `<button class="fc-collapse-btn">` | - | `data-on:click="$sidebarCollapsed = !$sidebarCollapsed; document.cookie = ..."` |
| Nav | `<nav class="fc-sidebar-nav" aria-label="Main">` | scrolls on its own; `data-signals` (`navOpen`) only when there is a section | Pages and sections, in the order of `nav` |
| Page | `<a class="fc-nav-item" title>` | - | `aria-current="page"` = current; icon `.fc-nav-icon` + `.fc-nav-label` |
| Section | `<div class="fc-nav-section">` | `fc-nav-section-current` when it holds the current page | A group of `nav` that has a label |
| Section button | `<button id="fc-nav-btn-{key}" class="fc-nav-section-btn" aria-controls="fc-nav-sec-{key}" aria-expanded>` | shown on the full sidebar | Opens and closes the section's pages; icon, label, and the two chevrons (CSS shows the one for its state) |
| Rail button | `<button class="fc-nav-rail-btn" popovertarget="fc-nav-fly-{key}" title>` | shown on the collapsed sidebar only | The section as one icon; opens its fly-out |
| Section pages | `<div id="fc-nav-sec-{key}" class="fc-nav-section-items" role="group" aria-labelledby="fc-nav-btn-{key}" data-show>` | `style="display: none"` rendered when closed | `.fc-nav-item` rows, indented by the icon column |
| Fly-out | `<div id="fc-nav-fly-{key}" popover class="fc-nav-flyout" role="group" aria-label="{label}">` after the sidebar | fixed, 232px, the sidebar's colours | Heading `.fc-nav-flyout-head` (`aria-hidden`) + pages `.fc-nav-flyout-item` |
| Footer / account | `.fc-sidebar-footer` > `<button class="fc-user-trigger" popovertarget="fc-user-menu">` | - | Opens the user menu |
| User menu | `<div id="fc-user-menu" popover class="fc-user-menu">` | - | Native popover: light dismiss and Escape are built in; items `.fc-menu-item` (`.danger` for Sign Out) |
| Main | `<div class="fc-main"><main class="p-[24px]">` | - | Shifts with `margin-left` 260px / 72px; 0 and 16px padding below 768px |
| Sidebar id | `<aside id="fc-sidebar">` | - | the top bar's `aria-controls` target |
| Close button | `<button id="fc-sidebar-close" class="fc-sidebar-close" aria-label="Close navigation">` (in the header) | shown below 768px only | `data-on:click="$sidebarMobileOpen = false; document.getElementById('fc-topbar-menu').focus()"` |
| Backdrop | `<div class="fc-sidebar-backdrop" aria-hidden="true">` (after the user menu) | shown below 768px while open | click closes; carries the window Escape listener |
| Top bar | `<header class="fc-topbar">` first in `.fc-main` | sticky, navy, below 768px only | `<button id="fc-topbar-menu" class="fc-topbar-menu" aria-label="Open navigation" aria-controls="fc-sidebar" aria-expanded>` (icon `menu`) + logo link `.fc-topbar-logo` |
| Theme picker | `<div class="fc-theme-choice" role="group" aria-label="Theme">` in the user menu, when `theme` is set | - | three `<button class="fc-theme-option" aria-pressed>`: System (`monitor`), Light (`sun`), Dark (`moon`) |

## Options

Each row maps one option value to the classes (or attributes) it adds. Exactly one value per option applies; the first listed is the default unless stated.

### collapsed (class on `<html>`)

| State | Effect |
|---|---|
| expanded | no class |
| collapsed | `fc-collapsed`: sidebar 72px, logo and user text hidden, pages and sections are their icons (the labels stay as accessible names, visually hidden), a section's button and pages are hidden and its rail button is shown, the rail button of the section holding the current page carries the current bar, `.fc-main` margin 72px |

The server renders the class as well as the signal's initial value, so a collapsed page is collapsed in its first paint: Datastar starts after it, and the signal alone would draw the 260px sidebar first and animate to 72px.

## Props

Language-neutral parameters (see `_conventions.md`, Props). Fixtures, from the ui-kit root: `fixtures/app-shell`, `fixtures/app-sidebar`, `fixtures/nav-flyouts` (the fly-outs alone, from the same props) and `fixtures/user-menu`.

| Prop | Type | Default | Notes |
|---|---|---|---|
| `logoHref` | string | - |  |
| `nav` | list<{label, key, icon, items: list<{label, href, icon, current}>}> | [] | a group without `label` is pages at the top level; with one it is a section (see Navigation). `key`: the section's key, default a slug of the label. `icon`: the section's icon, default `folder` |
| `navOpen` | string | - | the section the person last left open: the `fc_nav` cookie's value (a key, or `-` for none). See Navigation |
| `navScroll` | int | 0 | the navigation's scroll offset to draw the page at, in CSS pixels: the `fc_nav_scroll` cookie's value. See Scroll |
| `user` | {name, email, initials} | - |  |
| `version` | string | - |  |
| `profileHref` | string | - |  |
| `resetPasswordHref` | string | - | empty hides the item (IdP-managed users) |
| `signOutAction` | string | - | POST target |
| `signOutAttrs` | attrs | - | on the Sign Out form |
| `theme` | enum(system\|light\|dark) | - | the user's theme choice; set, it renders the theme picker in the user menu (pressed state from this value) |
| `brand` | {name, logoUrl, logoSvg, logoHeight} | - | the application's logo in place of the bolt (see Brand); absent renders the bolt at 32px, exactly as before |
| `default` | slot | - | page content inside `<main>` |

The `<html>` attributes (`data-signals:sidebar-collapsed` with the literal from the `fc_sidebar` cookie, `data-class:fc-collapsed`, the class `fc-collapsed` itself when collapsed, joined with the theme's `dark` in one `class` attribute, `data-signals:sidebar-mobile-open="false"`, `data-class:fc-mobile-open`, and the theme attributes below) belong to the page layout, not to this component; the fixtures cover the `<body>` content (`fixtures/user-menu/theme` the picker).

## Navigation

`nav` is a list of groups. A group **without a label** is pages at the top level of the sidebar. A group **with a label** is a **section**: a button with its own icon that opens and closes the section's pages. There are two levels and no more; a page does not have children.

**The sections are an accordion.** One is open at a time; opening one closes the other, and clicking the open one closes it, leaving none open.

**Which section is open when a page loads** is decided by the server and is in the HTML (`aria-expanded` on each button, `style="display: none"` on each closed section's pages, the initial value of `navOpen`), so the navigation is drawn as it will stay and nothing moves when Datastar starts. In order:

1. the section holding the current page;
2. else the stored choice, `navOpen`: a section's key opens that section, `-` leaves every section closed;
3. else the first section.

A stored key that is not one of the sections is ignored (rule 3 applies). The stored value is only ever compared with the sections' keys; it is never written into the page.

**The stored choice** is the cookie `fc_nav` (path `/`, a year, SameSite=Lax, readable by the page): a section's button writes the key of the section now open, or `-` when it closed the last one. The server reads it into `navOpen` (the views do this when the application leaves the prop empty).

**A section's key** is `key`, else the label, lower-cased, with every run of characters outside `a-z0-9` replaced by one `-` and none at either end (`Identity & Access` is `identity-access`). It is in the section's element ids (`fc-nav-btn-{key}`, `fc-nav-sec-{key}`, `fc-nav-fly-{key}`), the signal's value and the cookie, so it is unique among the sections.

Signal and expressions (`{k}` is the key as a JSON string):

| Where | Attribute | Value |
|---|---|---|
| `<nav>` | `data-signals` | `{"navOpen":"<the open section's key, or empty>"}`; omitted when there is no section |
| section button | `data-attr:aria-expanded` | `$navOpen === {k} ? 'true' : 'false'` |
| section button | `data-on:click` | `$navOpen = $navOpen === {k} ? '' : {k}; document.cookie = 'fc_nav=' + ($navOpen \|\| '-') + ';path=/;max-age=31536000;samesite=lax'` |
| section pages | `data-show` | `$navOpen === {k}` |

## Collapsed

On the collapsed sidebar (wide screens only) a page is its icon and a section is one icon, its rail button. The rail button's `popovertarget` is the section's **fly-out**, a native popover that lists the section's pages under the section's name; Escape and a click elsewhere close it, and Tab goes from the rail button into it. The fly-outs follow the sidebar in the document, one per section, whether or not the sidebar is collapsed (CSS shows the rail buttons only when it is).

The fly-out is placed by two expressions on itself (`el` is the fly-out):

| Attribute | Value | Effect |
|---|---|---|
| `data-on:beforetoggle` | `const b = document.querySelector('[popovertarget="' + el.id + '"]'); b && b.toggleAttribute('data-open', evt.newState === 'open'); evt.newState === 'open' && !!b && (el.style.left = (b.getBoundingClientRect().right + 10) + 'px', el.style.top = (b.getBoundingClientRect().top - 7) + 'px'); true` | 10px right of the sidebar, its heading level with the rail button; the button carries `data-open` while it is open (its hover style) |
| `data-on:toggle` | `evt.newState === 'open' && (el.style.top = Math.max(8, Math.min(parseFloat(el.style.top) \|\| 8, document.documentElement.clientHeight - el.offsetHeight - 8)) + 'px'); true` | kept 8px inside the window's bottom edge |

## Scroll

A navigation taller than the window scrolls on its own. Each page is a new document, so without help the navigation would be back at the top after every click and the entry just clicked could be out of sight.

The offset is kept in the cookie `fc_nav_scroll` (CSS pixels, an integer; path `/`, a year, SameSite=Lax), written by the `<nav>` on a click inside it (before the browser asks for the next page) and 100ms after a scroll:

```
document.cookie = 'fc_nav_scroll=' + Math.round(el.scrollTop) + ';path=/;max-age=31536000;samesite=lax'
```

The server reads it into `navScroll` (0 when it is absent, not an integer, negative or above 100000) and, when it is above 0, renders `style="--fc-nav-scroll: {n}px"` on the `<nav>`. The stylesheet pulls the navigation's content up by that much (`.fc-sidebar-nav > :first-child { margin-top: calc(-1 * var(--fc-nav-scroll, 0px)) }`), so the first paint shows the navigation where it was left. The `<nav>`'s `data-init` then makes it the element's real scroll offset in one step, and brings the current page's entry into view if it is not (a first visit, or a page reached some other way):

```
const o = parseInt(el.style.getPropertyValue('--fc-nav-scroll')) || 0; el.style.removeProperty('--fc-nav-scroll'); el.scrollTop = o; const c = el.querySelector('[aria-current="page"]'); const r = c && c.getClientRects().length ? c.getBoundingClientRect() : null; const n = el.getBoundingClientRect(); r && r.top < n.top && (el.scrollTop -= n.top - r.top + 8); r && r.bottom > n.bottom && (el.scrollTop += r.bottom - n.bottom + 8); true
```

The offset is rendered by the server rather than restored by script because Datastar starts after the first paint: a restore in `data-init` alone drew one frame at the top first.

## Brand

`brand` replaces the FlowCatalyst bolt with the application's logo, in the sidebar header and in the narrow-screen top bar. Every field is optional; with none set the markup is the Structure's, unchanged. Fixtures: `fixtures/app-sidebar/brand-image`, `brand-svg`, `brand-bolt`, `brand-blocked-url` and `fixtures/app-shell/brand`.

| Field | Type | Default | Notes |
|---|---|---|---|
| `name` | string | - | the logo's accessible name: the image's `alt`, or the bolt's `aria-label`; empty is `Logo` for an image, `FlowCatalyst` for the bolt |
| `logoUrl` | string | - | an image URL, `<img src>`; it passes the URL check (contract server-rendered-ui.md section 3 rule 3), so `data:` and script schemes become `about:invalid#blocked` |
| `logoSvg` | string | - | SVG markup, used when `logoUrl` is empty. Rendered as an image whose `src` is `data:image/svg+xml;base64,` + the markup's UTF-8 bytes in standard base64, built by the kit; **never inline** (an SVG in an `<img>` runs no script and loads nothing) |
| `logoHeight` | int | 32 | the logo height in the sidebar header in CSS pixels; 0 or less is 32 |

Sidebar header link, `h` = `logoHeight` (or 32):

```html
<!-- an image from logoUrl: at most h high, not scaled up -->
<a href="{logoHref}" class="fc-sidebar-logo" style="height: {h}px"><img src="{logoUrl}" alt="{name|Logo}" style="height: auto; max-height: {h}px"></a>
<!-- an image from logoSvg: fills the link's height (kit.css) -->
<a href="{logoHref}" class="fc-sidebar-logo" style="height: {h}px"><img src="data:image/svg+xml;base64,{base64}" alt="{name|Logo}"></a>
<!-- no image: the bolt at h -->
<a href="{logoHref}" class="fc-sidebar-logo" style="height: {h}px"><span style="width: {h}px; height: {h}px"><svg ... aria-label="{name|FlowCatalyst}">...</svg></span></a>
```

Top bar (below 768px): with an image, `<a href="{logoHref}" class="fc-topbar-logo fc-topbar-logo-image"><img src="{same src}" alt="{name|Logo}"></a>` (28px high, up to 160px wide); without one, the bolt as in the Structure with `aria-label="{name|FlowCatalyst}"`.

## Theming

The sidebar and top bar colours are design tokens (the contract's list, `theme/tokens.json`; defaults in `theme/tokens.css`, the navy look), so an application's theme re-colours the shell by setting them on `:root` and `.dark` (contract `server-rendered-ui.md` section 18). `--fc-sidebar-ink` (white) is the colour of the sidebar's text, rules and hover washes, which mix it with transparency; a light sidebar sets it dark.

| Token | Default | Used by |
|---|---|---|
| `--fc-sidebar-background` | `linear-gradient(180deg, #102a43 0%, #0a1929 100%)` | `.fc-sidebar` and `.fc-nav-flyout` background |
| `--fc-topbar-background` | `linear-gradient(90deg, #102a43 0%, #0a1929 100%)` | `.fc-topbar` background (below 768px) |
| `--fc-sidebar-accent` | `#47a3f3` | the bolt, the current page (text, 3px rule, and its background at 15% by `color-mix`), the icon of the section holding it, the navigation's and the top bar buttons' focus outline |
| `--fc-sidebar-ink` | `#ffffff` | the sidebar's and top bar's text, rules and hover washes (`color-mix` with transparency) |
| `--fc-avatar-background` | `linear-gradient(135deg, #0967d2 0%, #47a3f3 100%)` | the user's avatar |

A value per client comes through the client override (contract section 18 rules 9 to 11), which validates every value against the token's kind; never write a client's value into a `<style>`.

## Accessibility

- Collapse button: `aria-label="Collapse sidebar"` and `aria-expanded` (`data-attr:aria-expanded="$sidebarCollapsed ? 'false' : 'true'"`) (added in this port).
- Nav is a `<nav aria-label="Main">`; current page `aria-current="page"`; every page keeps its `title` for the icon-only state and for a label cut short.
- A section is the disclosure pattern: its button has `aria-expanded` and `aria-controls`, and the pages it controls are a `role="group"` named by the button (`aria-labelledby`). The keyboard is the elements' own: Enter or Space on the button, Tab into the pages.
- On the collapsed sidebar the labels are hidden visually, not removed (`clip-path`), so a page's and a rail button's accessible name is still its label. A fly-out is a `role="group"` with the section's name as `aria-label`; its visible heading is `aria-hidden` so the name is not read twice.
- The user menu is a native popover (Escape and outside click close it). Its trigger has `aria-label="Account menu"`.
- Narrow screens: the menu button has `aria-controls="fc-sidebar"` and `aria-expanded`; opening moves focus to the sidebar's close button, closing (button, backdrop, Escape) returns it to the menu button. Off canvas the sidebar is `visibility: hidden`, so its links are not in the tab order. The open sidebar is not modal (no focus trap), as the SPA's.
- Theme picker: a labelled group of toggle buttons (`aria-pressed`).

## Behaviour

**Collapse (b):** signal `sidebarCollapsed` on `<html>` (`data-class:fc-collapsed="$sidebarCollapsed"`). The click also writes the `fc_sidebar=collapsed` cookie (path `/`) so the server can render `<html class="fc-collapsed" data-signals:sidebar-collapsed="true">` on the next load: collapsed from the first paint. This replaces fc-web's inline `onclick` that toggled the class.

**Initial value:** `data-signals:sidebar-collapsed="document.cookie.includes('fc_sidebar=collapsed')"` works on a static page (the sidebar then collapses once Datastar starts); with a server, render the literal `true`/`false` and the class from the cookie instead.

**Menus (a):** `popover` is native (the user menu, the fly-outs). **Sections (b):** the `navOpen` signal, with the state on load rendered by the server (Navigation).

**Narrow screens (b), below 768px (the SPA's mobile breakpoint):** the sidebar is off canvas and the top bar shows. `$sidebarMobileOpen` (on `<html>`, class `fc-mobile-open`, always `false` on load) slides it in over the page with a backdrop. Collapse does not apply there (the collapsed rules are inside `@media (min-width: 768px)`), so a collapsed desktop sidebar opens full width on a phone. Nothing in the shell is wider than the viewport; page content keeps its own horizontal scroll (tables scroll in their container).

**Theme (b + server):** dark mode is `class="dark"` on `<html>`. To have it before Datastar runs (no inline scripts under a strict CSP), the server renders the class from two cookies (path `/`, a year, SameSite=Lax, readable by the page):

| Cookie | Value | Written by |
|---|---|---|
| `fc_theme` | `light` or `dark` (absent = follow the system) | the theme picker |
| `fc_scheme` | `light` or `dark`: the system scheme the page last saw | the page, in system mode |

`<html>` carries `data-signals:theme="'system'"` (the choice), `data-signals:dark="true|false"` (what the server rendered), `data-class:dark="$dark"`, and a `data-init` that, in system mode, sets `$dark` from `matchMedia('(prefers-color-scheme: dark)')`, follows its `change` event and records `fc_scheme`. The server resolves: `fc_theme` if set, else `fc_scheme`, else light; `?theme=light|dark` overrides one page (screenshots) without storing anything. Limit: in system mode a browser's **first** page (before `fc_scheme` exists), and the first page after the OS scheme changed, render light and switch when Datastar runs; every later page is right on first paint. Without an inline script the server cannot know the system scheme before then (`Sec-CH-Prefers-Color-Scheme` exists in Chromium only).

## Notes for a template author

- Parameters: logo (URL / svg / default bolt) and logo height (`brand`, above), the navigation (pages and sections), the stored section and scroll offset, current path, user name/email/initials, platform-admin flag, version string, IdP-managed flag (switches Reset Password between a link and a dialog).
- The `html` element carries Datastar attributes, so render them in the layout template. Datastar processes `<html>` (verified).
- The class names `fc-*` live in `theme/fc-components.css` and need no Tailwind scanning.
