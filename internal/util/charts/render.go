package charts

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/go-echarts/go-echarts/v2/charts"
	"github.com/go-echarts/go-echarts/v2/components"
	"github.com/go-echarts/go-echarts/v2/opts"
	"github.com/go-echarts/snapshot-chromedp/render"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

var (
	caser = cases.Title(language.AmericanEnglish)
)

// chartRenderer is the part of a go-echarts chart this package needs. Every
// chart type embeds render.Renderer, so one interface covers all of them and the
// chart-type switch only has to exist once.
//
// components.Charter is in there so a chart can also be put on a multi-chart
// page, which is what the debug tool draws. Stated as a requirement rather than
// asserted at the point of use: every chart type satisfies it today, and a new
// one that does not should fail to build rather than quietly go missing from
// the page.
type chartRenderer interface {
	Render(w io.Writer) error
	RenderContent() []byte
	components.Charter
}

// renderer builds the chart for this tracker's type.
//
// Single switch on purpose: it used to be repeated for the live and debug
// paths, which meant a new chart type silently worked in one and not the other.
func (c *ChartTracker) renderer(data []*ChartData, title string) (chartRenderer, error) {
	// Two passes every chart type gets, in one place so a new one cannot
	// forget either: condense cuts the rows down to what the canvas can hold
	// (see condense.go), shortenLabels cuts what is left down to what the axis
	// can hold.
	data, notes := c.condense(data)
	data = roundValues(data)
	data = shortenLabels(data)
	switch c.ChartType {
	case BarChart:
		return c.generateBarChart(data, title, notes), nil
	case PieChart:
		return c.generatePieChart(data, title, notes), nil
	case LineChart:
		return c.generateLineChart(data, title, notes), nil
	case HeatmapChart:
		return c.generateHeatMapChart(data, title, notes), nil
	case SunburstChart:
		return c.generateSunBurstChart(data, title, notes), nil
	case ThemeRiverChart:
		return c.generateThemeRiverChart(data, title, notes), nil
	case RadarChart:
		return c.generateRadarChart(data, title, notes), nil
	case ScatterChart:
		return c.generateScatterChart(data, title, notes), nil
	case NetworkChart:
		return c.generateNetworkChart(data, title, notes), nil
	case SankeyChart:
		return c.generateSankeyChart(data, title, notes)
	case WordCloudChart:
		return c.generateWordCloudChart(data, title, notes), nil
	default:
		return nil, fmt.Errorf("cannot draw a %q chart", c.ChartType)
	}
}

// title is the heading shown on the chart, derived from the metric and grouping.
func (c *ChartTracker) title() string {
	return fmt.Sprintf("%s by %s", c.Metric.displayName(), c.GroupBy.groupLabel())
}

// metricLabel names the series after the metric, for the legend and the
// tooltip.
//
// The series used to be named with MetricType.ToString, which is the form the
// metric travels in inside a Discord select value: "message;count;false". That
// is an implementation detail, and it was being shown to the user wherever
// ECharts prints a series name.
func (c *ChartTracker) metricLabel() string {
	return c.Metric.displayName()
}

// renderTo screenshots the chart into an image file at path.
func (c *ChartTracker) renderTo(data []*ChartData, title, path string) error {
	chart, err := c.renderer(data, title)
	if err != nil {
		return err
	}
	return render.MakeChartSnapshot(chart.RenderContent(), path)
}

// selectionError is a failure the user can fix by choosing differently: an
// empty date range, a filter that left too few people to compare. Its message
// is shown on the form, where every other failure stays vague on screen and
// detailed in the log, because the form is where the fix is.
type selectionError struct{ msg string }

func (e selectionError) Error() string { return e.msg }

// IsSelection reports whether a failure is one of those.
func IsSelection(err error) bool {
	var e selectionError
	return errors.As(err, &e)
}

// selectionErrorf builds one.
func selectionErrorf(format string, args ...any) error {
	return selectionError{msg: fmt.Sprintf(format, args...)}
}

// ErrNoData is returned when the selection matched no rows. Separate from a
// failure because nothing went wrong: every renderer will happily serialize an
// empty series, so without this the user got a blank picture, no error, and no
// clue that the date range was simply empty.
var ErrNoData error = selectionError{"no data for that selection; try a wider date range"}

func (c *ChartTracker) GenerateChart(client *bot.Client) (*discord.File, error) {
	data, err := c.getData(client)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, ErrNoData
	}
	slog.Debug("generating chart", slog.Any("data", data))

	fileName := fmt.Sprintf("%d.png", time.Now().UnixNano())
	if err := c.renderTo(data, c.title(), fileName); err != nil {
		return nil, err
	}

	image, err := os.ReadFile(fileName)
	if err != nil {
		return nil, err
	}
	os.Remove(fileName)
	return &discord.File{
		Name:   fileName,
		Reader: bytes.NewReader(image),
	}, nil
}

func (c *ChartTracker) generateBarChart(chartData []*ChartData, title string, notes []string) *charts.Bar {
	// create a new bar instance
	bar := charts.NewBar()
	bar.SetGlobalOptions(append(baseOptions(title, subtitle(notes...)),
		charts.WithXAxisOpts(opts.XAxis{
			Type:      "category",
			SplitArea: &opts.SplitArea{Show: opts.Bool(true)},
			AxisLabel: categoryAxisLabel(len(chartData), 45),
		}),
		cartesianGrid(false),
		noLegend(),
	)...)

	// Put data into instance
	bar.SetXAxis(toXaxes(chartData)).
		AddSeries(c.metricLabel(), genBarData(chartData))
	applyJS(bar, emojiAxisLabelJS("xAxis", c.emojiLabels(chartData, true)))
	// Where the magic happens
	return bar
}

func (c *ChartTracker) generatePieChart(chartData []*ChartData, title string, notes []string) *charts.Pie {
	pie := charts.NewPie()

	pie.SetGlobalOptions(append(baseOptions(title, subtitle(notes...)), noLegend())...)

	// Pulled in from the default 75% and nudged down, because the slice labels
	// are drawn outside the ring with a lead line: at the default size those
	// labels are what runs off the canvas, not the pie.
	pie.AddSeries(c.metricLabel(), genPieData(chartData),
		charts.WithPieChartOpts(opts.PieChart{
			Radius: []string{"0%", "55%"},
			Center: []string{"50%", "56%"},
		}))
	applyJS(pie, emojiSeriesLabelJS(c.emojiLabels(chartData, true)))
	return pie
}

func (c *ChartTracker) generateLineChart(chartData []*ChartData, title string, notes []string) *charts.Line {
	line := charts.NewLine()
	line.SetGlobalOptions(append(baseOptions(title, subtitle(notes...)),
		charts.WithXAxisOpts(opts.XAxis{
			Type:      "category",
			AxisLabel: categoryAxisLabel(len(chartData), 45),
		}),
		cartesianGrid(false),
		noLegend(),
	)...)

	line.SetXAxis(toXaxes(chartData)).
		AddSeries(c.metricLabel(), genLineData(chartData)).
		SetSeriesOptions(
			charts.WithLineChartOpts(opts.LineChart{
				ShowSymbol: opts.Bool(true),
			}),
			// The value printed at each point, but only while there are
			// few enough points for the numbers not to overlap each other.
			// A year by day is several hundred.
			charts.WithLabelOpts(opts.Label{
				Show:     opts.Bool(len(chartData) <= denseAxis),
				FontSize: labelFontSize,
			}),
		)
	applyJS(line, emojiAxisLabelJS("xAxis", c.emojiLabels(chartData, true)))
	return line
}

