package wrapped

import (
	"fmt"
	"html/template"
	"strings"
	"time"
	"unicode"

	"github.com/stollenaar/statisticsbot/internal/database"
	"github.com/stollenaar/statisticsbot/internal/util"
)

// Build gathers a year and lays it out as cards.
//
// The two editions are built side by side in this one file rather than in two,
// because nearly every card exists in both and the interesting part is the
// handful of words that differ: the server's Wrapped says "63 people wrote
// 185,010 messages", a person's says "you wrote 5,925, which is fourth".
// Splitting them would duplicate the arithmetic and let the two drift.
//
// A card is dropped when the year has nothing to put on it. A Wrapped of nine
// good cards reads better than one of twelve where three say "no data", and a
// young server with two months of history should still get something.
func Build(o Options, names *util.NameResolver) ([]Card, error) {
	f, err := gather(o)
	if err != nil {
		return nil, err
	}
	if f.Messages == 0 {
		return nil, nil
	}
	return deck(f, names), nil
}

// deck lays gathered facts out as cards.
//
// Split from Build so that the layout can be tested without a database: a year
// is a dozen queries, and the questions worth asking about this half — does a
// thin year drop the cards it cannot fill, does every card come out with
// something on it — are questions about the facts, not about the SQL.
func deck(f *facts, names *util.NameResolver) []Card {
	b := builder{facts: f, names: names}

	cards := compact([]*Card{
		b.numbers(),
		b.months(),
		b.loudestDay(),
		b.clock(),
		b.talking(),
		b.streak(),
		b.mood(),
		b.emoji(),
		b.channels(),
		b.words(),
		b.quote(),
		b.topics(),
		b.twins(),
		b.counterpart(),
		b.rooms(),
		b.monologue(),
		b.awards(),
		b.trackRecord(),
		b.oddsAndEnds(),
		b.strangeScenes(),
		b.theIncident(),
		b.theArgument(),
		b.theCoverUp(),
		b.theSilence(),
		b.catchphrase(),
	})

	// Accents and the footer are set here rather than on each card, so that the
	// colour order is a property of the deck and adding a card in the middle
	// does not mean renumbering the rest by hand.
	footer := fmt.Sprintf("%s · %d", b.subject(), f.Year)
	for i := range cards {
		cards[i].Accent = palette[i%len(palette)]
		cards[i].Footer = footer
	}
	return cards
}

// builder carries what every card needs: the year's facts and a way to turn an
// id into a name.
type builder struct {
	*facts
	names *util.NameResolver
}

func compact(cards []*Card) []Card {
	out := make([]Card, 0, len(cards))
	for _, card := range cards {
		if card != nil {
			out = append(out, *card)
		}
	}
	return out
}

// subject is what to call whoever the Wrapped is about.
func (b builder) subject() string {
	if b.Personal() {
		return b.user(b.UserID)
	}
	if b.Name != "" {
		return b.Name
	}
	return "this server"
}

// user and channel name an id, with channels marked as channels. Both go
// through the resolver, which falls back to the raw id: a nineteen-digit
// number on a card is bad, and a card that silently omits whoever left the
// server is worse.
func (b builder) user(id string) string {
	return standIn("user", id, b.names.User(id))
}

func (b builder) channel(id string) string {
	name := standIn("channel", id, b.names.Channel(id))
	if strings.HasPrefix(name, "#") {
		return name
	}
	return "#" + name
}

// you adapts a sentence to whichever edition is being built.
func (b builder) you(personal, server string) string {
	if b.Personal() {
		return personal
	}
	return server
}

func (b builder) numbers() *Card {
	card := &Card{
		Eyebrow:  b.you("YOUR YEAR IN NUMBERS", "THE YEAR IN NUMBERS"),
		Headline: commas(b.Messages),
		Unit:     "messages",
	}
	if b.Personal() {
		if b.RankOf > 0 {
			card.Lines = append(card.Lines,
				fmt.Sprintf("%s of %d people here", ordinal(b.Rank), b.RankOf))
		}
		card.Lines = append(card.Lines,
			fmt.Sprintf("in %s %s", commas(b.Channels), plural(b.Channels, "channel")),
			fmt.Sprintf("on %s of %s days", commas(b.Days), commas(b.daysSoFar())))
		return card
	}
	card.Lines = []string{
		fmt.Sprintf("from %s %s in %s %s",
			commas(b.People), people(b.People), commas(b.Channels), plural(b.Channels, "channel")),
		// Against the days that have happened, not the calendar's 365. Run on
		// the year in progress, the old wording compared the days the server
		// was busy against days that had not arrived yet and made every
		// December Wrapped read like a server in decline.
		fmt.Sprintf("on %s of %s days", commas(b.Days), commas(b.daysSoFar())),
		// Per day it was used, which is what the line above has just
		// established, rather than per day on the calendar.
		fmt.Sprintf("about %s on each of them", commas(b.Messages/max(b.Days, 1))),
	}
	return card
}

