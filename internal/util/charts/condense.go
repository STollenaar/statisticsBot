package charts

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

// A chart is a fixed 960x620 picture, and a server is not. Grouping a year of
// messages by date gives 365 categories; grouping reactions by user gives one
// per person who has ever pressed an emoji, which here is 457. Handed those
// directly, ECharts draws them all: a pie of 365 slices whose labels ring the
// canvas three deep and overwrite the title, a sunburst whose outer ring is a
// solid band of black text, an axis of 365 ticks two pixels apart.
//
// So the data is cut down to what the picture can hold before it is drawn, and
// the chart says underneath what it left out. There are two cuts, and which one
// applies depends on what the axis holds:
//
//   - A time axis is coarsened, never truncated. Keeping the fourteen busiest
//     days of a year would be a lie about the shape of the series; rolling the
//     year up into weeks or months is the same series at a coarser grain.
//   - Any other axis keeps the largest few and, where the rest can honestly be
//     added up, rolls them into "Other" — the reader can then see how much of
//     the total the named categories actually account for. Where it cannot,
//     the tail is dropped and the note says how much was left out.
//
// The limits live here, per chart type, because they are properties of the
// picture rather than of the data: a pie can hold ten slices and a bar chart
// fifteen bars, whatever they happen to be counting.

// timePoints is how many points a chart type can show along a time axis, or 0
// if it has no time axis to coarsen.
func (t ChartType) timePoints() int {
	switch t {
	case PieChart, SunburstChart:
		// A wedge has to be wide enough for its label's lead line. Twelve is
		// also a year of months, which is the natural grain to land on.
		return 12
	case RadarChart:
		return radarIndicators
	case HeatmapChart:
		return heatmapColumns
	case BarChart, LineChart, ThemeRiverChart:
		// About a year of weeks. Daily over a year is 365 bars on a 900px plot,
		// which is a smear rather than a series.
		return 60
	case WordCloudChart:
		// A cloud has no axis to crowd, so the limit is only about how small a
		// name may be drawn before it stops being readable.
		return wordCloudWords
	default:
		// Scatter and network place their points by similarity, not by date,
		// and a sankey caps both of its sides while building.
		return 0
	}
}

// categories is how many distinct categories a chart type can show on an axis
// that is not a time axis, or 0 when the chart type's own builder caps it.
func (t ChartType) categories() int {
	switch t {
	case PieChart:
		return 10
	case BarChart, LineChart:
		return 15
	case WordCloudChart:
		return wordCloudWords
	default:
		// Heatmap, radar, river, sunburst and sankey each cap both of their
		// axes while building, because their two axes need different limits.
		// Scatter and network have no category axis at all.
		return 0
	}
}

// poolsTail reports whether a chart type can show the tail it cut as one
// "Other" category.
//
// Most can, and gain by it: a pie whose named slices come to a fifth of the
// total tells the reader something by drawing the other four fifths. A word
// cloud cannot. It has no total for a share to be of — a name's size means only
// "more often than that one, less often than this one" — so an "Other" summing
// the several hundred names that were cut is just the largest name in the
// picture. The cloud of this server's top eighty emoji came out with the word
// "Other" written across the middle of it, drawn larger than any emoji in it
// and the only thing in it that was not an emoji.
func (t ChartType) poolsTail() bool {
	return t != WordCloudChart
}

// condense cuts the rows down to what this chart can draw, and returns the
// notes describing what it did, for the subtitle.
func (c *ChartTracker) condense(data []*ChartData) ([]*ChartData, []string) {
	// Whatever gathering the data had to say about it comes first: it
	// describes the rows themselves, where the rest describes what was done
	// to them to make them fit.
	notes := slices.Clone(c.notes)
	var note string

	// Asked once, before anything is rolled up: a bucket label like "2026-Q1"
	// is no longer a date that parses, so asking again afterwards would call a
	// coarsened time axis a category axis and truncate its tail.
	if isTimeAxis(data) {
		data, note = bucketDates(data, c.ChartType.timePoints(), c.Metric.Additive())
	} else {
		data, note = capCategories(data, c.ChartType.categories(),
			c.Metric.Additive() && c.GroupBy.completeTail() && c.ChartType.poolsTail(),
			c.GroupBy.groupNoun())
	}
	if note != "" {
		notes = append(notes, note)
	}
	return data, notes
}

