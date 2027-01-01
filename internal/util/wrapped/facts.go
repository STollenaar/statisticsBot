package wrapped

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/stollenaar/statisticsbot/internal/database"
)

// Options says whose year to gather, and when that year was.
type Options struct {
	GuildID string
	// UserID empty means the server's Wrapped rather than one person's.
	UserID string
	Year   int
	// Name is what the footer calls the subject: the guild's name for a
	// server Wrapped, and left to the resolver for one person's.
	Name string
	// Offset is how far local time runs from the stored timestamps, in hours.
	//
	// Every timestamp in the database is naive UTC, and half of what makes a
	// Wrapped readable is the hour of the day — a server whose evening peak
	// falls at 20:00 reads as one that never sleeps if the clock is left in
	// UTC. The deployment sets it, as WRAPPED_UTC_OFFSET.
	Offset int
}

// Personal reports whether this is one person's Wrapped.
func (o Options) Personal() bool { return o.UserID != "" }

func (o Options) start() time.Time {
	return time.Date(o.Year, time.January, 1, 0, 0, 0, 0, time.UTC)
}

func (o Options) end() time.Time { return o.start().AddDate(1, 0, 0) }

// local is the SQL for a message's timestamp in the server's own time.
func (o Options) local(column string) string {
	// Parenthesised, because a negative offset is a perfectly ordinary thing
	// to configure and DuckDB will not parse INTERVAL -5 HOUR without them.
	return fmt.Sprintf("(%s + INTERVAL (%d) HOUR)", column, o.Offset)
}

// scope is the predicate that narrows a query to the subject, and the
// parameters it needs after the guild and the two dates.
//
// A personal Wrapped is the server's queries with one more condition on nearly
// all of them, which is why the two editions share this file rather than having
// one each.
func (o Options) scope(column string) (string, []any) {
	if !o.Personal() {
		return "", nil
	}
	return fmt.Sprintf(" AND %s = ?", column), []any{o.UserID}
}

// stamp is how a moment is handed to the driver.
//
// As text with an explicit CAST on the other side, not as a time.Time: the
// driver refuses one with "unsupported data type: unknown type", which reads
// like a problem with the query and is not. The column is a naive TIMESTAMP,
// so the bound value has to be naive too, which this format is.
func stamp(at time.Time) string { return at.Format("2006-01-02 15:04:05") }

// args are the parameters every query here starts with.
func (o Options) args(extra ...any) []any {
	return append([]any{o.GuildID, stamp(o.start()), stamp(o.end())}, extra...)
}

// count is one labelled number, which is the shape most of these queries come
// back in: a person and how many, an emoji and how often, an hour and how busy.
type count struct {
	Key   string
	Value float64
	// Extra carries a second number where the card needs one, such as how many
	// messages the person who writes the longest ones actually wrote.
	Extra float64
}

