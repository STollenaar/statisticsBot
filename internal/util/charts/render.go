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
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/go-echarts/go-echarts/v2/charts"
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
type chartRenderer interface {
	Render(w io.Writer) error
	RenderContent() []byte
}

// renderer builds the chart for this tracker's type.
//
// Single switch on purpose: it used to be repeated for the live and debug
// paths, which meant a new chart type silently worked in one and not the other.
func (c *ChartTracker) renderer(data []*ChartData, title string) (chartRenderer, error) {
	// One place to cut the labels down, so every chart type gets it: see
	// shortenLabels.
	data = shortenLabels(data)
	switch c.ChartType {
	case BarChart:
		return c.generateBarChart(data, title), nil
	case PieChart:
		return c.generatePieChart(data, title), nil
	case LineChart:
		return c.generateLineChart(data, title), nil
	case HeatmapChart:
		return c.generateHeatMapChart(data, title), nil
	case SunburstChart:
		return c.generateSunBurstChart(data, title), nil
	case ThemeRiverChart:
		return c.generateThemeRiverChart(data, title), nil
	case RadarChart:
		return c.generateRadarChart(data, title), nil
	case ScatterChart:
		return c.generateScatterChart(data, title), nil
	case NetworkChart:
		return c.generateNetworkChart(data, title), nil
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

func (c *ChartTracker) GenerateDebugChart() {
	data, err := c.getDebugData()
	if err != nil {
		slog.Error("error getting debug chart data", slog.Any("err", err))
	}

	f, err := os.Create("chart.html")
	if err != nil {
		slog.Error("error creating the debug chart file", slog.Any("err", err))
		return
	}
	defer f.Close()

	chart, err := c.renderer(data, c.title())
	if err != nil {
		slog.Error("error building the debug chart", slog.Any("err", err))
		return
	}
	if err := chart.Render(f); err != nil {
		slog.Error("error rendering the debug chart", slog.Any("err", err))
	}
}

func (c *ChartTracker) generateBarChart(chartData []*ChartData, title string) *charts.Bar {
	// create a new bar instance
	bar := charts.NewBar()
	bar.SetGlobalOptions(append(baseOptions(title, ""),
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
	applyJS(bar, emojiAxisLabelJS("xAxis", toXaxes(chartData)))
	// Where the magic happens
	return bar
}

func (c *ChartTracker) generatePieChart(chartData []*ChartData, title string) *charts.Pie {
	pie := charts.NewPie()

	pie.SetGlobalOptions(append(baseOptions(title, ""), noLegend())...)

	// Pulled in from the default 75% and nudged down, because the slice labels
	// are drawn outside the ring with a lead line: at the default size those
	// labels are what runs off the canvas, not the pie.
	pie.AddSeries(c.metricLabel(), genPieData(chartData),
		charts.WithPieChartOpts(opts.PieChart{
			Radius: []string{"0%", "55%"},
			Center: []string{"50%", "56%"},
		}))
	applyJS(pie, emojiSeriesLabelJS(toXaxes(chartData)))
	return pie
}

func (c *ChartTracker) generateLineChart(chartData []*ChartData, title string) *charts.Line {
	line := charts.NewLine()
	line.SetGlobalOptions(append(baseOptions(title, ""),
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
	applyJS(line, emojiAxisLabelJS("xAxis", toXaxes(chartData)))
	return line
}

func (c *ChartTracker) generateSunBurstChart(chartData []*ChartData, title string) *charts.Sunburst {
	sunburst := charts.NewSunburst()

	sunburst.SetGlobalOptions(append(baseOptions(title, ""), noLegend())...)

	sunburst.AddSeries(c.metricLabel(), genSunburst(chartData))
	applyJS(sunburst, emojiSeriesLabelJS(append(toXaxes(chartData), toYaxes(chartData)...)))
	return sunburst
}

func (c *ChartTracker) generateHeatMapChart(chartData []*ChartData, title string) *charts.HeatMap {
	heatmap := charts.NewHeatMap()
	heatMapData, xAxes, yAxes, note := genHeatMap(chartData)

	heatmap.SetGlobalOptions(append(baseOptions(title, note),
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
		charts.WithVisualMapOpts(opts.VisualMap{
			Show: opts.Bool(false),
			InRange: &opts.VisualMapInRange{
				Color: []string{"#50a3ba", "#eac736", "#d94e5d"},
			},
		}),
		cartesianGrid(false),
		noLegend(),
	)...)

	heatmap.
		SetXAxis(xAxes).
		AddSeries(
			c.metricLabel(),
			heatMapData,
		)
	applyJS(heatmap, emojiAxisLabelJS("xAxis", xAxes), emojiAxisLabelJS("yAxis", yAxes))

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

func genHeatMap(chartData []*ChartData) (rs []opts.HeatMapData, xAxes, yAxes []string, note string) {
	xAxesTotals, yAxesTotals := make(map[string]float64), make(map[string]float64)
	for _, data := range chartData {
		xAxesTotals[data.XLabel] += data.Value
		yAxesTotals[data.YLabel] += data.Value
	}
	xAxes, yAxes = topNKeys(xAxesTotals, heatmapColumns), topNKeys(yAxesTotals, heatmapRows)
	note = subtitle(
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
		return nil, xAxes, yAxes, note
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

	for _, data := range filteredChartData {
		normalizedValue := normalizeLog(data.Value, minVal, maxVal) * 100
		// rs = append(rs, opts.HeatMapData{
		// 	Value: [3]interface{}{data.Xaxes, data.Yaxes, normalizedValue * 100}, // Scale to 0-100
		// })
		rs = append(rs, opts.HeatMapData{Value: [3]interface{}{slices.Index(xAxes, data.XLabel), slices.Index(yAxes, data.YLabel), normalizedValue}})
	}
	return
}

func genSunburst(chartData []*ChartData) (rs []opts.SunBurstData) {
	yAxes := uniqueStrings(toYaxes(chartData))

	type sunburst struct {
		value    float64
		children []*opts.SunBurstData
	}

	yAxesData := make(map[string]sunburst)

	for _, data := range chartData {
		if slices.Contains(yAxes, data.YLabel) {
			yData := yAxesData[data.YLabel]
			yData.value += data.Value
			yData.children = append(yData.children, &opts.SunBurstData{
				Value: data.Value,
				Name:  data.XLabel,
			})
			yAxesData[data.YLabel] = yData
		}
	}

	for key, data := range yAxesData {
		rs = append(rs, opts.SunBurstData{
			Value:    data.value,
			Name:     key,
			Children: data.children,
		})
	}

	return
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

func normalizeLog(value, minVal, maxVal float64) float64 {
	if value <= 0 {
		return 0 // Avoid log(0) issues
	}
	logMin := math.Log10(minVal + 1)
	logMax := math.Log10(maxVal + 1)
	logVal := math.Log10(value + 1)

	// Every cell holding the same value leaves no range to scale across, and
	// dividing by it produced NaN. That is worse than it sounds: go-echarts
	// cannot marshal NaN, so it drops the value, ECharts is handed a malformed
	// option, and the snapshot comes back blank with the TypeError visible only
	// inside the browser. A uniform heatmap maps to the middle of the scale,
	// which says "no variation" rather than "all maximal".
	if logMax == logMin {
		return 0.5
	}

	// Scale between 0 and 100
	return (logVal - logMin) / (logMax - logMin)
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

func (c *ChartTracker) generateThemeRiverChart(chartData []*ChartData, title string) *charts.ThemeRiver {
	river := charts.NewThemeRiver()
	bands, note := genThemeRiver(chartData)
	river.SetGlobalOptions(append(baseOptions(title, note),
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
	river.AddSeries(c.metricLabel(), bands)
	return river
}

func (c *ChartTracker) generateRadarChart(chartData []*ChartData, title string) *charts.Radar {
	radar := charts.NewRadar()
	indicators, series, note := genRadar(chartData)

	radar.SetGlobalOptions(append(baseOptions(title, note),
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

func (c *ChartTracker) generateScatterChart(chartData []*ChartData, title string) *charts.Scatter {
	scatter := charts.NewScatter()
	scatter.SetGlobalOptions(append(baseOptions(title, ""),
		// Both axes are principal components: the numbers on them are not a
		// quantity of anything, so the labels and grid lines are hidden and only
		// the arrangement of the points is offered.
		charts.WithXAxisOpts(opts.XAxis{
			Type:      "value",
			Show:      opts.Bool(false),
			SplitLine: &opts.SplitLine{Show: opts.Bool(false)},
		}),
		charts.WithYAxisOpts(opts.YAxis{
			Type:      "value",
			Show:      opts.Bool(false),
			SplitLine: &opts.SplitLine{Show: opts.Bool(false)},
		}),
		cartesianGrid(true),
		topLegend(),
	)...)

	for _, series := range genScatter(chartData) {
		scatter.AddSeries(series.name, series.data,
			charts.WithLabelOpts(opts.Label{Show: opts.Bool(false)}))
	}
	return scatter
}

func (c *ChartTracker) generateNetworkChart(chartData []*ChartData, title string) *charts.Graph {
	graph := charts.NewGraph()
	graph.SetGlobalOptions(append(baseOptions(title, ""), noLegend())...)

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
	note = subtitle(truncated(len(keep), len(totals), "bands"))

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
func genRadar(chartData []*ChartData) (indicators []*opts.Indicator, series []opts.RadarData, note string) {
	subjectTotals, axisTotals := map[string]float64{}, map[string]float64{}
	for _, d := range chartData {
		subjectTotals[d.XLabel] += d.Value
		axisTotals[d.YLabel] += d.Value
	}
	subjects := topNKeys(subjectTotals, radarSubjects)
	axes := topNKeys(axisTotals, radarIndicators)
	note = subtitle(
		truncated(len(subjects), len(subjectTotals), "subjects"),
		truncated(len(axes), len(axisTotals), "axes"),
	)

	values := map[string]map[string]float64{}
	var maxValue float64
	for _, d := range chartData {
		if !slices.Contains(subjects, d.XLabel) || !slices.Contains(axes, d.YLabel) {
			continue
		}
		if values[d.XLabel] == nil {
			values[d.XLabel] = map[string]float64{}
		}
		values[d.XLabel][d.YLabel] += d.Value
		if v := values[d.XLabel][d.YLabel]; v > maxValue {
			maxValue = v
		}
	}

	for _, axis := range axes {
		// One shared maximum across every axis. Per-axis maxima would stretch
		// each spoke to the edge and make every subject look alike.
		indicators = append(indicators, &opts.Indicator{Name: axis, Max: float32(maxValue)})
	}
	for _, subject := range subjects {
		row := make([]float64, len(axes))
		for i, axis := range axes {
			row[i] = values[subject][axis]
		}
		series = append(series, opts.RadarData{Name: subject, Value: row})
	}
	return
}

// scatterSeries is one group of points drawn in a single colour.
type scatterSeries struct {
	name string
	data []opts.ScatterData
}

// genScatter groups the projected points into one series per x label, so the
// legend colours them by channel.
func genScatter(chartData []*ChartData) []scatterSeries {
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
	series := make([]scatterSeries, 0, len(order))
	for _, name := range order {
		series = append(series, scatterSeries{name: name, data: grouped[name]})
	}
	return series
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