func (c *ChartTracker) generateSunBurstChart(chartData []*ChartData, title string, notes []string) *charts.Sunburst {
	sunburst := charts.NewSunburst()
	wedges, note := genSunburst(chartData)

	sunburst.SetGlobalOptions(append(baseOptions(title, subtitle(append(notes, note)...)), noLegend())...)

	sunburst.AddSeries(c.metricLabel(), wedges)
	applyJS(sunburst, emojiSeriesLabelJS(append(
		c.emojiLabels(chartData, true), c.emojiLabels(chartData, false)...)))
	return sunburst
}

func (c *ChartTracker) generateHeatMapChart(chartData []*ChartData, title string, notes []string) *charts.HeatMap {
	heatmap := charts.NewHeatMap()
	heatMapData, xAxes, yAxes, scale, note := genHeatMap(chartData)

	heatmap.SetGlobalOptions(append(baseOptions(title, subtitle(append(notes, note)...)),
		charts.WithXAxisOpts(opts.XAxis{
			Type:      "category",
			Data:      xAxes,
			SplitArea: &opts.SplitArea{Show: opts.Bool(true)},
			AxisLabel: categoryAxisLabel(len(xAxes), 45),
		}),
		charts.WithYAxisOpts(opts.YAxis{
			Type:      "category",
			Data:      yAxes,
			SplitArea: &opts.SplitArea{Show: opts.Bool(true)},
			// Not rotated: a horizontal axis label reads normally, and
			// ContainLabel widens the left margin to fit it.
			AxisLabel: categoryAxisLabel(len(yAxes), 0),
		}),
		// The colour scale, shown rather than hidden.
		//
		// Without it a heatmap is a field of colours that mean nothing in
		// particular: the reader can see that one cell is redder than another
		// and has no way to find out by how much. The cells carry a normalised
		// 0-100 value so that the colours use the whole range whatever the
		// data, so the bar is labelled at its ends with the real numbers those
		// extremes stand for.
		charts.WithVisualMapOpts(opts.VisualMap{
			Show:       opts.Bool(true),
			Calculable: opts.Bool(false),
			Min:        0,
			Max:        100,
			Text:       scale.ends(),
			Orient:     "horizontal",
			Left:       "center",
			Top:        "11%",
			TextStyle:  &opts.TextStyle{FontSize: labelFontSize},
			InRange: &opts.VisualMapInRange{
				Color: []string{"#50a3ba", "#eac736", "#d94e5d"},
			},
		}),
		// Lower than the other cartesian charts: the colour bar sits between
		// the title and the plot.
		heatmapGrid(),
		noLegend(),
	)...)

	heatmap.
		SetXAxis(xAxes).
		AddSeries(
			c.metricLabel(),
			heatMapData,
		)
	xKind, yKind, _ := c.GroupBy.axisKinds()
	applyJS(heatmap,
		emojiAxisLabelJS("xAxis", onlyIf(xKind == kindEmoji, xAxes)),
		emojiAxisLabelJS("yAxis", onlyIf(yKind == kindEmoji, yAxes)))

	return heatmap
}

// jsAdder is the part of a go-echarts chart used to attach post-setOption
// JavaScript. Every chart type embeds opts.JSFunctions, so one helper covers
// them all.
type jsAdder interface {
	AddJSFuncs(fn ...string)
}

// applyJS attaches post-setOption scripts, skipping the empty ones so a chart
// that needs none stays free of injected JavaScript entirely. The emoji label
// helpers return "" when no label names a custom emoji.
func applyJS(chart jsAdder, scripts ...string) {
	for _, js := range scripts {
		if js != "" {
			chart.AddJSFuncs(js)
		}
	}
}

// Missing lists the required selections that are still empty, named as the form
// labels them and in the order the form presents them.
//
// It exists so the complaint can say which menu to go back to. "Not all required
// options have been selected" is true of a form with one empty menu and of a
// form with four, and on a form whose menus have all been touched it reads like
// a malfunction.
func (c *ChartTracker) Missing() []string {
	var missing []string
	if c.ChartType == "" {
		missing = append(missing, "chart type")
	}
	if (c.Metric == MetricType{}) {
		missing = append(missing, "metric")
	}
	if (c.GroupBy == MetricType{}) {
		missing = append(missing, "grouping")
	}
	switch {
	case c.DateRange == "":
		missing = append(missing, "date range")
	case c.DateRange == "custom" && (c.CustomDateRange.Start == nil || c.CustomDateRange.End == nil):
		missing = append(missing, "custom start and end date")
	}
	return missing
}

func (c *ChartTracker) CanGenerate() bool {
	return len(c.Missing()) == 0
}

// emojiLabels returns the labels of one axis when that axis holds emoji, and
// nothing otherwise.
//
// Which axis holds emoji is a property of the grouping, not of the text on it.
// Matching the labels against the guild's emoji by name instead meant any
// label that happened to collide became a picture: a guild with an emoji
// called ":10:" drew hour 10 of a heatmap as an image, on an axis of hours.
func (c *ChartTracker) emojiLabels(chartData []*ChartData, xAxis bool) []string {
	xKind, yKind, _ := c.GroupBy.axisKinds()
	if xAxis {
		return onlyIf(xKind == kindEmoji, toXaxes(chartData))
	}
	return onlyIf(yKind == kindEmoji, toYaxes(chartData))
}

// onlyIf passes the labels through when the condition holds, and otherwise
// returns none, which the emoji helpers answer with no JavaScript at all.
func onlyIf(ok bool, labels []string) []string {
	if !ok {
		return nil
	}
	return labels
}

func toXaxes(chartData []*ChartData) (rs []string) {
	for _, data := range chartData {
		rs = append(rs, data.XLabel)
	}
	return
}

func toYaxes(chartData []*ChartData) (rs []string) {
	for _, data := range chartData {
		rs = append(rs, data.YLabel)
	}
	return
}

func genBarData(chartData []*ChartData) (rs []opts.BarData) {
	for _, data := range chartData {
		rs = append(rs, opts.BarData{Value: data.Value})
	}
	return
}

func genPieData(chartData []*ChartData) (rs []opts.PieData) {
	for _, data := range chartData {
		rs = append(rs, opts.PieData{Name: data.XLabel, Value: data.Value})
	}
	return
}

func genLineData(chartData []*ChartData) (rs []opts.LineData) {
	for _, data := range chartData {
		rs = append(rs, opts.LineData{Value: data.Value})
	}
	return
}

// heatScale is the real range the heatmap's colours stand for, for labelling
// the colour bar. Values on the cells themselves are normalised, so without
// this the bar would be labelled 0 and 100.
type heatScale struct {
	low, high float64
	known     bool
}

// ends labels the colour bar, high end first, the order ECharts draws them in.
func (h heatScale) ends() []string {
	if !h.known {
		return nil
	}
	return []string{formatValue(h.high), formatValue(h.low)}
}

// formatValue writes a cell value the way a reader would: whole numbers for
// counts, two decimals for the averages and scores.
func formatValue(v float64) string {
	if v == math.Trunc(v) && math.Abs(v) < 1e9 {
		return strconv.FormatFloat(v, 'f', 0, 64)
	}
	return strconv.FormatFloat(v, 'f', 2, 64)
}

