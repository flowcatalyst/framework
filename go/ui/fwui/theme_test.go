package fwui_test

import (
	"context"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/flowcatalyst/framework/go/fw"
	"github.com/flowcatalyst/framework/go/ui/fwui"
	"github.com/flowcatalyst/framework/go/ui/theme"
	"github.com/flowcatalyst/framework/go/ui/views"
)

var linkRe = regexp.MustCompile(`<link rel="stylesheet" href="([^"]+)"`)

func links(body string) []string {
	var out []string
	for _, m := range linkRe.FindAllStringSubmatch(body, -1) {
		out = append(out, m[1])
	}
	return out
}

func TestTheThemeAndAClientsOverrideThroughTheModule(t *testing.T) {
	var seen atomic.Value
	source := func(_ context.Context, cx fw.Context) (views.ClientTheme, error) {
		seen.Store(cx.Client().String())
		return views.ClientTheme{Tokens: theme.Values{
			Root: map[string]string{"--primary": "#1d4ed8"}, Dark: map[string]string{"--primary": "#60a5fa"},
		}}, nil
	}
	files := fstest.MapFS{"app-theme.css": {Data: []byte(":root { --radius-md: 6px; }\n")}}
	r := mustStart(t, setup{opts: []fwui.Option{fwui.WithTheme(files, "app-theme.css"), fwui.WithClientTheme(source)}})

	page := r.send("GET", "/orders", "")
	got := links(page.body())
	if len(got) != 3 || !strings.HasPrefix(got[0], "/fw-ui/kit.css?v=") || !strings.HasPrefix(got[1], "/fw-ui/app-theme.css?v=") ||
		!strings.HasPrefix(got[2], "/fw-ui/client/theme.css?v=") {
		t.Fatalf("stylesheets %v", got)
	}
	if s, _ := seen.Load().(string); s == "" {
		t.Fatal("the source was not given the request's client")
	}
	css := r.send("GET", got[2], "")
	if css.Code != 200 || css.body() != ":root{--primary:#1d4ed8}\n.dark{--primary:#60a5fa}\n" {
		t.Fatalf("client stylesheet %d %q", css.Code, css.body())
	}
	// The stylesheet's route resolves the context: without a session there is no client, so no stylesheet.
	r.cookie = ""
	if anon := r.send("GET", got[2], ""); anon.Code != 401 {
		t.Fatalf("anonymous stylesheet: %d", anon.Code)
	}
}

func TestWithoutTheOptionsNoRouteAndNoLink(t *testing.T) {
	r := mustStart(t, setup{})
	if got := links(r.send("GET", "/orders", "").body()); len(got) != 1 {
		t.Fatalf("stylesheets %v", got)
	}
	if got := r.send("GET", "/fw-ui/client/theme.css", ""); got.Code != 404 {
		t.Fatalf("the client stylesheet route answered %d without the option", got.Code)
	}
}

func TestABadThemeFileFailsTheBuild(t *testing.T) {
	files := fstest.MapFS{"app-theme.css": {Data: []byte("body { color: red; }")}}
	if _, err := start(t, setup{opts: []fwui.Option{fwui.WithTheme(files, "app-theme.css")}}); err == nil ||
		!strings.Contains(err.Error(), "app-theme.css") {
		t.Fatalf("got %v", err)
	}
}
