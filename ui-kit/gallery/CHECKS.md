# Gallery interaction checks

Scripted in system Chrome (headless, Playwright) against `gallery/` served over http, Datastar 1.0.4. Result of the last run: **69 passed, 0 failed**; the browser console had no errors or warnings.

| Result | Check |
|---|---|
| PASS | dialog (frosted): opens as modal with focus inside |
| PASS | dialog (frosted): Tab keeps focus inside (trap) |
| PASS | dialog (frosted): Escape closes and returns focus to trigger |
| PASS | dialog (frosted): mask click closes |
| PASS | dialog (frosted): close/cancel button closes |
| PASS | dialog (dark mask, X): opens as modal with focus inside |
| PASS | dialog (dark mask, X): Tab keeps focus inside (trap) |
| PASS | dialog (dark mask, X): Escape closes and returns focus to trigger |
| PASS | dialog (dark mask, X): mask click closes |
| PASS | dialog (dark mask, X): close/cancel button closes |
| PASS | alert dialog: opens as modal with focus inside |
| PASS | alert dialog: Tab keeps focus inside (trap) |
| PASS | alert dialog: Escape closes and returns focus to trigger |
| PASS | alert dialog: mask click does NOT close |
| PASS | alert dialog: close/cancel button closes |
| PASS | confirm dialog (hand-built): opens as modal with focus inside |
| PASS | confirm dialog (hand-built): Tab keeps focus inside (trap) |
| PASS | confirm dialog (hand-built): Escape closes and returns focus to trigger |
| PASS | confirm dialog (hand-built): mask click closes |
| PASS | confirm dialog (hand-built): close/cancel button closes |
| PASS | alert dialog: role=alertdialog and safe default focus (Keep it) |
| PASS | dialog X button closes |
| PASS | confirm dialog: submit closes |
| PASS | sheet left: opens modal, panel on the left, Escape closes |
| PASS | sheet right: opens modal, panel on the right, Escape closes |
| PASS | sheet top: opens modal, panel on the top, Escape closes |
| PASS | sheet bottom: opens modal, panel on the bottom, Escape closes |
| PASS | dropdown: summary click opens |
| PASS | dropdown: outside click closes (Datastar) |
| PASS | dropdown: Escape closes and focuses summary |
| PASS | dropdown: submenu opens; item click closes menu |
| PASS | dropdown: opening another menu leaves independent state |
| PASS | tooltip: shows on hover and on keyboard focus |
| PASS | hover card: shows on hover after delay |
| PASS | popover (native): opens, Escape closes |
| PASS | tabs: click switches panel and aria-current |
| PASS | tabs: URL hash unchanged on click (default prevented) |
| PASS | accordion: exclusive via name |
| PASS | checkbox toggles natively |
| PASS | switch toggles by label click |
| PASS | radio group: selecting one deselects other |
| PASS | dirty form: Save disabled + Discard hidden at rest |
| PASS | dirty form: typing enables Save and shows Discard |
| PASS | dirty form: change back disables Save again |
| PASS | dirty form: select change + Discard resets |
| PASS | list: filter box hides non-matching rows |
| PASS | list: no match shows empty state |
| PASS | list: sort by name toggles asc/desc and aria-sort |
| PASS | list: row click opens non-modal drawer with the row data |
| PASS | list: drawer stays interactive list (click another row switches) |
| PASS | list: Escape closes drawer |
| PASS | list: drawer X button closes |
| PASS | toolbar filters popover: opens, positioned under button, Escape closes |
| PASS | pick list: initial selection mirrored (count 1, Operator checked) |
| PASS | pick list: ticking adds to right pane, count 2, Save enabled |
| PASS | pick list: x on right pane unticks |
| PASS | pick list: filter hides non-matching items |
| PASS | local time: rewritten to viewer locale |
| PASS | theme switch toggles .dark on <html> and iframes |
| PASS | sidebar: starts expanded (16rem) |
| PASS | sidebar: trigger collapses to icon strip and expands again |
| PASS | sidebar: rail button collapses |
| PASS | sidebar: labels hidden (sr-only) when collapsed; active item has aria-current |
| PASS | app shell: collapse button toggles fc-collapsed + cookie |
| PASS | app shell: user menu popover opens; Escape closes |
| PASS | app shell: nav group <details> toggles |
| PASS | sidebar mobile: panel hidden, trigger opens sheet, Escape closes |
| PASS | sidebar mobile: close button and backdrop close |
| PASS | browser console: no errors/warnings |

## Added 2026-12-03

The section "Added 2026-12-03", checked on 2026-12-03 in Chrome with scripted events in the page (not the Playwright suite above), Datastar 1.0.5, light and dark. **37 passed, 0 failed**; the browser console had no errors or warnings.

