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
	"strings"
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
	return caser.String(strings.ReplaceAll(fmt.Sprintf("%s by %s", c.Metric.Title(), c.GroupBy.Title()), "_", " "))
}

// renderTo screenshots the chart into an image file at path.
func (c *ChartTracker) renderTo(data []*ChartData, title, path string) error {
	chart, err := c.renderer(data, title)
	if err != nil {
		return err
	}
	return render.MakeChartSnapshot(chart.RenderContent(), path)
}

// ErrNoData is returned when the selection matched no rows. Separate from a
// failure because nothing went wrong: every renderer will happily serialize an
// empty series, so without this the user got a blank picture, no error, and no
// clue that the date range was simply empty.
var ErrNoData = errors.New("no data for that selection; try a wider date range")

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
	bar.SetGlobalOptions(
		charts.WithInitializationOpts(opts.Initialization{
			BackgroundColor: "#FFFFFF",
			Width:           "100%",
		}),
		// Don't forget disable the Animation
		charts.WithAnimation(false),
		charts.WithTitleOpts(opts.Title{
			Title: title,
			Right: "40%",
		}),
		charts.WithXAxisOpts(opts.XAxis{
			Type:      "category",
			SplitArea: &opts.SplitArea{Show: opts.Bool(true)},
			AxisLabel: &opts.AxisLabel{
				Show:     opts.Bool(true),
				Interval: "0",
				Rotate:   45,
				FontSize: 10,
			},
		}),
		charts.WithLegendOpts(opts.Legend{Show: opts.Bool(false)}),
	)

	// Put data into instance
	bar.SetXAxis(toXaxes(chartData)).
		AddSeries(c.Metric.ToString(), genBarData(chartData))
	applyEmojiLabels(bar, emojiAxisLabelJS("xAxis", toXaxes(chartData)))
	// Where the magic happens
	return bar
}

func (c *ChartTracker) generatePieChart(chartData []*ChartData, title string) *charts.Pie {
	pie := charts.NewPie()

	pie.SetGlobalOptions(
		charts.WithInitializationOpts(opts.Initialization{
			BackgroundColor: "#FFFFFF",
			Width:           "100%",
		}),
		// Don't forget disable the Animation
		charts.WithAnimation(false),
		charts.WithTitleOpts(opts.Title{
			Title: title,
			Right: "40%",
		}),
		charts.WithLegendOpts(opts.Legend{Show: opts.Bool(false)}),
	)

	pie.AddSeries(c.Metric.ToString(), genPieData(chartData))
	applyEmojiLabels(pie, emojiSeriesLabelJS(toXaxes(chartData)))
	return pie
}

func (c *ChartTracker) generateLineChart(chartData []*ChartData, title string) *charts.Line {
	line := charts.NewLine()
	line.SetGlobalOptions(
		charts.WithInitializationOpts(opts.Initialization{
			BackgroundColor: "#FFFFFF",
			Width:           "100%",
		}),
		// Don't forget disable the Animation
		charts.WithAnimation(false),
		charts.WithTitleOpts(opts.Title{
			Title: title,
			Right: "40%",
		}),
		charts.WithLegendOpts(opts.Legend{Show: opts.Bool(false)}),
	)

	line.SetXAxis(toXaxes(chartData)).
		AddSeries(c.Metric.ToString(), genLineData(chartData)).
		SetSeriesOptions(
			charts.WithLineChartOpts(opts.LineChart{
				ShowSymbol: opts.Bool(true),
			}),
			charts.WithLabelOpts(opts.Label{
				Show: opts.Bool(true),
			}),
		)
	applyEmojiLabels(line, emojiAxisLabelJS("xAxis", toXaxes(chartData)))
	return line
}

func (c *ChartTracker) generateSunBurstChart(chartData []*ChartData, title string) *charts.Sunburst {
	sunburst := charts.NewSunburst()

	sunburst.SetGlobalOptions(
		charts.WithInitializationOpts(opts.Initialization{
			BackgroundColor: "#FFFFFF",
			Width:           "100%",
		}),
		// Don't forget disable the Animation
		charts.WithAnimation(false),
		charts.WithTitleOpts(opts.Title{
			Title: title,
			Right: "40%",
		}),
		charts.WithLegendOpts(opts.Legend{Show: opts.Bool(false)}),
	)

	sunburst.AddSeries(c.Metric.ToString(), genSunburst(chartData))
	applyEmojiLabels(sunburst, emojiSeriesLabelJS(append(toXaxes(chartData), toYaxes(chartData)...)))
	return sunburst
}

