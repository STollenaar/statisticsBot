package charts

import (
	"strings"

	"github.com/stollenaar/statisticsbot/internal/util"
)

// axisKind says what a grouping's raw keys are, which is the only thing the
// labeller needs to know about them.
type axisKind int

const (
	// kindPlain is a key that is already readable: a date, an hour, a
	// go_emotions label.
	kindPlain axisKind = iota
	kindUser
	kindChannel
	// kindEmoji is a key naming a reaction. It reads as it is, like a plain
	// key, but it is the only kind that may be redrawn as an image, and
	// saying so is what keeps the substitution off the axes that merely
	// happen to collide with an emoji's name. A guild with an emoji called
	// ":10:" turned hour 10 of a heatmap into a picture.
	kindEmoji
)

// groupingAxes says what the x and y keys of each grouping hold.
//
// It mirrors buildQuery's table entry for entry, because the two answer halves
// of the same question: that one picks the columns, this one says what came
// back. Keeping them in the same shape is what makes a missing grouping
// obvious. Note the inversion for the two-axis groupings — buildQuery selects y
// first and getData scans it first, so the second column is x.
//
// The entries are written x, y, z, and the flow groupings have all three. Their
// stages run y, x, z — the inversion again, since a flow's first stage is the
// column buildQuery selects first — so a chain reads out of the middle entry
// first. Each flow says its chain above it rather than leaving that to be
// worked out.
var groupingAxes = map[MetricType][]axisKind{
	{Category: "interaction", Metric: "user"}:                  {kindUser, kindPlain},
	{Category: "interaction", Metric: "bot"}:                   {kindUser, kindPlain},
	{Category: "single", Metric: "user"}:                       {kindUser, kindPlain},
	{Category: "single", Metric: "channel"}:                    {kindChannel, kindPlain},
	{Category: "single", Metric: "date"}:                       {kindPlain, kindPlain},
	{Category: "single", Metric: "month"}:                      {kindPlain, kindPlain},
	{Category: "single", Metric: "reaction"}:                   {kindEmoji, kindPlain},
	{Category: "single", Metric: "word"}:                       {kindPlain, kindPlain},
	{Category: "mood", Metric: "label"}:                        {kindPlain, kindPlain},
	{Category: "mood", Metric: "user", MultiAxes: true}:        {kindUser, kindPlain},
	{Category: "mood", Metric: "channel", MultiAxes: true}:     {kindChannel, kindPlain},
	{Category: "mood", Metric: "hour", MultiAxes: true}:        {kindPlain, kindPlain},
	{Category: "mood", Metric: "date", MultiAxes: true}:        {kindPlain, kindPlain},
	{Category: "reaction", Metric: "user", MultiAxes: true}:    {kindUser, kindEmoji},
	{Category: "reaction", Metric: "channel", MultiAxes: true}: {kindChannel, kindEmoji},
	{Category: "channel", Metric: "user", MultiAxes: true}:     {kindUser, kindChannel},
	// Both columns are user ids: the initiator on x, the bot that answered on y.
	{Category: "interaction", Metric: "user", MultiAxes: true}: {kindUser, kindUser},

	// The embedding groupings. These do not go through buildQuery — semantic.go
	// builds their rows and resolves their labels itself — but what their keys
	// hold is still a fact about the grouping, and anything else that has to
	// know reads it here. The similarity matrices put the same kind of subject
	// on both axes, which is what makes them matrices.
	{Category: "semantic", Metric: "user", MultiAxes: true}:    {kindUser, kindUser},
	{Category: "semantic", Metric: "channel", MultiAxes: true}: {kindChannel, kindChannel},
	// A topic name across, a message id down.
	{Category: "semantic", Metric: "message", MultiAxes: true}: {kindPlain, kindPlain},
	// A month across, a topic name down.
	{Category: "semantic", Metric: "date", MultiAxes: true}: {kindPlain, kindPlain},

	// The flow groupings, each a chain of three stages. See the note above on
	// the order these are written in.
	//
	// Hour → Channel → User.
	{Category: flowCategory, Metric: "hour_channel_user", MultiAxes: true}: {kindChannel, kindPlain, kindUser},
	// Emoji → User → Channel.
	{Category: flowCategory, Metric: "reaction_user_channel", MultiAxes: true}: {kindUser, kindEmoji, kindChannel},
	// Bot → User → Channel.
	{Category: flowCategory, Metric: "bot_user_channel", MultiAxes: true}: {kindUser, kindUser, kindChannel},
	// Channel → User → Emotion.
	{Category: flowCategory, Metric: "channel_user_mood", MultiAxes: true}: {kindUser, kindChannel, kindPlain},
	// Hour → Channel → Emotion.
	{Category: flowCategory, Metric: "hour_channel_mood", MultiAxes: true}: {kindChannel, kindPlain, kindPlain},
}

// axisKinds reports what the x, y and z keys of a grouping hold. z is the third
// stage of a flow grouping, and kindPlain for everything else, which has no
// third key for it to describe.
func (g MetricType) axisKinds() (x, y, z axisKind) {
	if kinds, ok := groupingAxes[g]; ok {
		if len(kinds) > 2 {
			return kinds[0], kinds[1], kinds[2]
		}
		return kinds[0], kinds[1], kindPlain
	}
	// buildQuery falls back to grouping by author_id, so an unrecognised
	// grouping still produces user ids. Guessing wrong here costs a wrong name;
	// returning nothing used to leave every label empty, which drew an axis of
	// blanks.
	return kindUser, kindPlain, kindPlain
}

