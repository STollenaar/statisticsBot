package charts

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
)

// Walks every (chart type, metric, grouping) the form can actually offer and
// reports what each one produces, so combinations that render nothing or blow
// up are visible as a table rather than as a user complaint.
func TestOptionMatrix(t *testing.T) {
	seed(t)

	chartTypes := []ChartType{
		PieChart, LineChart, BarChart, SunburstChart, HeatmapChart,
		ThemeRiverChart, RadarChart, ScatterChart, NetworkChart,
	}
	metrics := []string{
		"message;count", "message;avg_length", "message;freq",
		"reaction;count", "interaction;count",
		"mood;count", "mood;intensity",
		"semantic;similarity", "semantic;cluster", "semantic;novelty",
	}

	var offered, broken int
	for _, chart := range chartTypes {
		for _, metric := range metrics {
			c := &ChartTracker{
				GuildID: testGuild, ChartType: chart,
				Metric: GetMetricType(metric), DateRange: "30d",
			}
			// The form would not offer this chart type for this metric.
			if !c.suitsMetric(chart) {
				continue
			}
			row := c.getGroupBy()
			if row == nil {
				continue
			}
			menu, ok := row.Components[0].(discord.StringSelectMenuComponent)
			if !ok || len(menu.Options) == 0 {
				continue
			}

			for _, option := range menu.Options {
				offered++
				name := fmt.Sprintf("%s|%s|%s", chart, metric, option.Value)

				// A pie, sunburst or river of averages claims the slices add up
				// to something. They do not.
				if chart.partOfWhole() && !GetMetricType(metric).Additive() {
					t.Errorf("%-52s NON-ADDITIVE METRIC AS A SHARE OF A WHOLE", name)
					broken++
					continue
				}

				c := &ChartTracker{
					GuildID: testGuild, ChartType: chart,
					Metric: GetMetricType(metric), GroupBy: GetMetricType(option.Value),
					DateRange: "30d",
				}
				if !c.CanGenerate() {
					t.Errorf("%-52s OFFERED BUT NOT SUBMITTABLE", name)
					broken++
					continue
				}

				var data []*ChartData
				var err error
				if c.Metric.Category == "semantic" {
					data, err = c.semanticData(nil)
				} else {
					data, err = c.getDebugData()
				}
				if err != nil {
					t.Errorf("%-52s DATA ERROR: %v", name, err)
					broken++
					continue
				}
				if len(data) == 0 {
					t.Errorf("%-52s NO DATA", name)
					broken++
					continue
				}

				chartRenderer, err := c.renderer(data, "t")
				if err != nil {
					t.Errorf("%-52s RENDERER ERROR: %v", name, err)
					broken++
					continue
				}
				html := string(chartRenderer.RenderContent())
				if strings.Contains(html, "NaN") {
					t.Errorf("%-52s NaN IN OPTION", name)
					broken++
					continue
				}
				// "data":[] or a series with nothing in it means the chart draws
				// blank however valid the option is.
				if strings.Contains(html, `"data":[]`) || strings.Contains(html, `"data":null`) {
					t.Errorf("%-52s EMPTY SERIES", name)
					broken++
					continue
				}
				t.Logf("%-52s ok (%d rows)", name, len(data))
			}
		}
	}
	t.Logf("=== %d combinations offered, %d broken", offered, broken)
}

// What a user sees when their date range simply has no matching rows: a very
// common case (pick "Last 7 days" on a quiet channel, or a reaction metric in a
// window with no reactions).
func TestEmptyRange(t *testing.T) {
	seed(t)

	for _, tc := range []struct {
		name    string
		chart   ChartType
		metric  string
		groupBy string
	}{
		{"bar", BarChart, "message;count", "single;user"},
		{"pie", PieChart, "message;count", "single;channel"},
		{"line", LineChart, "message;count", "single;date"},
		{"heatmap", HeatmapChart, "message;count", "channel;user;true"},
		{"sunburst", SunburstChart, "message;count", "channel;user;true"},
		{"river", ThemeRiverChart, "mood;count", "mood;date;true"},
		{"radar", RadarChart, "mood;count", "mood;user;true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &ChartTracker{
				GuildID: "no-such-guild", ChartType: tc.chart,
				Metric: GetMetricType(tc.metric), GroupBy: GetMetricType(tc.groupBy),
				DateRange: "7d",
			}
			data, err := c.getDebugData()
			if err != nil {
				t.Fatalf("data error: %v", err)
			}
			t.Logf("rows=%d", len(data))

			chart, err := c.renderer(data, "t")
			if err != nil {
				t.Fatalf("renderer error: %v", err)
			}
			html := string(chart.RenderContent())
			hasSeries := strings.Contains(html, `"series"`)
			t.Logf("renders=%v len=%d", hasSeries, len(html))
		})
	}
}

// An empty selection has to be reported, not drawn blank.
func TestEmptyRangeIsReported(t *testing.T) {
	c := &ChartTracker{
		GuildID: "no-such-guild", ChartType: BarChart,
		// Grouped by date so getData does not reach for the member cache, which
		// a real caller always has and this test does not.
		Metric: GetMetricType("message;count"), GroupBy: GetMetricType("single;date"),
		DateRange: "7d",
	}
	_, err := c.GenerateChart(nil)
	if !errors.Is(err, ErrNoData) {
		t.Fatalf("got %v, want ErrNoData", err)
	}
	t.Logf("reported as: %v", err)
}
