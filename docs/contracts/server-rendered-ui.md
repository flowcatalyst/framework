# Contract: server-rendered UI (Java `framework-ui`, Go `go/ui`)

Written 2026-11-02 from the Java module as built (M-UI, 2026-10-16) and the platform's templ port, with the
owner's rulings of 2026-11-02 (section 14). **Owner ruling 2026-11-17: this is the frameworks' default UI**, the
Go implementation first; the shared Nuxt UI package (`docs/go/ui.md`) is the second option. (It reverses the
ruling of 2026-10-14, repeated here on 2026-11-02, that the Nuxt UI package was primary and this module the
optional one.) It is still a module an application chooses, and it needs no JavaScript build. Java renders with JTE (`framework-ui`), Go with templ (module `go/ui`). Both render the same
markup from the same specs, and are held to it by the same fixtures.

## 1. Shape

| Part | Java | Go |
|---|---|---|
| Components | `kit.Kit` (JTE templates in `src/main/jte/kit`), `kit.Props` | package `kit` (templ) |
| Escaping and expression values | `kit.Markup` | package `kit` (`ID`, `Signal`, `Path`, `URL`, `Attrs`, ...) |
| Static files | `UiAssets`, `UiModule` | package `assets` |
| Pages and answers | `Views`, `Patches` | package `views` |
| Page policy | `ViewCsp` | `views.CSP` |
| Datastar wire | `framework-http` `http.datastar` (http contract section 10) | package `ds` (same section) |
| Flash after a redirect | `Views.page(..., flashes)` + section 9 | package `views` (section 9) |
| Compression | not built | package `compress` and `assets.WithCompression`, opt-in (section 12) |

The Go module's packages that are plain `net/http` (`kit`, `ds`, `assets`, `views`, `compress`, `htmlnorm`,
`md`) do not import the framework's lifecycle or router, so an application that is not built on the framework
(the FlowCatalyst platform, ruling R1) can use them. One package (`go/ui/fwui`) wires them into `fw` and `httpfw`.

## 2. Components

1. The reference is `ui-kit/components/<name>.md` (purpose, props, variants and states, markup, behaviour,
   accessibility) and `ui-kit/theme/tokens.css`.
2. **Every spec with a fixture directory has a renderer in both implementations.** A renderer passes when its
   output for every case in `ui-kit/fixtures/<name>/` equals the golden HTML after the normalisation of
   `ui-kit/fixtures/README.md`. Props are decoded strictly (an unknown property fails the case) and every slot a
   case fills must appear in the output.
3. Coverage is checked both ways: a fixture directory without a renderer fails, and so does a renderer without a
   fixture directory. A temporary `NOT_YET` list may name fixture directories without a renderer; it must be empty
   when a phase that adds components is closed.
4. A new component gets its spec and its fixtures **before** any renderer. The golden HTML is written by hand from
   the spec, never generated from a renderer.
5. Components that need a script beyond Datastar (an *island*: the code editor, the diagram) name the asset in
   their spec. The page that uses them lists it (section 6, rule 5); the component itself emits no `<script>`.

## 3. Escaping, and values that become code

1. Every text and attribute value is HTML-escaped (`& < > " '`).
2. A map of extra attributes escapes its values, skips a null or `false` value, writes `true` as a bare
   attribute, and **refuses** a name that is not `[A-Za-z_][A-Za-z0-9_.:-]*` or that starts with `on` (any case).