// facts is everything the cards are built from.
//
// Gathered in one go and then turned into cards, rather than each card running
// its own queries, so that the whole Wrapped is one pass over the year and a
// card can say something that needs two of these without asking twice.
type facts struct {
	Options

	Messages int
	People   int
	Channels int
	Days     int

	ByMonth     []count
	ByHour      []count
	Posters     []count
	TopChannels []count
	Words       []count
	Moods       []count
	// MoodTotal is every non-neutral message, not just the six in Moods, so
	// that a share on the card is a share of the year's feeling rather than of
	// the shortlist the card happens to show.
	MoodTotal float64
	Emoji     []count

	// Rank is the subject's place among the server's posters and RankOf how
	// many posted at all. Only set for one person's Wrapped: the point of a
	// personal headline count is where it stands, not what it is.
	Rank   int
	RankOf int

	BusiestDay    count
	BusiestDayTop string
	Streak        count
	Starter       count
	LastWord      count
	Essayist      count
	Reactor       count
	Magnet        count
	NightOwl      count
	MoodiestMonth count

	// Breakout and Ghost are the channels that gained and lost the most
	// against last year; Extra on each is what it did last year. EmojiRiser is
	// the same comparison on reactions, where Extra is the gain itself.
	Breakout   count
	Ghost      count
	EmojiRiser count

	TopMessage quote

	// The embedding half, gathered in semantic.go. Twins and Rooms are the
	// closest pair of people and of channels, Loner and OddRoom the ones least
	// like anything else, Counterparts the ranking of everybody against one
	// person, and Topics what the year kept coming back to.
	Twins        pairing
	Loner        count
	Rooms        pairing
	OddRoom      count
	Counterparts []count
	Topics       []topic

	// The light half, gathered in oddities.go. Monologue is the longest run of
	// messages one person sent into a room without anybody answering, and
	// MonologueRoom is where; Rewritten and Longest are the single most edited
	// and the single longest message, where Value is versions and characters
	// rather than a count of anything.
	Monologue     count
	MonologueRoom string
	Shouter       count
	Laugher       count
	Asker         count
	Editor        count
	Rewritten     count
	Longest       count
	SelfReactor   count

	// The singular moments, gathered in moments.go. These are the one-off
	// things that happened rather than tallies of who did what most often: a
	// count of who laughed most is a statistic, and the room that went quiet
	// for three months after somebody said one specific thing is a story.
	//
	// Silence is the last thing said before the year's longest quiet spell,
	// where Count is how many minutes of nothing followed and SilenceRoom is
	// where. Necromancer is whoever answered the oldest message, Value in
	// minutes. Catchphrase is the most repeated message, Value times said and
	// Extra how many different people said it. Jinx is how often two people
	// said the same thing within a minute of each other, with Key an example.
	// BusiestMinute is the single loudest minute of the year. PileOn is the
	// message that collected the most different reactions, Count being how
	// many kinds.
	Silence       quote
	SilenceRoom   string
	Necromancer   count
	Catchphrase   count
	Jinx          count
	BusiestMinute count
	PileOn        quote

	// The incidents, gathered in incidents.go: the day a room went off, the
	// longest two people went at each other, and the message that was
	// rewritten until it said something else.
	Incident incident
	Argument argument
	CoverUp  coverUp
}

// quote is a message the Wrapped shows the words of.
type quote struct {
	AuthorID string
	Content  string
	Emoji    string
	Count    float64
}

// query runs one query and hands each row to scan.
func query(sqlText string, args []any, scan func(*sql.Rows) error) error {
	rows, err := database.QueryDuckDB(sqlText, args)
	if err != nil {
		return fmt.Errorf("running a wrapped query: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return fmt.Errorf("reading a wrapped row: %w", err)
		}
	}
	return rows.Err()
}

// counts runs a query whose rows are a key and a number, and optionally a
// second number.
func counts(sqlText string, args []any, extra bool) ([]count, error) {
	var out []count
	err := query(sqlText, args, func(rows *sql.Rows) error {
		var c count
		var key sql.NullString
		if extra {
			if err := rows.Scan(&key, &c.Value, &c.Extra); err != nil {
				return err
			}
		} else if err := rows.Scan(&key, &c.Value); err != nil {
			return err
		}
		c.Key = key.String
		out = append(out, c)
		return nil
	})
	return out, err
}

// first is the top row, or a zero count when the query found nothing. Every
// superlative needs this, because a quiet year is a legitimate year and a card
// that says nothing is better than a crash.
func first(rows []count, err error) (count, error) {
	if err != nil || len(rows) == 0 {
		return count{}, err
	}
	return rows[0], nil
}

// messageView is the set of messages a Wrapped is about, as a CTE the rest of
// the queries select from.
//
// Written once because every query below needs the same four conditions, and
// because getting one of them wrong in one query is the kind of mistake that
// produces a plausible wrong number rather than an error.
func (o Options) messageView() (string, []any) {
	scope, scopeArgs := o.scope("author_id")
	return fmt.Sprintf(`
	WITH y AS (
		SELECT *, %s AS local
		FROM latest_messages
		WHERE guild_id = ? AND date >= CAST(? AS TIMESTAMP) AND date < CAST(? AS TIMESTAMP)%s
	)`, o.local("date"), scope), scopeArgs
}

// openView is messageView with the subject filter left off.
//
// Some facts are about what one person did in a room full of other people:
// who opened a conversation, who was still talking at the end of the night,
// how long somebody went on without anybody answering. All three are defined
// by the messages around them, so narrowing the rows to one person first does
// not narrow the answer — it changes the question. Scoped, "conversations
// opened" counts every hour the subject went quiet and came back, and the
// longest monologue becomes every message they ever sent to a channel.
//
// The subject filter moves to the outside of the window function instead,
// which is why these queries take the scope predicate separately. For the
// server's own Wrapped the predicate is empty and this is the same query.
func (o Options) openView() string {
	return fmt.Sprintf(`
	WITH y AS (
		SELECT *, %s AS local
		FROM latest_messages
		WHERE guild_id = ? AND date >= CAST(? AS TIMESTAMP) AND date < CAST(? AS TIMESTAMP)
	)`, o.local("date"))
}