func (c *ChartTracker) generateHeatMapChart(chartData []*ChartData, title string) *charts.HeatMap {
	heatmap := charts.NewHeatMap()
	heatMapData, xAxes, yAxes := genHeatMap(chartData)

	heatmap.SetGlobalOptions(
		charts.WithInitializationOpts(opts.Initialization{
			BackgroundColor: "#FFFFFF",
			Width:           "100%",
		}),
		// Don't forget disable the Animation
		charts.WithAnimation(false),
		charts.WithTitleOpts(opts.Title{
			Title: title,
			Right: "40%",
		}),
		charts.WithXAxisOpts(opts.XAxis{
			Type:      "category",
			Data:      xAxes,
			SplitArea: &opts.SplitArea{Show: opts.Bool(true)},
			AxisLabel: &opts.AxisLabel{
				Show:     opts.Bool(true),
				Interval: "0",
				Rotate:   45,
				FontSize: 10,
			},
		}),
		charts.WithYAxisOpts(opts.YAxis{
			Type:      "category",
			Data:      yAxes,
			SplitArea: &opts.SplitArea{Show: opts.Bool(true)},
			AxisLabel: &opts.AxisLabel{
				Show:     opts.Bool(true), // Ensure labels are always displayed
				Interval: "0",             // Force every label to appear,
			},
		}),
		charts.WithVisualMapOpts(opts.VisualMap{
			Show: opts.Bool(false),
			InRange: &opts.VisualMapInRange{
				Color: []string{"#50a3ba", "#eac736", "#d94e5d"},
			},
		}),
		charts.WithLegendOpts(opts.Legend{Show: opts.Bool(false)}),
	)

	heatmap.
		SetXAxis(xAxes).
		AddSeries(
			c.Metric.ToString(),
			heatMapData,
		)
	applyEmojiLabels(heatmap, emojiAxisLabelJS("xAxis", xAxes), emojiAxisLabelJS("yAxis", yAxes))

	return heatmap
}

// jsAdder is the part of a go-echarts chart used to attach post-setOption
// JavaScript. Every chart type embeds opts.JSFunctions, so one helper covers
// them all.
type jsAdder interface {
	AddJSFuncs(fn ...string)
}

// applyEmojiLabels attaches whichever emoji label scripts were produced,
// skipping the empty ones so a chart with no custom emoji on it stays free of
// injected JavaScript entirely.
func applyEmojiLabels(chart jsAdder, scripts ...string) {
	for _, js := range scripts {
		if js != "" {
			chart.AddJSFuncs(js)
		}
	}
}

