package app_test

import (
	"net/url"
	"strings"
	"testing"

	"example.com/sample/service/app"

	"example.com/sample/service/sampleitem"
)

// The JSON operations and the pages through the whole pipeline: the session, the permission check,
// validation, the handler, the use case, the database.

var (
	viewer = app.Viewer.PlatformName()
	editor = app.Editor.PlatformName()
	admin  = app.Application + ":admin"
)

func TestTheOperationsOpenAndListItemsOfTheCallersClientOnly(t *testing.T) {
	s := startSite(t, nil)
	acme := s.person("acme", editor)
	opened := s.postJSON("/api/sample-items", acme, `{"title":"From the API"}`)
	if opened.status != 201 {
		t.Fatalf("open: %d %s", opened.status, opened.body)
	}
	if v := opened.json(t); v["title"] != "From the API" || v["status"] != "OPEN" || v["version"] != float64(1) {
		t.Errorf("opened %v", v)
	}
	if list := s.getJSON("/api/sample-items?status=OPEN", acme); list.status != 200 || !strings.Contains(list.body, "From the API") {
		t.Errorf("list: %d %s", list.status, list.body)
	}
	if other := s.getJSON("/api/sample-items", s.person("other", viewer)); other.status != 200 || strings.Contains(other.body, "From the API") {
		t.Errorf("another client's list: %d %s", other.status, other.body)
	}
}

func TestAListIsPagedByCursor(t *testing.T) {
	s := startSite(t, nil)
	acme := s.person("acme", editor)
	for _, title := range []string{"one", "two", "three"} {
		if a := s.postJSON("/api/sample-items", acme, `{"title":"`+title+`"}`); a.status != 201 {
			t.Fatalf("open: %d %s", a.status, a.body)
		}
	}
	first := s.getJSON("/api/sample-items?limit=2", acme).json(t)
	next, ok := first["nextCursor"].(string)
	if !ok || len(first["items"].([]any)) != 2 { //nolint:forcetypeassert // the page's items are a list
		t.Fatalf("first page %v", first)
	}
	last := s.getJSON("/api/sample-items?limit=2&after="+url.QueryEscape(next), acme).json(t)
	if _, more := last["nextCursor"]; more || len(last["items"].([]any)) != 1 { //nolint:forcetypeassert // as above
		t.Errorf("last page %v", last)
	}
}

func TestABadBodyIsAnsweredWithItsFieldAndEachDeclaredError(t *testing.T) {
	s := startSite(t, nil)
	acme := s.person("acme", editor)
	blank := s.postJSON("/api/sample-items", acme, `{"title":""}`)
	if blank.status != 400 || !strings.Contains(blank.body, `"title"`) {
		t.Errorf("blank title: %d %s", blank.status, blank.body)
	}
	long := s.postJSON("/api/sample-items", acme, `{"title":"`+strings.Repeat("x", sampleitem.TitleMax+1)+`"}`)
	if long.status != 400 || !strings.Contains(long.body, `"title"`) {
		t.Errorf("long title: %d %s", long.status, long.body)
	}
	if a := s.getJSON("/api/sample-items?after=nonsense", acme); a.status != 400 || a.json(t)["error"] != sampleitem.BadCursor {
		t.Errorf("a bad cursor: %d %s", a.status, a.body)
	}
}

func TestWithoutThePermissionItIs403AndWithoutASessionItIs401(t *testing.T) {
	s := startSite(t, nil)
	if a := s.postJSON("/api/sample-items", s.person("acme", viewer), `{"title":"No"}`); a.status != 403 {
		t.Errorf("a viewer opened: %d %s", a.status, a.body)
	}
	if a := s.getJSON("/api/sample-items", s.person("acme")); a.status != 403 {
		t.Errorf("no role listed: %d %s", a.status, a.body)
	}
	if a := s.getJSON("/api/sample-items", ""); a.status != 401 {
		t.Errorf("no session: %d %s", a.status, a.body)
	}
	if a := s.page("/sample-items", ""); a.status != 302 || !strings.HasPrefix(a.header.Get("Location"), "/auth/login") {
		t.Errorf("a page without a session: %d %s", a.status, a.header.Get("Location"))
	}
}

func TestThePagesListOpenAndClose(t *testing.T) {
	s := startSite(t, nil)
	acme := s.person("acme", editor)
	if a := s.page("/sample-items", acme); a.status != 200 || !strings.Contains(a.body, "open-sample-item") {
		t.Fatalf("list page: %d", a.status)
	}
	opened := s.postForm("/sample-items", acme, "title=From+the+form")
	if opened.status != 303 {
		t.Fatalf("open form: %d %s", opened.status, opened.body)
	}
	detail := opened.header.Get("Location")
	if a := s.page(detail, acme); a.status != 200 || !strings.Contains(a.body, "From the form") || !strings.Contains(a.body, "close-sample-item") {
		t.Fatalf("detail page %s: %d", detail, a.status)
	}
	if a := s.postForm(detail+"/close", acme, ""); a.status != 303 || a.header.Get("Location") != detail {
		t.Fatalf("close: %d %s", a.status, a.header.Get("Location"))
	}
	if a := s.page(detail, acme); strings.Contains(a.body, "close-sample-item") {
		t.Error("a closed item still offers to close")
	}
	if a := s.page("/sample-items/sampleitem_0000000000000", acme); a.status != 404 {
		t.Errorf("a missing item: %d", a.status)
	}
}

func TestABadFormShowsItsErrorNextToTheField(t *testing.T) {
	s := startSite(t, nil)
	a := s.postForm("/sample-items", s.person("acme", editor), "title=")
	if a.status != 422 || !strings.Contains(a.body, "open-sample-item-title-err") {
		t.Errorf("bad form: %d", a.status)
	}
}

func TestAPageWithoutThePermissionIsRefused(t *testing.T) {
	s := startSite(t, nil)
	if a := s.page("/sample-items", s.person("acme")); a.status != 403 {
		t.Errorf("list page without a role: %d", a.status)
	}
	if a := s.postForm("/sample-items", s.person("acme", viewer), "title=No"); a.status != 403 {
		t.Errorf("a viewer's form: %d", a.status)
	}
}

func TestTheAdminSectionCountsTheClientsItems(t *testing.T) {
	s := startSite(t, nil)
	if a := s.postJSON("/api/sample-items", s.person("acme", editor), `{"title":"Counted"}`); a.status != 201 {
		t.Fatal(a.body)
	}
	boss := s.person("acme", admin)
	if a := s.getJSON("/api/admin/sample-items/overview", boss); a.status != 200 || !strings.Contains(a.body, `"total":1`) {
		t.Errorf("overview: %d %s", a.status, a.body)
	}
	if a := s.page("/admin/sample-items", boss); a.status != 200 || !strings.Contains(a.body, "sample-items-admin-counts") {
		t.Errorf("admin page: %d", a.status)
	}
	if a := s.page("/admin", boss); a.status >= 400 {
		t.Errorf("admin index: %d", a.status)
	}
	if a := s.getJSON("/api/admin/sample-items/overview", s.person("acme", editor)); a.status != 403 {
		t.Errorf("overview for an editor: %d", a.status)
	}
	if a := s.page("/admin/sample-items", s.person("acme", editor)); a.status != 403 {
		t.Errorf("admin page for an editor: %d", a.status)
	}
}