// gather runs every query a Wrapped needs.
func gather(o Options) (*facts, error) {
	f := &facts{Options: o}
	view, scopeArgs := o.messageView()
	args := func(extra ...any) []any {
		return append(o.args(scopeArgs...), extra...)
	}

	// The headline numbers, and how many days of the year had anything on them
	// at all.
	if err := query(view+`
		SELECT COUNT(*), COUNT(DISTINCT author_id), COUNT(DISTINCT channel_id),
		       COUNT(DISTINCT CAST(local AS DATE))
		FROM y`, args(), func(rows *sql.Rows) error {
		return rows.Scan(&f.Messages, &f.People, &f.Channels, &f.Days)
	}); err != nil {
		return nil, err
	}
	if f.Messages == 0 {
		return f, nil
	}

	var err error
	if f.ByMonth, err = counts(view+`
		SELECT strftime('%m', local), COUNT(*) FROM y GROUP BY 1 ORDER BY 1`,
		args(), false); err != nil {
		return nil, err
	}
	if f.ByHour, err = counts(view+`
		SELECT strftime('%H', local), COUNT(*) FROM y GROUP BY 1 ORDER BY 1`,
		args(), false); err != nil {
		return nil, err
	}
	if f.Posters, err = counts(view+`
		SELECT author_id, COUNT(*) FROM y GROUP BY 1 ORDER BY 2 DESC LIMIT 5`,
		args(), false); err != nil {
		return nil, err
	}
	if f.TopChannels, err = counts(view+`
		SELECT channel_id, COUNT(*) FROM y GROUP BY 1 ORDER BY 2 DESC LIMIT 5`,
		args(), false); err != nil {
		return nil, err
	}
	if f.BusiestDay, err = first(counts(view+`
		SELECT strftime('%Y-%m-%d', local), COUNT(*) FROM y
		GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT 1`, args(), false)); err != nil {
		return nil, err
	}
	if f.BusiestDay.Key != "" {
		if err := query(view+`
			SELECT channel_id FROM y WHERE strftime('%Y-%m-%d', local) = ?
			GROUP BY 1 ORDER BY COUNT(*) DESC, 1 LIMIT 1`,
			args(f.BusiestDay.Key), func(rows *sql.Rows) error {
				return rows.Scan(&f.BusiestDayTop)
			}); err != nil {
			return nil, err
		}
	}

	// The longest run of days in a row with at least one message.
	//
	// Gaps and islands: number the distinct days each person posted on, and
	// subtract that number from the day. A run of consecutive days all give the
	// same answer, so grouping by it counts the run. The distinct days have to
	// be found before the numbering — numbering the messages instead counts a
	// busy day many times and turns a 263-day streak into an 11-day one.
	if f.Streak, err = first(counts(view+`
		SELECT author_id, MAX(run) FROM (
			SELECT author_id, COUNT(*) AS run FROM (
				SELECT author_id, d,
				       d - CAST(row_number() OVER (PARTITION BY author_id ORDER BY d) AS INTEGER) AS grp
				FROM (SELECT DISTINCT author_id, CAST(local AS DATE) AS d FROM y)
			) GROUP BY author_id, grp
		) GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT 1`, args(), false)); err != nil {
		return nil, err
	}

	for _, step := range []func(string, func(...any) []any) error{
		f.gatherAwards,
		f.gatherMood,
		f.gatherWords,
		f.gatherEmoji,
		f.gatherChannels,
		f.gatherQuote,
		f.gatherRank,
		f.gatherSemantic,
		f.gatherOddities,
		f.gatherMoments,
		f.gatherIncidents,
	} {
		if err := step(view, args); err != nil {
			return nil, err
		}
	}
	return f, nil
}

// conversationGap is how long a channel has to be quiet before the next message
// counts as starting something rather than continuing it.
const conversationGap = 60

// minMessages is how many messages someone needs before an average about them
// means anything. Without it the person who wrote four long messages in
// February is the server's essayist.
const minMessages = 100