3. The values of `href`, `action`, `formaction`, `src` and `xlink:href` pass through the URL check: characters
   up to `0x20` and `0x7f` are ignored when finding the scheme (the part before the first `:` that comes before
   any `/`, `?` or `#`); no scheme, or `http`, `https`, `mailto`, `tel` (any case), keeps the URL; anything else
   (`javascript:`, `data:`, `vbscript:`, ...) becomes `about:invalid#blocked`.
   *Amended 2026-11-09:* the one `data:` URL the kit writes is the app shell's brand logo
   (`app-shell.md`, Brand): the kit builds `data:image/svg+xml;base64,...` itself from the `logoSvg` prop, for
   an `<img src>` only, so no caller-supplied URL bypasses the check (the brand's `logoUrl` still passes it).
4. Datastar attribute values are code. An id, a signal name or a path that enters an expression is validated and
   refused: id `[A-Za-z][A-Za-z0-9_-]*`, signal `[A-Za-z][A-Za-z0-9]*` (its attribute form is kebab-case, a `-`
   before each capital that follows a lower-case letter or digit, then lower-cased), path `/[A-Za-z0-9/_-]*` not starting with `//` (*amended 2026-11-02:* `//host` would fetch from another host; Java's
   `Markup.path` accepted it).
   User data goes into plain attributes (`data-id`) and is read with `el.dataset`, never written into an
   expression.
5. An unknown variant or size is refused, never replaced by a default.
6. Refused means: Java `IllegalArgumentException`, Go a panic with a message naming the rule, both while
   rendering, so the request fails with 500 and nothing half-written is sent. (Go: a templ component's panic is
   recovered by the framework's handler; `views` renders into a buffer before writing.)
7. The only unescaped paths are the explicit raw API (Java `Markup.raw`, Go `templ.Raw` wrapped by
   `kit.Raw`) and fixture slots. Markdown (section 11) is sanitised before it is raw.

## 4. Static files

1. Served under a prefix, default `/fw-ui/`; the Go `assets` handler takes the prefix as an option, so an
   application mounted elsewhere (the platform: `/ui/assets/`) keeps its paths.
2. Files: `kit.css` (the Tailwind build of `ui-kit/theme`, committed), `datastar.js` (1.0.5, vendored, its sha256
   pinned in a test: `7380e0344b7f937d80ad70ededa1c28578173157ee4748be1850991491d911fd`), `lucide-sprite.svg`
   (the `ui-kit/icons` sprite), and the islands: `fc-code-editor.js` (CodeMirror 6), `fc-diagram.js` and
   `mermaid.min.js` (12.3.0). Each third-party file travels with its licence notice, and each has a pinned sha256.
3. `url(name)` = `<prefix><name>?v=<first 12 hex of the sha256>`; an unknown name is refused.
   The sprite's URL for `<use href>` is `<prefix>lucide-sprite.svg` (no `?v`, the fragment follows).
4. `ETag` = `"` + the first 32 hex of the sha256 + `"`. `If-None-Match` matches on `*`, the tag, or `W/` + the
   tag (comma-separated list): `304` with the `ETag` and `Cache-Control`, no body.
5. `Cache-Control`: with `?v` present `public, max-age=31536000, immutable`; without
   `public, max-age=3600, must-revalidate`.
6. Content types: `.css` `text/css; charset=utf-8`, `.js` `text/javascript; charset=utf-8`, `.svg`
   `image/svg+xml`. An unknown file is `404`.
7. The sprite also answers at `/icons/lucide-sprite.svg` (the path the specs and fixtures use).
8. Each file is read once at start-up; a missing file fails start-up.
9. Every icon name a component or a page uses must exist in the sprite (a test).

## 5. Pages: one template, a full document or a patch

1. The page content is wrapped in `<div id="fw-page">`; the flash stack has the id `flash-stack`.
2. A request with `Datastar-Request: true` (case-insensitive value) gets a `text/event-stream` answer whose one
   `datastar-patch-elements` event carries the wrapped content in the default mode (morph by id). **A Datastar
   answer is always `200`** (Datastar applies no other status), and carries no CSP header (it is not a document).
3. Any other request gets the full document with the given status (`200`, or `422` for a re-rendered form):
   - `<html lang>` (the request's resolved locale, [i18n.md](i18n.md); `en` without a resolver) with the theme attributes (section 10) and, with a shell, the shell attributes;
   - a head with the title (page title + the configured suffix), the stylesheet `url("kit.css")`, Datastar
     `url("datastar.js")` as `<script type="module">`, and the page's island scripts (section 6 rule 5);
   - with a shell: the app shell (section 7) around the flash stack and the content; without one:
     `<main class="mx-auto max-w-xl p-[24px]">` around the flash stack and the content;
   - the session-expired listener (section 8) when a login is configured;
   - no inline `<script>`, no `<style>` element, no `on*` attribute.
4. Document headers: `Content-Security-Policy` (section 6), `Cross-Origin-Opener-Policy: same-origin`,
   `Permissions-Policy: camera=(), microphone=(), geolocation=()`, `X-Content-Type-Options: nosniff`,
   `Cache-Control: private, no-cache`.
5. The same template yields the same fragment both ways (a test renders one page as a document and as a patch and
   compares the `#fw-page` element).
6. Flash messages given to a document render into its flash stack (section 9); a Datastar answer ignores them and
   patches a message instead (section 6, `flash`).
7. *Amended 2026-11-13 (owner ruling):* an application may render its documents with **its own copy of the
   kit** instead of the module's. What the copy supplies is six things, which the page layer asks of it: the
   **stylesheet** (an asset name, linked first), the **render context** (what its components read from the context,
   the module's kit puts the icon sprite's URL there), the **`<html>` attributes** for the request (the theme's
   and, with a shell, the shell's), the **wrapper of a document without a shell** (the bare `<main>` of rule 3 is
   the module kit's), the **flash stack** with the id `flash-stack`, and **one flash message**; plus, optionally, the
   application's own **shell component**, a function of the request whose children are the flash stack and the page
   (section 7 is then the copy's, not the module's). What stays the module's: the document skeleton (the doctype,
   `<html lang>`, the head's title, the Datastar script and the island scripts, the body and its session-expired
   listener), the page policy and the document headers (rule 4, section 6), the flash cookie (section 9), the
   `fw-page` wrapper and the patches (section 6); the flash types (kind and message) are shared by the module's kit
   and the copy. An application may also link **further stylesheets**, by asset name, after the look's own, in the
   order given and once each; each must be a CSS asset, and a stylesheet that is no asset is an error at build, as is
   a look whose stylesheet is no asset. Go: `views.WithLook(look.Look)` (the interface and `look.Flash` are in the
   leaf package `go/ui/look`; the module's kit is `kit.Look`, the default), `views.WithShellComponent`,
   `views.WithStylesheets`; giving `WithShell` and `WithShellComponent` together is an error. **With none of these
   options the output is unchanged, byte for byte** (Go `views/golden_test.go`). Go has it built as of this date;
   the Java module (`framework-ui`) does not, and has no such options.

## 6. The page policy and the answer helpers

1. CSP, exactly (hashes optional, each `sha256-`, `sha384-` or `sha512-` + base64, given without quotes, a
   malformed one refused at build):
   `default-src 'self'; script-src 'self' 'unsafe-eval'[ '<hash>']...; style-src 'self'; style-src-attr
   'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri
   'none'; form-action 'self'; object-src 'none'`
   (`'unsafe-eval'`: Datastar compiles expressions with `Function`; `style-src-attr`: a few kit `style`
   attributes. Nothing else is relaxed.)
   *Amended 2026-11-12 (owner ruling):* an application may name **extra image sources**, for images it loads from
   another host (a map's tiles from `https://tile.openstreetmap.org`, which `img-src 'self' data:` blocks). They
   follow `data:` in `img-src`, in the order given, a duplicate kept once:
   `img-src 'self' data:[ <source>]...`. Every implementation of this contract offers it (Go:
   `views.WithImageSources(sources...)`, through `fwui.WithViews`, and `views.CSPWithImageSources(hashes,
   sources)`; Java: `Views.Builder.imageSource(source)` and `ViewCsp.policy(hashes, sources)`); Go and Java have
   it built as of this date, and the Rust implementation has no server-rendered UI yet, so it takes this rule
   with the module. A source, after ASCII upper case is lowered, is an `https` origin, `https://host` or
   `https://host:port`, optionally with one leading wildcard label (`https://*.example.org`): host labels of
   letters, digits and hyphens, a port of 1 to 65535 without a leading zero, nothing after the authority (no
   path, query or fragment, not even a trailing `/`), no user-info; so never a bare `*`, a bare scheme
   (`https:`), `data:`, `blob:`, `http`, a keyword (`'self'`), whitespace, quotes, commas or semicolons. Any other
   source is refused at build, as a malformed hash is. **With no extra sources the policy is unchanged, byte for
   byte.** Only `img-src` can be widened; there is no such option for any other directive. Every implementation
   tests the same list of accepted and refused sources, written out in its own tests (Go
   `views/views_test.go`, Java `ViewsTest`; a new implementation copies the list).
2. The answer helpers (Java `Patches`, Go `views.Patches`), each one `datastar-patch-elements` event unless said:
   `outer(content)` (morph by root ids), `page(content)` (the wrapped page), `replace(selector, content)` (mode
   `replace`: remove and insert, for a modal dialog the answer closes), `inner`, `append`, `prepend`,
   `remove(selector)`, `focus(id)` and `closeDialog(id)` (a self-removing `<span hidden data-init="...">` appended
   to `body`, never a `<script>`), `flash(kind, summary, detail)` (appends a flash message to `#flash-stack`),
   `signals(map)` (`datastar-patch-signals`).
3. Added 2026-11-02 (from the platform's port), both implementations: `redirect(path)` and `replaceURL(path)`, by
   the same self-removing element (`window.location.assign(...)`, `history.replaceState(...)`); the path must be
   local (section 8 rule 3), otherwise the helper refuses it.
4. A handled Datastar request answers `200` with at least one patch. An expected failure (validation, a use-case
   refusal) patches the error where it belongs or flashes it (`error`). Mutating actions are sent with
   `{retryMaxCount: 0}` so a failure is not resubmitted.
5. A page names its island scripts by asset name (Go: `views.WithScripts("fc-code-editor.js")`, Java: the
   `page` overload taking scripts); each becomes `<script type="module" src="url(name)">` in the head. Only module
   assets can be named.

## 7. The shell

The application supplies a function from the request to the shell props (`AppShell`: logo link, navigation groups
and items with the current item, the user (name, email, initials), version, profile and reset-password links,
the sign-out action, the theme). The module fills in the theme from the cookies. Nothing in the module names an
application path; every link in the shell comes from those props.

## 8. Sessions, CSRF and form posts

1. **Session expiry.** When a login is configured (`sessionExpiredLogin(path)`), the document carries a listener
   that, on a Datastar fetch answered `401`, navigates to `<path>?returnTo=<current path and query,
   percent-encoded>`. *Fixed 2026-11-02:* the parameter is `returnTo` (sessions contract 4.1); both kits sent
   `redirect`. An application with its own sign-in (the platform) may name the parameter (Go:
   `views.WithLogin(path, param)`).
2. **Form posts (ruling R2; amends sessions contract 7.2 rule 5).** A route the application declares as a form
   route (Java: a route option; Go: `httpfw.AcceptForms()`) also accepts `application/x-www-form-urlencoded` and
   `multipart/form-data` bodies on cookie-authenticated requests. The provenance rules 1 to 4 of 7.2 are unchanged
   and still apply. Bearer requests are unaffected. Routes not declared keep the JSON-only rule.
3. A local path (for `returnTo`, `redirect` and `replaceURL`, which carry user-visible paths with queries) starts
   with a single `/`, does not start with `//` or `/\`, and has no control characters or `\`.
4. Native form posts: a re-rendered form answers `422` with the page; success answers `303` to a local path with
   the flash cookie (section 9). Go: `Views.SeeOther(w, r, path, flashKey)`; a Datastar request cannot follow a
   `303`, so it gets the flash cookie and a `redirect` patch (`200`) instead. Java: the same helper (GU3).
5. Login pages are not part of the module.

## 9. Flash after a redirect

1. The cookie `fw_flash` holds a **key**, never message text: the application maps keys to messages
   (kind, summary, detail) in code. Setting a key that is not registered is refused (an error, no cookie); an
   unknown key read from a cookie renders nothing.
2. Set on the `303`: `Path=/`, `HttpOnly`, `SameSite=Lax`, `Max-Age=60`, `Secure` unless the request is plain
   HTTP in `local` or `test`. The value is the key, `[a-z0-9-]{1,64}`, otherwise refused.
3. Read and cleared (`Max-Age=0`, same attributes) by the next document answer; the message renders in the flash
   stack.

## 10. Theme

Cookies `fc_theme` (`light`, `dark`, `system`; anything else is `system`), `fc_scheme` (`dark` when the browser
reported dark), `fc_sidebar` (`collapsed`). The document's `<html>` attributes follow Java `Theme.htmlAttrs` and
`Theme.shellHtmlAttrs`; the theme menu sets the cookies itself.

## 11. Markdown

`markdown` renders CommonMark + GFM (tables, strikethrough, task lists, autolinks) with heading ids, then
sanitises with a user-generated-content policy that also keeps heading ids, `language-*` classes on `code`,
`text-align` on table cells, task-list checkboxes, and links with `http`, `https` or `mailto` only. Raw HTML in the
source is removed by the sanitiser. Go: goldmark + bluemonday (the platform's `md`). Java: an equivalent; the
`markdown` fixtures decide.

## 12. Compression (ruling R3; Go only for now)

Off by default; switched on in code (Go: `compress.Handler(next, ...)`). When on: brotli or gzip chosen from
`Accept-Encoding` with q-values (brotli preferred on a tie, `identity;q=0` honoured), `Vary: Accept-Encoding` on
every answer it could have compressed, only for `text/html`, `text/event-stream`, `text/css`, `text/javascript`
and `image/svg+xml`, never when the answer already has a `Content-Encoding`, the encoder flushed on every flush
(so each SSE event reaches the browser), and an asset's `ETag` suffixed per encoding (`-br`, `-gz`). Static-assets
contract ruling 6 is amended: the SPA handler still does not compress.

The static files are compressed by the assets handler itself, also opt-in (Go: `assets.WithCompression()`, added
2026-11-03): each `text/css`, `text/javascript` and `image/svg+xml` file is compressed once per coding (Brotli 9,
gzip 9), by the first request that negotiates it, and kept for the life of the instance; a compressed body that is not
smaller than the file is not used. The answer has the coding, the variant's `ETag` (the suffix above) and its
`Content-Length`; `If-None-Match` matches the variant's tag or the plain tag (the `304` carries the tag that matched)
and never the other coding's; `Vary: Accept-Encoding` is on every answer for those files. The middleware passes such
an answer through, so the handler may still be wrapped by it, with the same answers.

## 13. Tests both implementations carry

Fixture conformance (section 2), an escaping suite (section 3, each rule), an **XSS sweep** (every string prop of
every fixture case replaced, one at a time, by a payload set; the render must refuse it or produce no `script` or
`img` element and no `on*` attribute; `markdown` may keep a sanitised `<img>`, as its spec allows, but never a
`script` or an `on*` attribute), the pages suite (section 5: document vs patch, headers, no inline script,
same fragment, escaping both ways, theme cookies, flash), the helpers (section 6: one event each, bytes per http
contract 10), assets (section 4: caching, 304, 404, alias, pins, every icon exists), the CSP builder, the local-path
check, the flash cookie and, for Go, compression.

## 14. Rulings (owner, 2026-11-02)

- **R1.** The FlowCatalyst platform stops keeping its own copy of the kit and imports the Go module, as the last
  phase.
- **R2.** UI routes accept form posts (section 8 rule 2); the same change in Java.
- **R3.** Compression is an opt-in part of the Go module (section 12).
- **R4.** In scope: the platform's extra components (code editor, diagram, markdown, password input, secret
  reference input, permission-denied dialog, tab list, search select), the same components in Java's kit, the
  thirteen spec-only components (accordion, alert-dialog, avatar, card, dirty-form, dropdown-menu, hover-card,
  json-block, kbd, progress, radio-group, separator, tooltip) in both, and a Go server-rendered orders demo.
- **Taken here:** the Go module is its own Go module (`go/ui`), so templ, goldmark, bluemonday and brotli stay out
  of the core module; its Datastar adapter is the framework's own, to http contract section 10, not
  `datastar-go`.

## 15. Amendments to other contracts (2026-11-02)

- http section 10: signals are read from the `datastar` query parameter for `GET`, `HEAD` **and `DELETE`**
  (Datastar 1.0.5 sends a body only for other methods: `!["GET","DELETE"].includes(method)` in its bundle);
  a body above 1 MiB is refused `413`.
- sessions-and-login 7.2 rule 5: form routes, section 8 rule 2.
- static-assets-and-spa 12 ruling 6: section 12.
- *Added 2026-11-03* ([i18n.md](i18n.md)): every user-visible kit string is a `kit.` catalog message (the English text is unchanged); `local-time` formats with the page's `lang`, and `local-number`, `local-money`, `local-quantity` join the kit with their fixtures; flashes and field errors may come from the catalogs.

## 16. Components added 2026-12-03

The owner asked for the controls the docs site listed as missing from the server-rendered kit. Twelve specs and
fifteen fixture directories (68 cases) were written first, proved in the gallery, then rendered in both
implementations (section 2 rule 4).

| Spec | Fixture directories | Go | Java |
|---|---|---|---|
| `date-input.md` | `date-input` | `kit.DateInput` | `Kit.dateInput` |
| `time-input.md` | `time-input` | `kit.TimeInput` | `Kit.timeInput` |
| `number-input.md` | `number-input` | `kit.NumberInput` | `Kit.numberInput` |
| `tag-input.md` | `tag-input` | `kit.TagInput`, `kit.TagValues` | `Kit.tagInput`, `Kit.tagValues` |
| `file-upload.md` | `file-upload` | `kit.FileUpload` | `Kit.fileUpload` |
| `stepper.md` | `stepper` | `kit.Stepper` | `Kit.stepper` |
| `tree.md` | `tree` | `kit.Tree`, `kit.TreeItems` | `Kit.tree`, `Kit.treeItems` |
| `context-menu.md` | `context-menu`, `context-region` | `kit.ContextMenu`, `kit.ContextRegion`, `kit.OpenContextMenu` | `Kit.contextMenu`, `Kit.contextRegion`, `Markup.openContextMenu`, `Markup.showContextMenu` |
| `command-palette.md` | `command-palette` | `kit.CommandPalette`, `kit.CommandPaletteList` | `Kit.commandPalette`, `Kit.commandPaletteList` |
| `timeline.md` | `timeline` | `kit.Timeline` | `Kit.timeline` |
| `calendar.md` | `calendar` | `kit.Calendar`, `kit.ValidMonth`, `kit.ShiftMonth` | `Kit.calendar`, `Kit.validMonth`, `Kit.shiftMonth` |
| `chart.md` | `bar-chart`, `line-chart`, `sparkline` | `kit.BarChart`, `kit.LineChart`, `kit.Sparkline` | `Kit.barChart`, `Kit.lineChart`, `Kit.sparkline` (geometry in `ChartGeometry`) |

Rules that these components add to the contract:

1. **The server reads every value of a tag input's name**, splits each on commas, trims white space from the
   parts (the Unicode `White_Space` property) and drops empty parts and repeats (`tag-input.md`). Each
   implementation has the rule as a function (`kit.TagValues`, `Kit.tagValues`) that gives the same list for the
   same values. The entry posts under the same name as the tags, so typed text is not lost and the control works
   without script. The page's `max` is a convenience; the server enforces it.
2. **A file upload travels in the form** (`multipart/form-data`, a form route, section 8 rule 2), bounded by the
   route's body limit. What the page checks (`accept`, `maxBytes`) the handler checks again, and the bytes are
   untrusted. A direct upload to an object store by signed URL is **not built** for server-rendered pages: the page
   policy (section 6 rule 1: `connect-src 'self'`, `form-action 'self'`) does not allow it.
3. **A context menu is never the only way to reach an action** (`context-menu.md`): it cannot be discovered and
   iOS Safari opens none. Its items are `row-actions.md`'s, under that spec's rules.
4. **A chart is SVG the server draws, with the geometry of `chart.md`** in integer arithmetic, so every
   implementation produces the same picture to the digit; its numbers are always also in a table in the page. No
   chart library and no island is loaded for it. A series' colour is a class (`fc-chart-s1` to `fc-chart-s8`, the
   tokens `--fc-chart-1` to `--fc-chart-8`), never a `style` attribute.
5. **The calendar reads no clock.** The page passes `today` (the viewer's day is the page's to decide), and
   `month` is the only value that is refused when malformed; a month taken from a request is checked first.
6. Refused, as section 3 rule 5 refuses a variant: an unknown stepper orientation, timeline tone or calendar week
   start; a month that is not `YYYY-MM`; a calendar in link mode without an address function; a tag input without
   a name; a chart with more than eight series, with a series whose values do not match the categories, with a
   value that is not finite or beyond ±10,000,000,000, with a negative value when stacked, without a title, or
   with a size out of range.

**Where the implementations differ** (no fixture depends on any of these):

- A value absent in Go is the zero value and in Java `null`: `kit.ShiftMonth` returns `""` and `Kit.shiftMonth`
  `null` for a month it cannot shift. The calendar's address function is a `func(date string) string` in Go and a
  `Function<String, String>` in Java.
- The command palette's `data-filter-text` is lower-cased by the language's own function (`strings.ToLower`,
  `toLowerCase(Locale.ROOT)`), which differ on a few characters (a capital dotted İ, a final sigma). The
  multi-select has the same difference.

**Decisions the build made; the owner has not ruled on them:**

- Date and time are the browser's own inputs with the kit's input classes; the kit adds no date picker. The
  calendar is a separate component for a month whose days carry state.
- The tree is nested `<details>` and the context menu a popover of links and buttons: neither takes the ARIA
  `tree` or `menu` role, as the dropdown menu and row actions do not, because the roles promise arrow-key
  behaviour the kit does not add.
- Charts are limited on purpose: bars (side by side or stacked), lines (with an optional area) and a sparkline;
  one value axis that includes zero; at most eight series; nothing the user manipulates. A chart beyond that
  belongs to the SPA.
- The command palette opens on Ctrl+K and ⌘K by default (`noShortcut` turns that off).
- Three icons joined the sprite: `minus`, `folder`, `calendar`.

**Not built:** direct-to-store uploads, upload progress and previews; a range of days and more than one month in
the calendar; arrow-key navigation, checkboxes and drag and drop in the tree; horizontal bars, pies, a second
axis, a logarithmic axis and a tooltip of the kit's own in charts; recently used items and nested pages in the
command palette; a failed state and free-order steps in the stepper.

## 17. The long-run component (added 2026-12-04)

`long-run.md` (fixture directory `long-run`, 15 cases): one long-running operation's state, bar, count,
failure, result link and cancel button, for the long-running operations contract (section 18 there, which
holds its decisions). Go `kit.LongRun`, Java `Kit.longRun`; the server-rendered modules over a run's view are
Go `fwui.LongRuns` and Java `LongRunViews`.

Rules it adds:

1. **The component opens its own stream** while the run is active, from an attribute: `data-live-url` holds the
   path and `data-init` reads it (`@get(el.dataset.liveUrl, {retry: 'always'})`), so the path never enters the
   expression. The path and the cancel path are local paths (the check of `autocomplete.md`'s `path`); anything
   else is refused.
2. **A patch of the component is a morph by its id** (`long-run-{run id}`), which leaves the live attribute as it
   was, so the stream is never opened twice. The server ends the stream after rendering a final state and answers
   `204` to a stream asked for a run that has ended.
3. Refused, as section 3 rule 5 refuses a variant: an unknown state, a negative count, a live or cancel path that
   is not a local path.
4. **The stream's first render waits for its push watch to be open** (amended 2026-12-04): the live bridge
   (Go `fwui.Live`, Java `PushLive.stream`) starts the watch, waits until the watch says it is open (push
   contract amendment 19, for at most two seconds) and only then renders, so a change made after that render's
   read always reaches the page. This holds for every caller of the bridge, not only this component.
