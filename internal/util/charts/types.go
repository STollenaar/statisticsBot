package charts

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

type (
	ChartType string
)

const (
	BarChart      ChartType = "bar"
	PieChart      ChartType = "pie"
	LineChart     ChartType = "line"
	SunburstChart ChartType = "sunburst"
	HeatmapChart  ChartType = "heatmap"
	// ThemeRiverChart stacks a category's share over time as a flowing band. It
	// suits the mood and topic breakdowns, where what matters is how the mix
	// shifted rather than the absolute totals.
	ThemeRiverChart ChartType = "themeriver"
	// RadarChart compares a handful of subjects across the same axes, for
	// example two users over the emotion labels.
	RadarChart ChartType = "radar"
	// ScatterChart plots messages in two continuous dimensions, which is what the
	// semantic projection needs; every other chart here has a category axis.
	ScatterChart ChartType = "scatter"
	// NetworkChart is a force-directed graph. Named "network" rather than "graph"
	// because the form's existing wording already calls a line chart a "Graph".
	NetworkChart ChartType = "network"
	// SankeyChart draws one grouping flowing into another: a band leaves each
	// category on the left with a width proportional to its total and splits
	// across the categories on the right. It suits the two-axis groupings where
	// one side is plainly a source and the other a destination — who posts in
	// which channel, which emotion arrives in which hour.
	SankeyChart ChartType = "sankey"
	// WordCloudChart sizes each category's name by its value and packs the
	// names together. It carries no axis and no scale, so it is the weakest way
	// to compare two numbers and the strongest way to show a few hundred of
	// them at once — which is what the word grouping produces.
	WordCloudChart ChartType = "wordcloud"
	InvalidChart   ChartType = "invalid"
)

type MetricType struct {
	Category  string
	Metric    string
	MultiAxes bool
}

// ChartData Basic count group for the max command
//
// Xaxes/Yaxes hold the raw grouping keys (an author id, a channel id, an emoji
// name) and XLabel/YLabel their display form, resolved once in getData so the
// renderers never need the Discord caches.
type ChartData struct {
	Xaxes  string  `json:"xAxes"`
	Yaxes  string  `json:"yAxes"`
	XLabel string  `json:"xLabel"`
	YLabel string  `json:"yLabel"`
	Value  float64 `json:"value"`

	// Zaxes is a third grouping key, which only the flow groupings have — the
	// multi-stage sankeys, where a row is one path across three columns rather
	// than one cell of a grid. It is the third stage, because the two-axis
	// groupings already read y into x: "Channel → User → Emotion" is y=channel,
	// x=user, z=emotion.
	//
	// A third field rather than a slice of stages: every other chart type reads
	// X and Y by name, and a slice would have made all of them index into it to
	// find the two axes they already had. Empty for every grouping but a flow,
	// which is how the rest of the package goes on ignoring it.
	Zaxes  string `json:"zAxes,omitempty"`
	ZLabel string `json:"zLabel,omitempty"`

	// Point is the position on a chart whose axes are both continuous, which is
	// only the semantic projection. Everywhere else the position comes from the
	// category axes and this is zero.
	Point *Point `json:"point,omitempty"`
}

// Point is a position in two continuous dimensions.
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type DateRange struct {
	Start *time.Time
	End   *time.Time
}

type ChartTracker struct {
	GuildID         string     `json:"guildID"`
	InteractionID   string     `json:"interactionID"`
	UserID          string     `json:"userID"`
	ChartType       ChartType  `json:"chart"`
	Metric          MetricType `json:"metrics"`
	Users           []string   `json:"users"`
	Channels        []string   `json:"channels"`
	DateRange       string     `json:"date"`
	CustomDateRange DateRange  `json:"customDate"`
	GroupBy         MetricType `json:"groupBy"`

	// notes are things the data-gathering stage learned that belong under the
	// chart's title: how much of a projection's variation its two axes carry,
	// how large a sample it drew. Unexported, so the form's state travels
	// without them; they are rebuilt with the data every time.
	notes []string
}

