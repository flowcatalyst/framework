# Charts: bar chart, line chart, sparkline

**Source:** new (2026-12-03)  
**Mechanism:** (a) native: an SVG the server draws, a legend, and the numbers in a table. No script, no island, no chart library  

## Purpose

A few numbers shown as a picture, in a page the server renders: orders per day, tickets per month by queue, a trend beside a figure.

- **Bar chart**: amounts per category. Several series stand side by side, or stacked with `stacked` when the parts add up to a whole.
- **Line chart**: change over an ordered axis (time). `area` fills under the line.
- **Sparkline**: the shape of a trend in a line of text or a table cell, with no axes and no numbers.

They are deliberately plain: one value axis that always includes zero, at most eight series, no zooming, no brushing, nothing the user manipulates. A chart the user explores (a crosshair across series, panning, thousands of points) is not this component; build it in the SPA.

## Structure

```html
<figure class="fc-chart" id="channel-chart">
  <figcaption class="fc-chart-title">Orders by channel</figcaption>
  <ul class="fc-chart-legend">
    <li><span class="fc-chart-swatch fc-chart-s1" aria-hidden="true"></span>Web</li>
    <li><span class="fc-chart-swatch fc-chart-s2" aria-hidden="true"></span>Phone</li>
  </ul>
  <svg class="fc-chart-plot" viewBox="0 0 480 200" role="img" aria-label="Orders by channel">
    <line class="fc-chart-axis" x1="48" x2="468" y1="172" y2="172"></line>
    <text class="fc-chart-tick" x="40" y="172" text-anchor="end" dominant-baseline="middle">0</text>
    <line class="fc-chart-grid" x1="48" x2="468" y1="132" y2="132"></line>
    <text class="fc-chart-tick" x="40" y="132" text-anchor="end" dominant-baseline="middle">500</text>
    …
    <text class="fc-chart-label" x="100.5" y="192" text-anchor="middle">Q1</text>
    …
    <path class="fc-chart-bar fc-chart-s1" d="M…Z"><title>Web, Q1: 1250</title></path>
    …
  </svg>
  <details class="fc-chart-data">
    <summary>Show data</summary>
    <table>
      <thead><tr><th scope="col">Quarter</th><th scope="col">Web</th><th scope="col">Phone</th></tr></thead>
      <tbody><tr><th scope="row">Q1</th><td>1250</td><td>640</td></tr> … </tbody>
    </table>
  </details>
</figure>
```

A sparkline:

```html
<svg class="fc-sparkline" width="96" height="24" viewBox="0 0 96 24" role="img" aria-label="Orders, last 14 days"><polyline class="fc-chart-line fc-chart-s1" points="…"></polyline><circle class="fc-chart-dot fc-chart-s1" cx="93" cy="4.5" r="3"></circle></svg>
```

The fixtures hold whole charts: `fixtures/bar-chart`, `fixtures/line-chart`, `fixtures/sparkline`.

## Parts

| Part | Element | Classes / attributes | Role |
|---|---|---|---|
| Root | `<figure class="fc-chart">` | `id` when given; + `class` | |
| Title | `<figcaption class="fc-chart-title">` | left out with `hideTitle` (the SVG keeps its name) | |
| Legend | `<ul class="fc-chart-legend">` of `<li><span class="fc-chart-swatch fc-chart-s{n}" aria-hidden="true"></span>{label}</li>` | only with two or more series | a single series is named by the title |
| Plot | `<svg class="fc-chart-plot" viewBox="0 0 {width} {height}" role="img" aria-label="{title}">` | scales to the width of its container | |
| Grid line, zero line | `<line class="fc-chart-grid">`, and `<line class="fc-chart-axis">` at zero | one per tick | |
| Tick | `<text class="fc-chart-tick" x="40" text-anchor="end" dominant-baseline="middle">` | follows its line | the value axis |
| Category label | `<text class="fc-chart-label" text-anchor="middle">` | after the ticks; some are left out when there are many | |
| Bar | `<path class="fc-chart-bar fc-chart-s{n}">` (side by side) or `<rect class="fc-chart-bar fc-chart-s{n}">` (stacked), with a `<title>` | | |
| Area | `<polygon class="fc-chart-area fc-chart-s{n}">` | line chart with `area` | |
| Line | `<polyline class="fc-chart-line fc-chart-s{n}">` | | |
| Point | `<g><circle class="fc-chart-hit" r="10"><circle class="fc-chart-dot fc-chart-s{n}" r="4"><title></g>` | only with 24 categories or fewer | the dot and a larger invisible target for its tip |
| Data | `<details class="fc-chart-data">` with a `<summary>` and a `<table>` | always present | every number, as text |
| No data | `<p class="fc-chart-empty">No data</p>` (catalog `kit.chart.empty`) | instead of the legend, the plot and the data when there are no categories or no series | |

