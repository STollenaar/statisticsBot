package charts

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/stollenaar/statisticsbot/internal/database"
)

// Walks every (chart type, metric, grouping) the form can actually offer and
// reports what each one produces, so combinations that render nothing or blow
// up are visible as a table rather than as a user complaint.
//
// It drives the real menu builders in the order the form calls them — pick a
// metric, read the chart types offered for it, read the groupings offered for
// that pair — so a combination is only tested if a user could actually reach it,
// and anything reachable has to work.
func TestOptionMatrix(t *testing.T) {
	seed(t)

	var offered, broken int
	for _, entry := range metricCatalog {
		metric := entry.Type.ToString()
		// What the chart-type menu shows once this metric is chosen.
		types := (&ChartTracker{Metric: entry.Type}).chartTypeOptions()
		if len(types) == 0 {
			t.Errorf("%-20s NO CHART TYPE OFFERED", metric)
			broken++
			continue
		}

		for _, offeredType := range types {
			chart := GetChartType(offeredType.Value)
			c := &ChartTracker{
				GuildID: testGuild, ChartType: chart,
				Metric: GetMetricType(metric), DateRange: "30d",
			}

			// Every offered chart type must have a grouping to offer. The
			// grouping is required, so a chart type without one is a form the
			// user cannot submit and cannot fix.
			row := c.getGroupBy()
			if row == nil {
				t.Errorf("%s|%s DEAD END: offered with no grouping", chart, metric)
				broken++
				continue
			}
			menu, ok := row.Components[0].(discord.StringSelectMenuComponent)
			if !ok || len(menu.Options) == 0 {
				t.Errorf("%s|%s DEAD END: empty grouping menu", chart, metric)
				broken++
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
					t.Errorf("%-52s OFFERED BUT NOT SUBMITTABLE (missing %s)",
						name, strings.Join(c.Missing(), ", "))
					broken++
					continue
				}

				data, err := c.getData(nil)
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

	// The debug page enumerates the same menus separately. If the two counts
	// drift, one of them is walking the form wrongly.
	if n := len(Combinations()); n != offered {
		t.Errorf("the form offers %d combinations but Combinations() lists %d", offered, n)
	}
}

// Switching the metric must not leave a grouping behind that belongs to the old
// one. The form would still submit, and buildQuery would go looking for a
// reaction column on the messages table.
func TestStaleGroupingIsCleared(t *testing.T) {
	c := &ChartTracker{
		ChartType: PieChart,
		Metric:    GetMetricType("reaction;count"),
		GroupBy:   GetMetricType("single;reaction"),
	}
	// Still valid while the metric is a reaction count.
	if c.getGroupBy(); c.GroupBy != GetMetricType("single;reaction") {
		t.Fatalf("cleared a valid grouping: %+v", c.GroupBy)
	}

	c.Metric = GetMetricType("message;count")
	c.getGroupBy()
	if (c.GroupBy != MetricType{}) {
		t.Errorf("kept %+v after the metric changed, which is no longer an option", c.GroupBy)
	}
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
			data, err := c.getData(nil)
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

// The heading and the legend are read by people, so neither may show a field
// name or an internal bucket word.
func TestHeadingsAreReadable(t *testing.T) {
	for _, tc := range []struct {
		metric, groupBy, want string
	}{
		{"message;count", "single;user", "Message Count by User"},
		{"message;avg_length", "single;date", "Average Message Length by Date"},
		{"reaction;count", "single;reaction", "Reaction Count by Emoji"},
		{"mood;count", "mood;label", "Mood Count by Emotion"},
		{"mood;count", "mood;date;true", "Mood Count by Emotion & Date"},
		{"message;count", "channel;user;true", "Message Count by Channel & User"},
		{"interaction;count", "interaction;user;true", "Bot Interactions by Bot & User"},
		{"semantic;similarity", "semantic;user;true", "Semantic Similarity by User"},
		{"semantic;cluster", "semantic;message;true", "Topic Clusters by Message"},
	} {
		c := &ChartTracker{Metric: GetMetricType(tc.metric), GroupBy: GetMetricType(tc.groupBy)}
		if got := c.title(); got != tc.want {
			t.Errorf("%s / %s: heading %q, want %q", tc.metric, tc.groupBy, got, tc.want)
		}
		// The select-menu encoding must never reach the canvas.
		if strings.Contains(c.metricLabel(), ";") {
			t.Errorf("%s: series name %q is the select-menu encoding", tc.metric, c.metricLabel())
		}
	}
}

// Long names have to be cut, but a label standing in for a custom emoji is
// replaced by an image and must be left exactly as it is, or the substitution
// stops matching.
func TestLabelShortening(t *testing.T) {
	if got := shorten("short"); got != "short" {
		t.Errorf("shortened a label that fits: %q", got)
	}
	long := "longestnameintheserverbyfar"
	got := shorten(long)
	if len([]rune(got)) != labelRunes+1 || !strings.HasSuffix(got, "…") {
		t.Errorf("shorten(%q) = %q", long, got)
	}

	emoji := "pepega"
	database.CustomEmojiCache[emoji] = "iVBORw0KGgoAAAA"
	t.Cleanup(func() { delete(database.CustomEmojiCache, emoji) })
	padded := emoji + "aVeryLongSuffixIndeed"
	database.CustomEmojiCache[padded] = "iVBORw0KGgoAAAA"
	t.Cleanup(func() { delete(database.CustomEmojiCache, padded) })

	out := shortenLabels([]*ChartData{{XLabel: padded, YLabel: "a_very_long_username_here"}})
	if out[0].XLabel != padded {
		t.Errorf("cut a custom emoji label to %q", out[0].XLabel)
	}
	if out[0].YLabel == "a_very_long_username_here" {
		t.Error("left a long username uncut")
	}
}

// Every grouping the form offers must say what its keys are, or getData falls
// back to treating them as user ids and the axis is labelled with somebody
// else's name — or, for a grouping that is already readable, with a snowflake
// run through the member cache and out again unchanged.
func TestEveryGroupingHasAxisKinds(t *testing.T) {
	for _, entry := range metricCatalog {
		for _, offeredType := range (&ChartTracker{Metric: entry.Type}).chartTypeOptions() {
			c := &ChartTracker{
				ChartType: GetChartType(offeredType.Value),
				Metric:    entry.Type,
			}
			row := c.getGroupBy()
			if row == nil {
				continue
			}
			menu := row.Components[0].(discord.StringSelectMenuComponent)
			for _, option := range menu.Options {
				group := GetMetricType(option.Value)
				if _, ok := groupingAxes[group]; !ok {
					t.Errorf("grouping %q is offered but groupingAxes does not cover it", option.Value)
				}
			}
		}
	}
}

// axisLabel.interval has to reach ECharts as a number. As a quoted string it is
// used in string arithmetic there — "24" + 1 is "241" — which labelled a year of
// dates at day 0 and day 241 and nowhere else.
func TestDenseAxisInterval(t *testing.T) {
	year := make([]*ChartData, 0, 365)
	for d := range 365 {
		day := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, d).Format("2006-01-02")
		year = append(year, &ChartData{Xaxes: day, XLabel: day, Value: float64(d)})
	}
	c := &ChartTracker{
		ChartType: LineChart,
		Metric:    GetMetricType("message;count"),
		GroupBy:   GetMetricType("single;date"),
	}
	chart, err := c.renderer(year, "t")
	if err != nil {
		t.Fatal(err)
	}
	html := string(chart.RenderContent())
	// A year is rolled up to weeks before it is drawn, so the stride is the
	// one the weekly axis needs rather than the daily one; what this test is
	// about is that whatever it is, it reaches ECharts as a number.
	if !regexp.MustCompile(`"interval":[1-9][0-9]*`).MatchString(html) {
		t.Error("dense axis did not get a numeric stride")
	}
	if !strings.Contains(html, "by week") {
		t.Error("a year of days was not rolled up to weeks")
	}
	if strings.Contains(html, `"interval":"`) {
		t.Error("interval reached the option as a string")
	}
	if strings.Contains(html, "__f__") {
		t.Error("raw-number markers survived rendering")
	}

	// A short axis labels every category.
	short, err := c.renderer(year[:10], "t")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(short.RenderContent()), `"interval":0`) {
		t.Error("short axis did not label every category")
	}
}

// The two menus have to agree. Whichever is picked first must leave the other
// offering exactly the partners that work, and picking from what is offered
// must never un-pick the first choice.
func TestMenusAreSymmetric(t *testing.T) {
	allTypes := (&ChartTracker{}).chartTypeOptions()
	if len(allTypes) == 0 {
		t.Fatal("no chart types offered on an empty form")
	}

	for _, offeredType := range allTypes {
		kind := GetChartType(offeredType.Value)
		c := &ChartTracker{ChartType: kind}
		metrics := c.metricOptions()
		if len(metrics) == 0 {
			t.Errorf("%s is offered but no metric can be charted with it", kind)
			continue
		}
		if c.ChartType != kind {
			t.Errorf("%s un-picked itself just by listing its metrics", kind)
		}

		for _, offeredMetric := range metrics {
			metric := GetMetricType(offeredMetric.Value)

			// Picking that metric must leave the chart type alone.
			both := &ChartTracker{ChartType: kind, Metric: metric}
			both.chartTypeOptions()
			both.metricOptions()
			if both.ChartType != kind || both.Metric != metric {
				t.Errorf("%s + %s did not survive a redraw: left with %q + %+v",
					kind, offeredMetric.Value, both.ChartType, both.Metric)
			}

			// And the other way round: that metric must offer this chart type.
			back := &ChartTracker{Metric: metric}
			var found bool
			for _, option := range back.chartTypeOptions() {
				if GetChartType(option.Value) == kind {
					found = true
				}
			}
			if !found {
				t.Errorf("%s offers %s, but %s does not offer %s back",
					kind, offeredMetric.Value, offeredMetric.Value, kind)
			}
		}
	}
}

// Every metric in the catalogue must be offered somewhere, or it is a menu
// entry nobody can reach.
func TestEveryMetricHasAChart(t *testing.T) {
	for _, entry := range metricCatalog {
		if len((&ChartTracker{Metric: entry.Type}).chartTypeOptions()) == 0 {
			t.Errorf("%q can be chosen but no chart type will draw it", entry.Name)
		}
	}
}

// A chart that keeps only the largest few has to say so. Without it a radar of
// the six busiest people reads as a server of six.
func TestTruncationIsAnnounced(t *testing.T) {
	var many []*ChartData
	users := []string{"ana", "ben", "cara", "dan", "eve", "finn", "gia", "hal", "ida"}
	emotions := []string{"joy", "anger", "fear", "sadness", "surprise", "disgust",
		"trust", "boredom", "relief", "pride", "envy", "hope"}
	for i, u := range users {
		for j, e := range emotions {
			many = append(many, &ChartData{XLabel: u, YLabel: e, Value: float64(100 - i*3 - j)})
		}
	}

	t.Run("radar names both caps", func(t *testing.T) {
		_, series, note := genRadar(many, true)
		if len(series) != radarSubjects {
			t.Errorf("drew %d shapes, want %d", len(series), radarSubjects)
		}
		for _, want := range []string{"showing 6 of 9 subjects", "8 of 12 axes"} {
			if !strings.Contains(note, want) {
				t.Errorf("subtitle %q does not mention %q", note, want)
			}
		}
		// One verb for both cuts, not one each.
		if strings.Count(note, "showing") != 1 {
			t.Errorf("subtitle %q says showing more than once", note)
		}
	})

	t.Run("heatmap names both axes", func(t *testing.T) {
		_, x, y, _, note := genHeatMap(many)
		if len(x) != 9 {
			t.Errorf("kept %d columns, want all 9", len(x))
		}
		if len(y) != heatmapRows {
			t.Errorf("kept %d rows, want %d", len(y), heatmapRows)
		}
		// Nine columns fit under the cap of fourteen, so only the rows were
		// cut and only the rows may be mentioned.
		if strings.Contains(note, "columns") {
			t.Errorf("subtitle %q claims columns were dropped, but all 9 fit", note)
		}
		if !strings.Contains(note, "showing 10 of 12 rows") {
			t.Errorf("subtitle %q does not say the rows were cut", note)
		}
	})

	t.Run("nothing dropped means no subtitle", func(t *testing.T) {
		small := []*ChartData{
			{XLabel: "ana", YLabel: "joy", Value: 1},
			{XLabel: "ben", YLabel: "joy", Value: 2},
		}
		if _, _, note := genRadar(small, true); note != "" {
			t.Errorf("subtitle %q on a chart that dropped nothing", note)
		}
		if _, _, _, _, note := genHeatMap(small); note != "" {
			t.Errorf("subtitle %q on a heatmap that dropped nothing", note)
		}
	})

	// And it has to reach the rendered option, not just the helper.
	c := &ChartTracker{Metric: GetMetricType("mood;count")}
	if html := content(t, c, RadarChart, many); !strings.Contains(html, "subtext") {
		t.Error("the radar option carries no subtitle")
	}
}

// A sankey node is identified by its name, so a name in two columns is one node
// with a band arriving back in a column the flow has already left. ECharts
// refuses to lay that out and draws nothing, so the collision has to be resolved
// before it reaches the browser — and with three columns there are three pairs
// of columns it can happen between.
func TestSankeyHasNoSelfLinks(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []*ChartData
		// How many links survive once the shared name is given up by the later
		// of the two columns holding it.
		links int
	}{
		{
			// "general" is both a channel and, improbably, someone's display
			// name.
			name: "two columns",
			data: []*ChartData{
				{Yaxes: "c1", YLabel: "general", Xaxes: "u1", XLabel: "general", Value: 10},
				{Yaxes: "c1", YLabel: "general", Xaxes: "u2", XLabel: "ada", Value: 6},
				{Yaxes: "c2", YLabel: "off-topic", Xaxes: "u1", XLabel: "general", Value: 4},
				{Yaxes: "c2", YLabel: "off-topic", Xaxes: "u2", XLabel: "ada", Value: 2},
			},
			links: 2,
		},
		{
			// The emotion at the end of the chain shares its name with an hour
			// at the start of it, which is two columns apart rather than
			// adjacent — still a band pointing back the way the flow came.
			name: "first and last columns",
			data: []*ChartData{
				{YLabel: "09", XLabel: "general", ZLabel: "09", Value: 10},
				{YLabel: "09", XLabel: "general", ZLabel: "joy", Value: 6},
				{YLabel: "10", XLabel: "off-topic", ZLabel: "joy", Value: 4},
			},
			// Both paths through "09" the emotion are gone, leaving two gaps
			// crossed by the two paths that end in joy.
			links: 4,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nodes, links, note := genSankey(tc.data)
			for _, link := range links {
				if link.Source == link.Target {
					t.Errorf("link from %v to itself", link.Source)
				}
			}
			names := map[string]int{}
			for _, node := range nodes {
				names[node.Name]++
			}
			for name, n := range names {
				if n > 1 {
					t.Errorf("node %q appears %d times", name, n)
				}
			}
			if len(links) != tc.links {
				t.Errorf("kept %d links, want the %d that do not touch the shared name",
					len(links), tc.links)
			}
			if !strings.Contains(note, "more than one column") {
				t.Errorf("note is %q, want it to say a name was dropped", note)
			}
		})
	}
}

