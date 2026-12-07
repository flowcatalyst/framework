package kit

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/a-h/templ"
)

// The sidebar's navigation (app-shell.md, Navigation): pages, and sections that hold pages. A group
// without a label is pages at the top level; a group with one is a section. The sections are an
// accordion: one is open at a time, and the one that holds the current page is open when the page
// loads. On the collapsed sidebar a section is its icon, which opens a fly-out of its pages.
//
// Everything a page shows on load is in its HTML (which section is open, the collapsed class), so
// nothing moves when Datastar starts.

// NavCookie is the cookie a section's button writes: the key of the section the person left open, or
// NavNone when they closed every one. The server reads it (NavOpenFromRequest) to render the next page
// with the same section open; it is used only on a page that is in no section, because a page in a
// section opens its own.
const NavCookie = "fc_nav"

// NavNone is NavCookie's value for "every section closed". A section's key is never this (NavKey
// yields letters, digits and inner dashes).
const NavNone = "-"

// NavOpenSignal is the Datastar signal holding the key of the open section ("" for none), on <nav>.
const NavOpenSignal = "navOpen"

// NavScrollCookie is the cookie holding the navigation's scroll offset in CSS pixels, written as the
// navigation is scrolled or clicked. The server renders the next page's navigation at that offset
// (NavScrollFromRequest, AppShellProps.NavScroll), so a long navigation is drawn where it was left and
// the entry that was clicked stays under the pointer.
const NavScrollCookie = "fc_nav_scroll"

// navScrollMax bounds the offset the server renders from the cookie.
const navScrollMax = 100000

// navScrollVar is the custom property that carries the rendered offset on <nav>: the stylesheet pulls
// the navigation's content up by it until Datastar turns it into the element's real scroll offset.
const navScrollVar = "--fc-nav-scroll"

// navSectionIconDefault is the icon of a section that names none.
const navSectionIconDefault = "folder"

// navSections are the groups that are sections (they have a label).
func navSections(groups []NavGroup) []NavGroup {
	var out []NavGroup
	for _, g := range groups {
		if g.Label != "" {
			out = append(out, g)
		}
	}
	return out
}

// NavKey is a section's key: its Key, else its label, as a slug ("Identity & Access" is
// "identity-access").
func NavKey(g NavGroup) string {
	k := g.Key
	if k == "" {
		k = g.Label
	}
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(k) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
		} else {
			dash = true
		}
	}
	return b.String()
}

// navSectionIcon is a section's icon, the default when it names none.
func navSectionIcon(g NavGroup) string {
	if g.Icon == "" {
		return navSectionIconDefault
	}
	return g.Icon
}

// NavSectionID is the id of a section's pages in the full sidebar, the target of its button's
// aria-controls.
func NavSectionID(key string) string { return "fc-nav-sec-" + key }

// NavSectionButtonID is the id of a section's button in the full sidebar: its label names the group of
// the section's pages (aria-labelledby).
func NavSectionButtonID(key string) string { return "fc-nav-btn-" + key }

// NavFlyoutID is the id of a section's fly-out (a popover) on the collapsed sidebar.
func NavFlyoutID(key string) string { return "fc-nav-fly-" + key }

// NavGroupHasCurrent reports whether the group contains the page's own entry.
func NavGroupHasCurrent(g NavGroup) bool {
	for _, it := range g.Items {
		if it.Current {
			return true
		}
	}
	return false
}

// NavInitialOpen is the key of the section that is open when the page loads ("" for none): the one
// holding the current page; else the stored choice (NavCookie's value: a section's key, or NavNone);
// else the first section. A stored key that is no longer a section is ignored.
func NavInitialOpen(groups []NavGroup, stored string) string {
	sections := navSections(groups)
	for _, g := range sections {
		if NavGroupHasCurrent(g) {
			return NavKey(g)
		}
	}
	if stored == NavNone {
		return ""
	}
	if stored != "" {
		for _, g := range sections {
			if NavKey(g) == stored {
				return stored
			}
		}
	}
	if len(sections) > 0 {
		return NavKey(sections[0])
	}
	return ""
}