`fc-chart-s1` to `fc-chart-s8` give a series its colour (the tokens `--fc-chart-1` to `--fc-chart-8`, one set for light and one for dark) to whatever carries the class: a bar's fill, a line's stroke, a swatch's background. A series keeps the class of its position in `series`, so the caller keeps the order stable and a series keeps its colour when another is filtered out only if the caller still passes it in the same place.

## Props

Language-neutral parameters (see `_conventions.md`, Props).

**Bar chart and line chart.**

| Prop | Type | Default | Notes |
|---|---|---|---|
| `title` | string | - | required; the caption and the plot's accessible name |
| `hideTitle` | boolean | false | no visible caption (the page has a heading for it) |
| `id` | string | - | on the root; validated when given |
| `categories` | list<string> | [] | the labels of the category axis, in order |
| `series` | list<{label, values}> | [] | at most 8; each `values` has one number per category |
| `stacked` | boolean | false | bar chart only: the series of a category are stacked |
| `area` | boolean | false | line chart only: fill between the line and zero |
| `width` | number | 480 | whole number, 160 to 2000: the width of the drawing's coordinate space, not of the element |
| `height` | number | 200 | whole number, 100 to 2000 |
| `dataLabel` | string | `Show data` | the summary of the data table (catalog `kit.chart.show_data`) |
| `categoryLabel` | string | `Category` | the table's first column heading (`kit.chart.category`) |
| `class` | string | - | on the root (`max-w-xl`) |

A series with an empty `label` is headed `Value` in the table (`kit.chart.value`).

**Sparkline.**

| Prop | Type | Default | Notes |
|---|---|---|---|
| `values` | list<number> | [] | in order; with none, nothing is rendered |
| `label` | string | - | the accessible name; without it the sparkline is `aria-hidden` (the number beside it says it) |
| `width` | number | 96 | whole number, 16 to 2000; the element's size in CSS pixels |
| `height` | number | 24 | whole number, 8 to 2000 |
| `class` | string | - | on the `<svg>`; the line takes the first series colour |

**Refused** (a programmer error, section 3 of the contract): more than 8 series; a series whose number of values differs from the number of categories; a value that is not finite or is beyond ±10,000,000,000; a negative value in a stacked bar chart; a `width` or `height` outside its range.

## Accessibility

