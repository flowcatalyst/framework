package kit

import (
	stdhtml "html"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/a-h/templ"
	"golang.org/x/net/html"
)

// Tests for the components added on 2026-12-03 beyond what their fixtures
// hold: what each refuses (contract section 3), and the helpers.

func TestTheStepperTimelineAndCalendarRefuseAnUnknownVariant(t *testing.T) {
	for name, c := range map[string]templ.Component{
		"orientation": Stepper(StepperProps{Orientation: "diagonal"}),
		"tone":        Timeline(TimelineProps{Items: []TimelineItem{{Title: "x", Tone: "loud"}}}),
		"week start":  Calendar(CalendarProps{ID: "c", Month: "2026-12", Name: "d", WeekStart: "friday"}),
	} {
		if msg := refused(func() { render(t, c, nil) }); !strings.Contains(msg, "contract section 3 rule 5") {
			t.Errorf("%s: %q", name, msg)
		}
	}
}

func TestValidMonthAndShiftMonth(t *testing.T) {
	for _, ok := range []string{"2026-12", "0001-01", "9999-12", "2028-02"} {
		if !ValidMonth(ok) {
			t.Errorf("ValidMonth(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "2026-13", "2026-00", "0000-05", "2026-1", "26-12", "2026-12-01", "2026/12", " 2026-12", "２０２６-12", "2026-12\n"} {
		if ValidMonth(bad) {
			t.Errorf("ValidMonth(%q) = true", bad)
		}
	}
	for _, c := range []struct {
		month string
		by    int
		want  string
	}{
		{"2026-12", 1, "2027-01"},
		{"2026-12", -1, "2026-11"},
		{"2026-01", -1, "2025-12"},
		{"2026-06", 0, "2026-06"},
		{"2026-06", 18, "2027-12"},
		{"2026-06", -18, "2024-12"},
		{"0001-01", -1, ""},
		{"9999-12", 1, ""},
		{"nope", 1, ""},
	} {
		if got := ShiftMonth(c.month, c.by); got != c.want {
			t.Errorf("ShiftMonth(%q, %d) = %q, want %q", c.month, c.by, got, c.want)
		}
	}
}

func TestTheCalendarRefusesAMonthItCannotDrawAndLinkModeWithoutHref(t *testing.T) {
	href := func(date string) string { return "/d/" + date }
	for _, month := range []string{"", "2026-13", "0000-01", "2026-1", "2026-12'); alert(1)//"} {
		if msg := refused(func() { render(t, Calendar(CalendarProps{ID: "c", Month: month, Href: href}), nil) }); !strings.HasPrefix(msg, "kit: calendar: invalid month") {
			t.Errorf("month %q: %q", month, msg)
		}
	}
	if msg := refused(func() { render(t, Calendar(CalendarProps{ID: "c", Month: "2026-12"}), nil) }); !strings.Contains(msg, "Href is required in link mode") {
		t.Errorf("no href: %q", msg)
	}
	if msg := refused(func() { render(t, Calendar(CalendarProps{ID: "bad id", Month: "2026-12", Href: href}), nil) }); !strings.HasPrefix(msg, "kit: ") {
		t.Errorf("id: %q", msg)
	}
}

// A month has the weeks that hold its days: February 2027 starts on a Monday
// and has exactly four; a 31-day month starting on a Sunday (Monday first) has six.
func TestTheCalendarDrawsOnlyTheWeeksOfTheMonth(t *testing.T) {
	href := func(date string) string { return "/d/" + date }
	for month, want := range map[string]struct{ weeks, days int }{
		"2027-02": {4, 28}, "2026-12": {5, 31}, "2026-03": {6, 31}, "2028-02": {5, 29}, "1900-02": {5, 28}, "2000-02": {5, 29},
	} {
		doc := parse(t, render(t, Calendar(CalendarProps{ID: "c", Month: month, Href: href}), nil))
		if got := len(find(doc, "tr")) - 1; got != want.weeks {
			t.Errorf("%s: %d weeks, want %d", month, got, want.weeks)
		}
		if got := len(find(doc, "a")); got != want.days {
			t.Errorf("%s: %d days, want %d", month, got, want.days)
		}
	}
}

// The weekday of a date is the same whichever day the week starts on.
func TestTheCalendarNamesEachDayByItsWeekday(t *testing.T) {
	href := func(date string) string { return "/d/" + date }
	for _, start := range []WeekStart{WeekStartMonday, WeekStartSunday, WeekStartSaturday} {
		out := render(t, Calendar(CalendarProps{ID: "c", Month: "2026-12", WeekStart: start, Href: href}), nil)
		for _, want := range []string{"Tuesday 1 December 2026", "Thursday 3 December 2026", "Thursday 31 December 2026"} {
			if !strings.Contains(out, ">"+want+"<") {
				t.Errorf("week starting %s: no %q", start, want)
			}
		}
	}
}

func TestAChartRefusesWhatItCannotDraw(t *testing.T) {
	cats := []string{"a", "b"}
	one := []ChartSeries{{Label: "s", Values: []float64{1, 2}}}
	nine := make([]ChartSeries, 9)
	for i := range nine {
		nine[i] = ChartSeries{Label: "s", Values: []float64{1, 2}}
	}
	for name, c := range map[string]templ.Component{
		"nine series":       BarChart(BarChartProps{Title: "t", Categories: cats, Series: nine}),
		"too few values":    BarChart(BarChartProps{Title: "t", Categories: cats, Series: []ChartSeries{{Values: []float64{1}}}}),
		"too many values":   LineChart(LineChartProps{Title: "t", Categories: cats, Series: []ChartSeries{{Values: []float64{1, 2, 3}}}}),
		"values, no axis":   LineChart(LineChartProps{Title: "t", Series: one}),
		"not a number":      BarChart(BarChartProps{Title: "t", Categories: cats, Series: []ChartSeries{{Values: []float64{1, math.NaN()}}}}),
		"infinite":          LineChart(LineChartProps{Title: "t", Categories: cats, Series: []ChartSeries{{Values: []float64{1, math.Inf(1)}}}}),
		"beyond the limit":  BarChart(BarChartProps{Title: "t", Categories: cats, Series: []ChartSeries{{Values: []float64{1, 1e10 + 1}}}}),
		"negative, stacked": BarChart(BarChartProps{Title: "t", Stacked: true, Categories: cats, Series: []ChartSeries{{Values: []float64{1, -1}}}}),
		"too narrow":        BarChart(BarChartProps{Title: "t", Categories: cats, Series: one, Width: 159}),
		"too tall":          LineChart(LineChartProps{Title: "t", Categories: cats, Series: one, Height: 2001}),
		"no title":          BarChart(BarChartProps{Categories: cats, Series: one}),
		"no title, hidden":  LineChart(LineChartProps{HideTitle: true}),
		"sparkline size":    Sparkline(SparklineProps{Values: []float64{1, 2}, Width: 15}),
		"sparkline value":   Sparkline(SparklineProps{Values: []float64{1, math.Inf(-1)}}),
	} {
		if msg := refused(func() { render(t, c, nil) }); !strings.HasPrefix(msg, "kit: ") || !strings.Contains(msg, "chart.md") {
			t.Errorf("%s: %q", name, msg)
		}
	}
	// the limit itself, and a negative value side by side, are drawn
	if out := render(t, BarChart(BarChartProps{Title: "t", Categories: cats, Series: []ChartSeries{{Values: []float64{-1e10, 1e10}}}}), nil); !strings.Contains(out, ">10B<") || !strings.Contains(out, ">-10B<") {
		t.Errorf("the limit: %s", out)
	}
}

func TestChartArithmetic(t *testing.T) {
	for _, c := range []struct{ a, b, floor, ceil, round int64 }{
		{7, 2, 3, 4, 4}, {-7, 2, -4, -3, -3}, {6, 2, 3, 3, 3}, {-6, 2, -3, -3, -3}, {5, 10, 0, 1, 1}, {4, 10, 0, 1, 0}, {-5, 10, -1, 0, 0}, {-6, 10, -1, 0, -1}, {0, 3, 0, 0, 0},
	} {
		if f, cl, r := floorDiv(c.a, c.b), ceilDiv(c.a, c.b), roundDiv(c.a, c.b); f != c.floor || cl != c.ceil || r != c.round {
			t.Errorf("%d/%d: floor %d ceil %d round %d, want %d %d %d", c.a, c.b, f, cl, r, c.floor, c.ceil, c.round)
		}
	}
	for v, want := range map[float64]int64{0: 0, 0.0004: 0, 0.0006: 1, 0.004: 4, 505.5: 505500, -45.5: -45500, -0.0004: 0, -0.0006: -1, 1e10: 1e13, 0.1 + 0.2: 300} {
		if got := milli(v); got != want {
			t.Errorf("milli(%v) = %d, want %d", v, got, want)
		}
	}
	for in, want := range map[int64]string{0: "0", 1720: "172", 1005: "100.5", 9: "0.9", 30: "3"} {
		if got := tenths(in); got != want {
			t.Errorf("tenths(%d) = %q, want %q", in, got, want)
		}
	}
	for _, c := range []struct {
		t, div int64
		want   string
	}{
		{1250000, 1000, "1250"}, {505500, 1000, "505.5"}, {4, 1000, "0.004"}, {-45500, 1000, "-45.5"}, {0, 1000, "0"}, {1500000000, 1e9, "1.5"}, {250, 1000, "0.25"}, {-200000, 1000, "-200"}, {1050, 1000, "1.05"},
	} {
		if got := decimalText(c.t, c.div); got != c.want {
			t.Errorf("decimalText(%d, %d) = %q, want %q", c.t, c.div, got, c.want)
		}
	}
}

// The value axis always includes zero, has at most five steps of 1, 2 or 5 times a power of ten, and
// covers the data.
func TestTheValueAxisCoversTheDataInAtMostFiveSteps(t *testing.T) {
	for _, c := range []struct{ lo, hi, step, aMin, aMax int64 }{
		{0, 31000, 10000, 0, 40000},
		{0, 0, 200, 0, 1000},
		{-210000, 120000, 100000, -300000, 200000},
		{5000, 7000, 2000, 0, 8000},
		{-3000, -1000, 1000, -3000, 0},
		{0, 4, 1, 0, 4},
		{0, 1e13, 2e12, 0, 1e13},
		{0, 12400000000, 5000000000, 0, 15000000000},
	} {
		a := newChartAxis(c.lo, c.hi, 480, 200)
		if a.step != c.step || a.aMin != c.aMin || a.aMax != c.aMax {
			t.Errorf("axis(%d, %d): step %d from %d to %d, want step %d from %d to %d", c.lo, c.hi, a.step, a.aMin, a.aMax, c.step, c.aMin, c.aMax)
		}
		if steps := (a.aMax - a.aMin) / a.step; steps < 1 || steps > 5 || a.aMin > 0 || a.aMax < 0 {
			t.Errorf("axis(%d, %d): %d steps from %d to %d", c.lo, c.hi, steps, a.aMin, a.aMax)
		}
	}
}

func TestATagInputNeedsANameAndAnID(t *testing.T) {
	if msg := refused(func() { render(t, TagInput(TagInputProps{ID: "t"}), nil) }); !strings.Contains(msg, "Name (name) is required") {
		t.Errorf("no name: %q", msg)
	}
	if msg := refused(func() { render(t, TagInput(TagInputProps{Name: "n"}), nil) }); !strings.HasPrefix(msg, "kit: ") {
		t.Errorf("no id: %q", msg)
	}
}

// A tag's text reaches the page as text and attribute values, never as part of an expression: the
// expressions of a tag input are the same whatever its values are.
func TestATagNeverEntersAnExpression(t *testing.T) {
	plain := parse(t, render(t, TagInput(TagInputProps{ID: "t", Name: "n", Values: []string{"a"}}), nil))
	hostile := parse(t, render(t, TagInput(TagInputProps{ID: "t", Name: "n", Values: []string{"'); alert(1); ('"}}), nil))
	for _, name := range []string{"data-on:click", "data-on:keydown", "data-on:change"} {
		if a, b := attr(find(plain, "div")[0], name), attr(find(hostile, "div")[0], name); a == "" || a != b {
			t.Errorf("%s differs with the tag's text:\n%s\n%s", name, a, b)
		}
	}
}

// The catalog's "Remove {label}" reaches the add expression quoted for JavaScript, in the page's language.
func TestTheTagInputNamesANewTagsRemoveButtonFromTheCatalog(t *testing.T) {
	doc := parse(t, render(t, TagInput(TagInputProps{ID: "t", Name: "n"}), nil))
	if expr := attr(find(doc, "div")[0], "data-on:change"); !strings.Contains(expr, "setAttribute('aria-label', 'Remove ' + v)") {
		t.Errorf("English: %s", expr)
	}
	var sb strings.Builder
	var missing []string
	if err := TagInput(TagInputProps{ID: "t", Name: "n", Values: []string{"koud"}}).Render(recordingContext("af", &missing), &sb); err != nil {
		t.Fatal(err)
	}
	doc = parse(t, sb.String())
	if expr := attr(find(doc, "div")[0], "data-on:change"); !strings.Contains(expr, "setAttribute('aria-label', 'Verwyder ' + v)") {
		t.Errorf("Afrikaans: %s", expr)
	}
	if got := attr(find(doc, "button")[0], "aria-label"); got != "Verwyder koud" {
		t.Errorf("Afrikaans remove label = %q", got)
	}
}

// The region's expression holds the menu's id and nothing else of the caller's, and the id is validated.
func TestOpenContextMenuValidatesTheMenuID(t *testing.T) {
	a := OpenContextMenu("order-7-ctx")
	if expr, _ := a["data-on:contextmenu__prevent"].(string); !strings.HasPrefix(expr, "const m = document.getElementById('order-7-ctx');") {
		t.Errorf("expression: %v", a)
	}
	if msg := refused(func() { OpenContextMenu("x'); alert(1); ('") }); !strings.HasPrefix(msg, "kit: ") {
		t.Errorf("a hostile id: %q", msg)
	}
	if msg := refused(func() { render(t, ContextRegion(ContextRegionProps{}), nil) }); !strings.HasPrefix(msg, "kit: ") {
		t.Errorf("no menu: %q", msg)
	}
}

// A branch is open when asked, and whenever the current page's node is below it, however deep.
func TestATreeOpensTheBranchesAboveTheCurrentNode(t *testing.T) {
	nodes := []TreeNode{
		{Label: "A", Children: []TreeNode{{Label: "A1", Children: []TreeNode{{Label: "A1a", Href: "/a1a", Current: true}}}, {Label: "A2", Children: []TreeNode{{Label: "A2a"}}}}},
		{Label: "B", Children: []TreeNode{{Label: "B1"}}},
		{Label: "C", Open: true, Children: []TreeNode{{Label: "C1"}}},
		{Label: "D", Current: true, Children: []TreeNode{{Label: "D1"}}},
	}
	doc := parse(t, render(t, Tree(TreeProps{Nodes: nodes}), nil))
	open := map[string]bool{}
	for _, d := range find(doc, "details") {
		open[text(find([]*html.Node{d}, "summary")[0])] = hasAttr(d, "open")
	}
	want := map[string]bool{"A": true, "A1": true, "A2": false, "B": false, "C": true, "D": false}
	for label, w := range want {
		if open[label] != w {
			t.Errorf("branch %s open = %v, want %v", label, open[label], w)
		}
	}
}

// TreeItems renders one level alone, for a branch filled by a patch.
func TestTreeItemsRendersOneLevel(t *testing.T) {
	doc := parse(t, render(t, TreeItems([]TreeNode{{Label: "x", Href: "/x"}, {Label: "y"}}), nil))
	if len(doc) != 2 || doc[0].Data != "li" || doc[1].Data != "li" {
		t.Fatalf("want two <li>, got %d nodes", len(doc))
	}
}

// The list alone carries the same ids and expressions as the palette's own list.
func TestCommandPaletteListIsThePalettesList(t *testing.T) {
	p := CommandPaletteProps{ID: "cmd", Signal: "cmdQuery", Groups: []CommandGroup{{Label: "Go to", Items: []CommandItem{{Label: "Orders", Href: "/orders", Keywords: "Sales"}}}}}
	whole, list := render(t, CommandPalette(p), nil), render(t, CommandPaletteList(p), nil)
	if !strings.Contains(whole, list) {
		t.Errorf("the palette does not contain its list:\n%s", list)
	}
	if !strings.Contains(list, `data-filter-text="orders sales"`) {
		t.Errorf("filter text: %s", list)
	}
	if msg := refused(func() { render(t, CommandPalette(CommandPaletteProps{ID: "cmd", Signal: "not a signal"}), nil) }); !strings.HasPrefix(msg, "kit: invalid signal name") {
		t.Errorf("signal: %q", msg)
	}
}

// The step states follow from Current alone.
func TestStepStates(t *testing.T) {
	steps := []Step{{Value: "a", Title: "A", Href: "/a"}, {Value: "b", Title: "B", Href: "/b"}, {Value: "c", Title: "C", Href: "/c"}}
	states := func(p StepperProps) (out []string, links int) {
		doc := parse(t, render(t, Stepper(p), nil))
		for _, li := range find(doc, "li") {
			out = append(out, attr(li, "data-state"))
		}
		return out, len(find(doc, "a"))
	}
	for name, c := range map[string]struct {
		p     StepperProps
		want  string
		links int
	}{
		"middle":   {StepperProps{Steps: steps, Current: "b"}, "complete current upcoming", 1},
		"first":    {StepperProps{Steps: steps, Current: "a"}, "current upcoming upcoming", 0},
		"unknown":  {StepperProps{Steps: steps, Current: "z"}, "upcoming upcoming upcoming", 0},
		"none":     {StepperProps{Steps: steps}, "upcoming upcoming upcoming", 0},
		"complete": {StepperProps{Steps: steps, Complete: true}, "complete complete complete", 3},
	} {
		got, links := states(c.p)
		if strings.Join(got, " ") != c.want || links != c.links {
			t.Errorf("%s: %v with %d links, want %s with %d", name, got, links, c.want, c.links)
		}
	}
}

// Afrikaans: the calendar's names and the other new components' text come from the catalog.
func TestTheAddedComponentsRenderInAfrikaans(t *testing.T) {
	var missing []string
	ctx := recordingContext("af", &missing)
	var sb strings.Builder
	for _, c := range []templ.Component{
		Calendar(CalendarProps{ID: "c", Month: "2026-12", Today: "2026-12-03", Name: "d"}),
		NumberInput(NumberInputProps{ID: "n"}),
		FileUpload(FileUploadProps{ID: "f", MaxBytes: 10}),
		BarChart(BarChartProps{Title: "t"}),
	} {
		if err := c.Render(ctx, &sb); err != nil {
			t.Fatal(err)
		}
	}
	out := stdhtml.UnescapeString(sb.String())
	for _, want := range []string{"Desember 2026", "Donderdag 3 Desember 2026, Vandag", `abbr="Maandag">Ma<`, "Vorige maand", "Verminder", "Sleep 'n lêer hierheen, of kies een", "'n Gekose lêer is groter as die perk.", "Geen data nie"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in the Afrikaans rendering", want)
		}
	}
	if len(missing) > 0 {
		t.Errorf("missing Afrikaans messages: %v", missing)
	}
}

// TagValues is the rule of tag-input.md for what the form posts.
func TestTagValuesSplitsTrimsAndDropsEmptyPartsAndRepeats(t *testing.T) {
	got := TagValues([]string{"urgent", "fragile", "cold, urgent ,  heavy load", "", " , "})
	if want := []string{"urgent", "fragile", "cold", "heavy load"}; !slices.Equal(got, want) {
		t.Errorf("TagValues = %q, want %q", got, want)
	}
	if got := TagValues(nil); len(got) != 0 {
		t.Errorf("TagValues(nil) = %q", got)
	}
	// White space is the Unicode White_Space property in every implementation.
	got = TagValues([]string{"\u00a0cold\u202f,\u3000heavy\u2007", "\u001cx\u001c"})
	if want := []string{"cold", "heavy", "\u001cx\u001c"}; !slices.Equal(got, want) {
		t.Errorf("TagValues = %q, want %q", got, want)
	}
}

// The calls the docs site shows (framework/ui/forms, framework/ui/charts, framework/ui/server-rendered)
// are compiled and rendered here, so a renamed field breaks this test before it breaks a reader.
func TestTheDocumentedCallsRender(t *testing.T) {
	f := struct {
		Due, Today, Start, Qty, PickupDate string
		Labels                             []string
	}{Due: "2026-12-24", Today: "2026-12-03", Start: "09:30", Qty: "3", PickupDate: "2026-12-12", Labels: []string{"urgent"}}
	month := "2026-12"
	fullDays := []string{"2026-12-25"}
	posted := []string{"urgent", "cold, fragile"}
	o := struct{ ID string }{ID: "7"}
	for name, c := range map[string]templ.Component{
		"date":   DateInput(DateInputProps{ID: "due", Name: "due", Value: f.Due, Min: f.Today, Required: true}),
		"time":   TimeInput(TimeInputProps{ID: "start", Name: "start", Value: f.Start, Min: "08:00", Max: "17:00", Step: "900"}),
		"number": NumberInput(NumberInputProps{ID: "qty", Name: "qty", Value: f.Qty, Min: "1", Max: "99"}),
		"calendar, form": Calendar(CalendarProps{
			ID: "pickup", Month: month, Name: "pickupDate", Selected: f.PickupDate, Min: f.Today, Required: true,
			DisabledDates: fullDays,
			PrevHref:      "/book?month=" + ShiftMonth(month, -1),
			NextHref:      "/book?month=" + ShiftMonth(month, 1),
			NavAttrs:      templ.Attributes{"data-on:click__prevent": "@get(el.href)"},
		}),
		"calendar, links": Calendar(CalendarProps{
			ID: "cal", Month: month, Selected: f.PickupDate, Today: f.Today,
			Href:     func(date string) string { return "/schedule?day=" + date },
			PrevHref: "/schedule?month=" + ShiftMonth(month, -1),
			NextHref: "/schedule?month=" + ShiftMonth(month, 1),
		}),
		"tags":   TagInput(TagInputProps{ID: "labels", Name: "labels", Values: f.Labels, Placeholder: "Add a label", Max: 5, MaxLength: 24}),
		"upload": FileUpload(FileUploadProps{ID: "doc", Name: "doc", Accept: ".pdf,application/pdf", Hint: "PDF, up to 10 MB", MaxBytes: 10 << 20, Required: true}),
		"bar chart": BarChart(BarChartProps{
			Title:         "Orders by channel",
			ID:            "channel-chart",
			Categories:    []string{"Q1", "Q2", "Q3", "Q4"},
			CategoryLabel: "Quarter",
			Series: []ChartSeries{
				{Label: "Web", Values: []float64{1250, 1410, 1380, 1720}},
				{Label: "Phone", Values: []float64{640, 590, 505.5, 480}},
			},
		}),
		"sparkline": Sparkline(SparklineProps{Label: "Orders, last 14 days", Values: []float64{12, 18, 9, 24, 31, 7, 14, 22, 19, 27, 31, 18, 15, 29}}),
		"row":       TR(TRProps{ID: "row-" + o.ID, Attrs: OpenContextMenu("order-" + o.ID + "-ctx")}),
		"context menu": ContextMenu(ContextMenuProps{ID: "order-" + o.ID + "-ctx", Label: "Actions for order " + o.ID, Items: []RowAction{
			{Icon: "eye", Label: "Open", Href: "/orders/" + o.ID},
			{Icon: "trash-2", Label: "Cancel order…", Destructive: true, Attrs: OpenModal("cancel-" + o.ID)},
		}}),
		"palette": CommandPalette(CommandPaletteProps{ID: "cmd", Signal: "cmdQuery", Groups: []CommandGroup{
			{Label: "Go to", Items: []CommandItem{{Label: "Orders", Href: "/orders", Icon: "box", Keywords: "sales"}}},
			{Label: "Actions", Items: []CommandItem{{Label: "Sign out", Icon: "log-out", Attrs: templ.Attributes{"data-on:click": "@post('/auth/logout', {retryMaxCount: 0})"}}}},
		}}),
		"palette button": Button(ButtonProps{Variant: ButtonOutline, Attrs: OpenModal("cmd")}),
		"stepper": Stepper(StepperProps{Label: "Checkout", Current: "delivery", Steps: []Step{
			{Value: "cart", Title: "Cart", Href: "/checkout/cart"},
			{Value: "delivery", Title: "Delivery"},
			{Value: "payment", Title: "Payment"},
		}}),
		"tree": Tree(TreeProps{Label: "Categories", Nodes: []TreeNode{
			{Label: "Beverages", Branch: true, ID: "cat-7-children", Attrs: templ.Attributes{"data-on:toggle__once": "el.open && @get('/ui/categories/7/children')"}},
			{Label: "Snacks", Href: "/categories/9", Current: true},
		}}),
		"timeline": Timeline(TimelineProps{Label: "Order history", Items: []TimelineItem{
			{Value: "delivered", Title: "Delivered", At: mustTime("2026-12-03T09:15:00Z"), Meta: "Thabo N.", Icon: "check", Tone: TimelineSuccess},
			{Title: "Order placed", At: mustTime("2026-12-02T14:01:00Z")},
		}, Bodies: map[string]templ.Component{"delivered": plain("Signed for at reception.")}}),
	} {
		if out := render(t, c, nil); out == "" {
			t.Errorf("%s rendered nothing", name)
		}
	}
	if got := TagValues(posted); !slices.Equal(got, []string{"urgent", "cold", "fragile"}) {
		t.Errorf("TagValues = %q", got)
	}
}