func (b builder) months() *Card {
	if len(b.ByMonth) < 3 {
		return nil
	}
	top := peak(b.ByMonth)
	return &Card{
		Eyebrow:  "MONTH BY MONTH",
		Headline: monthName(b.ByMonth[top].Key),
		Unit:     b.you("was your loudest month", "was the loudest month"),
		Lines: []string{fmt.Sprintf("%s messages in those 30-odd days",
			commas(int(b.ByMonth[top].Value)))},
		Bars: bars(b.ByMonth, top, func(i int, c count) string {
			return clip(monthName(c.Key), 3)
		}),
	}
}

func (b builder) loudestDay() *Card {
	day, err := time.Parse("2006-01-02", b.BusiestDay.Key)
	if err != nil {
		return nil
	}
	card := &Card{
		Eyebrow:  b.you("YOUR LOUDEST DAY", "THE LOUDEST DAY"),
		Headline: fmt.Sprintf("%d %s", day.Day(), day.Month()),
		Unit: fmt.Sprintf("%s messages in one day",
			commas(int(b.BusiestDay.Value))),
	}
	if b.BusiestDayTop != "" && !b.Personal() {
		card.Lines = append(card.Lines,
			"most of it in "+b.channel(b.BusiestDayTop))
	}
	// Against the average of the days that had anything on them, not of all
	// 365: a server that takes August off should not have every other day
	// score as exceptional.
	if average := float64(b.Messages) / float64(max(b.Days, 1)); average > 0 {
		if times := b.BusiestDay.Value / average; times >= 1.5 {
			card.Lines = append(card.Lines,
				fmt.Sprintf("%.1f× an ordinary day", times))
		}
	}
	return card
}

func (b builder) clock() *Card {
	if len(b.ByHour) < 12 {
		return nil
	}
	loud, quiet := peak(b.ByHour), trough(b.ByHour)
	return &Card{
		Eyebrow:  b.you("YOUR CLOCK", "THE SERVER CLOCK"),
		Headline: hourLabel(b.ByHour[loud].Key),
		Unit:     b.you("is your hour", "is when it gets loud"),
		Lines: []string{fmt.Sprintf("quietest at %s",
			hourLabel(b.ByHour[quiet].Key))},
		// Labelled every third hour. All twenty-four would be unreadable at
		// this width, and none at all leaves the shape meaningless.
		Bars: bars(b.ByHour, loud, func(i int, c count) string {
			if i%3 != 0 {
				return ""
			}
			return clip(hourLabel(c.Key), 2)
		}),
	}
}

func (b builder) talking() *Card {
	if b.Personal() || len(b.Posters) < 3 {
		return nil
	}
	var top float64
	for _, poster := range b.Posters {
		top += poster.Value
	}
	return &Card{
		Eyebrow:  "WHO DID THE TALKING",
		Headline: fmt.Sprintf("%.0f%%", 100*top/float64(b.Messages)),
		Unit:     fmt.Sprintf("came from these %d", len(b.Posters)),
		Rows: rows(b.Posters, b.user, func(c count) string {
			return commas(int(c.Value))
		}),
	}
}

// minStreak is how many days in a row are worth a card of their own. Three days
// is a weekend, not a streak.
const minStreak = 7

func (b builder) streak() *Card {
	days := int(b.Streak.Value)
	if days < minStreak {
		return nil
	}
	card := &Card{
		Eyebrow:  b.you("YOUR LONGEST STREAK", "THE LONGEST STREAK"),
		Headline: commas(days),
		Unit:     "days in a row",
	}
	if b.Personal() {
		card.Lines = []string{"you did not miss a day"}
	} else {
		card.Lines = []string{b.user(b.Streak.Key) + " did not miss a day"}
	}
	return card
}

