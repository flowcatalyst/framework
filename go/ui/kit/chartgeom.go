package kit

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// The charts' geometry (chart.md, Geometry). Everything after milli is whole
// numbers, so the three implementations of the kit draw the same picture to
// the last digit: coordinates are tenths of a unit, values thousandths.

const (
	chartMaxSeries = 8
	chartMaxValue  = 1e10
	chartX0        = 48
	chartPadRight  = 12
	chartYTop      = 12
	chartPadBottom = 28
)

// milli is a value in thousandths, rounded half up: the one floating-point
// step. A value that is not finite or is beyond the limit is refused.
func milli(v float64) int64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > chartMaxValue {
		panic(fmt.Sprintf("kit: chart: a value must be finite and within ±10,000,000,000, got %v (chart.md)", v))
	}
	// the conversion keeps the compiler from fusing the multiply and the add
	return int64(math.Floor(float64(v*1000) + 0.5))
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

func ceilDiv(a, b int64) int64 { return -floorDiv(-a, b) }

// roundDiv is a/b rounded half up.
func roundDiv(a, b int64) int64 { return floorDiv(2*a+b, 2*b) }

// tenths prints a coordinate held in tenths: "172", "100.5".
func tenths(t int64) string {
	q := floorDiv(t, 10)
	if r := t - q*10; r != 0 {
		return strconv.FormatInt(q, 10) + "." + strconv.FormatInt(r, 10)
	}
	return strconv.FormatInt(q, 10)
}

// decimalText prints t/div (div a power of ten) plainly: no grouping, no
// trailing zeros.
func decimalText(t, div int64) string {
	sign := ""
	if t < 0 {
		sign, t = "-", -t
	}
	q, r := t/div, t%div
	if r == 0 {
		return sign + strconv.FormatInt(q, 10)
	}
	width := len(strconv.FormatInt(div, 10)) - 1
	frac := strconv.FormatInt(r, 10)
	frac = strings.Repeat("0", width-len(frac)) + frac
	return sign + strconv.FormatInt(q, 10) + "." + strings.TrimRight(frac, "0")
}

// valueText is a value in thousandths as text, for tips and the data table.
func valueText(m int64) string { return decimalText(m, 1000) }

// chartAxis is the frame and the value axis of a bar or line chart.
type chartAxis struct {
	w, h               int64
	x0, x1, yTop, yBas int64
	plotW, plotH       int64
	step, aMin, aMax   int64
	div                int64
	suffix             string
}

func newChartAxis(lo, hi int64, width, height int) chartAxis {
	a := chartAxis{w: int64(width), h: int64(height)}
	a.x0, a.x1, a.yTop, a.yBas = chartX0, a.w-chartPadRight, chartYTop, a.h-chartPadBottom
	a.plotW, a.plotH = a.x1-a.x0, a.yBas-a.yTop
	lo, hi = min(0, lo), max(0, hi)
	if lo == hi {
		hi = 1000
	}
search:
	for k := int64(1); ; k *= 10 {
		for _, base := range [...]int64{1, 2, 5} {
			if s := base * k; ceilDiv(hi, s)-floorDiv(lo, s) <= 5 {
				a.step = s
				break search
			}
		}
	}
	a.aMin, a.aMax = floorDiv(lo, a.step)*a.step, ceilDiv(hi, a.step)*a.step
	switch m := max(-a.aMin, a.aMax); {
	case m >= 1e12:
		a.div, a.suffix = 1e12, "B"
	case m >= 1e9:
		a.div, a.suffix = 1e9, "M"
	case m >= 1e7:
		a.div, a.suffix = 1e6, "K"
	default:
		a.div = 1000
	}
	return a
}

// y is the position of value t (thousandths), in tenths.
func (a chartAxis) y(t int64) int64 {
	return a.yBas*10 - roundDiv((t-a.aMin)*a.plotH*10, a.aMax-a.aMin)
}

// center is the middle of category i of n, in tenths.
func (a chartAxis) center(i, n int) int64 {
	return a.x0*10 + floorDiv(int64(2*i+1)*a.plotW*10, int64(2*n))
}

func (a chartAxis) tickLabel(t int64) string {
	if t == 0 {
		return "0"
	}
	return decimalText(t, a.div) + a.suffix
}