func (f *facts) gatherAwards(view string, args func(...any) []any) error {
	var err error

	// Who opens a room that has gone quiet. Over everybody's messages, with
	// the subject picked out afterwards: see openView.
	scope, _ := f.scope("author_id")
	if f.Starter, err = first(counts(f.openView()+fmt.Sprintf(`
		SELECT author_id, COUNT(*) FROM (
			SELECT author_id, date_diff('minute',
				lag(local) OVER (PARTITION BY channel_id ORDER BY local), local) AS since
			FROM y
		) WHERE (since IS NULL OR since > %d)%s
		GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT 1`, conversationGap, scope),
		args(), false)); err != nil {
		return err
	}

	// Who is still talking when everyone else has stopped.
	if f.LastWord, err = first(counts(f.openView()+fmt.Sprintf(`
		SELECT author_id, COUNT(*) FROM (
			SELECT author_id, row_number() OVER (
				PARTITION BY CAST(local AS DATE) ORDER BY local DESC) AS rn
			FROM y
		) WHERE rn = 1%s GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT 1`, scope),
		args(), false)); err != nil {
		return err
	}

	if f.Essayist, err = first(counts(view+fmt.Sprintf(`
		SELECT author_id, AVG(length(content)), COUNT(*) FROM y
		WHERE content <> '' GROUP BY 1 HAVING COUNT(*) >= %d
		ORDER BY 2 DESC, 1 LIMIT 1`, minMessages), args(), true)); err != nil {
		return err
	}

	// The dead hours are the server's own, not a fixed 2am: a quiet hour is
	// whichever hour this server is quietest in, so the award means the same
	// thing whatever hours the server keeps.
	//
	// The quiet hours are the server's, not the subject's, which is the other
	// reason this one runs over everybody: a person's own quietest four hours
	// are whenever they sleep, and "posted in their own quiet hours" is not an
	// award, it is a contradiction.
	if f.NightOwl, err = first(counts(f.openView()+fmt.Sprintf(`
		SELECT author_id, COUNT(*) FROM y
		WHERE strftime('%%H', local) IN (
			SELECT strftime('%%H', local) FROM y GROUP BY 1 ORDER BY COUNT(*) ASC LIMIT 4
		)%s GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT 1`, scope), args(), false)); err != nil {
		return err
	}

	// Reactions are their own table and carry no author of the message, so
	// these two do not come from the view.
	given, givenArgs := f.scope("author_id")
	if f.Reactor, err = first(counts(fmt.Sprintf(`
		SELECT author_id, COUNT(*) FROM reactions
		WHERE guild_id = ? AND date >= CAST(? AS TIMESTAMP) AND date < CAST(? AS TIMESTAMP)%s
		GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT 1`, given),
		f.args(givenArgs...), false)); err != nil {
		return err
	}

	// Who collects them. The reaction's id is the message reacted to, so this
	// is the only way round to find who wrote it.
	got, gotArgs := f.scope("m.author_id")
	if f.Magnet, err = first(counts(fmt.Sprintf(`
		SELECT m.author_id, COUNT(*) FROM reactions r
		JOIN latest_messages m ON m.id = r.id
		WHERE r.guild_id = ? AND r.date >= CAST(? AS TIMESTAMP) AND r.date < CAST(? AS TIMESTAMP)%s
		GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT 1`, got),
		f.args(gotArgs...), false)); err != nil {
		return err
	}
	return nil
}

// neutral is the label the classifier gives two messages in three, because most
// of what anyone says carries no particular emotion.
//
// It is left out of the mood card rather than reported: "the server's mood this
// year was neutral" is true, useless, and the same answer every server would
// get. What is left is the mix that makes one server read differently from
// another.
const neutral = "neutral"