func (b builder) mood() *Card {
	if len(b.Moods) < 3 {
		return nil
	}
	total := b.MoodTotal
	if total <= 0 {
		return nil
	}
	card := &Card{
		Eyebrow:  b.you("HOW YOU SOUNDED", "HOW THE SERVER SOUNDED"),
		Headline: capitalise(b.Moods[0].Key),
		Unit:     b.you("ran through your year", "ran through the year"),
		Rows: rows(b.Moods, capitalise, func(c count) string {
			return fmt.Sprintf("%.0f%%", 100*c.Value/total)
		}),
	}
	if b.MoodiestMonth.Key != "" {
		card.Lines = []string{fmt.Sprintf("strongest in %s",
			monthName(b.MoodiestMonth.Key))}
	}
	return card
}

func (b builder) emoji() *Card {
	if len(b.Emoji) == 0 {
		return nil
	}
	top := b.Emoji[0]
	card := &Card{
		Emoji:   true,
		Eyebrow: b.you("YOUR EMOJI OF THE YEAR", "EMOJI OF THE YEAR"),
		Unit: fmt.Sprintf("%s %s", commas(int(top.Value)),
			plural(int(top.Value), "reaction")),
		Rows: rows(b.Emoji, func(name string) string {
			if _, custom := database.EmojiDataURI(name); custom {
				return ":" + name + ":"
			}
			return name
		}, func(c count) string { return commas(int(c.Value)) }),
	}
	// A custom emoji is a picture, so it is shown as one; a Unicode emoji is a
	// character the font already draws, and shown at headline size it is the
	// same gesture.
	if uri, custom := database.EmojiDataURI(top.Key); custom {
		card.Image = template.URL(uri)
	} else {
		card.Headline = top.Key
	}
	for i := range card.Rows {
		if uri, custom := database.EmojiDataURI(b.Emoji[i].Key); custom {
			card.Rows[i].Image = template.URL(uri)
			card.Rows[i].Label = ""
		}
	}
	if riser := b.EmojiRiser; riser.Key != "" && riser.Key != top.Key && riser.Extra > 0 {
		card.Lines = []string{fmt.Sprintf("%s rose the fastest: %s more than last year",
			emojiName(riser.Key), commas(int(riser.Extra)))}
	}
	return card
}

func (b builder) channels() *Card {
	if len(b.TopChannels) < 2 {
		return nil
	}
	card := &Card{
		Eyebrow:  b.you("WHERE YOU TALKED", "WHERE IT HAPPENED"),
		Headline: b.channel(b.TopChannels[0].Key),
		Unit: b.you("took most of your messages",
			fmt.Sprintf("took %.0f%% of everything",
				100*b.TopChannels[0].Value/float64(b.Messages))),
		Rows: rows(b.TopChannels, b.channel, func(c count) string {
			return commas(int(c.Value))
		}),
	}
	if b.Breakout.Key != "" {
		card.Lines = append(card.Lines, fmt.Sprintf("%s went from %s to %s",
			b.channel(b.Breakout.Key), commas(int(b.Breakout.Extra)),
			commas(int(b.Breakout.Value))))
	}
	switch {
	case b.Ghost.Key == "":
	case b.Ghost.Value == 0:
		card.Lines = append(card.Lines, fmt.Sprintf("%s fell silent after %s last year",
			b.channel(b.Ghost.Key), commas(int(b.Ghost.Extra))))
	default:
		card.Lines = append(card.Lines, fmt.Sprintf("%s went quiet: %s, down from %s",
			b.channel(b.Ghost.Key), commas(int(b.Ghost.Value)),
			commas(int(b.Ghost.Extra))))
	}
	return card
}

func (b builder) words() *Card {
	if len(b.Words) < 4 {
		return nil
	}
	rest := b.Words[1:]
	if len(rest) > 6 {
		rest = rest[:6]
	}
	card := &Card{
		Eyebrow:  b.you("YOUR WORD OF THE YEAR", "WORD OF THE YEAR"),
		Headline: b.Words[0].Key,
		Unit: fmt.Sprintf("in %s %s", commas(int(b.Words[0].Value)),
			plural(int(b.Words[0].Value), "message")),
		Rows: rows(rest, func(word string) string { return word },
			func(c count) string { return commas(int(c.Value)) }),
	}
	// Numbered from two, because these are the runners-up to the headline and
	// a list that starts at one would claim to be the whole ranking.
	for i := range card.Rows {
		card.Rows[i].Rank = i + 2
	}
	return card
}