- The plot is one image named by the title. Its numbers are in the table under "Show data", which is always rendered: the chart never is the only form of the data. Each mark also has a `<title>` (the browser's tooltip): `{category}: {value}`, or `{series}, {category}: {value}` with several series.
- Two or more series have a legend in text, and the table's column headings name them, so a series is never told by colour alone. The eight colours were checked for the common colour-vision deficiencies against the kit's light and dark surfaces, in this order.
- Tick and category labels are text in the muted text colour, never in a series colour.
- A sparkline is decoration beside a number unless it is given a `label`.

## Behaviour

**(a)** Nothing runs in the page. To update a chart, render it again and patch it by its `id`.

## Geometry

The three implementations must draw the same picture to the last digit, so the geometry is integer arithmetic and is specified here. Coordinates are computed in **tenths** of a unit and printed as an integer or with one decimal (`172`, `100.5`). Values are taken to **thousandths**: `m(v) = floor(v × 1000 + 0.5)`, the one floating-point step; everything after it is whole numbers. `floorDiv` and `ceilDiv` round toward negative and positive infinity, and `roundDiv(a, b) = floorDiv(2a + b, 2b)`.

**Frame.** With `W` and `H` the width and height: the plot runs from `x0 = 48` to `x1 = W − 12` and from `yTop = 12` down to `yBase = H − 28`; `plotW = x1 − x0`, `plotH = yBase − yTop`.

**Value axis.** `lo = min(0, smallest value)`, `hi = max(0, largest value)` (stacked: `lo = 0`, `hi` = the largest sum of a category); when both are 0, `hi = 1000` (that is, 1). The step is the first of 1, 2, 5, 10, 20, 50, … (in thousandths) for which `ceilDiv(hi, step) − floorDiv(lo, step) ≤ 5`. The axis runs from `aMin = floorDiv(lo, step) × step` to `aMax = ceilDiv(hi, step) × step`, with a tick at every step. A value `t` is at `Y(t) = yBase × 10 − roundDiv((t − aMin) × plotH × 10, aMax − aMin)` tenths.

Each tick, from `aMin` up, is its line (`x1="{x0}" x2="{x1}"`, both `y` at `Y(t)`; class `fc-chart-axis` when `t` is 0, else `fc-chart-grid`) followed by its text at `x="40"`. The tick text is `0` for zero; otherwise the value divided by a unit chosen from the larger of `|aMin|` and `|aMax|`: 1,000,000,000 and up in billions with `B`, 1,000,000 and up in millions with `M`, 10,000 and up in thousands with `K`, else as it is. A number is printed without grouping and without trailing zeros (`1.5M`, `0.25`, `-200`).

**Category axis.** With `n` categories, category `i` (from 0) is centred at `C(i) = x0 × 10 + floorDiv((2i + 1) × plotW × 10, 2n)` tenths. Labels are drawn at `y = H − 8` for every `k`-th category from the first, `k = ceilDiv(n, max(2, floorDiv(plotW, 48)))`.

**Bars, side by side.** `band = floorDiv(plotW × 10, n)`, `avail = floorDiv(band × 7, 10)`, and with `s` series the bar width is `bw = max(10, min(240, floorDiv(avail − 20 × (s − 1), s)))` tenths, with 2 units between bars; the group starts at `C(i) − floorDiv(bw × s + 20 × (s − 1), 2)` and series `j` is `j × (bw + 20)` further. A bar runs from `y0 = Y(0)` to `yv = Y(v)`, at least 1 unit long (`yv = min(yv, y0 − 10)` for a positive value, `max(yv, y0 + 10)` for a negative one). A value of 0 (after rounding to thousandths) draws nothing. The end away from zero is rounded with `r = min(40, floorDiv(bw, 2), |y0 − yv|)`; with `inner = yv + r` (positive) or `yv − r` (negative) the path is

`M{x},{y0}V{inner}Q{x},{yv} {x+r},{yv}H{x+bw−r}Q{x+bw},{yv} {x+bw},{inner}V{y0}Z`

**Bars, stacked.** One bar per category, `bw = min(240, avail)`, starting at `C(i) − floorDiv(bw, 2)`. Series are stacked in order from zero: a segment for value `v` on a running total `base` is a `<rect>` from `Y(base + v)` with height `Y(base) − Y(base + v)`, shortened by 2 units from the bottom when it is not the first drawn (`base > 0`) and is taller than 2 units, so segments are separated by the surface. Zero values draw nothing.

**Lines.** Series `j`'s points are `C(i),Y(v)`, joined by spaces in a `<polyline>`. With `area`, a `<polygon>` comes first whose points are `C(0),Y(0)`, the line's points, `C(n−1),Y(0)`. With 24 categories or fewer each point then gets its `<g>` (hit circle, dot, title). The value axis includes zero, as for bars.

**Order in the plot:** ticks (line, text) from the lowest; category labels; then the marks, category by category and within one by series for bars, series by series for lines (area, line, points).

**Sparkline.** Not a zero-based axis: the values are scaled between their smallest and largest, 3 units inside the box. With `n` values, point `i` is at `x = 30 + floorDiv(i × (width − 6) × 10, n − 1)` tenths (the middle, `width × 5`, when `n` is 1) and `y = (height − 3) × 10 − roundDiv((v − lo) × (height − 6) × 10, hi − lo)` (the middle, `height × 5`, when all values are equal). The last point has a dot of radius 3.

**Numbers as text** (tips and the table): the value in thousandths, printed plainly without grouping and without trailing zeros (`1250`, `505.5`, `0.004`). To show a number in the user's locale beside a chart use `local-number.md`.

## Notes for a template author

- Titles, labels and categories are text and attribute values, escaped. No value reaches a `style` attribute: the colours are classes and the geometry is SVG attributes.
- Aggregate on the server: a chart of 30 categories is readable, one of 300 is not. The component does not sample.
- Money: pass the amount in its unit as a number (`1250.5`) and name the currency in the title; three decimals are kept.
- The legend and the table follow `series` order; keep it the same on every render of a chart, so a series keeps its colour.
- Not built: a second value axis (by decision: use two charts), horizontal bars, pie and doughnut charts, a logarithmic axis, a tooltip of the kit's own, annotations, a time axis with uneven spacing.