func genHeatMap(chartData []*ChartData) (rs []opts.HeatMapData, xAxes, yAxes []string, scale heatScale, note string) {
	xAxesTotals, yAxesTotals := make(map[string]float64), make(map[string]float64)
	for _, data := range chartData {
		xAxesTotals[data.XLabel] += data.Value
		yAxesTotals[data.YLabel] += data.Value
	}

	columns, rows := heatmapColumns, heatmapRows
	if sameKeys(xAxesTotals, yAxesTotals) {
		// A matrix of a set against itself — who talks like whom — is only
		// readable if both axes hold the same members in the same order.
		// Keeping fourteen columns and ten rows of it dropped four members
		// from one side only, which moves every cell off the diagonal and
		// leaves a square chart that is not a comparison of anything.
		columns = min(columns, rows)
		rows = columns
	}

	xAxes, yAxes = axisKeys(xAxesTotals, columns), axisKeys(yAxesTotals, rows)
	if columns == rows && sameKeys(xAxesTotals, yAxesTotals) {
		yAxes = xAxes
	}
	note = showing(
		truncated(len(xAxes), len(xAxesTotals), "columns"),
		truncated(len(yAxes), len(yAxesTotals), "rows"),
	)
	var filteredChartData []*ChartData
	for _, data := range chartData {
		if slices.Contains(xAxes, data.XLabel) && slices.Contains(yAxes, data.YLabel) {
			filteredChartData = append(filteredChartData, data)
		}
	}

	// Nothing survived the top-N filter, which happens whenever the query came
	// back empty. Indexing element zero here panicked, and a panic in an
	// interaction handler takes more with it than a blank chart would.
	if len(filteredChartData) == 0 {
		return nil, xAxes, yAxes, scale, note
	}

	// Find min & max values
	var minVal, maxVal float64 = filteredChartData[0].Value, filteredChartData[0].Value
	for _, data := range filteredChartData {
		if data.Value < minVal {
			minVal = data.Value
		}
		if data.Value > maxVal {
			maxVal = data.Value
		}
	}
	scale = heatScale{low: minVal, high: maxVal, known: true}

	for _, data := range filteredChartData {
		normalizedValue := normalizeLog(data.Value, minVal, maxVal) * 100
		rs = append(rs, opts.HeatMapData{Value: [3]interface{}{slices.Index(xAxes, data.XLabel), slices.Index(yAxes, data.YLabel), normalizedValue}})
	}
	return
}

// sameKeys reports whether two axis totals cover exactly the same labels,
// which is what makes a heatmap a square matrix of a set against itself.
func sameKeys(a, b map[string]float64) bool {
	if len(a) != len(b) || len(a) == 0 {
		return false
	}
	for key := range a {
		if _, ok := b[key]; !ok {
			return false
		}
	}
	return true
}

// sunburstSlices and sunburstChildren cap the two rings.
//
// Nothing capped them before, and a sunburst of reactions by emoji and user
// came out as sixty-four inner wedges around four hundred outer ones: the
// outer ring was a solid band of overlapping black text and the inner wedges
// were a pixel wide each. These are what fits — eight wedges is 45 degrees
// apiece, and five children inside one of those is still a readable arc.
const (
	sunburstSlices   = 8
	sunburstChildren = 5
)

// sunburstLabelShare is the smallest share of the whole a slice can be and
// still be labelled, on either ring. Below about this the arc is narrower than
// its own text, so the label is drawn over its neighbours' and none of them
// can be read.
const sunburstLabelShare = 0.02

// genSunburst nests the rows into two rings: the y grouping inside, its x
// groupings outside.
//
// Both rings keep the largest few and roll the rest into "Other", which is
// what a share-of-the-whole chart has to do with a long tail — dropping it
// would leave the wedges adding up to less than the total they claim to
// divide.
func genSunburst(chartData []*ChartData) (rs []opts.SunBurstData, note string) {
	type group struct {
		total    float64
		children map[string]float64
		order    []string
	}

	groups := map[string]*group{}
	for _, data := range chartData {
		found, ok := groups[data.YLabel]
		if !ok {
			found = &group{children: map[string]float64{}}
			groups[data.YLabel] = found
		}
		if _, seen := found.children[data.XLabel]; !seen {
			found.order = append(found.order, data.XLabel)
		}
		found.total += data.Value
		found.children[data.XLabel] += data.Value
	}

	totals := map[string]float64{}
	for name, found := range groups {
		totals[name] = found.total
	}
	kept := topNKeys(totals, sunburstSlices)

	var whole float64
	for _, found := range groups {
		whole += found.total
	}
	var cutChildren bool
	var mostChildren int

	build := func(name string, found *group) opts.SunBurstData {
		ranked := slices.Clone(found.order)
		sort.SliceStable(ranked, func(i, j int) bool {
			return found.children[ranked[i]] > found.children[ranked[j]]
		})
		if len(ranked) > mostChildren {
			mostChildren = len(ranked)
		}

		var children []*opts.SunBurstData
		add := func(label string, value float64) {
			child := opts.SunBurstData{Name: label, Value: value}
			if whole > 0 && value/whole < sunburstLabelShare {
				child.Label = &opts.Label{Show: opts.Bool(false)}
			}
			children = append(children, &child)
		}
		for _, label := range ranked[:min(len(ranked), sunburstChildren)] {
			add(label, found.children[label])
		}
		if len(ranked) > sunburstChildren {
			cutChildren = true
			var rest float64
			for _, label := range ranked[sunburstChildren:] {
				rest += found.children[label]
			}
			add("Other", rest)
		}
		wedge := opts.SunBurstData{Name: name, Value: found.total, Children: children}
		if whole > 0 && found.total/whole < sunburstLabelShare {
			wedge.Label = &opts.Label{Show: opts.Bool(false)}
		}
		return wedge
	}

	for _, name := range kept {
		rs = append(rs, build(name, groups[name]))
	}

	// Everything past the eighth group becomes one wedge with nothing inside
	// it. Giving it children was tried, and they can only be the dropped
	// groups themselves, which puts two different kinds of thing on the same
	// ring — emoji beside the users in the other wedges — and makes the
	// reader believe the outer ring means one thing when it means two.
	if len(groups) > len(kept) {
		var rest float64
		for name, found := range groups {
			if !slices.Contains(kept, name) {
				rest += found.total
			}
		}
		rs = append(rs, opts.SunBurstData{Name: "Other", Value: rest})
	}

	note = showing(
		truncated(len(kept), len(groups), "groups"),
		truncatedEach(sunburstChildren, mostChildren, cutChildren),
	)
	return rs, note
}

// truncatedEach describes a cut made separately inside each group, where no
// single "n of m" is true of all of them.
func truncatedEach(kept, most int, cut bool) string {
	if !cut {
		return ""
	}
	return fmt.Sprintf("%d of up to %d in each", kept, most)
}

// Unique values in a slice
func uniqueStrings(input []string) []string {
	seen := make(map[string]struct{})
	var result []string

	for _, v := range input {
		if _, exists := seen[v]; !exists {
			seen[v] = struct{}{}
			result = append(result, v)
		}
	}
	return result
}