func (b builder) quote() *Card {
	if b.TopMessage.Content == "" {
		return nil
	}
	card := &Card{
		Eyebrow: b.you("YOUR MOST-LIKED MESSAGE", "THE MOST-LIKED MESSAGE"),
		Quote:   b.TopMessage.Content,
	}
	if !b.Personal() {
		card.Lines = append(card.Lines, "— "+b.user(b.TopMessage.AuthorID))
	}
	card.Lines = append(card.Lines, fmt.Sprintf("%s × %s",
		emojiName(b.TopMessage.Emoji), commas(int(b.TopMessage.Count))))
	return card
}

func (b builder) awards() *Card {
	if b.Personal() {
		return nil
	}
	// Label carries the deed and Value the name, rather than the other way
	// round: the names are the answers, and the answers belong in the column
	// the eye runs down.
	//
	// Each row is a named title with its number after it, rather than the
	// sentence the other list cards use. That is the whole difference between
	// this card and the two after it: three cards of "did this thing the most
	// → somebody" are indistinguishable at a glance, and a reader has no way
	// to tell why a given row landed on one of them rather than another. An
	// award has a name; an odd end does not.
	var out []Row
	add := func(c count, format string, args ...any) {
		if c.Key == "" {
			return
		}
		out = append(out, Row{Rank: -1, Label: fmt.Sprintf(format, args...), Value: b.user(c.Key)})
	}
	add(b.Starter, "THE OPENER · %s conversations", commas(int(b.Starter.Value)))
	add(b.LastWord, "THE CLOSER · %s last words", commas(int(b.LastWord.Value)))
	add(b.Essayist, "THE ESSAYIST · %d characters a message", int(b.Essayist.Value))
	add(b.NightOwl, "THE NIGHT OWL · %s in the dead hours", commas(int(b.NightOwl.Value)))
	add(b.Reactor, "THE ENTHUSIAST · %s reactions given", commas(int(b.Reactor.Value)))
	add(b.Magnet, "THE MAGNET · %s reactions drawn", commas(int(b.Magnet.Value)))
	if len(out) < 3 {
		return nil
	}
	return &Card{Eyebrow: "THE AWARDS", Rows: out}
}

// topics is the five things the year kept coming back to, which is the nearest
// this bot has to a top-genres card.
func (b builder) topics() *Card {
	if len(b.Topics) < 3 {
		return nil
	}
	top := b.Topics[0].Share
	out := make([]Row, len(b.Topics))
	for i, t := range b.Topics {
		out[i] = Row{
			Label: t.Label,
			Value: fmt.Sprintf("%.0f%%", 100*t.Share),
			Share: t.Share / top,
		}
	}
	return &Card{
		Eyebrow: b.you("WHAT YOU KEPT COMING BACK TO", "WHAT THE SERVER KEPT COMING BACK TO"),
		Rows:    out,
	}
}

// twins is the pair of people whose messages sit closest together.
//
// No percentage anywhere on this card. Two people's mean embeddings are
// nearly always 80-something per cent alike, so the number says far less than
// it appears to and would be read as a score. What carries the claim is that
// it is the best of every pair there was, which is a fact a reader can check.
func (b builder) twins() *Card {
	if b.Personal() || !b.Twins.Found() {
		return nil
	}
	card := &Card{
		Eyebrow:  "TWO OF A KIND",
		Headline: b.user(b.Twins.A) + " & " + b.user(b.Twins.B),
		Unit:     "write the most alike",
		Lines: []string{fmt.Sprintf("the closest of %s pairs of people",
			commas(b.Twins.Of))},
	}
	if b.Loner.Key != "" {
		card.Lines = append(card.Lines,
			b.user(b.Loner.Key)+" sounds least like anybody else")
	}
	return card
}

func (b builder) rooms() *Card {
	if b.Personal() || !b.Rooms.Found() {
		return nil
	}
	card := &Card{
		Eyebrow:  "ROOMS THAT RHYME",
		Headline: b.channel(b.Rooms.A) + " & " + b.channel(b.Rooms.B),
		Unit:     "are hard to tell apart",
		Lines: []string{fmt.Sprintf("the closest of %s pairs of channels",
			commas(b.Rooms.Of))},
	}
	if b.OddRoom.Key != "" {
		card.Lines = append(card.Lines,
			"nothing reads like "+b.channel(b.OddRoom.Key))
	}
	return card
}