// dateGrains are the grains a time axis can be rolled up to, finest first.
//
// Each one maps a timestamp to the label of the bucket it falls in, and the
// labels sort lexically in time order, which is what keeps the axis in
// sequence without carrying the times alongside.
var dateGrains = []struct {
	name string
	key  func(time.Time) string
}{
	{"day", func(t time.Time) string { return t.Format("2006-01-02") }},
	{"week", func(t time.Time) string {
		// Monday of that week, so the label is a date the reader can place.
		offset := (int(t.Weekday()) + 6) % 7
		return t.AddDate(0, 0, -offset).Format("2006-01-02")
	}},
	{"month", func(t time.Time) string { return t.Format("2006-01") }},
	{"quarter", func(t time.Time) string {
		return fmt.Sprintf("%d-Q%d", t.Year(), (int(t.Month())-1)/3+1)
	}},
	{"year", func(t time.Time) string { return t.Format("2006") }},
}

// dateLayouts are the forms a grouping key arrives in. buildQuery emits the
// first two and the topic clusters the second; an hour-of-day key ("00".."23")
// matches neither, which is what keeps a 24-hour axis out of here.
var dateLayouts = []string{"2006-01-02", "2006-01"}

// parseDateLabel reads a grouping key as a date.
func parseDateLabel(label string) (time.Time, bool) {
	for _, layout := range dateLayouts {
		if when, err := time.Parse(layout, label); err == nil {
			return when, true
		}
	}
	return time.Time{}, false
}

// isTimeAxis reports whether every x key is a date.
func isTimeAxis(data []*ChartData) bool {
	if len(data) == 0 {
		return false
	}
	for _, d := range data {
		if _, ok := parseDateLabel(d.Xaxes); !ok {
			return false
		}
	}
	return true
}

// bucketDates rolls a time axis up to the finest grain that fits in limit
// points, and returns the rows regrouped onto it.
//
// Values are summed or averaged according to whether the metric means anything
// added together: a week's message count is its days' counts added, but a
// week's average message length is not.
func bucketDates(data []*ChartData, limit int, additive bool) ([]*ChartData, string) {
	if limit <= 0 || !isTimeAxis(data) {
		return data, ""
	}

	times := make([]time.Time, len(data))
	for i, d := range data {
		times[i], _ = parseDateLabel(d.Xaxes)
	}

	for _, grain := range dateGrains {
		distinct := map[string]struct{}{}
		for _, when := range times {
			distinct[grain.key(when)] = struct{}{}
		}
		if len(distinct) > limit {
			continue
		}
		if grain.name == "day" {
			// Already fits; nothing was done, so nothing is announced.
			return data, ""
		}
		return regroup(data, times, grain.key, additive), "by " + grain.name
	}

	// Even by year there are more points than the chart can hold, which takes a
	// range of decades. Nothing left to coarsen to, so draw it as it is rather
	// than pretend.
	return data, ""
}

// regroup rebuilds the rows against a coarser time key, keeping the buckets in
// time order and, within each, the order the y labels first appeared.
func regroup(data []*ChartData, times []time.Time, key func(time.Time) string, additive bool) []*ChartData {
	type cell struct {
		row   *ChartData
		count int
	}
	cells := map[string]*cell{}
	var order []string

	for i, d := range data {
		bucket := key(times[i])
		id := bucket + "\x00" + d.Yaxes
		found, ok := cells[id]
		if !ok {
			row := *d
			row.Xaxes, row.XLabel = bucket, bucket
			// A bucket is a span, not a point, so a position projected for a
			// single message no longer belongs to it.
			row.Point = nil
			found = &cell{row: &row}
			cells[id] = found
			order = append(order, id)
		} else {
			found.row.Value += d.Value
		}
		found.count++
	}

	out := make([]*ChartData, 0, len(order))
	for _, id := range order {
		found := cells[id]
		if !additive && found.count > 1 {
			found.row.Value /= float64(found.count)
		}
		out = append(out, found.row)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Xaxes < out[j].Xaxes })
	return out
}