func (f *facts) gatherMood(_ string, _ func(...any) []any) error {
	scope, scopeArgs := f.scope("m.author_id")
	where := fmt.Sprintf(`WHERE m.guild_id = ? AND m.date >= CAST(? AS TIMESTAMP) AND m.date < CAST(? AS TIMESTAMP)%s
		AND mm.label <> '%s'`, scope, neutral)
	from := `FROM latest_messages m JOIN message_moods mm ON mm.id = m.id ` + where

	var err error
	if f.Moods, err = counts(fmt.Sprintf(
		`SELECT mm.label, COUNT(*) %s GROUP BY 1 ORDER BY 2 DESC LIMIT 6`, from),
		f.args(scopeArgs...), false); err != nil {
		return err
	}
	if len(f.Moods) == 0 {
		return nil
	}
	if err := query(fmt.Sprintf("SELECT COUNT(*) %s", from), f.args(scopeArgs...),
		func(rows *sql.Rows) error { return rows.Scan(&f.MoodTotal) }); err != nil {
		return err
	}

	// The month in which the strongest feeling of the year ran hardest, as a
	// share of that month rather than a count, so a busy month does not win it
	// by being busy.
	f.MoodiestMonth, err = first(counts(fmt.Sprintf(`
		SELECT strftime('%%m', %s), 100.0 * COUNT(*) FILTER (WHERE mm.label = ?) / COUNT(*)
		%s GROUP BY 1 HAVING COUNT(*) >= 200 ORDER BY 2 DESC, 1 LIMIT 1`,
		f.local("m.date"), from),
		// The label is bound first because its ? comes first in the text: this
		// is the one query here whose parameters are not simply the guild and
		// the two dates, and handing them over in struct order rather than in
		// query order silently compared the label to the guild id and found
		// nothing.
		append([]any{f.Moods[0].Key}, f.args(scopeArgs...)...), false))
	return err
}

// stopwords are the words that top any count of a chat log and say nothing
// about it. See the charts package, which keeps the same list for its word
// cloud; this one is short on purpose, because a Wrapped shows ten words and
// over-filtering starts removing the ones people would recognise.
var stopwords = []string{
	"the", "and", "that", "you", "for", "this", "not", "but", "they", "with",
	"have", "has", "had", "was", "were", "are", "its", "your", "what", "when",
	"all", "can", "will", "would", "just", "like", "get", "got", "out", "one",
	"there", "here", "from", "about", "then", "than", "too", "very", "some",
	"any", "more", "most", "only", "also", "even", "still", "back", "well",
	"think", "know", "see", "say", "said", "make", "need", "want", "really",
	"i'm", "it's", "that's", "don't", "didn't", "doesn't", "isn't", "can't",
	"http", "https", "www", "com", "gif", "yeah", "good", "now", "time",
	// Function words and filler. These were added when the topic labels came
	// back as "been · them · because": the word-of-the-year card tolerates a
	// bland word at number four, but a topic named after three of them is
	// worse than no topic at all.
	"been", "them", "their", "these", "those", "into", "such", "does", "done",
	"over", "after", "before", "other", "each", "same", "ever", "never",
	"maybe", "probably", "actually", "literally", "basically", "pretty",
	"should", "could", "much", "many", "every", "thing", "things", "stuff",
	"something", "someone", "somebody", "anyone", "everyone", "everything",
	"anything", "nothing", "kinda", "they're", "we're", "you're", "there's",
	"i've", "i'll", "we've", "they've", "wasn't", "won't", "wouldn't",
	"couldn't", "shouldn't", "haven't",
}

func (f *facts) gatherWords(view string, args func(...any) []any) error {
	quoted := make([]string, len(stopwords))
	for i, word := range stopwords {
		quoted[i] = "'" + strings.ReplaceAll(word, "'", "''") + "'"
	}

	var err error
	f.Words, err = counts(view+fmt.Sprintf(`
		SELECT word, COUNT(DISTINCT id) FROM (
			SELECT id, trim(token, '''') AS word FROM (
				SELECT id, unnest(regexp_split_to_array(
					lower(replace(content, '’', '''')), '[^a-z'']+')) AS token
				FROM y
			)
		) WHERE length(word) >= 4 AND word NOT IN (%s)
		GROUP BY 1 ORDER BY 2 DESC LIMIT 8`, strings.Join(quoted, ", ")),
		args(), false)
	return err
}

func (f *facts) gatherEmoji(_ string, _ func(...any) []any) error {
	scope, scopeArgs := f.scope("author_id")
	var err error
	f.Emoji, err = counts(fmt.Sprintf(`
		SELECT reaction, COUNT(*) FROM reactions
		WHERE guild_id = ? AND date >= CAST(? AS TIMESTAMP) AND date < CAST(? AS TIMESTAMP)%s
		GROUP BY 1 ORDER BY 2 DESC LIMIT 5`, scope),
		f.args(scopeArgs...), false)
	return err
}

