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
		b.awards(),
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
		return b.names.User(b.UserID)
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
			fmt.Sprintf("on %s %s of the year", commas(b.Days), plural(b.Days, "day")))
		return card
	}
	card.Lines = []string{
		fmt.Sprintf("from %s %s in %s %s",
			commas(b.People), people(b.People), commas(b.Channels), plural(b.Channels, "channel")),
		fmt.Sprintf("on %s of the year's %d days", commas(b.Days), b.yearLength()),
		fmt.Sprintf("about %s a day", commas(b.Messages/max(b.Days, 1))),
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
	var out []Row
	add := func(c count, format string, args ...any) {
		if c.Key == "" {
			return
		}
		out = append(out, Row{Rank: -1, Label: fmt.Sprintf(format, args...), Value: b.user(c.Key)})
	}
	add(b.Starter, "Opened %s conversations", commas(int(b.Starter.Value)))
	add(b.LastWord, "Had the last word on %s nights", commas(int(b.LastWord.Value)))
	add(b.Essayist, "Averaged %d characters a message", int(b.Essayist.Value))
	add(b.NightOwl, "Posted %s times in the dead hours", commas(int(b.NightOwl.Value)))
	add(b.Reactor, "Gave %s reactions", commas(int(b.Reactor.Value)))
	add(b.Magnet, "Collected %s reactions", commas(int(b.Magnet.Value)))
	if len(out) < 3 {
		return nil
	}
	return &Card{Eyebrow: "THE AWARDS", Rows: out}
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