// note records something for the chart's subtitle.
func (c *ChartTracker) note(text string) { c.notes = append(c.notes, text) }

func (c *ChartTracker) Marshal() string {
	return fmt.Sprintf("%s|%s|%s|%s|%s", c.InteractionID, c.UserID, c.ChartType, strings.Join(c.Users, "-"), c.DateRange)
}

func (c *ChartTracker) Unmarshal(data []byte) error {
	d := strings.Split(string(data), "|")
	if len(d) != 5 {
		return errors.New("unknown data format")
	}
	c.InteractionID = d[0]
	c.UserID = d[1]
	c.ChartType = GetChartType(d[2])
	c.Users = strings.Split(d[3], "-")
	c.DateRange = d[4]

	return nil
}

func GetChartType(in string) ChartType {
	switch in {
	case "pie":
		return PieChart
	case "graph":
		return LineChart
	case "histogram":
		return BarChart
	case "sunburst":
		return SunburstChart
	case "heatmap":
		return HeatmapChart
	case "themeriver":
		return ThemeRiverChart
	case "radar":
		return RadarChart
	case "scatter":
		return ScatterChart
	case "network":
		return NetworkChart
	case "sankey":
		return SankeyChart
	case "wordcloud":
		return WordCloudChart
	default:
		return InvalidChart
	}
}

func (m *MetricType) ToString() string {
	return fmt.Sprintf("%s;%s;%t", m.Category, m.Metric, m.MultiAxes)
}

func (m *MetricType) Title() string {
	return fmt.Sprintf("%s_%s", m.Category, m.Metric)
}

func GetMetricType(in string) MetricType {
	cat, metric, multi := strings.Split(in, ";")[0], strings.Split(in, ";")[1], "false"
	if len(strings.Split(in, ";")) == 3 {
		multi = strings.Split(in, ";")[2]
	}
	return MetricType{Category: cat, Metric: metric, MultiAxes: multi == "true"}
}

// Additive reports whether a metric's values mean anything added together.
//
// Counts do: two users' message counts sum to the pair's total. Averages and
// rates do not — adding one user's average message length to another's is
// arithmetic without a referent, and the same goes for a per-day frequency, a
// mean classifier confidence, a mean cosine distance and a similarity
// percentage.
//
// It matters because some chart types are claims about parts of a whole. A pie,
// a sunburst and a river all say "these pieces add up to this total", so
// rendering a non-additive metric in one states something false, however valid
// the option was. See chartTypesFor.
func (m MetricType) Additive() bool {
	switch m.Metric {
	case "count", "cluster":
		return true
	default:
		// avg_length, freq, intensity, novelty, similarity.
		return false
	}
}

// flowCategory is the category every multi-stage grouping is filed under. Its
// Metric names the stages in the order they flow, joined by underscores
// ("channel_user_mood"), which is what buildQuery, groupingAxes and groupLabel
// each key off. One category rather than a stage count on MetricType, because
// the select value a Discord menu sends back is three fields and no more.
const flowCategory = "flow"

// flow reports whether a grouping is a chain of stages rather than one or two
// axes. Only a sankey offers these: a chain means "this flowed into that and
// then into the other", which is the one thing a sankey says and no other chart
// type here says at all.
func (m MetricType) flow() bool { return m.Category == flowCategory }

// flowStages names a flow grouping's stages in the order they flow, and
// returns nothing for any other grouping.
func (m MetricType) flowStages() []string {
	if !m.flow() {
		return nil
	}
	return strings.Split(m.Metric, "_")
}

// partOfWhole reports whether a chart type presents its values as shares of a
// total.
//
// A sankey and a word cloud are in here for the same reason a pie is. A
// sankey's bands are cut from the width of the node they leave, so the widths
// are shares by construction; a word cloud has no scale at all, so the only
// thing a word's size can be read against is the other words, which makes it a
// share of their sum. Neither can show a mean without implying it adds up.
func (t ChartType) partOfWhole() bool {
	switch t {
	case PieChart, SunburstChart, ThemeRiverChart, SankeyChart, WordCloudChart:
		return true
	default:
		return false
	}
}