// normalizeLog maps a value onto 0-1 within its range, compressing the top end
// so one enormous cell cannot flatten every other into the same colour.
//
// The range is shifted to start at zero before the logarithm, which is what
// makes it defined for every input. Taking log(value+1) directly, as this used
// to, assumes the values are positive — and a semantic similarity is a cosine,
// so it runs from -100 to 100. One pair of channels that talk about opposite
// things gave minVal = -2.85, log10(-1.85) = NaN, and from there every cell in
// the chart was NaN.
//
// That failure is invisible from the Go side: go-echarts cannot marshal NaN so
// it drops the field, ECharts is handed a malformed option and throws, and the
// result is a blank container with the error only in the browser's console. The
// heatmap of similarity between channels was doing this in production.
func normalizeLog(value, minVal, maxVal float64) float64 {
	// Every cell holding the same value leaves no range to scale across, and
	// dividing by it produced NaN too. A uniform heatmap maps to the middle of
	// the scale, which says "no variation" rather than "all maximal".
	if maxVal <= minVal {
		return 0.5
	}
	if value <= minVal {
		return 0
	}
	if value >= maxVal {
		return 1
	}
	if minVal > 0 {
		return (math.Log10(value) - math.Log10(minVal)) /
			(math.Log10(maxVal) - math.Log10(minVal))
	}
	// A cosine similarity runs from -1 to 1 and a count can legitimately be
	// zero; neither has a logarithm. Linear is the right scale for them
	// anyway, since they do not span orders of magnitude.
	return (value - minVal) / (maxVal - minVal)
}

// axisKeys picks and orders the labels for one axis of a heatmap.
//
// A time axis keeps every position, in time order. Everything else keeps the
// largest n, in that order. The two cannot be the same rule: taking the
// fourteen busiest months of a year and laying them out by volume drew an axis
// reading July, February, June, March — a sequence the reader has every reason
// to read left to right, and which runs in no direction at all.
func axisKeys(totals map[string]float64, n int) []string {
	if orderedAxis(totals) && len(totals) <= orderedCeiling {
		keys := make([]string, 0, len(totals))
		for key := range totals {
			keys = append(keys, key)
		}
		// The labels are written so that sorting them as text sorts them in
		// time: zero-padded hours, and dates most significant part first.
		sort.Strings(keys)
		return keys
	}
	return topNKeys(totals, n)
}

func topNKeys(m map[string]float64, n int) []string {
	type kv struct {
		Key   string
		Value float64
	}
	var sorted []kv
	for k, v := range m {
		sorted = append(sorted, kv{k, v})
	}
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Value > sorted[j].Value
	})

	top := []string{}
	for i := 0; i < n && i < len(sorted); i++ {
		top = append(top, sorted[i].Key)
	}
	return top
}

// heatmapColumns and heatmapRows cap a heatmap's two axes. A cell has to be
// wide enough to read its colour against its neighbours, and the row labels
// have to fit down the left-hand side.
const (
	heatmapColumns = 14
	heatmapRows    = 10
)

// themeRiverTopNames caps how many bands a river shows, keeping the largest.
// Past about half a dozen the bands are too thin to follow and the palette
// starts repeating colours.
const themeRiverTopNames = 6

// radarSubjects caps how many overlaid shapes a radar shows.
//
// The limit is colour, not ink: the shapes are unfilled outlines, so they do not
// hide each other, but the only thing telling one from another is its colour and
// the palette holds nine. Six leaves the lines followable and the legend on one
// row. It was three, on the stated grounds that the fills would obscure each
// other — there are no fills, and three subjects is not a comparison.
const radarSubjects = 6

// radarIndicators caps the axes on a radar. The classifier emits 28 emotion
// labels, which as 28 spokes is a circle of unreadable text.
const radarIndicators = 8

// networkNeighbours is how many of its closest peers each subject is linked to.
//
// An absolute threshold was tried first and does not work. Everything written
// by people in one server sits in a narrow band of embedding space — the mean
// vectors of two members are typically 0.7 to 0.95 alike — so any cutoff low
// enough to keep a real edge keeps every edge, and the graph came out complete,
// which is the one shape that says nothing at all. What the chart is asked is
// who each person talks *most* like, and that is a ranking, not a threshold.
//
// Three is enough for the clusters to show and few enough to leave the circle
// readable: at twelve subjects it is at most 36 edges rather than 66.
const networkNeighbours = 3

// networkEdgeWidths is the range a link's thickness is drawn in, from the
// weakest kept edge to the strongest.
const (
	networkMinWidth = 0.6
	networkMaxWidth = 4.0
)

func (c *ChartTracker) generateThemeRiverChart(chartData []*ChartData, title string, notes []string) *charts.ThemeRiver {
	river := charts.NewThemeRiver()
	bands, note := genThemeRiver(chartData)
	river.SetGlobalOptions(append(baseOptions(title, subtitle(append(notes, note)...)),
		charts.WithSingleAxisOpts(opts.SingleAxis{
			Type: "time",
			// The bands are laid out inside this axis, so its box is the
			// chart's plotting area: it has to clear the title and the legend
			// above and leave room for the date labels below.
			Top:    "24%",
			Bottom: "12%",
			Left:   "5%",
			Right:  "5%",
		}),
		charts.WithTooltipOpts(opts.Tooltip{Show: opts.Bool(true), Trigger: "axis"}),
		topLegend(),
	)...)
	// No labels inside the bands: ECharts writes each band's name at its left
	// edge, where on a year of data the bands are a few pixels apart and the
	// names land on top of each other. The legend above already names them.
	river.AddSeries(c.metricLabel(), bands,
		charts.WithLabelOpts(opts.Label{Show: opts.Bool(false)}))
	return river
}

func (c *ChartTracker) generateRadarChart(chartData []*ChartData, title string, notes []string) *charts.Radar {
	radar := charts.NewRadar()
	indicators, series, note := genRadar(chartData, c.Metric.Additive())

	radar.SetGlobalOptions(append(baseOptions(title, subtitle(append(notes, note)...)),
		charts.WithRadarComponentOpts(opts.RadarComponent{
			Indicator: indicators,
			Shape:     "polygon",
			SplitArea: &opts.SplitArea{Show: opts.Bool(true)},
			SplitLine: &opts.SplitLine{Show: opts.Bool(true)},
			// Nudged below the middle to clear the title and legend. The web
			// has no radius option, so the axis names sit wherever the default
			// 75% puts them; the offset is what keeps the topmost one from
			// landing on the legend.
			Center:   []string{"50%", "58%"},
			AxisName: &opts.AxisName{Show: opts.Bool(true), FontSize: labelFontSize},
		}),
		// The only chart here where the legend is load-bearing: the shapes are
		// distinguishable only by colour.
		topLegend(),
	)...)

	// One series per subject rather than one series of several shapes. Radar
	// draws either the same way, but go-echarts builds the legend from the
	// series names — Validate overwrites whatever legend data it was given — so
	// a single series produced a one-entry legend naming the metric, for a chart
	// whose whole point is telling the subjects apart by colour.
	for _, subject := range series {
		radar.AddSeries(subject.Name, []opts.RadarData{subject})
	}
	return radar
}