// counterpartsShown is how many runners-up a personal card prints.
const counterpartsShown = 4

// counterpart is the personal half of the twins card.
func (b builder) counterpart() *Card {
	if !b.Personal() || len(b.Counterparts) < 3 {
		return nil
	}
	// The runners-up, numbered from two, with the nearest already standing as
	// the headline.
	//
	// No bars and no percentages on these rows. The top few people are within
	// a point or two of cosine of each other, so a bar drawn to scale is the
	// same bar four times and a bar stretched to fill the card turns a
	// hairsbreadth into a landslide. The order is the whole finding.
	shown := b.Counterparts[1:]
	if len(shown) > counterpartsShown {
		shown = shown[:counterpartsShown]
	}
	out := make([]Row, len(shown))
	for i, c := range shown {
		out[i] = Row{Rank: i + 2, Label: b.user(c.Key)}
	}
	return &Card{
		Eyebrow:  "YOU SOUND LIKE",
		Headline: b.user(b.Counterparts[0].Key),
		Unit:     "writes most like you",
		Rows:     out,
		Lines: []string{b.user(b.Counterparts[len(b.Counterparts)-1].Key) +
			" is your opposite"},
	}
}

// monologue is the longest anybody talked into an empty room.
func (b builder) monologue() *Card {
	run := int(b.Monologue.Value)
	if run < minMonologue {
		return nil
	}
	who := b.you("you", b.user(b.Monologue.Key))
	return &Card{
		Eyebrow:  "THE MONOLOGUE",
		Headline: commas(run),
		Unit:     "messages in a row",
		Lines: []string{fmt.Sprintf("%s in %s, with nobody answering",
			who, b.channel(b.MonologueRoom))},
	}
}

// trackRecord is the awards card for a Wrapped about one person.
//
// The same facts, turned the other way round. On the server's card the
// interesting column is who; scoped to one person the who is always the same
// and the number is the whole point, so the two halves of the row swap over.
func (b builder) trackRecord() *Card {
	if !b.Personal() {
		return nil
	}
	var out []Row
	add := func(c count, label, value string) {
		if c.Key == "" {
			return
		}
		out = append(out, Row{Rank: -1, Label: label, Value: value})
	}
	add(b.Starter, "Conversations you opened", commas(int(b.Starter.Value)))
	add(b.LastWord, "Nights you had the last word", commas(int(b.LastWord.Value)))
	add(b.Essayist, "Your average message", fmt.Sprintf("%d characters", int(b.Essayist.Value)))
	add(b.NightOwl, "Messages in the dead hours", commas(int(b.NightOwl.Value)))
	add(b.Reactor, "Reactions you gave", commas(int(b.Reactor.Value)))
	add(b.Magnet, "Reactions you collected", commas(int(b.Magnet.Value)))
	if len(out) < 3 {
		return nil
	}
	return &Card{Eyebrow: "YOUR TRACK RECORD", Rows: out}
}

// oddsAndEnds is the card nobody screenshots the numbers from and everybody
// screenshots.
//
// Laid out like the awards for the server and like the track record for one
// person, for the same reason: whose caps lock it was is the joke when there
// are sixty-three people, and how many times it was yours is the joke when
// there is one.
func (b builder) oddsAndEnds() *Card {
	var out []Row
	add := func(c count, deed, personal, value string) {
		if c.Key == "" || c.Value == 0 {
			return
		}
		if b.Personal() {
			out = append(out, Row{Rank: -1, Label: personal, Value: value})
			return
		}
		out = append(out, Row{Rank: -1, Label: deed, Value: b.user(c.Key)})
	}
	shouted, laughed := int(b.Shouter.Value), int(b.Laugher.Value)
	asked, edited := int(b.Asker.Value), int(b.Editor.Value)
	rewrites, longest := int(b.Rewritten.Value), int(b.Longest.Value)
	self := int(b.SelfReactor.Value)

	add(b.Shouter, fmt.Sprintf("SHOUTED IN CAPS %s TIMES", commas(shouted)),
		"Shouted in caps", commas(shouted))
	add(b.Laugher, fmt.Sprintf("Laughed %s times", commas(laughed)),
		"Times you laughed", commas(laughed))
	add(b.Asker, fmt.Sprintf("Asked %s questions", commas(asked)),
		"Questions you asked", commas(asked))
	add(b.Editor, fmt.Sprintf("Quietly edited %s messages", commas(edited)),
		"Messages you quietly edited", commas(edited))
	// A version count of one is every message that was never touched, so the
	// award only exists once somebody has rewritten something twice.
	//
	// Dropped entirely when the cover-up card was built, because that card is
	// this same fact with the before and the after actually shown. Left in,
	// the deck says "rewrote one message eight times" on one card and then
	// spends a whole card on that very message.
	if rewrites > 1 && b.CoverUp.First == "" {
		add(b.Rewritten, fmt.Sprintf("Rewrote one message %s times", commas(rewrites)),
			"Most rewrites of one message", commas(rewrites))
	}
	add(b.SelfReactor, fmt.Sprintf("Reacted to their own message %s times", commas(self)),
		"Times you reacted to yourself", commas(self))
	add(b.Longest, fmt.Sprintf("Wrote %s characters in one go", commas(longest)),
		"Your longest message", fmt.Sprintf("%s characters", commas(longest)))

	if len(out) < 4 {
		return nil
	}
	card := &Card{Eyebrow: "ODDS AND ENDS", Rows: out}
	// Said out loud on the server's edition, because "Laughed 903 times" next
	// to a name reads just as easily as the server's total as it does as one
	// person's record. A personal card needs no such line: the rows are in
	// the second person and the numbers are plainly the subject's own.
	if !b.Personal() {
		card.Lines = []string{"the year's record holders"}
	}
	return card
}

