package wrapped

import (
	"database/sql"
	"fmt"
)

// The small, undignified facts.
//
// A year told only in totals and superlatives reads like a quarterly report.
// What people actually send each other afterwards is the line about the
// forty-one messages in a row nobody answered, so these are gathered with the
// same care as the headline numbers and given two cards of their own.

const (
	// laughter is what laughing looks like in writing here. Word boundaries on
	// the short ones, because "lol" is inside "lolling" and "lmao" is not
	// inside anything.
	laughter = `(\blol+\b|\blmf?ao+\b|\brofl\b|hahah*|💀|😂|🤣)`

	// shouting is how long a message has to be before all caps is a choice
	// rather than an acronym. "OK" and "IMO" are not shouting.
	shouting = 8

	// minMonologue is how many messages in a row stop being a conversation and
	// start being a bit. Three is somebody finishing a thought.
	minMonologue = 10
)

// gatherOddities fills in everything the two light cards need.
func (f *facts) gatherOddities(view string, args func(...any) []any) error {
	// Six facts from one scan. They are all per-author counts over the same
	// rows, and asking six times would be six passes over the year for answers
	// that are one GROUP BY apart.
	// Where each column of that scan ends up, and what it is ranked by.
	columns := []struct {
		into *count
		of   func(stat) float64
	}{
		{&f.Shouter, func(s stat) float64 { return s.shouted }},
		{&f.Laugher, func(s stat) float64 { return s.laughed }},
		{&f.Asker, func(s stat) float64 { return s.asked }},
		{&f.Editor, func(s stat) float64 { return s.edited }},
		{&f.Longest, func(s stat) float64 { return s.longest }},
		{&f.Rewritten, func(s stat) float64 { return s.versions }},
	}

	var stats []stat
	if err := query(view+fmt.Sprintf(`
		SELECT author_id,
		       COUNT(*) FILTER (WHERE length(content) >= %d
		                          AND content = upper(content)
		                          AND content <> lower(content)),
		       COUNT(*) FILTER (WHERE regexp_matches(lower(content), '%s')),
		       COUNT(*) FILTER (WHERE trim(content) LIKE '%%?'),
		       COUNT(*) FILTER (WHERE version > 1),
		       MAX(length(content)),
		       MAX(version)
		FROM y GROUP BY 1`, shouting, laughter), args(),
		func(r *sql.Rows) error {
			var s stat
			if err := r.Scan(&s.author, &s.shouted, &s.laughed, &s.asked,
				&s.edited, &s.longest, &s.versions); err != nil {
				return err
			}
			stats = append(stats, s)
			return nil
		}); err != nil {
		return err
	}
	for _, c := range columns {
		*c.into = leader(stats, c.of)
	}

	if err := f.gatherMonologue("", args); err != nil {
		return err
	}
	return f.gatherSelfReactions()
}

// stat is one person's row of the combined scan.
type stat struct {
	author                          string
	shouted, laughed, asked, edited float64
	longest, versions               float64
}

// leader is whoever scores highest on one of the columns, or nothing when
// nobody scored at all.
func leader(stats []stat, of func(stat) float64) count {
	var best count
	for _, s := range stats {
		if v := of(s); v > best.Value {
			best = count{Key: s.author, Value: v}
		}
	}
	return best
}

// gatherMonologue finds the longest run of messages by one person in one
// channel with nobody else saying anything in between.
//
// Gaps and islands again, but on position rather than on date: number the
// channel's messages, number each person's messages within that channel, and
// subtract. A run by one person keeps the difference constant, and anybody
// else speaking shifts it.
// Over everybody's messages rather than the subject's, because a run is only a
// run if nobody else was talking: see Options.openView. Narrowed to one person
// first, the answer is every message they ever sent to their favourite channel.
func (f *facts) gatherMonologue(_ string, args func(...any) []any) error {
	scope, _ := f.scope("author_id")
	return query(f.openView()+fmt.Sprintf(`
		SELECT author_id, channel_id, MAX(run) FROM (
			SELECT author_id, channel_id, COUNT(*) AS run FROM (
				SELECT author_id, channel_id,
				       row_number() OVER (PARTITION BY channel_id ORDER BY local)
				     - row_number() OVER (PARTITION BY channel_id, author_id ORDER BY local) AS grp
				FROM y
			) GROUP BY author_id, channel_id, grp
		) WHERE TRUE%s GROUP BY 1, 2 ORDER BY 3 DESC, 1, 2 LIMIT 1`, scope),
		args(), func(r *sql.Rows) error {
			return r.Scan(&f.Monologue.Key, &f.MonologueRoom, &f.Monologue.Value)
		})
}

// gatherSelfReactions counts reacting to your own message, which is its own
// kind of confidence.
func (f *facts) gatherSelfReactions() error {
	scope, scopeArgs := f.scope("m.author_id")
	return query(fmt.Sprintf(`
		SELECT m.author_id, COUNT(*) FROM reactions r
		JOIN latest_messages m ON m.id = r.id
		WHERE r.guild_id = ? AND r.date >= CAST(? AS TIMESTAMP)
		  AND r.date < CAST(? AS TIMESTAMP)
		  AND r.author_id = m.author_id%s
		GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT 1`, scope),
		f.args(scopeArgs...), func(r *sql.Rows) error {
			return r.Scan(&f.SelfReactor.Key, &f.SelfReactor.Value)
		})
}