// capCategories keeps the largest limit categories on a single-axis chart and
// rolls the rest into one "Other" row, or drops them when the metric cannot be
// added up.
//
// Two-axis data is left alone: the chart types that take it cap both of their
// axes themselves, with a different limit for each. So is the three-stage data
// of a flow grouping, for the same reason and more so — ranking a sankey's rows
// by value here would keep whole paths and drop others, which is not what
// capping a column means.
// rollUp says whether the tail can be added into an "Other" row. Two reasons it
// cannot. An average of averages is not an average and a rate of rates is
// nothing at all, so a non-additive metric has no tail to sum. And a grouping
// whose query already stopped short — the word grouping returns the top few
// hundred words, not every word ever typed — has no complete tail to sum
// either: an "Other" built from part of it is a number that looks like the rest
// and is not.
func capCategories(data []*ChartData, limit int, rollUp bool, noun string) ([]*ChartData, string) {
	if limit <= 0 || len(data) <= limit {
		return data, ""
	}
	for _, d := range data {
		if d.Yaxes != "" || d.Zaxes != "" {
			return data, ""
		}
	}

	ranked := make([]*ChartData, len(data))
	copy(ranked, data)
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].Value > ranked[j].Value })

	kept := ranked[:limit]
	note := fmt.Sprintf("top %d of %d %s", limit, len(data), noun)

	if !rollUp {
		return kept, note
	}

	var rest float64
	for _, d := range ranked[limit:] {
		rest += d.Value
	}
	return append(kept, &ChartData{
		Xaxes: "other", XLabel: "Other",
		Value: rest,
	}), note
}

// groupNoun names one row of a grouping, in the plural, for the truncation
// note: "top 10 of 457 users".
func (m MetricType) groupNoun() string {
	word := strings.ToLower(m.groupLabel())
	switch {
	case word == "emoji", strings.HasSuffix(word, "s"):
		return word
	default:
		return word + "s"
	}
}

// orderedKey reports whether a grouping key names a position in time rather
// than a category: an hour of the day, or any of the labels a date axis is
// bucketed into.
//
// It matters wherever an axis is built by taking the largest few of something.
// Ranking a time axis by volume puts July before February and leaves the
// reader a chart that looks like a sequence and is not one.
func orderedKey(key string) bool {
	switch {
	case len(key) == 2: // hour of the day
		return isDigits(key)
	case len(key) == 4: // year
		return isDigits(key)
	case len(key) == 7 && key[4] == '-':
		// A month, or a quarter.
		return isDigits(key[:4]) && (isDigits(key[5:]) || (key[5] == 'Q' && isDigits(key[6:])))
	case len(key) == 10:
		_, ok := parseDateLabel(key)
		return ok
	}
	return false
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// orderedAxis reports whether every key on an axis names a position in time.
func orderedAxis(totals map[string]float64) bool {
	if len(totals) == 0 {
		return false
	}
	for key := range totals {
		if !orderedKey(key) {
			return false
		}
	}
	return true
}

// orderedCeiling is the most positions a time axis may hold before it is
// ranked like any other. Twenty-four is an hour of the day and thirty-one a
// month of days; past that, condense has already rolled the axis up to
// something that fits, so reaching this means the keys are not really a
// sequence after all.
const orderedCeiling = 31

// displayPrecision is how many decimals a chart shows for a value that is not
// a whole number.
//
// Two is what a reader can use. The averages arrive from DuckDB at full
// float64 precision — an average message length comes back as
// 111.05208333333333 — and ECharts prints a point's value exactly as it is
// given it, so a line chart of sixteen averages was sixteen seventeen-digit
// numbers written across each other.
//
// Below one, two decimals would round a value away entirely, so small values
// keep enough digits to stay distinguishable: a messages-per-day figure of
// 0.0038 is not "0.00".
const displayPrecision = 2

// displayValue rounds a value to the precision the chart shows.
func displayValue(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v == math.Trunc(v) {
		return v
	}
	digits := float64(displayPrecision)
	if abs := math.Abs(v); abs < 1 {
		// Enough decimals to keep two significant figures, up to a limit.
		digits = math.Min(4, digits-math.Floor(math.Log10(abs)))
	}
	scale := math.Pow(10, digits)
	return math.Round(v*scale) / scale
}

// roundValues returns the rows with their values rounded for display.
//
// Done once before rendering rather than with a formatter on each chart type:
// a formatter only reaches the one place it is attached, and the same number
// is printed as a point label, in a tooltip and in the colour bar's end
// labels. The rows are copied, like shortenLabels, because the caller's data
// is also what the tests and the debug page inspect.
func roundValues(data []*ChartData) []*ChartData {
	out := make([]*ChartData, len(data))
	for i, d := range data {
		row := *d
		row.Value = displayValue(row.Value)
		out[i] = &row
	}
	return out
}