// previous is the first moment of the year before this one, so that a fact can
// be stated as a change rather than a level. "Nine hundred messages in
// #general" is a number; "three times what it was last year" is a story.
func (o Options) previous() time.Time { return o.start().AddDate(-1, 0, 0) }

// movers finds what grew and what died, over two years of one table.
//
// Both callers want the same thing — a per-key count for this year beside last
// year's — so the window arithmetic lives here once. The query spans both years
// and splits them with FILTER, because scanning the range once and bucketing is
// cheaper than two passes, and because a key absent from one year still has to
// appear in the result with a zero rather than dropping out of the comparison.
func (o Options) movers(table, keyColumn, scopeColumn string) ([]count, error) {
	scope, scopeArgs := o.scope(scopeColumn)
	args := append([]any{
		stamp(o.start()), stamp(o.end()),
		stamp(o.previous()), stamp(o.start()),
		o.GuildID, stamp(o.previous()), stamp(o.end()),
	}, scopeArgs...)
	return counts(fmt.Sprintf(`
		SELECT %s,
		       COUNT(*) FILTER (WHERE date >= CAST(? AS TIMESTAMP) AND date < CAST(? AS TIMESTAMP)),
		       COUNT(*) FILTER (WHERE date >= CAST(? AS TIMESTAMP) AND date < CAST(? AS TIMESTAMP))
		FROM %s
		WHERE guild_id = ? AND date >= CAST(? AS TIMESTAMP) AND date < CAST(? AS TIMESTAMP)%s
		GROUP BY 1`, keyColumn, table, scope), args, true)
}

// floor is how much traffic a thing needs before a change in it is worth
// reporting, scaled to the size of the Wrapped so that the same rule works for
// a server with two hundred thousand messages and for one person with two
// thousand.
func (f *facts) floor() float64 {
	if scaled := float64(f.Messages) / 100; scaled > 20 {
		return scaled
	}
	return 20
}

// smoothing keeps a channel that had one message last year and twelve this
// year from winning the breakout award with a 1200% rise.
const smoothing = 50

func (f *facts) gatherChannels(_ string, _ func(...any) []any) error {
	rows, err := f.movers("latest_messages", "channel_id", "author_id")
	if err != nil {
		return err
	}
	// Value is this year, Extra is last year. Breakout is measured as a ratio,
	// because a channel going from 100 to 900 is the better story than one
	// going from 9000 to 9800; Ghost is the same ratio the other way up.
	var breakout, ghost float64
	for _, row := range rows {
		if row.Value >= f.floor() {
			if rise := row.Value / (row.Extra + smoothing); rise > breakout {
				breakout, f.Breakout = rise, row
			}
		}
		if row.Extra >= f.floor() {
			if fall := row.Extra / (row.Value + smoothing); fall > ghost {
				ghost, f.Ghost = fall, row
			}
		}
	}
	// A rise of less than half again is not a breakout, and a channel that is
	// merely quieter is not a ghost. Better to drop the card than to dress up
	// a flat year as a dramatic one.
	if breakout < 1.5 {
		f.Breakout = count{}
	}
	if ghost < 1.5 {
		f.Ghost = count{}
	}

	emoji, err := f.movers("reactions", "reaction", "author_id")
	if err != nil {
		return err
	}
	// Emoji go by plain gain rather than ratio: "used 300 more times than last
	// year" is something a reader can picture, where a ratio on something as
	// spiky as a single emoji mostly finds noise.
	for _, row := range emoji {
		gain := row.Value - row.Extra
		if row.Value >= f.floor()/2 && gain > f.EmojiRiser.Extra {
			f.EmojiRiser = count{Key: row.Key, Value: row.Value, Extra: gain}
		}
	}
	return nil
}

// tender are the labels that mark a message as somebody's bad day.
//
// The most-reacted messages of a year are not its funniest: a server rallies
// around grief far harder than it does around a joke, so the top of that list
// is reliably a death in the family. Quoting one back inside a cheerful
// year-in-review is the single worst thing this feature could do, so anything
// the classifier reads as painful is passed over, and the card takes the
// best-liked message that is not.
var tender = []string{"grief", "sadness", "remorse", "nervousness", "fear", "disappointment"}

// quoteLimits keep the card to something that fits and is worth reading: long
// enough not to be a bare "lol", short enough to set on a card at all.
const (
	quoteMinLength = 12
	quoteMaxLength = 180
)

