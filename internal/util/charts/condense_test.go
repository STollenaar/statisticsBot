package charts

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-echarts/go-echarts/v2/opts"
	"github.com/stollenaar/statisticsbot/internal/database"
	"github.com/stollenaar/statisticsbot/internal/embeddings"
)

// year builds one row per day of 2026, with an optional y grouping.
func year(value func(day int) float64) []*ChartData {
	var rows []*ChartData
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for day := range 365 {
		key := start.AddDate(0, 0, day).Format("2006-01-02")
		rows = append(rows, &ChartData{Xaxes: key, XLabel: key, Value: value(day)})
	}
	return rows
}

// A date axis is rolled up, never cut short: the chart has to still cover the
// range it says it does.
//
// Keeping the busiest fourteen days of a year and drawing them side by side is
// a chart of a year that is missing 96% of it, with no gap to show for it —
// the reader sees a continuous series. The old top-N cut did exactly this to
// every grouping that was not a date, and left dates alone entirely, so a pie
// of a year came out with 365 wedges.
func TestDateAxisIsCoarsenedNotTruncated(t *testing.T) {
	rows := year(func(day int) float64 { return float64(day + 1) })

	for _, tc := range []struct {
		kind   ChartType
		points int
		grain  string
	}{
		{PieChart, 12, "by month"},
		{LineChart, 60, "by week"},
		{HeatmapChart, heatmapColumns, "by month"},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			c := &ChartTracker{
				ChartType: tc.kind,
				Metric:    GetMetricType("message;count"),
				GroupBy:   GetMetricType("single;date"),
			}
			out, notes := c.condense(rows)
			if len(out) > tc.points {
				t.Errorf("%d points, more than the %d this chart holds", len(out), tc.points)
			}
			if got := strings.Join(notes, " "); got != tc.grain {
				t.Errorf("subtitle %q, want %q", got, tc.grain)
			}

			// The whole year, start and end, is still on the chart.
			if first := out[0].Xaxes; !strings.HasPrefix(first, "2025-12") &&
				!strings.HasPrefix(first, "2026-01") {
				t.Errorf("first point is %q, want the start of the range", first)
			}
			if last := out[len(out)-1].Xaxes; !strings.HasPrefix(last, "2026-12") {
				t.Errorf("last point is %q, want the end of the range", last)
			}

			// And no message was lost or counted twice on the way.
			var total float64
			for _, row := range out {
				total += row.Value
			}
			if want := 365.0 * 366 / 2; total != want {
				t.Errorf("rolled up to %v, want %v", total, want)
			}
		})
	}
}

// Summing is only right for the metrics that mean something summed. A week's
// messages are its days' messages added together; a week's average message
// length is not its days' averages added together, which would read as a
// server that writes seven times longer in a week than in a day.
func TestNonAdditiveValuesAreAveraged(t *testing.T) {
	rows := year(func(int) float64 { return 100 })
	c := &ChartTracker{
		ChartType: LineChart,
		Metric:    GetMetricType("message;avg_length"),
		GroupBy:   GetMetricType("single;date"),
	}
	out, _ := c.condense(rows)
	for _, row := range out {
		if math.Abs(row.Value-100) > 1e-9 {
			t.Fatalf("a week of 100s averaged to %v, want 100", row.Value)
		}
	}
}

// An hour-of-day axis is twenty-four categories that are not dates, and
// nothing here may mistake them for dates and try to roll them into weeks.
func TestHourAxisIsLeftAlone(t *testing.T) {
	var rows []*ChartData
	for hour := range 24 {
		key := fmt.Sprintf("%02d", hour)
		rows = append(rows, &ChartData{Xaxes: key, XLabel: key, Value: 1})
	}
	c := &ChartTracker{
		ChartType: HeatmapChart,
		Metric:    GetMetricType("mood;count"),
		GroupBy:   GetMetricType("mood;hour;true"),
	}
	out, notes := c.condense(rows)
	if len(out) != 24 || len(notes) != 0 {
		t.Errorf("24 hours became %d rows with notes %v", len(out), notes)
	}
}