// strangeScenes is the card of things that happened once.
//
// The rows mix a name and a number in the value column, which the other
// list cards do not. It is deliberate: each of these is a different shape of
// fact, and forcing them into one shape would mean dropping the half that has
// no person attached — the minute everybody talked at once belongs to nobody,
// and is one of the better lines on the card.
func (b builder) strangeScenes() *Card {
	var out []Row
	add := func(label, value string) {
		out = append(out, Row{Rank: -1, Label: label, Value: value})
	}

	if b.Necromancer.Key != "" {
		late := span(b.Necromancer.Value)
		if b.Personal() {
			add("The longest you left a reply", late)
		} else {
			add("Answered a message "+late+" late", b.user(b.Necromancer.Key))
		}
	}
	if b.PileOn.AuthorID != "" {
		kinds := int(b.PileOn.Count)
		// Not "collected", which is the awards card's word for the person who
		// drew the most reactions over the year. This row is about one message
		// drawing many different ones, which is a different fact entirely.
		if b.Personal() {
			add("Different reactions on one message", commas(kinds))
		} else {
			add(fmt.Sprintf("One message, %d different reactions", kinds),
				b.user(b.PileOn.AuthorID))
		}
	}
	if b.Jinx.Value > 0 {
		times := int(b.Jinx.Value)
		add(b.you("Said it at the same time as somebody",
			"Said the same thing at the same time"),
			commas(times)+"×")
	}
	if b.BusiestMinute.Key != "" {
		add(b.you("Your loudest minute: ", "Loudest minute: ")+
			minuteLabel(b.BusiestMinute.Key),
			fmt.Sprintf("%s %s", commas(int(b.BusiestMinute.Value)),
				plural(int(b.BusiestMinute.Value), "message")))
	}

	if len(out) < 3 {
		return nil
	}
	card := &Card{Eyebrow: "STRANGE SCENES", Rows: out}
	// The jinx is a count on its own, which says nothing about what was
	// actually said twice. The example goes above the list, with a line to say
	// what it is: a quote on a card of statistics is otherwise just a sentence
	// floating there with nothing to attach it to.
	if b.Jinx.Key != "" {
		card.Quote = b.Jinx.Key
		card.Lines = []string{b.you("you and somebody else, within the minute",
			"two people, within the minute of each other")}
	}
	return card
}

// theIncident is the day one room did many times its usual traffic, with the
// first thing said in it that day sitting above the number.
func (b builder) theIncident() *Card {
	i := b.Incident
	day, err := time.Parse("2006-01-02", i.Day)
	if err != nil || i.Messages == 0 {
		return nil
	}
	card := &Card{
		Eyebrow:  "THE INCIDENT",
		Headline: commas(int(i.Messages)),
		Unit: fmt.Sprintf("messages in %s on %d %s", b.channel(i.Channel),
			day.Day(), day.Month()),
		Lines: []string{fmt.Sprintf("%.0f× an ordinary day in there",
			i.Multiple())},
	}
	// The opener goes above the figure, where the template puts a quote, so
	// the card reads as how it started and then what it turned into.
	if i.Opener.Content != "" {
		card.Quote = i.Opener.Content
		card.Lines = append(card.Lines,
			b.you("it started with you", "it started with "+b.user(i.Opener.AuthorID)))
	}
	return card
}