// NavSignalsJSON is the nav's data-signals value: the open section.
func NavSignalsJSON(groups []NavGroup, stored string) string {
	b, _ := json.Marshal(map[string]string{NavOpenSignal: NavInitialOpen(groups, stored)})
	return string(b)
}

// jsString is s as a JavaScript string literal (JSON: double-quoted, with <, > and & escaped). It is
// only ever given a section's key, which is letters, digits and dashes.
func jsString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// The expressions below are Datastar expressions: each runs as a function body whose last statement
// is returned, so none ends in a block (one that would ends with "; true"), and "$" is used only for
// signals.

// NavToggleExpr opens a section, closing the one that was open, or closes it when it is the open one,
// and stores the choice in NavCookie.
func NavToggleExpr(key string) string {
	k := jsString(key)
	return "$" + NavOpenSignal + " = $" + NavOpenSignal + " === " + k + " ? '' : " + k + "; " +
		"document.cookie = '" + NavCookie + "=' + ($" + NavOpenSignal + " || '" + NavNone + "') + '" + cookieTail + "'"
}

// NavOpenExpr is the show condition of a section's pages.
func NavOpenExpr(key string) string { return "$" + NavOpenSignal + " === " + jsString(key) }

// NavExpandedExpr is a section button's aria-expanded.
func NavExpandedExpr(key string) string {
	return "$" + NavOpenSignal + " === " + jsString(key) + " ? 'true' : 'false'"
}

// navScrollInitExpr runs when the navigation (el) is set up. The server drew the navigation at the
// stored offset by pulling its content up (navScrollVar); this makes that the element's real scroll
// offset, in one step, so nothing moves on screen. It then brings the current page's entry into view
// if it is not (the first visit, or a page reached some other way than the navigation).
const navScrollInitExpr = "const o = parseInt(el.style.getPropertyValue('" + navScrollVar + "')) || 0; " +
	"el.style.removeProperty('" + navScrollVar + "'); " +
	"el.scrollTop = o; " +
	"const c = el.querySelector('[aria-current=\"page\"]'); " +
	"const r = c && c.getClientRects().length ? c.getBoundingClientRect() : null; " +
	"const n = el.getBoundingClientRect(); " +
	"r && r.top < n.top && (el.scrollTop -= n.top - r.top + 8); " +
	"r && r.bottom > n.bottom && (el.scrollTop += r.bottom - n.bottom + 8); " +
	"true"

// navScrollSaveExpr stores the navigation's (el's) scroll offset in NavScrollCookie. It runs on a
// click in the navigation, before the browser asks for the next page, and shortly after a scroll.
const navScrollSaveExpr = "document.cookie = '" + NavScrollCookie + "=' + Math.round(el.scrollTop) + '" + cookieTail + "'"

// navScrollStyle is the <nav>'s style attribute for a rendered offset; none for 0.
func navScrollStyle(offset int) templ.Attributes {
	if offset <= 0 {
		return nil
	}
	if offset > navScrollMax {
		offset = navScrollMax
	}
	return templ.Attributes{"style": navScrollVar + ": " + strconv.Itoa(offset) + "px"}
}

// flyoutBeforeToggleExpr places a section's fly-out (el) beside the button that opens it, before it
// is shown: 10px right of the collapsed sidebar, its heading level with the button. The button
// carries data-open while the fly-out is open, for its style.
const flyoutBeforeToggleExpr = "const b = document.querySelector('[popovertarget=\"' + el.id + '\"]'); " +
	"b && b.toggleAttribute('data-open', evt.newState === 'open'); " +
	"evt.newState === 'open' && !!b && (el.style.left = (b.getBoundingClientRect().right + 10) + 'px', el.style.top = (b.getBoundingClientRect().top - 7) + 'px'); " +
	"true"

// flyoutToggleExpr keeps an open fly-out 8px inside the window's bottom edge.
const flyoutToggleExpr = "evt.newState === 'open' && (el.style.top = Math.max(8, Math.min(parseFloat(el.style.top) || 8, document.documentElement.clientHeight - el.offsetHeight - 8)) + 'px'); true"