// The tail of a long category axis becomes one "Other", so the named
// categories can be read against the total they are a share of.
func TestCategoryTailBecomesOther(t *testing.T) {
	var rows []*ChartData
	var whole float64
	for i := range 100 {
		id := fmt.Sprintf("u%03d", i)
		value := float64(100 - i)
		whole += value
		rows = append(rows, &ChartData{Xaxes: id, XLabel: id, Value: value})
	}

	c := &ChartTracker{
		ChartType: PieChart,
		Metric:    GetMetricType("message;count"),
		GroupBy:   GetMetricType("single;user"),
	}
	out, notes := c.condense(rows)
	if len(out) != PieChart.categories()+1 {
		t.Fatalf("%d wedges, want %d and an Other", len(out), PieChart.categories())
	}
	last := out[len(out)-1]
	if last.XLabel != "Other" {
		t.Fatalf("last wedge is %q, want Other", last.XLabel)
	}

	// The wedges still add up to everything there was.
	var total float64
	for _, row := range out {
		total += row.Value
	}
	if total != whole {
		t.Errorf("wedges total %v, want %v", total, whole)
	}
	if want := "top 10 of 100 users"; strings.Join(notes, " ") != want {
		t.Errorf("subtitle %v, want %q", notes, want)
	}
}

// A tail of averages cannot be rolled into one, so it is dropped — and the
// subtitle still has to say so, because a bar chart of the fifteen longest
// winded people looks exactly like a bar chart of everyone.
func TestNonAdditiveTailIsDroppedAndAnnounced(t *testing.T) {
	var rows []*ChartData
	for i := range 100 {
		id := fmt.Sprintf("u%03d", i)
		rows = append(rows, &ChartData{Xaxes: id, XLabel: id, Value: float64(100 - i)})
	}
	c := &ChartTracker{
		ChartType: BarChart,
		Metric:    GetMetricType("message;avg_length"),
		GroupBy:   GetMetricType("single;user"),
	}
	out, notes := c.condense(rows)
	if len(out) != BarChart.categories() {
		t.Fatalf("%d bars, want %d", len(out), BarChart.categories())
	}
	for _, row := range out {
		if row.XLabel == "Other" {
			t.Error("averages were added together into an Other bar")
		}
	}
	if want := "top 15 of 100 users"; strings.Join(notes, " ") != want {
		t.Errorf("subtitle %v, want %q", notes, want)
	}
}

// Two-axis data is left for the chart type to cut, because its two axes need
// different limits and only it knows which is which.
func TestTwoAxisDataIsNotCappedHere(t *testing.T) {
	var rows []*ChartData
	for i := range 40 {
		id := fmt.Sprintf("u%02d", i)
		rows = append(rows, &ChartData{
			Xaxes: id, XLabel: id, Yaxes: "joy", YLabel: "joy", Value: 1,
		})
	}
	c := &ChartTracker{
		ChartType: HeatmapChart,
		Metric:    GetMetricType("mood;count"),
		GroupBy:   GetMetricType("mood;user;true"),
	}
	if out, _ := c.condense(rows); len(out) != 40 {
		t.Errorf("condense cut two-axis data down to %d rows", len(out))
	}
}

