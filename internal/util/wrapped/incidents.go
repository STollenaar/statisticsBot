package wrapped

import (
	"database/sql"
	"fmt"
)

// The things that went wrong.
//
// moments.go collects the odd one-offs and oddities.go the tallies. These are
// the third kind: the afternoon a quiet room took 847 messages, the fourteen
// minutes two people spent going at each other with nobody else getting a word
// in, the message that was rewritten eight times until it said something else
// entirely. A server remembers its incidents by date, and none of them show up
// in a ranking of who posted most.

const (
	// An incident is measured against the room's own ordinary day, so the room
	// needs enough ordinary days to have one. Under this it is not a room that
	// went off, it is a room that was used twice.
	minIncidentDays = 20

	// And the spike itself has to be real volume. A quiet channel going from
	// one message to fifteen is a hundredfold and is nothing.
	minIncidentMessages = 50

	// minIncidentTypical is how settled the ordinary day has to be before a
	// multiple of it means anything. Against a median of one, every number is
	// its own multiple: a personal Wrapped read "274 messages, 274× an
	// ordinary day", which is arithmetic rather than a finding.
	minIncidentTypical = 3

	// minIncidentMultiple is how far past ordinary a day has to be before it
	// was an incident rather than a busy afternoon.
	minIncidentMultiple = 3

	// argumentGap is how long a pause is allowed inside one exchange, in
	// minutes. Past this the two of them went away and came back, which is a
	// second argument rather than a longer one. Fifteen rather than five: at
	// five the longest exchange of a real year came out at thirteen messages,
	// which is not an argument, it is two people agreeing quickly.
	argumentGap = 15

	// minArgument is how many messages back and forth stop being a
	// conversation and start being a card. Six is two people agreeing about
	// something.
	minArgument = 12

	// minCoverUp is how many versions a message needs before the rewriting is
	// the story. Two is a typo.
	minCoverUp = 4

	// minRewrite is the fewest characters that have to differ between the
	// first version and the last, whatever the message's length.
	minRewrite = 12
)

// incident is the day a room went off.
type incident struct {
	Channel  string
	Day      string
	Messages float64
	// Typical is the room's median day, which is what Messages is absurd
	// compared to.
	Typical float64
	// Opener is the first thing said in that room that day.
	Opener quote
}

// Multiple is how far past an ordinary day the incident went.
func (i incident) Multiple() float64 {
	if i.Typical <= 0 {
		return 0
	}
	return i.Messages / i.Typical
}

// argument is the longest two people went back and forth uninterrupted.
type argument struct {
	Channel  string
	A, B     string
	Messages float64
	Minutes  float64
}

// coverUp is the most rewritten message, as it started and as it ended.
type coverUp struct {
	AuthorID string
	First    string
	Last     string
	Versions float64
}

// gatherIncidents fills in the three incident cards.
func (f *facts) gatherIncidents(view string, args func(...any) []any) error {
	for _, step := range []func(string, func(...any) []any) error{
		f.gatherIncident,
		f.gatherArgument,
		f.gatherCoverUp,
	} {
		if err := step(view, args); err != nil {
			return err
		}
	}
	return nil
}

// gatherIncident finds the day one room did many times its usual traffic.
//
// Measured against the room's own median day rather than against the server's,
// because the interesting event is a quiet room filling up, and against a
// server-wide average the answer is always whichever channel is busiest anyway.
// The median rather than the mean, so that one previous incident in the same
// room does not raise the bar against the next one.
func (f *facts) gatherIncident(view string, args func(...any) []any) error {
	if err := query(view+fmt.Sprintf(`,
		d AS (
			SELECT channel_id, CAST(local AS DATE) AS day, COUNT(*) AS n
			FROM y GROUP BY 1, 2
		),
		base AS (
			SELECT channel_id, median(n) AS typical, COUNT(*) AS days
			FROM d GROUP BY 1
		)
		SELECT d.channel_id, strftime('%%Y-%%m-%%d', d.day), d.n, base.typical
		FROM d JOIN base ON base.channel_id = d.channel_id
		WHERE base.days >= %d AND base.typical >= %d AND d.n >= %d
		  AND d.n >= base.typical * %d
		ORDER BY d.n / base.typical DESC, d.channel_id, d.day LIMIT 1`,
		minIncidentDays, minIncidentTypical, minIncidentMessages,
		minIncidentMultiple),
		args(), func(rows *sql.Rows) error {
			i := &f.Incident
			return rows.Scan(&i.Channel, &i.Day, &i.Messages, &i.Typical)
		}); err != nil {
		return err
	}
	if f.Incident.Channel == "" {
		return nil
	}

	// How it started: the first thing said in that room that day. Not
	// necessarily the cause, but it is what somebody scrolling back would find
	// at the top, which is the same thing for the purposes of a card.
	return query(view+fmt.Sprintf(`
		SELECT author_id, content FROM y
		WHERE channel_id = ? AND strftime('%%Y-%%m-%%d', local) = ?
		  AND length(content) BETWEEN %d AND %d
		  AND%s
		ORDER BY local, id LIMIT 1`,
		quoteMinLength, quoteMaxLength, quotable("content", "y.id")),
		args(f.Incident.Channel, f.Incident.Day), func(rows *sql.Rows) error {
			q := &f.Incident.Opener
			return rows.Scan(&q.AuthorID, &q.Content)
		})
}