func (c *ChartTracker) CanGenerate() bool {
	return ((c.DateRange != "" && c.DateRange != "custom") || (c.DateRange == "custom" && c.CustomDateRange.End != nil && c.CustomDateRange.Start != nil)) && c.Metric != MetricType{} && c.GroupBy != MetricType{} && c.ChartType != ""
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

func genHeatMap(chartData []*ChartData) (rs []opts.HeatMapData, xAxes []string, yAxes []string) {
	xAxesTotals, yAxesTotals := make(map[string]float64), make(map[string]float64)
	for _, data := range chartData {
		xAxesTotals[data.XLabel] += data.Value
		yAxesTotals[data.YLabel] += data.Value
	}
	xAxes, yAxes = topNKeys(xAxesTotals, 14), topNKeys(yAxesTotals, 10)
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
		return nil, xAxes, yAxes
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

// themeRiverTopNames caps how many bands a river shows, keeping the largest.
// Past about half a dozen the bands are too thin to follow and the palette
// starts repeating colours.
const themeRiverTopNames = 6

// radarSubjects caps how many overlaid shapes a radar shows. Three is already
// busy; more and the fills obscure each other whatever the opacity.
const radarSubjects = 3

// radarIndicators caps the axes on a radar. The classifier emits 28 emotion
// labels, which as 28 spokes is a circle of unreadable text.
const radarIndicators = 8

// networkEdgeFloor is the similarity, on the 0-100 scale similarityData
// produces, below which an edge is not drawn. Everything is somewhat similar to
// everything else in embedding space, so without a floor the graph is complete
// and tells you nothing.
const networkEdgeFloor = 60

func (c *ChartTracker) generateThemeRiverChart(chartData []*ChartData, title string) *charts.ThemeRiver {
	river := charts.NewThemeRiver()
	river.SetGlobalOptions(
		charts.WithInitializationOpts(opts.Initialization{
			BackgroundColor: "#FFFFFF",
			Width:           "100%",
		}),
		charts.WithAnimation(false),
		charts.WithTitleOpts(opts.Title{
			Title: title,
			Right: "40%",
		}),
		charts.WithSingleAxisOpts(opts.SingleAxis{
			Type:   "time",
			Bottom: "10%",
		}),
		charts.WithTooltipOpts(opts.Tooltip{Show: opts.Bool(true), Trigger: "axis"}),
		charts.WithLegendOpts(opts.Legend{Show: opts.Bool(true), Top: "5%"}),
	)
	river.AddSeries(c.Metric.ToString(), genThemeRiver(chartData))
	return river
}

func (c *ChartTracker) generateRadarChart(chartData []*ChartData, title string) *charts.Radar {
	radar := charts.NewRadar()
	indicators, series := genRadar(chartData)

	radar.SetGlobalOptions(
		charts.WithInitializationOpts(opts.Initialization{
			BackgroundColor: "#FFFFFF",
			Width:           "100%",
		}),
		charts.WithAnimation(false),
		charts.WithTitleOpts(opts.Title{
			Title: title,
			Right: "40%",
		}),
		charts.WithRadarComponentOpts(opts.RadarComponent{
			Indicator: indicators,
			Shape:     "polygon",
			SplitArea: &opts.SplitArea{Show: opts.Bool(true)},
			SplitLine: &opts.SplitLine{Show: opts.Bool(true)},
		}),
		// The only chart here where the legend is load-bearing: the shapes are
		// distinguishable only by colour.
		charts.WithLegendOpts(opts.Legend{Show: opts.Bool(true), Top: "5%"}),
	)
	radar.AddSeries(c.Metric.ToString(), series)
	return radar
}

func (c *ChartTracker) generateScatterChart(chartData []*ChartData, title string) *charts.Scatter {
	scatter := charts.NewScatter()
	scatter.SetGlobalOptions(
		charts.WithInitializationOpts(opts.Initialization{
			BackgroundColor: "#FFFFFF",
			Width:           "100%",
		}),
		charts.WithAnimation(false),
		charts.WithTitleOpts(opts.Title{
			Title: title,
			Right: "40%",
		}),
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
		charts.WithLegendOpts(opts.Legend{Show: opts.Bool(true), Top: "5%"}),
	)

	for _, series := range genScatter(chartData) {
		scatter.AddSeries(series.name, series.data,
			charts.WithLabelOpts(opts.Label{Show: opts.Bool(false)}))
	}
	return scatter
}

func (c *ChartTracker) generateNetworkChart(chartData []*ChartData, title string) *charts.Graph {
	graph := charts.NewGraph()
	graph.SetGlobalOptions(
		charts.WithInitializationOpts(opts.Initialization{
			BackgroundColor: "#FFFFFF",
			Width:           "100%",
		}),
		charts.WithAnimation(false),
		charts.WithTitleOpts(opts.Title{
			Title: title,
			Right: "40%",
		}),
		charts.WithLegendOpts(opts.Legend{Show: opts.Bool(false)}),
	)

	nodes, links := genNetwork(chartData)
	graph.AddSeries(c.Metric.ToString(), nodes, links,
		charts.WithGraphChartOpts(opts.GraphChart{
			Layout: "force",
			Force:  &opts.GraphForce{Repulsion: 2000, Gravity: 0.1},
			// Without this the force layout keeps running after the snapshot is
			// taken, so the picture is of a half-settled graph.
			Roam:               opts.Bool(false),
			FocusNodeAdjacency: opts.Bool(false),
		}),
		charts.WithLabelOpts(opts.Label{Show: opts.Bool(true), Position: "right"}),
	)
	return graph
}

func genThemeRiver(chartData []*ChartData) (rs []opts.ThemeRiverData) {
	// Largest bands only, chosen on the total across the whole range so a name
	// does not appear and vanish between time points.
	totals := map[string]float64{}
	for _, d := range chartData {
		totals[d.YLabel] += d.Value
	}
	keep := topNKeys(totals, themeRiverTopNames)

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
func genRadar(chartData []*ChartData) (indicators []*opts.Indicator, series []opts.RadarData) {
	subjectTotals, axisTotals := map[string]float64{}, map[string]float64{}
	for _, d := range chartData {
		subjectTotals[d.XLabel] += d.Value
		axisTotals[d.YLabel] += d.Value
	}
	subjects := topNKeys(subjectTotals, radarSubjects)
	axes := topNKeys(axisTotals, radarIndicators)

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

// genNetwork turns a similarity matrix into a force-directed graph.
//
// Self-pairs are dropped (every subject is identical to itself), each pair is
// kept once, and weak edges are cut at networkEdgeFloor. Node size tracks how
// connected a subject turned out to be, so the people who talk like everyone
// else sit large in the middle.
func genNetwork(chartData []*ChartData) ([]opts.GraphNode, []opts.GraphLink) {
	degree := map[string]float64{}
	seen := map[string]bool{}
	var links []opts.GraphLink

	for _, d := range chartData {
		if d.Xaxes == d.Yaxes || d.Value < networkEdgeFloor {
			continue
		}
		pair := d.XLabel + "\x00" + d.YLabel
		reverse := d.YLabel + "\x00" + d.XLabel
		if seen[pair] || seen[reverse] {
			continue
		}
		seen[pair] = true
		links = append(links, opts.GraphLink{
			Source: d.XLabel,
			Target: d.YLabel,
			Value:  float32(d.Value),
		})
		degree[d.XLabel] += d.Value
		degree[d.YLabel] += d.Value
	}

	// Every subject gets a node, including ones the floor left unconnected:
	// "this person talks like nobody else here" is a finding, and dropping them
	// would hide it.
	var order []string
	for _, d := range chartData {
		if _, ok := degree[d.XLabel]; !ok {
			degree[d.XLabel] = 0
		}
		if !slices.Contains(order, d.XLabel) {
			order = append(order, d.XLabel)
		}
	}

	nodes := make([]opts.GraphNode, 0, len(order))
	for _, name := range order {
		nodes = append(nodes, opts.GraphNode{
			Name:       name,
			Value:      float32(degree[name]),
			SymbolSize: 14 + degree[name]/float64(max(len(order), 1))/4,
		})
	}
	return nodes, links
}