func (c *ChartTracker) generateScatterChart(chartData []*ChartData, title string, notes []string) *charts.Scatter {
	scatter := charts.NewScatter()
	points, note := genScatter(chartData)
	scatter.SetGlobalOptions(append(baseOptions(title, subtitle(append(notes, showing(note))...)),
		// Both axes are principal components. The numbers on them are not a
		// quantity of anything — they are positions along a direction found in
		// the data, in arbitrary units — so the ticks carry no labels. The
		// axes themselves are drawn and named, because a cloud of dots in an
		// empty white rectangle reads as a chart that failed to draw its axes
		// rather than as one whose axes have no scale to show.
		charts.WithXAxisOpts(opts.XAxis{
			Type:         "value",
			Name:         "component 1",
			NameLocation: "center",
			NameGap:      20,
			Scale:        opts.Bool(true),
			AxisLabel:    &opts.AxisLabel{Show: opts.Bool(false)},
			AxisTick:     &opts.AxisTick{Show: opts.Bool(false)},
			AxisLine:     &opts.AxisLine{Show: opts.Bool(true)},
			SplitLine:    &opts.SplitLine{Show: opts.Bool(true)},
		}),
		charts.WithYAxisOpts(opts.YAxis{
			Type:         "value",
			Name:         "component 2",
			NameLocation: "center",
			NameGap:      20,
			Scale:        opts.Bool(true),
			AxisLabel:    &opts.AxisLabel{Show: opts.Bool(false)},
			AxisLine:     &opts.AxisLine{Show: opts.Bool(true)},
			SplitLine:    &opts.SplitLine{Show: opts.Bool(true)},
		}),
		namedAxisGrid(),
		topLegend(),
	)...)

	for _, series := range points {
		options := []charts.SeriesOpts{
			charts.WithLabelOpts(opts.Label{Show: opts.Bool(false)}),
		}
		if series.muted {
			options = append(options,
				charts.WithItemStyleOpts(opts.ItemStyle{Color: "#bbbbbb"}))
		} else if anchor, ok := series.anchor(); ok {
			// The group's name written where its points are.
			//
			// Without it the chart is a cloud of coloured dots above a legend,
			// and matching a colour in the legend to a region of the cloud is
			// work the reader should not have to do — particularly here, where
			// the names are whole sentences and the regions overlap.
			options = append(options, charts.WithMarkPointNameCoordItemOpts(
				opts.MarkPointNameCoordItem{
					Name:       series.name,
					Coordinate: []any{anchor.X, anchor.Y},
					Symbol:     "circle",
					SymbolSize: 8,
					Label: &opts.Label{
						Show:      opts.Bool(true),
						Formatter: "{b}",
						Position:  "top",
						FontSize:  labelFontSize,
					},
				}))
		}
		scatter.AddSeries(series.name, series.data, options...)
	}
	return scatter
}

func (c *ChartTracker) generateNetworkChart(chartData []*ChartData, title string, notes []string) *charts.Graph {
	graph := charts.NewGraph()
	graph.SetGlobalOptions(append(baseOptions(title, subtitle(notes...)), noLegend())...)

	nodes, links := genNetwork(chartData)
	graph.AddSeries(c.metricLabel(), nodes, links,
		charts.WithGraphChartOpts(opts.GraphChart{
			// Circular rather than force-directed.
			//
			// A force layout starts from random positions and keeps moving, so
			// the snapshot caught it mid-settle and in a different arrangement
			// every time — including arrangements with a node half off the top
			// of the canvas and its label over the title. A circle is
			// deterministic and inscribed in the series box, so the picture is
			// the same for the same data and always fits.
			//
			// What it gives up is clustering: a force layout pulls similar
			// subjects together, and a circle does not. The edges still carry
			// that, since an edge is only drawn above networkEdgeFloor, and
			// node size still shows who resembles everyone.
			Layout:             "circular",
			Roam:               opts.Bool(false),
			FocusNodeAdjacency: opts.Bool(false),
		}),
		charts.WithLabelOpts(opts.Label{
			Show: opts.Bool(true), Position: "right", FontSize: labelFontSize,
		}),
	)
	// Room for the title above and, on the right, for the node labels, which
	// are drawn outside the box.
	applyJS(graph, seriesBoxJS("22%", "20%", "8%", "6%"))
	return graph
}

func genThemeRiver(chartData []*ChartData) (rs []opts.ThemeRiverData, note string) {
	// Largest bands only, chosen on the total across the whole range so a name
	// does not appear and vanish between time points.
	totals := map[string]float64{}
	for _, d := range chartData {
		totals[d.YLabel] += d.Value
	}
	keep := topNKeys(totals, themeRiverTopNames)
	note = showing(truncated(len(keep), len(totals), "bands"))

	for _, d := range chartData {
		// Zero values are dropped rather than carried: opts.ThemeRiverData tags
		// Value as omitempty, so a zero would serialize to a point with no value
		// at all, which is worse than no point.
		if d.Value == 0 || !slices.Contains(keep, d.YLabel) {
			continue
		}
		rs = append(rs, opts.ThemeRiverData{
			Date:  d.XLabel,
			Value: d.Value,
			Name:  d.YLabel,
		})
	}
	return
}

// genRadar turns the rows into one shape per subject over a shared set of axes.
//
// The x grouping is the subject (a user) and the y grouping is the axis (an
// emotion), matching how the mood groupings select them.
func genRadar(chartData []*ChartData, additive bool) (indicators []*opts.Indicator, series []opts.RadarData, note string) {
	subjectTotals, axisTotals := map[string]float64{}, map[string]float64{}
	for _, d := range chartData {
		subjectTotals[d.XLabel] += d.Value
		axisTotals[d.YLabel] += d.Value
	}
	subjects := topNKeys(subjectTotals, radarSubjects)
	axes := topNKeys(axisTotals, radarIndicators)

	values := map[string]map[string]float64{}
	for _, d := range chartData {
		if !slices.Contains(subjects, d.XLabel) || !slices.Contains(axes, d.YLabel) {
			continue
		}
		if values[d.XLabel] == nil {
			values[d.XLabel] = map[string]float64{}
		}
		values[d.XLabel][d.YLabel] += d.Value
	}

	for _, axis := range axes {
		low, high := axisRange(values, subjects, axis, additive)
		indicators = append(indicators, &opts.Indicator{
			Name: axis,
			Min:  float32(low),
			Max:  float32(high),
		})
	}
	for _, subject := range subjects {
		row := make([]float64, len(axes))
		for i, axis := range axes {
			row[i] = values[subject][axis]
		}
		series = append(series, opts.RadarData{Name: subject, Value: row})
	}

	note = subtitle(
		showing(
			truncated(len(subjects), len(subjectTotals), "subjects"),
			truncated(len(axes), len(axisTotals), "axes"),
		),
		zoomedNote(additive),
	)
	return
}

// radarFloor is how much of a spoke's range is left below its lowest reading,
// so the subject holding it is drawn just inside the centre rather than on it.
// A point exactly at the centre is indistinguishable from a missing one.
const radarFloor = 0.1

// axisRange is the span one spoke of a radar is drawn over.
//
// Where it starts is the whole question. A count's zero is a real quantity —
// nobody used that emoji — so a count is drawn from zero, and a subject that
// scored nothing sits at the centre where it belongs.
//
// A score's zero is not. Mood intensity runs about 0.64 to 0.86 and a cosine
// similarity between two members of the same server about 0.93 to 1.00, so
// drawn from zero every subject lands within a few pixels of the rim and six
// shapes become one thick outline — which is what this chart was doing. For
// those the spoke covers the readings themselves, so the differences between
// subjects are the whole of the picture rather than a rounding error at its
// edge. That is a suppressed baseline, which is why the chart says so
// underneath.
func axisRange(values map[string]map[string]float64, subjects []string, axis string, additive bool) (low, high float64) {
	first := true
	for _, subject := range subjects {
		v, ok := values[subject][axis]
		if !ok {
			// A subject with no reading on this axis is drawn at zero by
			// ECharts, so zero has to be inside the range.
			v = 0
		}
		if first {
			low, high, first = v, v, false
			continue
		}
		low, high = math.Min(low, v), math.Max(high, v)
	}

	if additive {
		low = math.Min(low, 0)
	} else if span := high - low; span > 0 {
		low -= span * radarFloor
	}

	if high <= low {
		// Every subject scored the same, so there is no range to draw over.
		// Widening it by a unit keeps ECharts from dividing by zero, and puts
		// the one shared reading in the middle of the spoke, which says "no
		// difference" rather than "all maximal".
		low, high = low-1, high+1
	}
	return low, high
}