// Both of a sunburst's rings are capped. Neither was, and a server's reactions
// drew sixty-four inner wedges around four hundred outer ones.
func TestSunburstCapsBothRings(t *testing.T) {
	var rows []*ChartData
	for group := range 30 {
		for child := range 50 {
			rows = append(rows, &ChartData{
				Yaxes:  fmt.Sprintf("g%02d", group),
				YLabel: fmt.Sprintf("g%02d", group),
				Xaxes:  fmt.Sprintf("c%02d", child),
				XLabel: fmt.Sprintf("c%02d", child),
				Value:  float64(30-group) * float64(50-child),
			})
		}
	}

	wedges, note := genSunburst(rows)
	if len(wedges) != sunburstSlices+1 {
		t.Fatalf("%d inner wedges, want %d and an Other", len(wedges), sunburstSlices)
	}
	for _, wedge := range wedges[:sunburstSlices] {
		if len(wedge.Children) != sunburstChildren+1 {
			t.Errorf("%q has %d children, want %d and an Other",
				wedge.Name, len(wedge.Children), sunburstChildren)
		}
	}

	// The catch-all wedge is a leaf. Its children could only be the groups it
	// stands for, which would put groups and their members on the same ring.
	rest := wedges[len(wedges)-1]
	if rest.Name != "Other" {
		t.Fatalf("last wedge is %q, want Other", rest.Name)
	}
	if len(rest.Children) != 0 {
		t.Errorf("the Other wedge has %d children, want none", len(rest.Children))
	}

	for _, want := range []string{"8 of 30 groups", "5 of up to 50 in each"} {
		if !strings.Contains(note, want) {
			t.Errorf("subtitle %q does not mention %q", note, want)
		}
	}
	// One verb, however many cuts it describes.
	if strings.Count(note, "showing") != 1 {
		t.Errorf("subtitle %q says showing more than once", note)
	}
}

// The scatter colours at most as many groups as the palette has colours.
//
// With more, ECharts cycles the palette and the legend hands out the same blue
// to four different channels, which is worse than no legend: it says two
// points are the same channel when they are not.
func TestScatterLegendFitsThePalette(t *testing.T) {
	var rows []*ChartData
	for channel := range 40 {
		for point := range 5 {
			rows = append(rows, &ChartData{
				Xaxes:  fmt.Sprintf("c%02d", channel),
				XLabel: fmt.Sprintf("c%02d", channel),
				Point:  &Point{X: float64(channel), Y: float64(point)},
			})
		}
	}
	series, note := genScatter(rows)
	if len(series) != scatterSeriesMax+1 {
		t.Fatalf("%d series, want %d and an Other", len(series), scatterSeriesMax)
	}
	rest := series[len(series)-1]
	if rest.name != "Other" || !rest.muted {
		t.Errorf("the catch-all series is %q, muted=%v", rest.name, rest.muted)
	}
	if want := 32 * 5; len(rest.data) != want {
		t.Errorf("the catch-all holds %d points, want %d", len(rest.data), want)
	}
	if !strings.Contains(note, "8 of 40 groups") {
		t.Errorf("subtitle %q does not say what was folded together", note)
	}
}

// A matrix of a set against itself has to stay square, or its diagonal — the
// one part of it whose value is known in advance — lands somewhere else.
func TestSimilarityMatrixStaysSquare(t *testing.T) {
	names := []string{"ana", "ben", "cal", "dee", "eve", "fay", "gil", "hal",
		"ida", "jon", "kay", "lee"}
	var rows []*ChartData
	for i, a := range names {
		for j, b := range names {
			value := 90.0 + float64((i*j)%10)
			if a == b {
				value = 100
			}
			rows = append(rows, &ChartData{
				Xaxes: a, XLabel: a, Yaxes: b, YLabel: b, Value: value,
			})
		}
	}

	cells, x, y, scale, _ := genHeatMap(rows)
	if len(x) != len(y) {
		t.Fatalf("%d columns against %d rows", len(x), len(y))
	}
	for i := range x {
		if x[i] != y[i] {
			t.Fatalf("axis %d is %q across and %q down", i, x[i], y[i])
		}
	}
	if !scale.known {
		t.Error("no colour scale was reported")
	}

	// Every cell on the diagonal is the self-comparison, so all of them sit at
	// the top of the scale.
	for _, cell := range cells {
		values := cell.Value.([3]any)
		if values[0] == values[1] && values[2].(float64) != 100 {
			t.Errorf("diagonal cell %v is not at the top of the scale", values)
		}
	}
}