// theArgument is the longest two people went back and forth with nobody else
// getting a word in.
func (b builder) theArgument() *Card {
	a := b.Argument
	if a.Messages == 0 || a.A == "" || a.B == "" {
		return nil
	}
	// Whoever the Wrapped is about goes first, so a personal card reads as
	// something they did rather than something done near them.
	one, two := b.user(a.A), b.user(a.B)
	if b.Personal() {
		one, two = "you", b.user(a.B)
		if a.B == b.UserID {
			two = b.user(a.A)
		}
	}
	card := &Card{
		Eyebrow:  b.you("YOUR LONGEST EXCHANGE", "THE ARGUMENT"),
		Headline: commas(int(a.Messages)),
		Unit:     fmt.Sprintf("messages between %s and %s", one, two),
		Lines:    []string{"in " + b.channel(a.Channel) + ", with nobody else getting a word in"},
	}
	if minutes := int(a.Minutes); minutes > 0 {
		card.Lines = append(card.Lines, fmt.Sprintf("it took %s",
			span(a.Minutes)))
	}
	return card
}

// theCoverUp is the message that was rewritten until it said something else.
func (b builder) theCoverUp() *Card {
	c := b.CoverUp
	if c.First == "" || c.Last == "" {
		return nil
	}
	edits := int(c.Versions) - 1
	card := &Card{
		Eyebrow: b.you("YOUR COVER-UP", "THE COVER-UP"),
		Quote:   c.First,
		Lines: []string{
			fmt.Sprintf("%s %s later it read", commas(edits), plural(edits, "edit")),
			"\u201c" + clip(c.Last, quoteMaxLength) + "\u201d",
		},
	}
	if !b.Personal() {
		card.Lines = append(card.Lines, "— "+b.user(c.AuthorID))
	}
	return card
}

// theSilence is the longest a busy room went without anybody in it.
//
// The quote sits above the number because the template puts it there and
// because it reads in the right order: the last thing anybody said, then how
// long nothing followed it.
func (b builder) theSilence() *Card {
	if b.Silence.Content == "" || b.Silence.Count == 0 {
		return nil
	}
	return &Card{
		Eyebrow:  "AND THEN NOTHING",
		Quote:    b.Silence.Content,
		Headline: span(b.Silence.Count),
		Unit:     "of nobody saying anything in " + b.channel(b.SilenceRoom),
		Lines: []string{b.you("— you, and then nobody",
			"— "+b.user(b.Silence.AuthorID)+", and then nobody")},
	}
}

// catchphrase is the thing said most often, word for word.
func (b builder) catchphrase() *Card {
	said := int(b.Catchphrase.Value)
	if b.Catchphrase.Key == "" || said == 0 {
		return nil
	}
	card := &Card{
		Eyebrow: b.you("WHAT YOU KEPT SAYING", "WHAT THE SERVER KEPT SAYING"),
		Quote:   b.Catchphrase.Key,
		Lines: []string{fmt.Sprintf("said %s %s", commas(said),
			plural(said, "time"))},
	}
	// How many people said it is what separates a running joke from one person
	// with a habit, and on a personal Wrapped the answer is always one.
	if voices := int(b.Catchphrase.Extra); !b.Personal() && voices > 1 {
		card.Lines = append(card.Lines,
			fmt.Sprintf("by %s of you", commas(voices)))
	}
	return card
}

// rows turns counts into a ranked list, with every bar measured against the
// longest so the top row always fills its track.
func rows(counts []count, label func(string) string, value func(count) string) []Row {
	if len(counts) == 0 {
		return nil
	}
	top := counts[0].Value
	for _, c := range counts {
		if c.Value > top {
			top = c.Value
		}
	}
	out := make([]Row, len(counts))
	for i, c := range counts {
		out[i] = Row{Label: label(c.Key), Value: value(c), Share: c.Value / top}
	}
	return out
}

