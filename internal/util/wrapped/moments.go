package wrapped

import (
	"database/sql"
	"fmt"
)

// The things that happened once.
//
// oddities.go counts who did what most often, which is a statistic with a name
// attached. These are single events with a time and a place: the room that went
// quiet for three months, the reply that arrived the following spring, the two
// people who typed the same sentence eleven seconds apart. A tally is something
// you read; a moment is something somebody remembers happening, and those are
// the cards that get sent back to the channel they came from.

const (
	// minSilenceRoom is how much traffic a room needs in the year before its
	// quiet spell is worth reporting. Without it the longest silence is always
	// some abandoned #rules channel with two messages ten months apart, which
	// is not a room falling silent — it is a room nobody was ever in.
	minSilenceRoom = 200

	// minSilence is how long nothing has to happen before it counts. A day is
	// an ordinary night's sleep on a quiet server.
	minSilence = 48 * 60

	// jinxWindow is how close together two people have to say the same thing
	// for it to be a coincidence rather than agreement, in seconds.
	jinxWindow = 60

	// jinxMinLength keeps the jinxes to ones that are actually surprising. Two
	// people saying "lol" within the minute is not telepathy, it is a server;
	// two people independently typing eight or more identical characters is
	// worth a line on a card.
	jinxMinLength = 8

	// jinxExampleMax bounds the one that gets quoted. Ranked by length, the
	// winner over a real year was a hundred and seventy characters of
	// "fafafafafa", which is not two minds meeting — it is one person holding a
	// key down in two places.
	jinxExampleMax = 60

	// A catchphrase has to be short enough to be a catchphrase and long enough
	// to be a phrase. The upper bound is what fits across a card in one line.
	//
	// Both bounds are generous, and a space is required on top of them, because
	// without that the answer is "yes" — true, said seven hundred times, and a
	// card that may as well be blank. Two words is the difference between a
	// word the server uses and a thing the server says.
	catchphraseMinLength = 6
	catchphraseMaxLength = 60

	// minCatchphrase is how many times something has to be said before it is a
	// running joke rather than a repeated typo.
	minCatchphrase = 5

	// minNecromancy is how stale a message has to be before answering it is
	// funny rather than just slow, in minutes. A day late is a normal reply on
	// a server where people sleep.
	minNecromancy = 7 * 24 * 60
)

// gatherMoments fills in the one-off facts.
func (f *facts) gatherMoments(view string, args func(...any) []any) error {
	for _, step := range []func(string, func(...any) []any) error{
		f.gatherSilence,
		f.gatherNecromancy,
		f.gatherCatchphrase,
		f.gatherJinx,
		f.gatherBusiestMinute,
		f.gatherPileOn,
	} {
		if err := step(view, args); err != nil {
			return err
		}
	}
	return nil
}

// gatherSilence finds the longest a busy room went without anybody saying
// anything, and what the last thing said was.
//
// Over everybody's messages, with the subject picked out afterwards: a silence
// is only a silence if nobody else was talking either, so narrowing the rows to
// one person first would measure the gaps between their own visits. See
// Options.openView.
//
// The content filters sit outside the window rather than inside it, so the gap
// is still measured across every message. The cost is that when the last thing
// said was a picture, the card reports the next-longest silence instead — which
// is the honest answer for a card whose whole point is the words.
func (f *facts) gatherSilence(_ string, args func(...any) []any) error {
	scope, _ := f.scope("author_id")
	return query(f.openView()+fmt.Sprintf(`,
		busy AS (
			SELECT channel_id FROM y GROUP BY 1 HAVING COUNT(*) >= %d
		)
		SELECT channel_id, author_id, content, gap FROM (
			SELECT channel_id, author_id, content, id,
			       date_diff('minute', local,
			           lead(local) OVER (PARTITION BY channel_id ORDER BY local)) AS gap
			FROM y WHERE channel_id IN (SELECT channel_id FROM busy)
		) q
		WHERE gap >= %d AND length(content) BETWEEN %d AND %d%s
		  AND%s
		ORDER BY gap DESC, q.id LIMIT 1`,
		minSilenceRoom, minSilence, quoteMinLength, quoteMaxLength, scope,
		quotable("content", "q.id")),
		args(), func(rows *sql.Rows) error {
			q := &f.Silence
			return rows.Scan(&f.SilenceRoom, &q.AuthorID, &q.Content, &q.Count)
		})
}

// gatherNecromancy finds whoever answered the oldest message.
//
// reply_message_id has been in the schema since the first migration and nothing
// has ever read it. The message being replied to is looked up across the whole
// table rather than inside the year, because a reply to something from three
// years ago is the best possible version of this fact.
func (f *facts) gatherNecromancy(view string, args func(...any) []any) error {
	return query(view+fmt.Sprintf(`
		SELECT y.author_id, date_diff('minute', p.date, y.date)
		FROM y JOIN latest_messages p
		  ON p.id = y.reply_message_id AND p.guild_id = ?
		WHERE y.reply_message_id IS NOT NULL AND y.reply_message_id <> ''
		  AND p.date < y.date
		  AND date_diff('minute', p.date, y.date) >= %d
		ORDER BY 2 DESC, y.id LIMIT 1`, minNecromancy),
		args(f.GuildID), func(rows *sql.Rows) error {
			return rows.Scan(&f.Necromancer.Key, &f.Necromancer.Value)
		})
}

