package charts

import (
	"fmt"
	"io"
	"log/slog"

	"github.com/disgoorg/disgo/discord"
	"github.com/go-echarts/go-echarts/v2/charts"
	"github.com/go-echarts/go-echarts/v2/components"
	"github.com/go-echarts/go-echarts/v2/opts"
)

// Combination is one chart the /plot form can produce: a chart type, a metric,
// and a grouping that all three menus agree on.
type Combination struct {
	ChartType ChartType
	Metric    MetricType
	GroupBy   MetricType
}

// Label names a combination the way the form's three menus do.
func (c Combination) Label() string {
	return fmt.Sprintf("%s · %s · %s",
		c.ChartType.displayName(), c.Metric.displayName(), c.GroupBy.groupLabel())
}

// ChartName is the chart type's name in the /plot menu, which is not always
// its name in the code: a line chart is offered as "Graph" and a bar chart as
// "Histogram". Anyone filtering the debug page is reading the menu's words.
func (c Combination) ChartName() string { return c.ChartType.displayName() }

// Tracker builds a form in this combination's state, for a guild and range.
func (c Combination) Tracker(guildID, dateRange string) *ChartTracker {
	return &ChartTracker{
		GuildID:   guildID,
		ChartType: c.ChartType,
		Metric:    c.Metric,
		GroupBy:   c.GroupBy,
		DateRange: dateRange,
	}
}

// Combinations lists every chart the form offers, in the order its menus do:
// chart type, then the metrics that type can present, then that pair's
// groupings.
//
// It walks the menu builders rather than a list of its own, so the debug page
// and the option tests cover exactly what a user can reach — no more, and no
// less when something new is added.
func Combinations() []Combination {
	var all []Combination
	for _, typeOption := range (&ChartTracker{}).chartTypeOptions() {
		kind := GetChartType(typeOption.Value)
		for _, metricOption := range (&ChartTracker{ChartType: kind}).metricOptions() {
			metric := GetMetricType(metricOption.Value)

			probe := &ChartTracker{ChartType: kind, Metric: metric}
			row := probe.getGroupBy()
			if row == nil {
				continue
			}
			menu, ok := row.Components[0].(discord.StringSelectMenuComponent)
			if !ok {
				continue
			}
			for _, groupOption := range menu.Options {
				all = append(all, Combination{
					ChartType: kind,
					Metric:    metric,
					GroupBy:   GetMetricType(groupOption.Value),
				})
			}
		}
	}
	return all
}

// DebugPage draws every given combination onto one HTML page.
//
// A combination that cannot be drawn becomes a chart saying so, in place,
// rather than being left out or aborting the page: a tool for seeing what every
// chart currently looks like is most useful on the day one of them is broken.
func DebugPage(w io.Writer, guildID, dateRange string, combos []Combination) error {
	page := components.NewPage()
	page.SetPageTitle(fmt.Sprintf("statisticsBot charts · %s · %s", guildID, dateRange))
	// Flex tiles the charts instead of stacking them, so a page of ninety is a
	// grid to scan rather than a column to scroll.
	page.SetLayout(components.PageFlexLayout)

	for _, combo := range combos {
		tracker := combo.Tracker(guildID, dateRange)
		chart, err := tracker.debugChart(combo)
		if err != nil {
			slog.Warn("chart failed", slog.String("combination", combo.Label()),
				slog.Any("err", err))
			chart = failedChart(combo, err)
		}
		page.AddCharts(chart)
	}
	return page.Render(w)
}

// debugChart builds one combination's chart from the live database, with no
// Discord client: the name resolver falls back to raw ids, which is the most a
// tool run from a terminal can show.
func (c *ChartTracker) debugChart(combo Combination) (chartRenderer, error) {
	data, err := c.getData(nil)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, ErrNoData
	}
	xKind, yKind, zKind := c.GroupBy.axisKinds()
	for _, row := range data {
		row.XLabel = standIn(xKind, row.Xaxes, row.XLabel)
		row.YLabel = standIn(yKind, row.Yaxes, row.YLabel)
		row.ZLabel = standIn(zKind, row.Zaxes, row.ZLabel)
	}
	return c.renderer(data, combo.Label())
}

// failedChart is the placeholder for a combination that would not draw. It is a
// real chart with no data, so the page can hold it like any other, carrying the
// reason where the title goes.
func failedChart(combo Combination, cause error) chartRenderer {
	bar := charts.NewBar()
	bar.SetGlobalOptions(append(baseOptions(
		"⚠ "+combo.Label(),
		cause.Error(),
	), noLegend())...)
	bar.SetXAxis([]string{}).AddSeries("", []opts.BarData{})
	return bar
}

// GenerateDebugChart writes a single chart to chart.html, for looking at one
// combination without the rest of the page.
func (c *ChartTracker) GenerateDebugChart(w io.Writer) error {
	data, err := c.getData(nil)
	if err != nil {
		return err
	}
	chart, err := c.renderer(data, c.title())
	if err != nil {
		return err
	}
	return chart.Render(w)
}

// DebugNames turns stand-in names on or off for the debug page.
//
// The tool has no Discord client, so getData's resolver hands back the raw
// snowflake for every user and channel. Nineteen digits is not what the bot
// draws and not what any axis has to fit: a page of them is unreadable, and
// worse, it is unreadable in a way the real chart is not, so it misleads about
// exactly the thing the page exists to show. A stand-in of a plausible length
// stands in its place.
func DebugNames(on bool) { standInNames = on }

var (
	standInNames  bool
	standIns      = map[string]string{}
	standInCounts = map[string]int{}
)

// standIn gives an id a short name, the same one every time it is seen, so a
// person can be followed from one chart to the next.
func standIn(kind axisKind, key, label string) string {
	if !standInNames || label != key || !isSnowflakeID(key) {
		return label
	}
	if name, ok := standIns[key]; ok {
		return name
	}
	noun := "id"
	switch kind {
	case kindUser:
		noun = "user"
	case kindChannel:
		noun = "channel"
	}
	standInCounts[noun]++
	name := fmt.Sprintf("%s %d", noun, standInCounts[noun])
	standIns[key] = name
	return name
}

// isSnowflakeID reports whether a key looks like a Discord id rather than a
// name: all digits, and of the length Discord's snowflakes have had.
func isSnowflakeID(key string) bool {
	if len(key) < 17 || len(key) > 20 {
		return false
	}
	for _, r := range key {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