// The heatmap's colours mean something only if the reader is told what.
func TestHeatmapColourScaleIsLabelled(t *testing.T) {
	var rows []*ChartData
	for i := range 5 {
		for j := range 5 {
			rows = append(rows, &ChartData{
				Xaxes: fmt.Sprintf("u%d", i), XLabel: fmt.Sprintf("u%d", i),
				Yaxes: fmt.Sprintf("e%d", j), YLabel: fmt.Sprintf("e%d", j),
				Value: float64((i + 1) * (j + 1) * 7),
			})
		}
	}
	c := &ChartTracker{Metric: GetMetricType("mood;count"), GroupBy: GetMetricType("mood;user;true")}
	html := content(t, c, HeatmapChart, rows)

	if !strings.Contains(html, `"show":true`) {
		t.Error("the colour bar is hidden")
	}
	// Labelled with the real values, not with the 0-100 the cells carry.
	for _, want := range []string{`"7"`, `"175"`} {
		if !strings.Contains(html, want) {
			t.Errorf("the colour bar is not labelled %s", want)
		}
	}
}

// A radar scales each spoke to its own largest value.
//
// Against one shared maximum, a single dominant axis — one emoji everybody
// uses — pulls every other reading to within a few pixels of the centre, and
// six subjects that differ from each other are drawn as one knot.
func TestRadarScalesEachAxis(t *testing.T) {
	rows := []*ChartData{
		{XLabel: "ana", YLabel: "huge", Value: 10000},
		{XLabel: "ben", YLabel: "huge", Value: 5000},
		{XLabel: "ana", YLabel: "small", Value: 10},
		{XLabel: "ben", YLabel: "small", Value: 2},
	}
	indicators, series, _ := genRadar(rows, true)

	maxima := map[string]float32{}
	for _, indicator := range indicators {
		maxima[indicator.Name] = indicator.Max
		// A count is drawn from zero: scoring nothing has to mean the centre.
		if indicator.Min != 0 {
			t.Errorf("axis %q starts at %v, want 0 for a count", indicator.Name, indicator.Min)
		}
	}
	if maxima["huge"] != 10000 || maxima["small"] != 10 {
		t.Fatalf("axis maxima %v, want each axis scaled to its own largest", maxima)
	}

	// With a shared maximum ana's "small" reading would be a thousandth of the
	// radius; against its own axis it is the whole of it.
	for _, subject := range series {
		if subject.Name != "ana" {
			continue
		}
		for i, indicator := range indicators {
			share := radius(subject.Value.([]float64)[i], indicator)
			if share != 1 {
				t.Errorf("ana reaches %.3f of the %q axis, want all of it",
					share, indicator.Name)
			}
		}
	}
}

// radius is where ECharts draws a reading on a spoke, as a share of the way
// out from the centre.
func radius(value float64, indicator *opts.Indicator) float64 {
	return (value - float64(indicator.Min)) / float64(indicator.Max-indicator.Min)
}

// A score's spoke covers the readings, not the whole of a scale they never
// visit.
//
// Mood intensity runs about 0.64 to 0.86 and a cosine similarity between two
// members of one server about 0.93 to 1.00. Drawn from zero, every subject
// lands within a few pixels of the rim: six users came out as one thick
// octagon with no visible difference between them.
func TestRadarZoomsToTheReadings(t *testing.T) {
	var rows []*ChartData
	intensities := map[string]float64{"ana": 0.86, "ben": 0.75, "cal": 0.64}
	for subject, value := range intensities {
		for _, emotion := range []string{"joy", "anger"} {
			rows = append(rows, &ChartData{XLabel: subject, YLabel: emotion, Value: value})
		}
	}

	indicators, series, note := genRadar(rows, false)
	for _, indicator := range indicators {
		if indicator.Min <= 0 {
			t.Errorf("axis %q still starts at %v", indicator.Name, indicator.Min)
		}
		if indicator.Max > 0.87 {
			t.Errorf("axis %q reaches %v, well past the largest reading", indicator.Name, indicator.Max)
		}
	}

	// The spread between subjects has to use most of the spoke, which is the
	// difference between a chart and a thick line round the rim.
	var low, high float64 = 1, 0
	for _, subject := range series {
		r := radius(subject.Value.([]float64)[0], indicators[0])
		low, high = math.Min(low, r), math.Max(high, r)
	}
	if high-low < 0.8 {
		t.Errorf("the subjects span %.2f of the spoke, want most of it", high-low)
	}

	// A suppressed baseline has to be declared.
	if !strings.Contains(note, "not from zero") {
		t.Errorf("subtitle %q does not say the spokes are zoomed", note)
	}
}