// The drawing a chart template writes out.
type (
	chartTick struct {
		Y, Label string
		Zero     bool
	}
	chartLabel struct{ X, Text string }
	// chartBar is a side-by-side bar (D, a path) or a stacked segment (a rect).
	chartBar struct {
		Series     int
		D          string
		X, Y, W, H string
		Tip        string
	}
	chartRow struct {
		Category string
		Values   []string
	}
	chartDot  struct{ X, Y, Tip string }
	chartLine struct {
		Series int
		// Area is the polygon's points, or "" without the area.
		Area, Points string
		Dots         []chartDot
	}
	chartPlot struct {
		W, H   int
		X0, X1 string
		LabelY string
		Ticks  []chartTick
		Labels []chartLabel
		Bars   []chartBar
		Lines  []chartLine
		// Rows is the data table: a category and its value per series.
		Rows []chartRow
		// Empty: no categories or no series; nothing but the title is drawn.
		Empty bool
	}
)

// ChartSeries is one series of a chart: a value per category.
type ChartSeries struct {
	Label  string    `json:"label"`
	Values []float64 `json:"values"`
}

// chartSize is the drawing's size, defaults applied, refused outside its range.
func chartSize(width, height int) (int, int) {
	width, height = cmpOr(width, 480), cmpOr(height, 200)
	if width < 160 || width > 2000 || height < 100 || height > 2000 {
		panic(fmt.Sprintf("kit: chart: width must be 160 to 2000 and height 100 to 2000, got %d by %d (chart.md)", width, height))
	}
	return width, height
}

func cmpOr(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}

// chartValues checks the series against the categories and returns their
// values in thousandths.
func chartValues(categories []string, series []ChartSeries) [][]int64 {
	if len(series) > chartMaxSeries {
		panic(fmt.Sprintf("kit: chart: at most %d series, got %d (chart.md)", chartMaxSeries, len(series)))
	}
	vals := make([][]int64, len(series))
	for j, s := range series {
		if len(s.Values) != len(categories) {
			panic(fmt.Sprintf("kit: chart: series %d has %d values for %d categories (chart.md)", j, len(s.Values), len(categories)))
		}
		vals[j] = make([]int64, len(s.Values))
		for i, v := range s.Values {
			vals[j][i] = milli(v)
		}
	}
	return vals
}

func chartTip(categories []string, series []ChartSeries, j, i int, v int64) string {
	if len(series) == 1 {
		return categories[i] + ": " + valueText(v)
	}
	return series[j].Label + ", " + categories[i] + ": " + valueText(v)
}

// frame fills in the ticks, the category labels and the data table.
func (a chartAxis) frame(categories []string, vals [][]int64) chartPlot {
	p := chartPlot{W: int(a.w), H: int(a.h), X0: strconv.FormatInt(a.x0, 10), X1: strconv.FormatInt(a.x1, 10), LabelY: strconv.FormatInt(a.h-8, 10)}
	for t := a.aMin; t <= a.aMax; t += a.step {
		p.Ticks = append(p.Ticks, chartTick{Y: tenths(a.y(t)), Label: a.tickLabel(t), Zero: t == 0})
	}
	n := len(categories)
	every := int(ceilDiv(int64(n), max(2, a.plotW/48)))
	for i, c := range categories {
		if i%every == 0 {
			p.Labels = append(p.Labels, chartLabel{X: tenths(a.center(i, n)), Text: c})
		}
	}
	p.Rows = chartRows(categories, vals)
	return p
}

func chartRows(categories []string, vals [][]int64) []chartRow {
	rows := make([]chartRow, len(categories))
	for i, c := range categories {
		row := chartRow{Category: c, Values: make([]string, len(vals))}
		for j := range vals {
			row.Values[j] = valueText(vals[j][i])
		}
		rows[i] = row
	}
	return rows
}