// label resolves one raw grouping key to its display form.
func label(names *util.NameResolver, kind axisKind, key string) string {
	if key == "" {
		return ""
	}
	switch kind {
	case kindUser:
		return names.User(key)
	case kindChannel:
		return names.Channel(key)
	default:
		return key
	}
}

// chartEntry is one chart type as the user meets it: the wording in the /plot
// menu, and the value that menu sends back.
type chartEntry struct {
	Type        ChartType
	Value       string
	Name        string
	Description string
}

// chartCatalog is every chart type the form offers, in menu order.
//
// The menu's names are not the type names: a line chart is offered as "Graph"
// and a bar chart as "Histogram", which is the wording the form has always
// used. Anywhere a chart type is shown to someone it comes from here, so the
// debug page calls a themeriver a River like the menu does.
var chartCatalog = []chartEntry{
	{PieChart, "pie", "Pie", "Shares of a total"},
	{LineChart, "graph", "Graph", "A value over a sequence"},
	{BarChart, "histogram", "Histogram", "Compare values side by side"},
	{SunburstChart, "sunburst", "Sunburst", "Shares of a total, nested"},
	{HeatmapChart, "heatmap", "Heatmap", "Two groupings against each other"},
	{ThemeRiverChart, "themeriver", "River", "How a mix shifted over time"},
	{RadarChart, "radar", "Radar", "Compare a few subjects on shared axes"},
	{ScatterChart, "scatter", "Scatter", "Messages placed by what they are about"},
	{NetworkChart, "network", "Network", "Who resembles whom, as a web"},
	{SankeyChart, "sankey", "Sankey", "How one grouping flows into the next"},
	{WordCloudChart, "wordcloud", "Word Cloud", "Names sized by their value"},
}

// displayName is the chart type's name in the menu.
func (t ChartType) displayName() string {
	for _, entry := range chartCatalog {
		if entry.Type == t {
			return entry.Name
		}
	}
	return caser.String(string(t))
}

// metricEntry is one metric as the user meets it: the wording in the /plot menu
// and in the heading of the chart it produces.
type metricEntry struct {
	Type        MetricType
	Name        string
	Description string
}

// metricCatalog is every metric the form offers, in menu order.
//
// One table rather than a menu built in one place and headings derived in
// another. Derived from the field names a heading read "Message Avg Length By
// Single User" — the parts are identifiers — and the menu called the same thing
// "Avg. Message Length", so the chart did not answer to the name it was ordered
// by.
var metricCatalog = []metricEntry{
	{MetricType{Category: "reaction", Metric: "count"}, "Reaction Count",
		"How many times a reaction was used"},
	{MetricType{Category: "message", Metric: "count"}, "Message Count",
		"How many messages are sent"},
	{MetricType{Category: "message", Metric: "avg_length"}, "Average Message Length",
		"Average length of each message"},
	{MetricType{Category: "message", Metric: "freq"}, "Messages Per Day",
		"How often messages are sent"},
	{MetricType{Category: "interaction", Metric: "count"}, "Bot Interactions",
		"How many times a bot has been interacted with"},
	{MetricType{Category: "mood", Metric: "count"}, "Mood Count",
		"How often each emotion won a message"},
	{MetricType{Category: "mood", Metric: "intensity"}, "Mood Intensity",
		"How clear-cut the emotion readings were"},
	{MetricType{Category: "semantic", Metric: "similarity"}, "Semantic Similarity",
		"Who or what talks most alike"},
	{MetricType{Category: "semantic", Metric: "cluster"}, "Topic Clusters",
		"What the server talks about, grouped"},
	{MetricType{Category: "semantic", Metric: "novelty"}, "Semantic Novelty",
		"How unusual each day's subject matter was"},
}

// displayName is the metric's heading.
func (m MetricType) displayName() string {
	bare := MetricType{Category: m.Category, Metric: m.Metric}
	for _, entry := range metricCatalog {
		if entry.Type == bare {
			return entry.Name
		}
	}
	return caser.String(strings.ReplaceAll(m.Title(), "_", " "))
}

// groupLabel names a grouping for the chart heading.
//
// A grouping's two fields are not symmetrical. For the one-axis groupings the
// category is a bucket — "single", or the metric's own family — and only the
// second field names anything; for the two-axis ones both fields are axes and
// both belong in the heading. A few of the words differ from the column they
// came from, because the column is named for the data and the heading is read
// by a person: a "reaction" is an emoji, a mood "label" is an emotion.
func (m MetricType) groupLabel() string {
	pretty := map[string]string{
		"reaction": "emoji",
		"label":    "emotion",
		"mood":     "emotion",
	}
	part := func(p string) string {
		if word, ok := pretty[p]; ok {
			return word
		}
		return p
	}
	switch {
	case m.flow():
		// A flow is named by its chain, built from the stages themselves rather
		// than from a table beside them: the menu entry and the chart heading
		// are both this string, so there is nothing for them to disagree about.
		// Arrows rather than "&" because the order is the whole point — the
		// stages are not two things compared but one path taken.
		stages := m.flowStages()
		for i, stage := range stages {
			stages[i] = caser.String(part(stage))
		}
		return strings.Join(stages, " → ")
	case m.Category == "interaction" && m.MultiAxes:
		// Both axes are people: who invoked, and which bot answered.
		return "Bot & User"
	case !m.MultiAxes, m.Category == "single", m.Category == "semantic":
		return caser.String(part(m.Metric))
	default:
		return caser.String(part(m.Category) + " & " + part(m.Metric))
	}
}