// Both sides are capped, and a node that nothing flows through is not drawn.
func TestSankeyCapsEachSide(t *testing.T) {
	var data []*ChartData
	for channel := range sankeyNodes + 5 {
		for user := range sankeyNodes + 5 {
			data = append(data, &ChartData{
				Yaxes:  fmt.Sprintf("c%d", channel),
				YLabel: fmt.Sprintf("channel %d", channel),
				Xaxes:  fmt.Sprintf("u%d", user),
				XLabel: fmt.Sprintf("user %d", user),
				Value:  float64((sankeyNodes+5-channel)*10 + (sankeyNodes + 5 - user)),
			})
		}
	}

	nodes, links, note := genSankey(data)
	if len(nodes) != 2*sankeyNodes {
		t.Errorf("drew %d nodes, want %d a side", len(nodes), sankeyNodes)
	}
	if len(links) != sankeyNodes*sankeyNodes {
		t.Errorf("drew %d links, want %d", len(links), sankeyNodes*sankeyNodes)
	}
	for _, want := range []string{"10 of 15 sources", "10 of 15 destinations"} {
		if !strings.Contains(note, want) {
			t.Errorf("note is %q, want it to say %q", note, want)
		}
	}
}

// A third column is capped harder than the first, pinned to its own depth, and
// announced in the subtitle as what it is: somewhere the flow passes through.
func TestSankeyCapsEachStageOfAFlow(t *testing.T) {
	const wide = sankeyNodes + 5
	var data []*ChartData
	for hour := range wide {
		for channel := range wide {
			for user := range wide {
				data = append(data, &ChartData{
					YLabel: fmt.Sprintf("%02d", hour),
					XLabel: fmt.Sprintf("channel %d", channel),
					ZLabel: fmt.Sprintf("user %d", user),
					Value:  float64((wide-hour)*100 + (wide-channel)*10 + (wide - user)),
				})
			}
		}
	}

	nodes, links, note := genSankey(data)

	// Every path crosses both gaps, so each column keeps everything it was
	// allowed and nothing is left unused.
	wantNodes := sankeyNodes + 2*sankeyStageNodes
	if len(nodes) != wantNodes {
		t.Errorf("drew %d nodes, want %d: %d then %d then %d",
			len(nodes), wantNodes, sankeyNodes, sankeyStageNodes, sankeyStageNodes)
	}
	wantLinks := sankeyNodes*sankeyStageNodes + sankeyStageNodes*sankeyStageNodes
	if len(links) != wantLinks {
		t.Errorf("drew %d links, want %d", len(links), wantLinks)
	}

	// Depth is what keeps a node in its own column: ECharts would otherwise put
	// anything with no outgoing band in the last one.
	depths := map[int]int{}
	for _, node := range nodes {
		if node.Depth == nil {
			t.Fatalf("node %q is not pinned to a column", node.Name)
		}
		depths[*node.Depth]++
	}
	for depth, want := range map[int]int{0: sankeyNodes, 1: sankeyStageNodes, 2: sankeyStageNodes} {
		if depths[depth] != want {
			t.Errorf("column %d holds %d nodes, want %d", depth, depths[depth], want)
		}
	}

	for _, want := range []string{"10 of 15 sources", "6 of 15 stops", "6 of 15 destinations"} {
		if !strings.Contains(note, want) {
			t.Errorf("note is %q, want it to say %q", note, want)
		}
	}
}