// barPlot lays out a bar chart.
func barPlot(categories []string, series []ChartSeries, stacked bool, width, height int) chartPlot {
	width, height = chartSize(width, height)
	vals := chartValues(categories, series)
	n, s := len(categories), len(series)
	if n == 0 || s == 0 {
		return chartPlot{Empty: true}
	}
	var lo, hi int64
	for i := range n {
		var sum int64
		for j := range s {
			v := vals[j][i]
			if stacked && v < 0 {
				panic(fmt.Sprintf("kit: chart: a stacked bar chart takes no negative value, got %s (chart.md)", valueText(v)))
			}
			sum += v
			if !stacked {
				lo, hi = min(lo, v), max(hi, v)
			}
		}
		if stacked {
			hi = max(hi, sum)
		}
	}
	a := newChartAxis(lo, hi, width, height)
	p := a.frame(categories, vals)
	avail := floorDiv(floorDiv(a.plotW*10, int64(n))*7, 10)
	for i := range n {
		c := a.center(i, n)
		if stacked {
			bw := min(240, avail)
			x := c - floorDiv(bw, 2)
			var base int64
			for j := range s {
				v := vals[j][i]
				if v == 0 {
					continue
				}
				yb, yt := a.y(base), a.y(base+v)
				h := yb - yt
				if base > 0 && h > 20 {
					h -= 20
				}
				base += v
				if h <= 0 {
					continue
				}
				p.Bars = append(p.Bars, chartBar{Series: j + 1, X: tenths(x), Y: tenths(yt), W: tenths(bw), H: tenths(h), Tip: chartTip(categories, series, j, i, v)})
			}
			continue
		}
		bw := max(10, min(240, floorDiv(avail-20*int64(s-1), int64(s))))
		gx := c - floorDiv(bw*int64(s)+20*int64(s-1), 2)
		y0 := a.y(0)
		for j := range s {
			v := vals[j][i]
			if v == 0 {
				continue
			}
			x := gx + int64(j)*(bw+20)
			yv := a.y(v)
			if v > 0 {
				yv = min(yv, y0-10)
			} else {
				yv = max(yv, y0+10)
			}
			r := min(40, floorDiv(bw, 2), max(y0-yv, yv-y0))
			inner := yv + r
			if v < 0 {
				inner = yv - r
			}
			d := "M" + tenths(x) + "," + tenths(y0) + "V" + tenths(inner) + "Q" + tenths(x) + "," + tenths(yv) + " " + tenths(x+r) + "," + tenths(yv) +
				"H" + tenths(x+bw-r) + "Q" + tenths(x+bw) + "," + tenths(yv) + " " + tenths(x+bw) + "," + tenths(inner) + "V" + tenths(y0) + "Z"
			p.Bars = append(p.Bars, chartBar{Series: j + 1, D: d, Tip: chartTip(categories, series, j, i, v)})
		}
	}
	return p
}

// linePlot lays out a line chart.
func linePlot(categories []string, series []ChartSeries, area bool, width, height int) chartPlot {
	width, height = chartSize(width, height)
	vals := chartValues(categories, series)
	n := len(categories)
	if n == 0 || len(series) == 0 {
		return chartPlot{Empty: true}
	}
	var lo, hi int64
	for _, vs := range vals {
		for _, v := range vs {
			lo, hi = min(lo, v), max(hi, v)
		}
	}
	a := newChartAxis(lo, hi, width, height)
	p := a.frame(categories, vals)
	y0 := tenths(a.y(0))
	for j, vs := range vals {
		line := chartLine{Series: j + 1}
		xs, ys := make([]string, n), make([]string, n)
		pts := make([]string, n)
		for i, v := range vs {
			xs[i], ys[i] = tenths(a.center(i, n)), tenths(a.y(v))
			pts[i] = xs[i] + "," + ys[i]
		}
		line.Points = strings.Join(pts, " ")
		if area {
			line.Area = xs[0] + "," + y0 + " " + line.Points + " " + xs[n-1] + "," + y0
		}
		if n <= 24 {
			for i, v := range vs {
				line.Dots = append(line.Dots, chartDot{X: xs[i], Y: ys[i], Tip: chartTip(categories, series, j, i, v)})
			}
		}
		p.Lines = append(p.Lines, line)
	}
	return p
}

// sparkPlot is a sparkline's drawing: the line's points and the last point.
type sparkPlot struct {
	W, H         string
	ViewBox      string
	Points       string
	LastX, LastY string
}

func newSparkPlot(values []float64, width, height int) sparkPlot {
	width, height = cmpOr(width, 96), cmpOr(height, 24)
	if width < 16 || width > 2000 || height < 8 || height > 2000 {
		panic(fmt.Sprintf("kit: sparkline: width must be 16 to 2000 and height 8 to 2000, got %d by %d (chart.md)", width, height))
	}
	w, h, n := int64(width), int64(height), len(values)
	vals := make([]int64, n)
	lo, hi := int64(math.MaxInt64), int64(math.MinInt64)
	for i, v := range values {
		vals[i] = milli(v)
		lo, hi = min(lo, vals[i]), max(hi, vals[i])
	}
	s := sparkPlot{W: strconv.Itoa(width), H: strconv.Itoa(height), ViewBox: "0 0 " + strconv.Itoa(width) + " " + strconv.Itoa(height)}
	pts := make([]string, n)
	for i, v := range vals {
		x, y := w*5, h*5
		if n > 1 {
			x = 30 + floorDiv(int64(i)*(w-6)*10, int64(n-1))
		}
		if lo != hi {
			y = (h-3)*10 - roundDiv((v-lo)*(h-6)*10, hi-lo)
		}
		s.LastX, s.LastY = tenths(x), tenths(y)
		pts[i] = s.LastX + "," + s.LastY
	}
	s.Points = strings.Join(pts, " ")
	return s
}