// Every subject reading the same is not every subject at the rim.
func TestRadarWithNoSpreadSitsInTheMiddle(t *testing.T) {
	var rows []*ChartData
	for _, subject := range []string{"ana", "ben"} {
		rows = append(rows, &ChartData{XLabel: subject, YLabel: "joy", Value: 0.7})
	}
	indicators, series, _ := genRadar(rows, false)
	for _, subject := range series {
		if r := radius(subject.Value.([]float64)[0], indicators[0]); math.Abs(r-0.5) > 1e-6 {
			t.Errorf("%s sits at %.2f of the spoke, want the middle", subject.Name, r)
		}
	}
}

// An axis nobody scored on cannot be a spoke from zero to zero.
func TestRadarAxisWithNoValuesStillHasARange(t *testing.T) {
	rows := []*ChartData{
		{XLabel: "ana", YLabel: "joy", Value: 5},
		{XLabel: "ana", YLabel: "fear", Value: 0},
	}
	indicators, _, _ := genRadar(rows, true)
	for _, indicator := range indicators {
		if indicator.Max <= 0 {
			t.Errorf("axis %q has a maximum of %v", indicator.Name, indicator.Max)
		}
	}
}

// A time axis runs in time order, whole, however busy its positions are.
//
// Ranking it by volume is what every other axis here does, and on a date axis
// it drew months reading July, February, June, March — which the reader has
// every reason to take as a sequence, because every other chart's x axis is
// one.
func TestTimeAxisKeepsItsOrder(t *testing.T) {
	months := []string{"2026-01", "2026-02", "2026-03", "2026-04", "2026-05",
		"2026-06", "2026-07", "2026-08", "2026-09", "2026-10", "2026-11", "2026-12"}
	var rows []*ChartData
	for i, month := range months {
		// Deliberately not in step with the calendar: if the axis came out in
		// time order by accident of the volumes, this would not catch it.
		weight := float64((i*7)%12 + 1)
		for _, emotion := range []string{"joy", "anger"} {
			rows = append(rows, &ChartData{
				Xaxes: month, XLabel: month,
				Yaxes: emotion, YLabel: emotion,
				Value: weight,
			})
		}
	}

	_, x, _, _, note := genHeatMap(rows)
	if len(x) != len(months) {
		t.Fatalf("%d columns, want all %d months", len(x), len(months))
	}
	for i, month := range months {
		if x[i] != month {
			t.Fatalf("column %d is %q, want %q — the axis is out of order", i, x[i], month)
		}
	}
	if strings.Contains(note, "columns") {
		t.Errorf("subtitle %q claims columns were dropped", note)
	}

	// The whole 24 hours, likewise, and not the ten busiest of them.
	rows = nil
	for hour := range 24 {
		key := fmt.Sprintf("%02d", hour)
		rows = append(rows, &ChartData{
			Xaxes: "joy", XLabel: "joy", Yaxes: key, YLabel: key,
			Value: float64((hour*5)%24 + 1),
		})
	}
	_, _, y, _, _ := genHeatMap(rows)
	if len(y) != 24 {
		t.Fatalf("%d hour rows, want 24", len(y))
	}
	for i, key := range y {
		if want := fmt.Sprintf("%02d", i); key != want {
			t.Fatalf("row %d is %q, want %q", i, key, want)
		}
	}
}

