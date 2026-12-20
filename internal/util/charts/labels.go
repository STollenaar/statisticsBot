package charts

import (
	"strings"

	"github.com/stollenaar/statisticsbot/internal/util"
)

// axisKind says what a grouping's raw keys are, which is the only thing the
// labeller needs to know about them.
type axisKind int

const (
	// kindPlain is a key that is already readable: a date, an hour, an emoji
	// name, a go_emotions label.
	kindPlain axisKind = iota
	kindUser
	kindChannel
)

// groupingAxes says what the x and y keys of each grouping hold.
//
// It mirrors buildQuery's table entry for entry, because the two answer halves
// of the same question: that one picks the columns, this one says what came
// back. Keeping them in the same shape is what makes a missing grouping
// obvious. Note the inversion for the two-axis groupings — buildQuery selects y
// first and getData scans it first, so the second column is x.
var groupingAxes = map[MetricType][2]axisKind{
	{Category: "interaction", Metric: "user"}:                  {kindUser, kindPlain},
	{Category: "interaction", Metric: "bot"}:                   {kindUser, kindPlain},
	{Category: "single", Metric: "user"}:                       {kindUser, kindPlain},
	{Category: "single", Metric: "channel"}:                    {kindChannel, kindPlain},
	{Category: "single", Metric: "date"}:                       {kindPlain, kindPlain},
	{Category: "single", Metric: "month"}:                      {kindPlain, kindPlain},
	{Category: "single", Metric: "reaction"}:                   {kindPlain, kindPlain},
	{Category: "mood", Metric: "label"}:                        {kindPlain, kindPlain},
	{Category: "mood", Metric: "user", MultiAxes: true}:        {kindUser, kindPlain},
	{Category: "mood", Metric: "channel", MultiAxes: true}:     {kindChannel, kindPlain},
	{Category: "mood", Metric: "hour", MultiAxes: true}:        {kindPlain, kindPlain},
	{Category: "mood", Metric: "date", MultiAxes: true}:        {kindPlain, kindPlain},
	{Category: "reaction", Metric: "user", MultiAxes: true}:    {kindUser, kindPlain},
	{Category: "reaction", Metric: "channel", MultiAxes: true}: {kindChannel, kindPlain},
	{Category: "channel", Metric: "user", MultiAxes: true}:     {kindUser, kindChannel},
	// Both columns are user ids: the initiator on x, the bot that answered on y.
	{Category: "interaction", Metric: "user", MultiAxes: true}: {kindUser, kindUser},
}

// axisKinds reports what the x and y keys of a grouping hold.
func (g MetricType) axisKinds() (x, y axisKind) {
	if kinds, ok := groupingAxes[g]; ok {
		return kinds[0], kinds[1]
	}
	// buildQuery falls back to grouping by author_id, so an unrecognised
	// grouping still produces user ids. Guessing wrong here costs a wrong name;
	// returning nothing used to leave every label empty, which drew an axis of
	// blanks.
	return kindUser, kindPlain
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
	case m.Category == "interaction" && m.MultiAxes:
		// Both axes are people: who invoked, and which bot answered.
		return "Bot & User"
	case !m.MultiAxes, m.Category == "single", m.Category == "semantic":
		return caser.String(part(m.Metric))
	default:
		return caser.String(part(m.Category) + " & " + part(m.Metric))
	}
}