// What a node takes in is what it gives out. A path whose last stage was cut is
// dropped from the gaps before it too, because a band that arrives somewhere
// and does not leave reads as a flow stopping in mid-air, when what actually
// happened is that its continuation is not on the chart at all.
func TestSankeyFlowIsConserved(t *testing.T) {
	// One hour into one channel into more people than the last column can hold.
	var data []*ChartData
	for user := range sankeyStageNodes + 3 {
		data = append(data, &ChartData{
			YLabel: "09",
			XLabel: "general",
			ZLabel: fmt.Sprintf("user %d", user),
			Value:  float64(sankeyStageNodes + 3 - user),
		})
	}

	_, links, note := genSankey(data)
	incoming, outgoing := map[string]float32{}, map[string]float32{}
	for _, link := range links {
		outgoing[link.Source.(string)] += link.Value
		incoming[link.Target.(string)] += link.Value
	}
	if incoming["general"] == 0 {
		t.Fatal("nothing reaches #general at all")
	}
	if got := outgoing["general"]; got != incoming["general"] {
		t.Errorf("#general passes on %v of the %v it receives", got, incoming["general"])
	}
	// And the subtitle is what says the rest of the people are missing, since
	// the bands no longer do.
	if !strings.Contains(note, fmt.Sprintf("%d of %d destinations", sankeyStageNodes, sankeyStageNodes+3)) {
		t.Errorf("note is %q, want it to say how many people were left out", note)
	}
}

// A selection that leaves no pair of categories with anything between them is
// reported, not drawn: ECharts throws on a sankey with no links.
func TestSankeyWithNothingFlowingIsRefused(t *testing.T) {
	c := &ChartTracker{
		ChartType: SankeyChart,
		Metric:    MetricType{Category: "message", Metric: "count"},
		GroupBy:   MetricType{Category: "channel", Metric: "user", MultiAxes: true},
	}
	// Both axes carry the same name, so the only link there could be is from
	// that node to itself, which genSankey drops.
	data := []*ChartData{
		{Yaxes: "c1", YLabel: "general", Xaxes: "u1", XLabel: "general", Value: 10},
	}
	_, err := c.renderer(data, "nothing")
	if err == nil {
		t.Fatal("a sankey with no links rendered anyway")
	}
	if !IsSelection(err) {
		t.Errorf("error is %v, want one the form can show the asker", err)
	}
}