// Only an axis that holds emoji may be redrawn as emoji.
//
// The substitution used to be decided by matching each label against the
// guild's emoji by name, so any label that collided became a picture. A guild
// with an emoji called ":10:" drew hour 10 of a mood-by-hour heatmap as that
// image, on an axis whose other twenty-three labels were numbers.
func TestEmojiLabelsStayOnEmojiAxes(t *testing.T) {
	database.CustomEmojiCache["10"] = magentaPNG(t)
	t.Cleanup(func() { delete(database.CustomEmojiCache, "10") })

	var hours []*ChartData
	for hour := range 24 {
		key := fmt.Sprintf("%02d", hour)
		hours = append(hours, &ChartData{
			Xaxes: "joy", XLabel: "joy", Yaxes: key, YLabel: key, Value: 1,
		})
	}
	byHour := &ChartTracker{
		Metric:  GetMetricType("mood;count"),
		GroupBy: GetMetricType("mood;hour;true"),
	}
	if html := content(t, byHour, HeatmapChart, hours); strings.Contains(html, "data:image/png") {
		t.Error("an hour of the day was redrawn as an emoji")
	}

	// And the axis that does hold emoji still gets them.
	database.CustomEmojiCache["pepega"] = magentaPNG(t)
	t.Cleanup(func() { delete(database.CustomEmojiCache, "pepega") })
	byEmoji := &ChartTracker{
		Metric:  GetMetricType("reaction;count"),
		GroupBy: GetMetricType("single;reaction"),
	}
	html := content(t, byEmoji, BarChart, []*ChartData{
		{Xaxes: "pepega", XLabel: "pepega", Value: 3},
	})
	if !strings.Contains(html, "data:image/png") {
		t.Error("an emoji axis was left as names")
	}
}