// zoomedNote says that the spokes do not start at zero, for the charts where
// they do not.
func zoomedNote(additive bool) string {
	if additive {
		return ""
	}
	return "spokes cover their own range, not from zero"
}

// scatterSeries is one group of points drawn in a single colour.
type scatterSeries struct {
	name string
	data []opts.ScatterData
	// muted marks the catch-all series, drawn in grey so it reads as
	// background rather than as one more channel.
	muted bool
}

// scatterSeriesMax is how many groups the scatter colours separately. The
// default palette holds nine, and the tenth series repeats the first.
const scatterSeriesMax = 8

// anchor is where the group's name is written: the median of its points, not
// the mean, so one outlier cannot drag the label off into empty space.
func (s scatterSeries) anchor() (Point, bool) {
	if len(s.data) == 0 {
		return Point{}, false
	}
	xs := make([]float64, 0, len(s.data))
	ys := make([]float64, 0, len(s.data))
	for _, point := range s.data {
		pair, ok := point.Value.([]any)
		if !ok || len(pair) != 2 {
			continue
		}
		x, xok := pair[0].(float64)
		y, yok := pair[1].(float64)
		if !xok || !yok {
			continue
		}
		xs = append(xs, x)
		ys = append(ys, y)
	}
	if len(xs) == 0 {
		return Point{}, false
	}
	sort.Float64s(xs)
	sort.Float64s(ys)
	return Point{X: xs[len(xs)/2], Y: ys[len(ys)/2]}, true
}

// genScatter groups the projected points into one series per x label, so the
// legend colours them by channel.
func genScatter(chartData []*ChartData) ([]scatterSeries, string) {
	var order []string
	grouped := map[string][]opts.ScatterData{}
	for _, d := range chartData {
		if d.Point == nil {
			continue
		}
		if _, seen := grouped[d.XLabel]; !seen {
			order = append(order, d.XLabel)
		}
		grouped[d.XLabel] = append(grouped[d.XLabel], opts.ScatterData{
			Value: []any{d.Point.X, d.Point.Y},
			// Small and semi-transparent: with a thousand points the density of
			// the cloud is the signal, and opaque markers hide it.
			SymbolSize: 6,
		})
	}

	// Biggest groups first so the legend leads with the channels that dominate
	// the picture.
	sort.SliceStable(order, func(i, j int) bool { return len(grouped[order[i]]) > len(grouped[order[j]]) })

	// One series per channel for the busiest few, and one for everything else.
	//
	// The palette holds nine colours and ECharts cycles it, so a server with
	// thirty-six channels got a legend four rows deep in which four different
	// channels were the same blue. A legend that cannot be used to tell two
	// points apart is worse than no legend: it invites the reader to.
	kept := order
	var rest []opts.ScatterData
	if len(order) > scatterSeriesMax {
		kept = order[:scatterSeriesMax]
		for _, name := range order[scatterSeriesMax:] {
			rest = append(rest, grouped[name]...)
		}
	}

	series := make([]scatterSeries, 0, len(kept)+1)
	for _, name := range kept {
		series = append(series, scatterSeries{name: name, data: grouped[name]})
	}
	if len(rest) > 0 {
		series = append(series, scatterSeries{name: "Other", data: rest, muted: true})
	}
	return series, truncated(len(kept), len(order), "groups")
}

// genNetwork turns a similarity matrix into a graph of who talks most like whom.
//
// Each subject is linked to its networkNeighbours closest peers, and a pair is
// drawn if either of them ranks the other that highly. Keeping the union rather
// than the intersection matters: a quiet member whose nearest neighbour is the
// server's most prolific poster would otherwise have no edge at all, because
// that poster's own three closest are other prolific posters.
func genNetwork(chartData []*ChartData) ([]opts.GraphNode, []opts.GraphLink) {
	order, similarity := similarityMatrix(chartData)

	// Each subject's own shortlist, unioned into one set of undirected pairs.
	type pair struct{ a, b string }
	kept := map[pair]float64{}
	for _, from := range order {
		for _, to := range nearestPeers(from, order, similarity) {
			key := pair{from, to}
			if from > to {
				key = pair{to, from}
			}
			kept[key] = similarity[from][to]
		}
	}

	// Sorted so the same matrix always produces the same option, which is what
	// lets the rendered chart be compared between runs.
	pairs := make([]pair, 0, len(kept))
	for p := range kept {
		pairs = append(pairs, p)
	}
	sort.Slice(pairs, func(i, j int) bool {
		if kept[pairs[i]] != kept[pairs[j]] {
			return kept[pairs[i]] > kept[pairs[j]]
		}
		if pairs[i].a != pairs[j].a {
			return pairs[i].a < pairs[j].a
		}
		return pairs[i].b < pairs[j].b
	})

	weakest, strongest := math.Inf(1), math.Inf(-1)
	for _, v := range kept {
		weakest, strongest = math.Min(weakest, v), math.Max(strongest, v)
	}

	degree := map[string]int{}
	links := make([]opts.GraphLink, 0, len(pairs))
	for _, p := range pairs {
		degree[p.a]++
		degree[p.b]++
		links = append(links, opts.GraphLink{
			Source: p.a,
			Target: p.b,
			Value:  float32(kept[p]),
			// Thickness carries the similarity. Scaled across the edges that
			// survived rather than from zero, because they all sit in the same
			// narrow band and a 0-100 scale would draw them identically.
			LineStyle: &opts.LineStyle{
				Width:   float32(scale(kept[p], weakest, strongest, networkMinWidth, networkMaxWidth)),
				Opacity: opts.Float(float32(scale(kept[p], weakest, strongest, 0.35, 0.9))),
			},
		})
	}

	// Ordered so that subjects who resemble each other sit next to each other
	// on the circle. The layout places nodes in data order, so without this the
	// ring is arranged by who talks most, which says nothing about who
	// resembles whom — the question the chart is for.
	nodes := make([]opts.GraphNode, 0, len(order))
	for _, name := range seriate(order, similarity) {
		nodes = append(nodes, opts.GraphNode{
			Name: name,
			// Size is the count of edges, not their total similarity: every
			// subject's similarities add up to about the same amount, so the
			// total made every node the same size.
			Value:      float32(degree[name]),
			SymbolSize: 12 + 4*degree[name],
		})
	}
	return nodes, links
}

// similarityMatrix reads the rows into a lookup, dropping the diagonal — every
// subject is identical to itself, which is not a finding.
func similarityMatrix(chartData []*ChartData) ([]string, map[string]map[string]float64) {
	var order []string
	similarity := map[string]map[string]float64{}
	for _, d := range chartData {
		if !slices.Contains(order, d.XLabel) {
			order = append(order, d.XLabel)
		}
		if d.Xaxes == d.Yaxes {
			continue
		}
		if similarity[d.XLabel] == nil {
			similarity[d.XLabel] = map[string]float64{}
		}
		similarity[d.XLabel][d.YLabel] = d.Value
	}
	return order, similarity
}

// nearestPeers returns a subject's closest peers, most similar first.
func nearestPeers(from string, order []string, similarity map[string]map[string]float64) []string {
	peers := make([]string, 0, len(order))
	for _, to := range order {
		if to == from {
			continue
		}
		if _, ok := similarity[from][to]; ok {
			peers = append(peers, to)
		}
	}
	sort.SliceStable(peers, func(i, j int) bool {
		return similarity[from][peers[i]] > similarity[from][peers[j]]
	})
	if len(peers) > networkNeighbours {
		peers = peers[:networkNeighbours]
	}
	return peers
}

