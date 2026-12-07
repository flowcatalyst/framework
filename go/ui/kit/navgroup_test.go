package kit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func renderShellPart(t *testing.T, p AppShellProps) string {
	t.Helper()
	var sb strings.Builder
	if err := AppShell(p).Render(context.Background(), &sb); err != nil {
		t.Fatal(err)
	}
	return sb.String()
}

func renderSidebar(t *testing.T, p AppShellProps) string {
	t.Helper()
	var sb strings.Builder
	if err := AppSidebar(p).Render(context.Background(), &sb); err != nil {
		t.Fatal(err)
	}
	return sb.String()
}

// testNav is one page at the top level and three sections; the current page is in the second section.
func testNav(current string) []NavGroup {
	item := func(label, href string) NavItem {
		return NavItem{Label: label, Href: href, Icon: "list", Current: href == current}
	}
	return []NavGroup{
		{Items: []NavItem{item("Dashboard", "/")}},
		{Label: "Identity & Access", Icon: "users", Items: []NavItem{item("Users", "/users"), item("Roles", "/roles")}},
		{Label: "Messaging", Icon: "inbox", Items: []NavItem{item("Events", "/events"), item("Pools", "/pools")}},
		{Label: "Mail", Key: "post", Items: []NavItem{item("Deliveries", "/mail")}},
	}
}

func TestNavKey(t *testing.T) {
	for _, c := range []struct {
		g    NavGroup
		want string
	}{
		{NavGroup{Label: "Identity & Access"}, "identity-access"},
		{NavGroup{Label: "Mail", Key: "post"}, "post"},
		{NavGroup{Label: "  Reference   data "}, "reference-data"},
		{NavGroup{Label: "Ünïcode 9"}, "n-code-9"},
	} {
		if got := NavKey(c.g); got != c.want {
			t.Errorf("NavKey(%+v) = %q, want %q", c.g, got, c.want)
		}
	}
	if NavKey(NavGroup{Label: "-"}) == NavNone {
		t.Error("a section's key must never be the cookie's value for no section")
	}
}