| Result | Check |
|---|---|
| PASS | number input: the buttons step by the input's step and dispatch `input` and `change` each time |
| PASS | number input: stepping stops at `max` |
| PASS | tag input: Enter adds what is typed, split on commas and trimmed, and clears the entry |
| PASS | tag input: a value already in the list is not added twice |
| PASS | tag input: a new tag posts under the control's name and its remove button is named "Remove {tag}" |
| PASS | tag input: the remove button removes its tag |
| PASS | tag input: Backspace in an empty entry removes the last tag |
| PASS | tag input: Enter in an empty entry is not prevented (the form submits) |
| PASS | tag input: a comma is prevented and adds the tag |
| PASS | tag input: typed markup becomes text, not elements |
| PASS | file upload: dragover is prevented and marks the zone; leaving unmarks it |
| PASS | file upload: a drop on a single-file input sets the first file and dispatches `change` |
| PASS | file upload: a drop on a `multiple` input sets every file |
| PASS | file upload: a file above `maxBytes` makes the input invalid with the catalog's message |
| PASS | file upload: choosing a file within the limit clears the error |
| PASS | stepper: steps before the current one are complete and linked; the current one has `aria-current="step"` |
| PASS | tree: the branches above the current page's node are open, the others closed |
| PASS | context menu: `contextmenu` on the region is prevented and opens the popover at the pointer |
| PASS | context menu: focus moves to the first item |
| PASS | context menu: near the edge the menu is kept 8px inside the viewport |
| PASS | command palette: Ctrl+K opens it as a modal with focus in the search box |
| PASS | command palette: ⌘K opens it |
| PASS | command palette: typing filters the items by label and keywords |
| PASS | command palette: a heading hides while none of its items match |
| PASS | command palette: "No matches" shows when nothing matches |
| PASS | command palette: Arrow Down moves to the first and then the next visible item |
| PASS | command palette: Arrow Up from the first item returns to the search box |
| PASS | command palette: closing clears the search text |
| PASS | command palette: a click on the mask closes it |
| PASS | calendar (links): 31 day links for December 2026; the selected day has `aria-current="date"` |
| PASS | calendar (links): today's name ends with ", Today" |
| PASS | calendar (form): one radio per day under one name; the selected day is checked |
| PASS | calendar (form): days before `min` are disabled |
| PASS | calendar (form): choosing a day posts its date |
| PASS | charts: series colours resolve in the light and in the dark theme, on bars, lines and legend swatches |
| PASS | charts: the data table is present and closed until asked for |
| PASS | browser console: no errors/warnings |

Looked at, not scripted: the layout of every example in both themes (screenshots).

Not covered: Firefox, Safari, screen readers, touch, a real backend (the Datastar action patterns were separately verified against a throwaway mock SSE server).

## Design tokens: the look did not change (2026-12-04)

Contract `server-rendered-ui.md` section 18 rule 4. The `fc-*` raw colours, shadows and radii became tokens. Checked
with Playwright in Chromium: the computed style (colours, backgrounds, borders, radii, shadows, outlines, fonts,
sizes, spacing, fill, stroke; colours compared as the RGBA a canvas paints) of every element of every golden fixture
(98 directories) plus one element per `fc-*` class, with `::before`, `::after`, `::placeholder`, `::backdrop` and
`::file-selector-button`, light and dark, plain, every element hovered and every element focused (forced through the
DevTools protocol), transitions off, at 1280px and (shell and classes) at 600px, under `framework-ui`'s `kit.css`
before and after: 5,242,188 and 1,290,300 values. Equal everywhere except four dark-mode rules where an old dark
override had outweighed a rule by specificity, against the light look, and now does not:

| Where | Before (dark) | After (dark, as light) |
|---|---|---|
| the danger zone's section title (`form-section/danger`) | ordinary title colour | red (`--fc-danger`) |
| a disabled menu item, hovered (`context-menu/default`) | hover colours | no hover |
| a disabled danger row action, hovered (`row-actions/disabled`) | red wash | no hover |
| the pressed theme choice, hovered (`user-menu/theme`) | hover wash | the card colour |

The gallery's "Example theme" switch (or `?example-theme`) links `theme/example-theme.css` after the kit: checked
in Chromium, `--primary` is the theme's in light and dark, the radii follow, no console error.

## Gallery layout (2026-12-05)

The gallery's chrome changed (a top bar, a sidebar of sections with the current section's examples, a box that finds
an example by name, a wider page column, a link on every example); the component markup and its order did not. Checked
by hand in Chrome at 1728px, with Datastar 1.0.5, not with the Playwright suite above (which was not run again):