// selfHarm is a last line in front of the quote card.
//
// The mood filter cannot do this one on its own. The year's best-liked message
// on a real server was "i'd kill myself to increase shareholder value tbh",
// which the classifier reads as neutral and which it is — it is a joke, and the
// reactions are laughing at the joke. Blown up to fifty-six point and posted
// under a cheerful heading by a bot, it is something else. This is a crude
// pattern over a handful of phrasings rather than anything that could be called
// a safety check: it costs one card in the rare case it fires on something
// harmless, which is a trade worth making for the case where it does not.
const selfHarm = `(kill(ing)? myself|\bkms\b|hang myself|end (it all|my life)|suicid|unalive)`

// slurs is the other last line in front of any card that quotes somebody.
//
// The mood classifier reads for feeling, not for language. The year's loudest
// day on a real server opened with a message quoting a slur back at something
// the poster had been recommended — a joke, read as amused, and entirely fine
// in the thread it was in. Reprinted in fifty-six point by a bot, under a
// heading, with no thread around it, it is the server's year-in-review opening
// with a slur.
//
// Deliberately blunt, and deliberately not a moderation feature: it decides
// what this one bot reprints unprompted, nothing else. The cost of a false
// positive is one card picking its second choice, which is no cost at all.
const slurs = `(\bn[i1]gg|\bf[a@]gg|\bretard|\btrann|\bk[i1]ke\b|\bsp[i1]c\b|` +
	`\bch[i1]nk\b|\bw[e3]tback|\bgook\b|\bcoon\b|\btard\b)`

// quotable is the predicate a message has to pass before the Wrapped sets it in
// large type. Shared rather than repeated, because there are now several cards
// that quote somebody and the filters on this are the kind that must not be
// half-applied on one of them.
//
// A link and a raw mention both quote badly: the first is a picture or a video
// the reactions were really for, and the second sets as <@497544520695808000>
// because nothing resolves ids inside content. A bare custom emoji has the same
// problem, in <:shut:1234> form.
func quotable(content, id string) string {
	labels := make([]string, len(tender))
	for i, label := range tender {
		labels[i] = "'" + label + "'"
	}
	return fmt.Sprintf(`
		  %[1]s NOT LIKE '%%http%%' AND %[1]s NOT LIKE '%%<@%%'
		  AND %[1]s NOT LIKE '%%<:%%'
		  AND NOT regexp_matches(lower(%[1]s), '%[3]s')
		  AND NOT regexp_matches(lower(%[1]s), '%[5]s')
		  AND NOT EXISTS (
			SELECT 1 FROM message_moods mm
			WHERE mm.id = %[2]s AND mm.label IN (%[4]s)
		  )`, content, id, selfHarm, strings.Join(labels, ", "), slurs)
}

func (f *facts) gatherQuote(view string, args func(...any) []any) error {
	return query(view+fmt.Sprintf(`
		SELECT any_value(y.author_id), any_value(y.content), mode(r.reaction), COUNT(*)
		FROM y JOIN reactions r ON r.id = y.id
		WHERE length(y.content) BETWEEN %d AND %d
		  AND%s
		GROUP BY y.id ORDER BY 4 DESC, y.id LIMIT 1`,
		quoteMinLength, quoteMaxLength, quotable("y.content", "y.id")),
		args(), func(rows *sql.Rows) error {
			q := &f.TopMessage
			return rows.Scan(&q.AuthorID, &q.Content, &q.Emoji, &q.Count)
		})
}

// gatherRank finds where one person stands among everybody who posted.
//
// The only query here that deliberately ignores the scope: the subject's own
// count is already known, and what is wanted is everyone else's for comparison.
func (f *facts) gatherRank(_ string, _ func(...any) []any) error {
	if !f.Personal() {
		return nil
	}
	return query(`
		WITH t AS (
			SELECT author_id, COUNT(*) AS n FROM latest_messages
			WHERE guild_id = ? AND date >= CAST(? AS TIMESTAMP) AND date < CAST(? AS TIMESTAMP)
			GROUP BY 1
		)
		SELECT (SELECT COUNT(*) FROM t WHERE n > COALESCE(
			(SELECT n FROM t WHERE author_id = ?), 0)) + 1,
		       (SELECT COUNT(*) FROM t)`,
		f.args(f.UserID), func(rows *sql.Rows) error {
			return rows.Scan(&f.Rank, &f.RankOf)
		})
}