// The open section on load: the current page's; else the stored one; else the first.
func TestNavInitialOpen(t *testing.T) {
	for _, c := range []struct {
		name, current, stored, want string
	}{
		{"the current page's section wins over the stored one", "/pools", "identity-access", "messaging"},
		{"the current page's section opens though every section was closed", "/pools", NavNone, "messaging"},
		{"a top-level page keeps the stored section", "/", "post", "post"},
		{"a top-level page keeps every section closed", "/", NavNone, ""},
		{"nothing stored opens the first section", "/", "", "identity-access"},
		{"a stored key that is no section is ignored", "/", "gone", "identity-access"},
	} {
		if got := NavInitialOpen(testNav(c.current), c.stored); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	if got := NavInitialOpen([]NavGroup{{Items: []NavItem{{Label: "A"}}}}, ""); got != "" {
		t.Errorf("no sections: got %q", got)
	}
}

// The page is drawn as it will stay: the open section's pages are shown, every other section's carry
// display: none, and each button's aria-expanded says which, all in the HTML.
func TestSectionStateIsRendered(t *testing.T) {
	out := renderSidebar(t, AppShellProps{Nav: testNav("/pools"), NavOpen: "identity-access"})
	doc := parse(t, out)

	open := map[string]bool{}
	for _, d := range find(doc, "div") {
		if !strings.Contains(attr(d, "class"), "fc-nav-section-items") {
			continue
		}
		open[attr(d, "id")] = attr(d, "style") == ""
		if s := attr(d, "style"); s != "" && s != "display: none" {
			t.Errorf("%s: unexpected style %q", attr(d, "id"), s)
		}
	}
	want := map[string]bool{"fc-nav-sec-identity-access": false, "fc-nav-sec-messaging": true, "fc-nav-sec-post": false}
	for id, w := range want {
		if got, ok := open[id]; !ok || got != w {
			t.Errorf("section %s shown = %v (present %v), want %v", id, got, ok, w)
		}
	}
	for _, b := range find(doc, "button") {
		if !strings.Contains(attr(b, "class"), "fc-nav-section-btn") {
			continue
		}
		sec := attr(b, "aria-controls")
		if got, w := attr(b, "aria-expanded"), map[bool]string{true: "true", false: "false"}[want[sec]]; got != w {
			t.Errorf("%s: aria-expanded %q, want %q", sec, got, w)
		}
	}
	if !strings.Contains(out, `data-signals="{&#34;navOpen&#34;:&#34;messaging&#34;}"`) {
		t.Errorf("the nav's signal should start as the open section: %s", out)
	}
	if !strings.Contains(out, `class="fc-nav-section fc-nav-section-current"`) {
		t.Error("the section holding the current page should be marked")
	}
}

// A section has a button for the full sidebar and one for the collapsed sidebar, which opens its
// fly-out; the fly-out lists the same pages and marks the current one.
func TestSectionRailAndFlyout(t *testing.T) {
	out := renderShellPart(t, AppShellProps{Nav: testNav("/pools")})
	doc := parse(t, out)
	rails := map[string]string{}
	for _, b := range find(doc, "button") {
		if strings.Contains(attr(b, "class"), "fc-nav-rail-btn") {
			rails[attr(b, "popovertarget")] = attr(b, "title")
		}
	}
	if len(rails) != 3 || rails["fc-nav-fly-messaging"] != "Messaging" || rails["fc-nav-fly-post"] != "Mail" {
		t.Fatalf("rail buttons: %v", rails)
	}
	flyouts := 0
	for _, d := range find(doc, "div") {
		if !strings.Contains(attr(d, "class"), "fc-nav-flyout") || attr(d, "class") != "fc-nav-flyout" {
			continue
		}
		flyouts++
		if _, ok := rails[attr(d, "id")]; !ok {
			t.Errorf("fly-out %s has no button", attr(d, "id"))
		}
		if !hasAttr(d, "popover") {
			t.Errorf("fly-out %s is not a popover", attr(d, "id"))
		}
		if attr(d, "id") != "fc-nav-fly-messaging" {
			continue
		}
		if attr(d, "aria-label") != "Messaging" {
			t.Errorf("fly-out label %q", attr(d, "aria-label"))
		}
		var hrefs []string
		current := ""
		for _, a := range find([]*html.Node{d}, "a") {
			hrefs = append(hrefs, attr(a, "href"))
			if attr(a, "aria-current") == "page" {
				current = attr(a, "href")
			}
		}
		if strings.Join(hrefs, ",") != "/events,/pools" || current != "/pools" {
			t.Errorf("fly-out pages %v, current %q", hrefs, current)
		}
	}
	if flyouts != 3 {
		t.Errorf("%d fly-outs, want 3", flyouts)
	}
	// A section that names no icon gets the default one, in both buttons and the fly-out's heading.
	if n := strings.Count(out, "#i-"+navSectionIconDefault+`"`); n != 3 {
		t.Errorf("the default section icon is drawn %d times, want 3", n)
	}
}

// A navigation of top-level pages only has no section machinery.
func TestNoSections(t *testing.T) {
	out := renderShellPart(t, AppShellProps{Nav: []NavGroup{{Items: []NavItem{{Label: "X", Href: "/x", Icon: "list"}}}}})
	for _, not := range []string{"navOpen", "fc-nav-section", "fc-nav-flyout", "fc-nav-rail-btn"} {
		if strings.Contains(out, not) {
			t.Errorf("a navigation without sections should not render %s", not)
		}
	}
	if !strings.Contains(out, `class="fc-nav-item"`) {
		t.Error("the page's row is missing")
	}
}

// The navigation is drawn at the stored scroll offset, and only then.
func TestNavScrollIsRendered(t *testing.T) {
	if out := renderSidebar(t, AppShellProps{Nav: testNav("/"), NavScroll: 174}); !strings.Contains(out, `style="--fc-nav-scroll: 174px`) {
		t.Errorf("offset not rendered: %s", out)
	}
	if out := renderSidebar(t, AppShellProps{Nav: testNav("/")}); strings.Contains(out, "--fc-nav-scroll:") {
		t.Error("no offset should render no style")
	}
	if out := renderSidebar(t, AppShellProps{Nav: testNav("/"), NavScroll: navScrollMax * 2}); !strings.Contains(out, `--fc-nav-scroll: 100000px`) {
		t.Error("the rendered offset should be bounded")
	}
}

// The cookies are read as data: anything that is not a number in range is no offset, and the stored
// section is only ever compared with the sections' keys.
func TestNavCookies(t *testing.T) {
	req := func(cookies ...*http.Cookie) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		return r
	}
	for value, want := range map[string]int{"174": 174, "0": 0, "-5": 0, "1e3": 0, "174px": 0, "": 0, "999999999": 0} {
		if got := NavScrollFromRequest(req(&http.Cookie{Name: NavScrollCookie, Value: value})); got != want {
			t.Errorf("fc_nav_scroll=%q: got %d, want %d", value, got, want)
		}
	}
	if got := NavScrollFromRequest(req()); got != 0 {
		t.Errorf("no cookie: got %d", got)
	}
	if got := NavOpenFromRequest(req(&http.Cookie{Name: NavCookie, Value: "messaging"})); got != "messaging" {
		t.Errorf("fc_nav: got %q", got)
	}
	hostile := `"><script>alert(1)</script>`
	out := renderSidebar(t, AppShellProps{Nav: testNav("/"), NavOpen: hostile})
	if strings.Contains(out, "<script>") || strings.Contains(out, "alert(1)") {
		t.Error("a stored section that is not a key must not reach the page")
	}
}

// A collapsed page carries the class itself, beside the theme's, so it is drawn collapsed before
// Datastar runs.
func TestCollapsedClassIsRendered(t *testing.T) {
	if got := ShellHTMLAttrs(true)["class"]; got != "fc-collapsed" {
		t.Errorf("collapsed class %v", got)
	}
	if _, ok := ShellHTMLAttrs(false)["class"]; ok {
		t.Error("an expanded page should render no class")
	}
	if got := ShellHTMLAttrs(true)["data-signals:sidebar-collapsed"]; got != "true" {
		t.Errorf("collapsed signal %v", got)
	}
	both := HTMLAttrs(ThemeHTMLAttrs(ThemeDark, true), ShellHTMLAttrs(true))
	if got := both["class"]; got != "dark fc-collapsed" {
		t.Errorf("joined class %q", got)
	}
	if both["data-class:dark"] != "$dark" || both["data-class:fc-collapsed"] != "$sidebarCollapsed" {
		t.Errorf("joined attributes lost one: %v", both)
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(&http.Cookie{Name: SidebarCookie, Value: "collapsed"})
	r.AddCookie(&http.Cookie{Name: ThemeCookie, Value: "dark"})
	if got := (Look{}).HTMLAttrs(r, true)["class"]; got != "dark fc-collapsed" {
		t.Errorf("Look.HTMLAttrs class %q", got)
	}
	if got := (Look{}).HTMLAttrs(r, false)["class"]; got != "dark" {
		t.Errorf("without a shell: class %q", got)
	}
}