| Result | Check |
|---|---|
| PASS | the sidebar marks the section in view while the page scrolls, and lists that section's examples |
| PASS | the find box shows only the sections and examples whose name contains the text; "No example has that name." when none does; clearing it restores the list |
| PASS | Dark and Example theme switch the page; `?theme=dark` and `?example-theme` set them on load |
| PASS | the two shells in their iframes follow Dark |
| PASS | list page: a click on a row opens the drawer over the page and the top bar; Escape closes it |
| PASS | dialog (frosted): opens as a modal above the chrome; Escape closes |
| PASS | at 420px the page does not scroll sideways: the switches wrap to a second row, the sections become a strip above the page, a wide table scrolls inside its card |
| PASS | browser console: no errors |

### How to use the kit (2026-12-06)

The intro has a block that says what a reader adds to an application: the Go module and the Java dependency, one
component call in each (the Go call is `go/ui/fwui/adminui/admin.templ`'s, the Java one `DocumentedCallsTest`'s), and
links to the docs site's set-up guide. The sidebar's first entry goes to it. Looked at in Chrome, light and dark, at
1512px; the two columns become one under 960px (the rule is in `gallery.css`, not looked at).

## The kit's own look (2026-12-05)

The default token values changed (contract section 18 rule 4a), with the tag, the badge and the list header. This is a
change of look, so the comparison of 2026-12-04 (equal computed styles before and after) does not apply: what was
checked is that the new values arrive. In Chrome, from `dist/kit.css` rebuilt by `./build.sh`, light and dark
(computed styles read with `getComputedStyle`; a control's colours read after its 0.15s transition):

| Result | Check |
|---|---|
| PASS | `html` is 14px; the body is `--background` and `--foreground` in both modes (`#f6f8fb` and `#1c3148`; `#0b1a2a` and `#dfe7ef`) |
| PASS | a control's text is 13px: the button, the input and the hand-built `fc-btn` and `fc-input` (`--text-sm`); the primary button is 28px high, a 6px radius, white on `#0967d2` |
| PASS | `fc-input` and the input's border are `--field-border` and `--input` (`#748ca4`), a 6px radius |
| PASS | `fc-tag-success`: the tint and the text of `--fc-tag-success-*` in both modes, a pill (`--fc-radius-tag`), semibold, 12px |
| PASS | the badge's `destructive` variant: `--fc-tag-danger-bg` and `--fc-tag-danger-fg`, a pill; `success-solid`: white on `--success` (light), `--success-foreground` on `--success` (dark) |
| PASS | the list header (the data table's head): 12px, `--muted-foreground`, no capitals, no letter spacing |
| PASS | a dialog opens with a 12px radius and its shadow; the sidebar and the app shell are flat navy in their iframes, in both modes |
| PASS | Example theme, light and dark: `--primary` and the primary tag's pair are the theme's (`#818cf8` and `#a5b4fc` in dark), the tag's radius follows (3px) |
| PASS | the page is as wide as the window (no sideways scroll); browser console: no errors |

Contrast of the default values, computed (WCAG 2.x relative luminance), not measured in the browser: white on
`--primary`, `--success`, `--info`, `--warning` and `--destructive` in the light mode is 5.41, 4.99, 5.59, 4.60 and
5.54; the dark mode's foregrounds on the same five fills are 6.12, 6.91, 7.03, 6.32 and 5.97; each tag pair is 5.75 or
better in the light mode and 6.2 or better on the card in the dark mode; `--muted-foreground` is 5.16 on the card,
4.85 on the page and 4.66 on a hovered row (light); `--field-border` is 3.48 on the card and 3.27 on the page (light),
3.53 and 3.93 (dark). Not better than before: the hand-built solid buttons in the dark mode (`--fc-success`,
`--fc-info`, `--fc-warn`, `--fc-danger` under white text) read 3.5 to 3.9, and the filter count (`fc-badge`: white on
the dark mode's `--primary`) 2.6.

axe on real pages (`make -C go e2e-orders-templ`: the Go demo's list, its drawer, its create dialog with errors, and
the list in dark; Chromium, axe-core 4.13, WCAG 2.1 A and AA): no colour-contrast finding, where the look before had
nine. The first run found two, both in the app shell, which axe could not measure over the old gradient: the group
labels (3.56:1) and the current item's label (4.29:1). The label's ink went from 40 % to 55 % (5.4:1) and
`--fc-sidebar-accent` from `#5ba3f0` to `#74b4f6` (5.0:1 on its own 15 % wash); the check's allowance for
colour contrast is gone (`examples/orders-demo-jte/e2e/browser-check.mjs`). The same check against the Java demo was
not run.

Not run again: the Playwright interaction suite at the top of this file, and the screenshots in `gallery/screenshots/`,
which still show the look before this change.