// gatherArgument finds the longest stretch of two people and nobody else.
//
// Islands again, but on which pair of people is speaking rather than on dates
// or positions. Each message is labelled with the unordered pair of its author
// and the last person to say anything different, and a run where that label
// never changes is two people going at each other.
//
// The "last different speaker" is carried forward rather than read off the
// previous row, which matters more than it sounds: read off the previous row,
// any double-text labels itself with nobody and cuts the run in half. People
// double-text constantly, and the first version of this query topped out at
// thirteen messages across a whole year for exactly that reason.
//
// Carrying it forward has its own failure — one person talking to themselves
// for an hour keeps the label of whoever last spoke, and a monologue is not an
// argument. The HAVING clause is the guard: both people have to be there, and
// neither may be under a third of the exchange.
//
// Over everybody's messages: an argument is defined by nobody else joining in,
// so narrowing to one person first would make every conversation they ever had
// look like one. See Options.openView.
func (f *facts) gatherArgument(_ string, args func(...any) []any) error {
	// Not Options.scope: the subject can be either side of an argument, and
	// the two columns are derived rather than stored.
	scope, scopeArgs := "", []any{}
	if f.Personal() {
		scope = " AND (a = ? OR b = ?)"
		scopeArgs = []any{f.UserID, f.UserID}
	}
	return query(f.openView()+fmt.Sprintf(`,
		m AS (
			SELECT channel_id, local, author_id,
			       lag(author_id) OVER (PARTITION BY channel_id ORDER BY local) AS prev,
			       date_diff('minute',
			           lag(local) OVER (PARTITION BY channel_id ORDER BY local),
			           local) AS since
			FROM y
		),
		o AS (
			SELECT channel_id, local, author_id, since,
			       last_value(CASE WHEN prev <> author_id THEN prev END IGNORE NULLS)
			           OVER (PARTITION BY channel_id ORDER BY local
			                 ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW) AS other
			FROM m
		),
		p AS (
			SELECT channel_id, local, author_id,
			       CASE WHEN other IS NOT NULL AND since <= %d
			            THEN least(author_id, other) END AS a,
			       CASE WHEN other IS NOT NULL AND since <= %d
			            THEN greatest(author_id, other) END AS b
			FROM o
		),
		-- The lag and the running sum need a CTE each: DuckDB will not let one
		-- window call sit inside another's arguments.
		q AS (
			SELECT channel_id, local, author_id, a, b,
			       lag(a) OVER (PARTITION BY channel_id ORDER BY local) AS pa,
			       lag(b) OVER (PARTITION BY channel_id ORDER BY local) AS pb
			FROM p
		),
		g AS (
			SELECT channel_id, local, author_id, a, b,
			       SUM(CASE WHEN a IS DISTINCT FROM pa OR b IS DISTINCT FROM pb
			                THEN 1 ELSE 0 END)
			           OVER (PARTITION BY channel_id ORDER BY local
			                 ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW) AS grp
			FROM q
		)
		SELECT channel_id, a, b, COUNT(*) + 1,
		       date_diff('minute', MIN(local), MAX(local))
		FROM g WHERE a IS NOT NULL%s
		GROUP BY channel_id, a, b, grp
		HAVING COUNT(*) + 1 >= %d
		   AND COUNT(*) FILTER (WHERE author_id = a) * 3 >= COUNT(*)
		   AND COUNT(*) FILTER (WHERE author_id = b) * 3 >= COUNT(*)
		ORDER BY 4 DESC, 1, 2, 3 LIMIT 1`,
		argumentGap, argumentGap, scope, minArgument),
		args(scopeArgs...), func(rows *sql.Rows) error {
			a := &f.Argument
			return rows.Scan(&a.Channel, &a.A, &a.B, &a.Messages, &a.Minutes)
		})
}

// gatherCoverUp finds the message that was rewritten the most, and what it said
// before and after.
//
// The only query in the Wrapped that reads messages rather than
// latest_messages: every edit is kept as its own row, so version 1 is still
// there, and nothing has ever looked at it.
//
// The edit has to have changed the message rather than corrected it. Without
// the distance test the winner on a real year was "disaapear" becoming
// "disappear", which is three versions of somebody noticing a typo and is not
// a cover-up. A third of the message has to be different before the rewrite is
// the story.
func (f *facts) gatherCoverUp(_ string, _ func(...any) []any) error {
	scope, scopeArgs := f.scope("m1.author_id")
	return query(fmt.Sprintf(`
		SELECT m1.author_id, m1.content, mn.content, mn.version
		FROM messages m1
		JOIN latest_messages mn ON mn.id = m1.id
		WHERE m1.version = 1 AND m1.guild_id = ?
		  AND m1.date >= CAST(? AS TIMESTAMP) AND m1.date < CAST(? AS TIMESTAMP)%s
		  AND mn.version >= %d
		  AND levenshtein(lower(trim(m1.content)), lower(trim(mn.content)))
		      >= greatest(%d, length(trim(m1.content)) / 3)
		  AND length(m1.content) BETWEEN %d AND %d
		  AND length(mn.content) BETWEEN %d AND %d
		  AND%s
		  AND%s
		-- Ties on the version count are common and the id breaks them, so the
		-- card does not change between two runs over the same year. Among
		-- equally rewritten messages the one that changed most is the better
		-- story, which is what the distance ranks.
		ORDER BY mn.version DESC,
		         levenshtein(lower(trim(m1.content)), lower(trim(mn.content))) DESC,
		         m1.id
		LIMIT 1`,
		scope, minCoverUp, minRewrite,
		quoteMinLength, quoteMaxLength, quoteMinLength, quoteMaxLength,
		quotable("m1.content", "m1.id"), quotable("mn.content", "mn.id")),
		f.args(scopeArgs...), func(rows *sql.Rows) error {
			c := &f.CoverUp
			return rows.Scan(&c.AuthorID, &c.First, &c.Last, &c.Versions)
		})
}
