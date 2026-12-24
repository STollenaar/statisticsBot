package charts

import (
	"fmt"
	"strings"
	"time"
)

const (
	MessageQuery = `
	WITH latest_messages AS (
		SELECT *
		FROM (
			SELECT *,
				ROW_NUMBER() OVER (PARTITION BY id ORDER BY version DESC) AS rn
			FROM %s
		) t
		WHERE rn = 1
	)
	SELECT %s, %s AS value
	FROM latest_messages
	WHERE guild_id = ?
	AND date BETWEEN ? AND ?
`

	MoodQuery = `
	SELECT %s, %s AS value
	FROM latest_messages m
	JOIN message_moods mm ON mm.id = m.id
	WHERE m.guild_id = ?
	AND m.date BETWEEN ? AND ?
`

	ReactionQuery = `
	SELECT %s, %s AS value
	FROM reactions
	WHERE guild_id = ?
	AND date BETWEEN ? AND ?
`

	QueryCont = `
	%s
	GROUP BY %s
	ORDER BY %s;
`
)

func (c *ChartTracker) buildQuery(start, end time.Time) (query string, err error) {
	// One message becomes one row per word it contains before anything is
	// counted, so the word grouping needs its own query shape rather than a
	// different select expression in this one. See words.go.
	if c.GroupBy == wordGrouping {
		return c.buildWordQuery(), nil
	}

	// Determine aggregation
	var aggExpr string
	switch c.Metric.Metric {
	case "count":
		aggExpr = "COUNT(*)"
	case "avg_length":
		aggExpr = "AVG(LENGTH(content))"
	case "intensity":
		// The classifier is multi-label, so score is the confidence of the single
		// winning emotion rather than a share of anything. Averaging it says how
		// clear-cut the readings were, which is a different question from how
		// often an emotion won.
		aggExpr = "AVG(mm.score)"
	case "freq":
		aggExpr = fmt.Sprintf(
			"COUNT(*) * 1.0 / DATEDIFF('day', DATE '%s', DATE '%s')",
			start.Format("2006-01-02"),
			end.Format("2006-01-02"),
		)
	}

	// Determine grouping
	var selectExpr, groupField string
	switch c.GroupBy {
	case MetricType{Category: "interaction", Metric: "user"}:
		selectExpr, groupField = "interaction_author_id AS xaxes", "interaction_author_id"
	case MetricType{Category: "interaction", Metric: "bot"}:
		selectExpr, groupField = "author_id AS xaxes", "author_id"
	case MetricType{Category: "single", Metric: "user"}:
		selectExpr, groupField = "author_id AS xaxes", "author_id"
	case MetricType{Category: "single", Metric: "date"}:
		selectExpr, groupField = "strftime('%Y-%m-%d', date) AS xaxes", "strftime('%Y-%m-%d', date)"
	case MetricType{Category: "single", Metric: "month"}:
		selectExpr, groupField = "strftime('%Y-%m', date) AS xaxes", "strftime('%Y-%m', date)"
	case MetricType{Category: "single", Metric: "channel"}:
		selectExpr, groupField = "channel_id AS xaxes", "channel_id"
	case MetricType{Category: "single", Metric: "reaction"}:
		// The emoji itself on the axis. Without this the reaction metrics could
		// only be grouped by who reacted or where, never by which emoji, which
		// is the question the data is most obviously for.
		selectExpr, groupField = "reaction AS xaxes", "reaction"
	case MetricType{Category: "mood", Metric: "label"}:
		selectExpr, groupField = "mm.label AS xaxes", "mm.label"
	case MetricType{Category: "mood", Metric: "user", MultiAxes: true}:
		selectExpr, groupField = "mm.label AS yaxes, m.author_id AS xaxes", "mm.label, m.author_id"
	case MetricType{Category: "mood", Metric: "channel", MultiAxes: true}:
		selectExpr, groupField = "mm.label AS yaxes, m.channel_id AS xaxes", "mm.label, m.channel_id"
	case MetricType{Category: "mood", Metric: "hour", MultiAxes: true}:
		selectExpr, groupField = "strftime('%H', m.date) AS yaxes, mm.label AS xaxes", "strftime('%H', m.date), mm.label"
	case MetricType{Category: "mood", Metric: "date", MultiAxes: true}:
		selectExpr, groupField = "mm.label AS yaxes, strftime('%Y-%m-%d', m.date) AS xaxes", "mm.label, strftime('%Y-%m-%d', m.date)"
	case MetricType{Category: "channel", Metric: "user", MultiAxes: true}:
		selectExpr, groupField = "channel_id AS yaxes, author_id AS xaxes", "channel_id, author_id"
	case MetricType{Category: "reaction", Metric: "user", MultiAxes: true}:
		selectExpr, groupField = "reaction AS yaxes, author_id AS xaxes", "reaction, author_id"
	case MetricType{Category: "reaction", Metric: "channel", MultiAxes: true}:
		selectExpr, groupField = "reaction AS yaxes, channel_id AS xaxes", "reaction, channel_id"
	case MetricType{Category: "interaction", Metric: "user", MultiAxes: true}:
		selectExpr, groupField = "author_id AS yaxes, interaction_author_id AS xaxes", "author_id, interaction_author_id"

	// The flow groupings: three columns rather than two, in the order the
	// stages flow. Each stage has to be something the one before it divides
	// into, which is why these are chains of columns of a single row — one
	// message was sent at an hour, in a channel, by a person, and that is a
	// path rather than a pair.
	case MetricType{Category: flowCategory, Metric: "hour_channel_user", MultiAxes: true}:
		selectExpr, groupField = "strftime('%H', date) AS yaxes, channel_id AS xaxes, author_id AS zaxes",
			"strftime('%H', date), channel_id, author_id"
	case MetricType{Category: flowCategory, Metric: "reaction_user_channel", MultiAxes: true}:
		selectExpr, groupField = "reaction AS yaxes, author_id AS xaxes, channel_id AS zaxes",
			"reaction, author_id, channel_id"
	case MetricType{Category: flowCategory, Metric: "bot_user_channel", MultiAxes: true}:
		selectExpr, groupField = "author_id AS yaxes, interaction_author_id AS xaxes, channel_id AS zaxes",
			"author_id, interaction_author_id, channel_id"
	case MetricType{Category: flowCategory, Metric: "channel_user_mood", MultiAxes: true}:
		selectExpr, groupField = "m.channel_id AS yaxes, m.author_id AS xaxes, mm.label AS zaxes",
			"m.channel_id, m.author_id, mm.label"
	case MetricType{Category: flowCategory, Metric: "hour_channel_mood", MultiAxes: true}:
		selectExpr, groupField = "strftime('%H', m.date) AS yaxes, m.channel_id AS xaxes, mm.label AS zaxes",
			"strftime('%H', m.date), m.channel_id, mm.label"
	default:
		selectExpr, groupField = "author_id", "author_id" // fallback
	}

	orderByField := "value DESC"
	switch c.GroupBy.Metric {
	case "date", "month", "hour":
		// A time axis has to run in time order; sorting it by value would draw a
		// line chart that descends by construction.
		orderByField = fmt.Sprintf("%s ASC", groupField)
	}

	switch c.Metric.Category {
	case "mood":
		query = fmt.Sprintf(MoodQuery, selectExpr, aggExpr)
	case "reaction":
		query = fmt.Sprintf(ReactionQuery, selectExpr, aggExpr)
	case "interaction":
		query = fmt.Sprintf(MessageQuery, "bot_messages", selectExpr, aggExpr)
	case "message":
		fallthrough
	default:
		query = fmt.Sprintf(MessageQuery, "messages", selectExpr, aggExpr)
	}

	// Which column the user filter means, and which table alias to qualify it
	// with. On bot_messages the person who did something is
	// interaction_author_id; author_id is the bot that answered, so filtering
	// that against a list of people matched nothing and the chart came back
	// empty whenever a user was selected.
	alias, userColumn := "", "author_id"
	switch c.Metric.Category {
	case "interaction":
		userColumn = "interaction_author_id"
	case "mood":
		// The mood query joins message_moods, so the message columns need
		// their alias.
		alias = "m"
	}
	filters := c.scope().Predicates(alias, userColumn)
	if c.Metric.Category == "interaction" {
		filters = append(filters, "interaction_author_id IS NOT NULL")
	}

	whereClause := ""
	if len(filters) > 0 {
		whereClause = "AND " + strings.Join(filters, " AND ")
	}

	query += fmt.Sprintf(QueryCont, whereClause, groupField, orderByField)
	return
}