// seriate orders subjects so that similar ones end up adjacent, by walking from
// the first to its nearest unvisited peer and on from there.
//
// A greedy chain, not an optimal ordering — that is a travelling-salesman
// problem and this is a dozen points on a circle. It starts from order[0],
// which similarityData has already made the most talkative subject, so the
// result is deterministic for a given matrix.
func seriate(order []string, similarity map[string]map[string]float64) []string {
	if len(order) < 3 {
		return order
	}
	visited := map[string]bool{order[0]: true}
	chain := []string{order[0]}
	for len(chain) < len(order) {
		current := chain[len(chain)-1]
		best, bestValue := "", math.Inf(-1)
		for _, candidate := range order {
			if visited[candidate] {
				continue
			}
			if v := similarity[current][candidate]; v > bestValue {
				best, bestValue = candidate, v
			}
		}
		if best == "" {
			// No similarity recorded from here to anything left; take them in
			// the order they came.
			for _, candidate := range order {
				if !visited[candidate] {
					best = candidate
					break
				}
			}
		}
		visited[best] = true
		chain = append(chain, best)
	}
	return chain
}

// scale maps a value from one range onto another, returning the middle of the
// target range when the source range is empty.
func scale(value, low, high, min, max float64) float64 {
	if high <= low {
		return (min + max) / 2
	}
	return min + (value-low)/(high-low)*(max-min)
}

// sankeyNodes caps the first column of a sankey, and both columns of a
// two-column one.
//
// A band has to be thick enough to be followed across the gap, and the node it
// leaves has to be tall enough to hold its name. Ten a side is up to a hundred
// bands, which is already dense; the real constraint is the labels, since ten
// names down 500px of canvas is about as many as fit without overlapping.
const sankeyNodes = 10

// sankeyStageNodes caps every column after the first of a multi-stage sankey.
//
// Three columns of ten would be two hundred bands, twice what the two-column
// chart already strains to hold, and every extra column also takes a share of
// the width the bands need in order to be followed across. Ten into six into
// six is ninety-six bands, which is the crowding of the chart that works. The
// first column keeps the ten because it is the one the reader starts from.
const sankeyStageNodes = 6

// generateSankeyChart draws the groupings flowing into each other, left to
// right: the y grouping into the x grouping, and on into the z grouping where
// the grouping has a third stage.
//
// y is the source because that is the order the headings read in: buildQuery
// selects the y column first and groupLabel names it first, so "Channel & User"
// is channels on the left and users on the right, and "Hour → Channel → User"
// is hours, channels and people in that order across the canvas.
func (c *ChartTracker) generateSankeyChart(chartData []*ChartData, title string, notes []string) (*charts.Sankey, error) {
	sankey := charts.NewSankey()
	nodes, links, note := genSankey(chartData)
	if len(links) == 0 {
		// Handed nothing to lay out, ECharts throws while placing the first
		// node and the canvas stays blank, so this is reported rather than
		// drawn. It takes a selection narrow enough that no pair of categories
		// has a row between them — one user and one channel they never posted
		// in — which is a choice the asker can take back.
		return nil, selectionErrorf("nothing flows between those groupings in this selection")
	}

	sankey.SetGlobalOptions(append(baseOptions(title, subtitle(append(notes, note)...)), noLegend())...)

	sankey.AddSeries(c.metricLabel(), nodes, links,
		charts.WithLabelOpts(opts.Label{
			Show: opts.Bool(true), FontSize: labelFontSize,
		}),
		// Translucent bands, coloured from the node they leave. Opaque ones
		// hide each other where they cross, and a sankey of a hundred bands is
		// mostly crossings; at this opacity the overlaps darken instead, which
		// is the picture the reader wants anyway.
		charts.WithLineStyleOpts(opts.LineStyle{
			Color: "source", Opacity: opts.Float(0.35), Curveness: 0.5,
		}),
	)
	// Room for the title above and, on the right, for the names of the
	// right-hand column, which ECharts draws outside the node. A sankey has no
	// grid to be laid out in, so this goes the same way the network chart's box
	// does — see seriesBoxJS.
	applyJS(sankey, seriesBoxJS("16%", "16%", "5%", "2%"),
		emojiSeriesLabelJS(append(
			c.emojiLabels(chartData, true), c.emojiLabels(chartData, false)...)))
	return sankey, nil
}

// genSankey turns the grouped rows into a flow across the chart's columns: the
// y categories into the x categories, and on into the z categories where the
// grouping has a third stage.
//
// The tail of a column is dropped rather than rolled into an "Other" node. Two
// "Other"s would be one node by name — a sankey identifies a node by its name —
// and so a band from one column's leftovers to the next column's leftovers
// would be an edge from that node to itself, which is a cycle and lays out as
// nothing. The note says what was left out.
func genSankey(chartData []*ChartData) (nodes []opts.SankeyNode, links []opts.SankeyLink, note string) {
	columns := sankeyColumns(chartData)

	// What each column's categories are worth, so the largest few can be kept.
	totals := make([]map[string]float64, columns)
	for column := range totals {
		totals[column] = map[string]float64{}
	}
	for _, d := range chartData {
		for column, name := range sankeyPath(d, columns) {
			totals[column][name] += d.Value
		}
	}

	// The largest few of each column, and then the cycle guard. A name an
	// earlier column has already taken is given up by the later one: the same
	// name in two columns is one node with a band leaving it that arrives back
	// in a column the flow has already passed, which is a cycle the layout
	// cannot resolve and draws as nothing. With two columns that is the person
	// whose display name is exactly a channel's name; with three there are
	// three pairs of columns it can happen between. Either way the columns hold
	// different kinds of thing, so it is rare, and worth surviving rather than
	// blanking the chart over.
	kept := make([][]string, columns)
	taken := map[string]bool{}
	var collided int
	for column := range kept {
		limit := sankeyNodes
		if column > 0 && columns > 2 {
			limit = sankeyStageNodes
		}
		kept[column] = slices.DeleteFunc(topNKeys(totals[column], limit),
			func(name string) bool {
				if taken[name] {
					collided++
					return true
				}
				return false
			})
		for _, name := range kept[column] {
			taken[name] = true
		}
	}

	// Summed rather than assigned: the rows are already one per path, but
	// shortenLabels can cut two long names to the same sixteen characters, and
	// two links between the same pair of nodes draw on top of each other.
	//
	// A row counts only where every one of its stages survived the cap. Taking
	// the part of a path whose two ends both happen to be drawn would leave a
	// middle node with more arriving than leaves it, which ECharts draws as a
	// band that stops in mid-air — and what stopped there is rows that are not
	// on the chart to be seen. This way every band runs the whole way across.
	flows := make([]map[string]map[string]float64, columns-1)
	for gap := range flows {
		flows[gap] = map[string]map[string]float64{}
	}
	for _, d := range chartData {
		path := sankeyPath(d, columns)
		if !keptPath(path, kept) {
			continue
		}
		for gap := range flows {
			if flows[gap][path[gap]] == nil {
				flows[gap][path[gap]] = map[string]float64{}
			}
			flows[gap][path[gap]][path[gap+1]] += d.Value
		}
	}

	used := map[string]bool{}
	for gap, flow := range flows {
		for _, source := range kept[gap] {
			for _, target := range kept[gap+1] {
				value := flow[source][target]
				if value <= 0 {
					continue
				}
				used[source], used[target] = true, true
				links = append(links, opts.SankeyLink{
					Source: source, Target: target, Value: float32(value),
				})
			}
		}
	}

	// Only the nodes something actually flows through. A node with no band is
	// drawn as a bare rectangle with a name beside it, which reads as a
	// category whose value is too small to see rather than one that was cut.
	drawn := make([]int, columns)
	for column, names := range kept {
		depth := column
		for _, name := range names {
			if !used[name] {
				continue
			}
			drawn[column]++
			// Every node is pinned to the column it was counted in. Left to
			// itself ECharts works a column out from the links, and nodeAlign
			// defaults to "justify", which puts any node with nothing leaving
			// it in the last column of the chart — so a person in the middle
			// of a chain would be drawn among the channels at the end of it
			// the moment a band stopped there. None does, because a band only
			// counts if it runs the whole way across, but which column a node
			// belongs to is a fact about the grouping and should not rest on
			// that.
			nodes = append(nodes, opts.SankeyNode{Name: name, Depth: &depth})
		}
	}

	cuts := make([]string, columns)
	for column := range cuts {
		cuts[column] = truncated(drawn[column], len(totals[column]),
			sankeyNoun(column, columns))
	}
	note = showing(cuts...)
	if collided > 0 {
		note = subtitle(note, fmt.Sprintf("%d name in more than one column, dropped", collided))
	}
	return nodes, links, note
}