// gatherCatchphrase finds the thing said most often, word for word.
//
// Case and surrounding space are ignored, because "What" and "what " are the
// same joke. The second number is how many different people said it, which is
// what separates a running joke from one person with a habit.
func (f *facts) gatherCatchphrase(view string, args func(...any) []any) error {
	var err error
	f.Catchphrase, err = first(counts(view+fmt.Sprintf(`
		SELECT lower(trim(content)), COUNT(*), COUNT(DISTINCT author_id)
		FROM y
		WHERE length(trim(content)) BETWEEN %d AND %d
		  AND content NOT LIKE '%%http%%' AND content NOT LIKE '%%<@%%'
		  AND content NOT LIKE '%%<:%%'
		  AND trim(content) LIKE '%% %%'
		GROUP BY 1 HAVING COUNT(*) >= %d
		ORDER BY 2 DESC, 1 LIMIT 1`,
		catchphraseMinLength, catchphraseMaxLength, minCatchphrase),
		args(), true))
	return err
}

// gatherJinx counts the times two people said the same thing at the same time.
//
// Both views at once: the first side of the join is the subject's messages and
// the second is everybody's, so a personal Wrapped counts the times the subject
// was one of the two. For the server the scope is empty and the two are the
// same set.
//
// One direction only — the later message is always the b side — so a pair is
// counted once rather than twice, and three people saying it counts as three.
func (f *facts) gatherJinx(_ string, args func(...any) []any) error {
	scope, _ := f.scope("author_id")
	return query(f.openView()+fmt.Sprintf(`,
		s AS (SELECT * FROM y WHERE TRUE%[1]s)
		SELECT total, content FROM (
			SELECT COUNT(*) OVER () AS total, a.content AS content
			FROM s a JOIN y b
			  ON b.channel_id = a.channel_id
			 AND lower(trim(b.content)) = lower(trim(a.content))
			 AND b.author_id <> a.author_id
			 -- Implied by the equality above and the filter below, but stated
			 -- so the build side of the join is the short list rather than
			 -- every message of the year.
			 AND length(trim(b.content)) >= %[3]d
			 AND b.local > a.local
			 AND b.local <= a.local + INTERVAL (%[2]d) SECOND
			WHERE length(trim(a.content)) >= %[3]d
			  AND a.content NOT LIKE '%%http%%' AND a.content NOT LIKE '%%<@%%'
			  AND a.content NOT LIKE '%%<:%%'
		)
		-- Ranked among the ones that could be quoted, but counted over all of
		-- them: the window above runs before this filter, so a year whose only
		-- quotable jinx is short still reports the true total.
		WHERE length(content) <= %[4]d AND trim(content) LIKE '%% %%'
		ORDER BY length(content) DESC, content LIMIT 1`,
		scope, jinxWindow, jinxMinLength, jinxExampleMax),
		args(), func(rows *sql.Rows) error {
			return rows.Scan(&f.Jinx.Value, &f.Jinx.Key)
		})
}

// gatherBusiestMinute finds the single loudest minute of the year.
func (f *facts) gatherBusiestMinute(view string, args func(...any) []any) error {
	var err error
	f.BusiestMinute, err = first(counts(view+`
		SELECT strftime('%Y-%m-%d %H:%M', local), COUNT(*) FROM y
		GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT 1`, args(), false))
	return err
}

// gatherPileOn finds the message that collected the most different reactions.
//
// Different kinds, not the most reactions: the most-reacted message is already
// its own card, and what is interesting here is the message nobody could agree
// on a response to.
func (f *facts) gatherPileOn(_ string, _ func(...any) []any) error {
	scope, scopeArgs := f.scope("m.author_id")
	return query(fmt.Sprintf(`
		SELECT m.author_id, m.content, COUNT(DISTINCT r.reaction)
		FROM reactions r JOIN latest_messages m ON m.id = r.id
		WHERE r.guild_id = ? AND r.date >= CAST(? AS TIMESTAMP)
		  AND r.date < CAST(? AS TIMESTAMP)%s
		  AND length(m.content) BETWEEN %d AND %d
		  AND%s
		GROUP BY r.id, m.author_id, m.content
		HAVING COUNT(DISTINCT r.reaction) > 1
		ORDER BY 3 DESC, COUNT(*) DESC, r.id LIMIT 1`,
		scope, quoteMinLength, quoteMaxLength, quotable("m.content", "m.id")),
		f.args(scopeArgs...), func(rows *sql.Rows) error {
			q := &f.PileOn
			return rows.Scan(&q.AuthorID, &q.Content, &q.Count)
		})
}
