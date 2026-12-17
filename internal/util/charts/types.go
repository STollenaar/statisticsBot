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
	InvalidChart ChartType = "invalid"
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
}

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