// Values reach the chart at the precision a reader can use.
//
// DuckDB returns an average at full float64 precision, and ECharts prints a
// point's label exactly as it is given it, so a line of sixteen averages was
// sixteen numbers like 111.05208333333333 written over each other.
func TestValuesAreRoundedForDisplay(t *testing.T) {
	for _, tc := range []struct {
		in, want float64
	}{
		{111.05208333333333, 111.05},
		{74.16666666666674, 74.17},
		{65.83038265502702, 65.83},
		{42, 42},               // a count is left exactly as it is
		{0.5, 0.5},             //
		{0.0038461538, 0.0038}, // too small for two decimals to say anything
		{0.12345, 0.123},
		{-2.8549999, -2.85},
	} {
		if got := displayValue(tc.in); got != tc.want {
			t.Errorf("displayValue(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}

	// And through the renderer, where it matters: no long tail of decimals
	// may reach the option.
	c := &ChartTracker{
		Metric:  GetMetricType("message;avg_length"),
		GroupBy: GetMetricType("single;user"),
	}
	html := content(t, c, LineChart, []*ChartData{
		{Xaxes: "u1", XLabel: "u1", Value: 111.05208333333333},
		{Xaxes: "u2", XLabel: "u2", Value: 74.16666666666674},
	})
	if !strings.Contains(html, "111.05") || !strings.Contains(html, "74.17") {
		t.Error("the rounded values are not in the option")
	}
	if strings.Contains(html, "111.052083") || strings.Contains(html, "74.166666") {
		t.Error("full float64 precision reached the chart")
	}
}

// The sample has to be drawn from the rows the selection asked for.
//
// Written at the end of a filtered SELECT, DuckDB's USING SAMPLE is applied
// before the WHERE clause rather than after it: a request for 1500 rows of one
// guild's last year took 1500 rows of the whole table and then filtered them
// down, which on the real database left 247. Every chart built on the sample —
// the projection, the clusters, the similarity matrix — was working from a
// sixth of what it was told it had, and far less again whenever a user or
// channel filter was added.
func TestSampleIsDrawnFromTheSelection(t *testing.T) {
	seed(t)
	model := embeddings.ModelName()

	// Far more messages outside the range than inside it, so a sample taken
	// before the filter would come back nearly empty.
	old := time.Now().AddDate(-4, 0, 0)
	for i := range 600 {
		id := fmt.Sprintf("old%d", i)
		exec(t, `INSERT INTO messages (id, guild_id, channel_id, author_id, content, date, version)
			VALUES (?, ?, ?, ?, ?, ?, 1) ON CONFLICT DO NOTHING`,
			id, testGuild, "111", "u1", "an old message", old.AddDate(0, 0, -i))
		if err := database.SaveMessageEmbedding(id, model, []float32{1, 0, 0, 0, 0, 0, 0, 0}); err != nil {
			t.Fatalf("seeding: %v", err)
		}
	}

	start := time.Now().AddDate(0, 0, -30)
	sample, err := database.SampleEmbeddings(testGuild, start, time.Now(), model, 60,
		database.Scope{})
	if err != nil {
		t.Fatalf("sampling: %v", err)
	}
	if len(sample) != 60 {
		t.Errorf("asked for 60 rows inside the range, got %d", len(sample))
	}
	for _, s := range sample {
		if s.Date.Before(start) {
			t.Fatalf("sampled a message from %s, outside the range", s.Date)
		}
	}
}

// The word grouping's rows are the top few hundred words, not every word, so
// what condense cuts from them cannot be added up into an "Other".
func TestWordTailIsDroppedRatherThanPooled(t *testing.T) {
	var data []*ChartData
	for i := range 40 {
		word := fmt.Sprintf("word%02d", i)
		data = append(data, &ChartData{
			Xaxes: word, XLabel: word, Value: float64(40 - i),
		})
	}

	c := &ChartTracker{
		ChartType: PieChart,
		Metric:    MetricType{Category: "message", Metric: "count"},
		GroupBy:   wordGrouping,
	}
	out, notes := c.condense(data)

	for _, row := range out {
		if row.XLabel == "Other" {
			t.Fatalf("the word tail was pooled into Other: %v", notes)
		}
	}
	if len(out) != PieChart.categories() {
		t.Errorf("kept %d words, want %d", len(out), PieChart.categories())
	}
	if want := "top 10 of 40 words"; !slices.Contains(notes, want) {
		t.Errorf("notes are %v, want one saying %q", notes, want)
	}

	// The same cut on an ordinary grouping still pools, because there the rows
	// are the whole of it.
	c.GroupBy = MetricType{Category: "single", Metric: "user"}
	out, _ = c.condense(data)
	if out[len(out)-1].XLabel != "Other" {
		t.Errorf("a complete grouping should still end in Other, got %q",
			out[len(out)-1].XLabel)
	}
}

// A word cloud has no total for a share to be of, so the tail it cuts is
// dropped rather than drawn as one enormous "Other".
func TestWordCloudNeverPoolsTheTail(t *testing.T) {
	var data []*ChartData
	for i := range 200 {
		name := fmt.Sprintf("emoji%03d", i)
		data = append(data, &ChartData{
			Xaxes: name, XLabel: name, Value: float64(200 - i),
		})
	}

	c := &ChartTracker{
		ChartType: WordCloudChart,
		// An ordinary complete grouping of an additive metric: every other
		// chart type pools this one's tail.
		Metric:  MetricType{Category: "reaction", Metric: "count"},
		GroupBy: MetricType{Category: "single", Metric: "reaction"},
	}
	out, notes := c.condense(data)

	for _, row := range out {
		if row.XLabel == "Other" {
			t.Fatalf("a word cloud drew an Other of the %d names it cut: %v",
				len(data)-wordCloudWords, notes)
		}
	}
	if len(out) != wordCloudWords {
		t.Errorf("kept %d names, want %d", len(out), wordCloudWords)
	}
	if want := "top 80 of 200 emoji"; !slices.Contains(notes, want) {
		t.Errorf("notes are %v, want one saying %q", notes, want)
	}

	// The same data in a pie still pools, because there the sizes are shares.
	c.ChartType = PieChart
	out, _ = c.condense(data)
	if out[len(out)-1].XLabel != "Other" {
		t.Errorf("a pie should still end in Other, got %q", out[len(out)-1].XLabel)
	}
}