// sankeyColumns is how many columns the rows describe.
//
// Read from the rows rather than taken from the grouping, because genSankey is
// handed nothing else, and because a flow whose third stage came back empty on
// every row is a two-column chart whatever the menu called it.
func sankeyColumns(chartData []*ChartData) int {
	for _, d := range chartData {
		if d.ZLabel != "" {
			return 3
		}
	}
	return 2
}

// sankeyPath is one row's name in each column, or nothing when the row cannot
// be placed in the flow at all: an empty label is a node with no name, and a
// value of zero or less is a band with no width.
func sankeyPath(d *ChartData, columns int) []string {
	if d.Value <= 0 {
		return nil
	}
	path := []string{d.YLabel, d.XLabel, d.ZLabel}[:columns]
	for _, name := range path {
		if name == "" {
			return nil
		}
	}
	return path
}

// keptPath reports whether every stage of a path survived its column's cap. A
// row that could not be placed at all has no path and is not kept.
func keptPath(path []string, kept [][]string) bool {
	if len(path) == 0 {
		return false
	}
	for column, name := range path {
		if !slices.Contains(kept[column], name) {
			return false
		}
	}
	return true
}

// sankeyNoun names one column's categories for the truncation note. The two
// ends of a flow are where it comes from and where it ends up; a column in
// between is somewhere it passes through on the way.
func sankeyNoun(column, columns int) string {
	switch column {
	case 0:
		return "sources"
	case columns - 1:
		return "destinations"
	default:
		return "stops"
	}
}

// generateWordCloudChart sizes each category's name by its value.
func (c *ChartTracker) generateWordCloudChart(chartData []*ChartData, title string, notes []string) *charts.WordCloud {
	cloud := charts.NewWordCloud()
	// A word cloud is not an ECharts series: it comes from a plugin, and
	// go-echarts reaches for a build of it that only works against ECharts 4,
	// pulling in a second copy of the whole library to run it. That cannot
	// stand on the debug page, where every chart shares one set of script tags
	// — whichever copy loads last is the one window.echarts refers to, so
	// either the word clouds draw nothing or every other chart is quietly drawn
	// by a library five major versions old. Swapped here for the plugin's own
	// ECharts 5 build. See wordCloudPlugin.
	cloud.JSAssets.Remove(opts.CompatibleEchartsJS)
	cloud.JSAssets.Remove(wordCloudLegacyPlugin)
	cloud.AddCustomizedJSAssets(wordCloudPlugin)

	cloud.SetGlobalOptions(append(baseOptions(title, subtitle(notes...)), noLegend())...)

	words := genWordCloud(chartData)
	// Before the series is added: the substitution changes the names the
	// plugin lays out, so it has to happen while the words are still ours.
	emoji := swapWordCloudEmoji(words, c.emojiLabels(chartData, true))
	cloud.AddSeries(c.metricLabel(), words,
		charts.WithWorldCloudChartOpts(opts.WordCloudChart{
			Shape: "circle",
			// The largest name is six times the smallest. The bottom of the
			// range is where a name stops being readable once Discord has
			// scaled the image; the top is what makes the cloud fill its box,
			// since the plugin lays words out from the middle and stops once
			// they all fit — at a lower ceiling eighty words sit in a huddle in
			// the centre with white space all round them.
			SizeRange: []float32{14, 86},
			// Horizontal only. Rotated words pack tighter, but a cloud of a
			// server's vocabulary is read, not admired, and turning a quarter
			// of it on its side doubles the work of reading it.
			RotationRange: []float32{0, 0},
		}))
	applyJS(cloud, wordCloudBoxJS(words), emoji)
	return cloud
}

// wordCloudBoxJS places the cloud on the canvas and colours it.
//
// Both go through a merging setOption for the same reason the network chart's
// box does — see seriesBoxJS — and both have to, for reasons of the plugin's
// own. It takes its area from left/top/width/height and ignores right and
// bottom, so the usual four margins put the cloud off centre. And its colour is
// a callback, which go-echarts writes into textStyle.normal, where ECharts 5
// does not look: left alone every word comes out the same shade of blue.
func wordCloudBoxJS(words []opts.WordCloudData) string {
	low, high := math.Inf(1), math.Inf(-1)
	for _, word := range words {
		value, ok := word.Value.(float64)
		if !ok {
			continue
		}
		low, high = math.Min(low, value), math.Max(high, value)
	}
	if math.IsInf(low, 1) || high <= low {
		// One word, or none. Nothing to shade against, so everything takes the
		// dark end rather than dividing by zero.
		low, high = 0, 1
	}

	// Darker the more often the word was used, from one hue, rather than the
	// plugin's own default of a different random colour per word. A random
	// colour is a difference the reader can see and cannot account for; this
	// one says the same thing the size does, which is what makes a cloud of a
	// hundred words skimmable rather than merely dense.
	//
	// Square-rooted because word counts are not spread evenly: the top word
	// here is said five times as often as the tenth and fifty times as often as
	// the eightieth, so a linear ramp leaves everything but the first few at
	// the palest end.
	return fmt.Sprintf(`%%MY_ECHARTS%%.setOption({series:[{
		left:"6%%", top:"17%%", width:"88%%", height:"78%%",
		textStyle:{color:function(p){
			var t=Math.sqrt(Math.max(0,Math.min(1,(p.value-%[1]f)/%[2]f)));
			var a=[160,174,222], b=[49,68,140], o=[];
			for(var i=0;i<3;i++){o.push(Math.round(a[i]+(b[i]-a[i])*t));}
			return "rgb("+o.join(",")+")";
		}}
	}]});`, low, high-low)
}

// genWordCloud turns the rows into sized names.
//
// Zero and negative values are dropped: the plugin maps a value onto a font
// size, and a word with nothing behind it would still be drawn at the bottom of
// the range, where it looks exactly like a word that was said a few times.
func genWordCloud(chartData []*ChartData) (rs []opts.WordCloudData) {
	for _, d := range chartData {
		if d.Value <= 0 || d.XLabel == "" {
			continue
		}
		rs = append(rs, opts.WordCloudData{Name: d.XLabel, Value: d.Value})
	}
	return
}