// bars turns counts into a column chart, with the given index marked as the
// peak.
func bars(counts []count, peak int, label func(int, count) string) []Bar {
	var top float64
	for _, c := range counts {
		if c.Value > top {
			top = c.Value
		}
	}
	out := make([]Bar, len(counts))
	for i, c := range counts {
		// A floor under every column, so an hour with almost nothing in it
		// still reads as an hour rather than as a gap in the chart.
		share := 0.02
		if top > 0 {
			share += 0.98 * c.Value / top
		}
		out[i] = Bar{Label: label(i, c), Share: share, Peak: i == peak}
	}
	return out
}

func peak(counts []count) int {
	best := 0
	for i, c := range counts {
		if c.Value > counts[best].Value {
			best = i
		}
	}
	return best
}

func trough(counts []count) int {
	worst := 0
	for i, c := range counts {
		if c.Value < counts[worst].Value {
			worst = i
		}
	}
	return worst
}

// yearLength is how many days the year had, because one in four has 366 and a
// card that says "on 366 of the year's 365 days" is a card nobody trusts again.
func (o Options) yearLength() int {
	return int(o.end().Sub(o.start()).Hours() / 24)
}

// DefaultYear is the year a Wrapped is about when nobody says which.
//
// The year just gone, for the whole of January, and the current one after
// that. A Wrapped is a look back, and the days either side of New Year are
// exactly when somebody asks for one — at which point "this year" is a few
// hours old and the honest answer about it is that nothing has happened yet.
// That is not a hypothetical: the first real run of this command was at 00:49
// on the first of January and it reported that nothing had been posted.
//
// Worth knowing that the clock here is the process's, and a bot in Kubernetes
// keeps UTC while the person typing the command may be hours behind it. The
// two disagree about what year it is for as long as that offset, which is why
// this is a month of slack rather than a day of it.
func DefaultYear(now time.Time) int {
	if now.Month() == time.January {
		return now.Year() - 1
	}
	return now.Year()
}

// daysSoFar is how many days of the year have actually happened.
//
// A Wrapped is usually run in the last week of the year it describes, and a
// year still in progress has fewer days in it than the calendar says. Counting
// against 365 in March would report a busy server as having been quiet for ten
// months.
func (o Options) daysSoFar() int {
	elapsed := int(time.Since(o.start()).Hours()/24) + 1
	return min(max(elapsed, 1), o.yearLength())
}

// clip shortens a tick label to fit under a column.
//
// By runes and never past the end: these labels are sliced out of values that
// come from the database, and a key the parser did not recognise comes back
// unchanged and shorter than the slice expected. A chart that quietly says
// "Jan" where it meant something else is a small bug; one that panics in the
// middle of drawing a Wrapped is not.
func clip(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}
	return string(runes[:n])
}

func monthName(key string) string {
	month, err := time.Parse("01", key)
	if err != nil {
		return key
	}
	return month.Month().String()
}

// minuteLabel turns a stored minute into something a person reads, dropping the
// year: the card already says which year it was.
func minuteLabel(key string) string {
	at, err := time.Parse("2006-01-02 15:04", key)
	if err != nil {
		return key
	}
	return at.Format("15:04 on 2 January")
}

// span puts a number of minutes into the largest unit that still reads as a
// number somebody can picture.
//
// Days all the way up rather than rolling over into years: "412 days" is both
// more precise and more striking than "over a year", and the absurdity of the
// number is the entire point of the line it goes on.
func span(minutes float64) string {
	m := int(minutes)
	switch {
	case m < 120:
		return fmt.Sprintf("%d %s", m, plural(m, "minute"))
	case m < 48*60:
		h := m / 60
		return fmt.Sprintf("%d %s", h, plural(h, "hour"))
	default:
		d := m / (24 * 60)
		return fmt.Sprintf("%s %s", commas(d), plural(d, "day"))
	}
}

func hourLabel(key string) string {
	if len(key) == 1 {
		key = "0" + key
	}
	return key + ":00"
}

// emojiName is how an emoji reads in a sentence: a Unicode one as itself, a
// custom one as the :name: people type.
func emojiName(key string) string {
	if _, custom := database.EmojiDataURI(key); custom {
		return ":" + key + ":"
	}
	return key
}

func capitalise(word string) string {
	runes := []rune(word)
	if len(runes) == 0 {
		return word
	}
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

// people is the one plural English will not form with an s.
func people(n int) string {
	if n == 1 {
		return "person"
	}
	return "people"
}

func ordinal(n int) string {
	suffix := "th"
	// Eleventh through thirteenth are the exceptions to the digit rule.
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return commas(n) + suffix
}
