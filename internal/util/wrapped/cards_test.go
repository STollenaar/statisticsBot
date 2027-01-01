package wrapped

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stollenaar/statisticsbot/internal/util"
)

// fullYear is a server that did everything, so every card in the deck has
// something to draw. Numbers are plausible rather than real: the point is the
// shape of the facts, not their truth.
func fullYear() *facts {
	f := &facts{
		Options:  Options{GuildID: "g", Year: 2026, Name: "The Server"},
		Messages: 185010, People: 63, Channels: 154, Days: 357,
		MoodTotal: 60000,
		ByMonth:   series("%02d", 1, 12, 9000),
		ByHour:    series("%02d", 0, 24, 400),
		Posters:   named("poster", 5, 20000),
		TopChannels: []count{
			{Key: "c1", Value: 73166}, {Key: "c2", Value: 15207},
			{Key: "c3", Value: 12183}, {Key: "c4", Value: 7704},
			{Key: "c5", Value: 7045},
		},
		Words: named("word", 8, 2700),
		Moods: []count{
			{Key: "approval", Value: 12000}, {Key: "curiosity", Value: 11800},
			{Key: "amusement", Value: 10500}, {Key: "disapproval", Value: 9000},
			{Key: "admiration", Value: 8700}, {Key: "confusion", Value: 7000},
		},
		Emoji:         named("emoji", 5, 4800),
		BusiestDay:    count{Key: "2026-03-12", Value: 2211},
		BusiestDayTop: "c1",
		Streak:        count{Key: "u4", Value: 263},
		Starter:       count{Key: "u1", Value: 1053},
		LastWord:      count{Key: "u7", Value: 39},
		Essayist:      count{Key: "u8", Value: 70, Extra: 4000},
		Reactor:       count{Key: "u9", Value: 2873},
		Magnet:        count{Key: "u1", Value: 1335},
		NightOwl:      count{Key: "u2", Value: 128},
		MoodiestMonth: count{Key: "07", Value: 9.4},
		Breakout:      count{Key: "c6", Value: 1956, Extra: 182},
		Ghost:         count{Key: "c7", Value: 0, Extra: 3762},
		EmojiRiser:    count{Key: "shut", Value: 2903, Extra: 2331},
		TopMessage:    quote{AuthorID: "u6", Content: "Im gonna be a boy dad", Emoji: "⭐", Count: 39},
		Twins:         pairing{A: "u1", B: "u3", Similarity: 0.94, Of: 861},
		Loner:         count{Key: "u7", Value: 0.61},
		Rooms:         pairing{A: "c3", B: "c8", Similarity: 0.91, Of: 1431},
		OddRoom:       count{Key: "c9", Value: 0.55},
		Monologue:     count{Key: "u4", Value: 80},
		MonologueRoom: "c10",
		Shouter:       count{Key: "u2", Value: 286},
		Laugher:       count{Key: "u11", Value: 903},
		Asker:         count{Key: "u12", Value: 1619},
		Editor:        count{Key: "u1", Value: 962},
		Rewritten:     count{Key: "u3", Value: 8},
		Longest:       count{Key: "u8", Value: 3989},
		SelfReactor:   count{Key: "u13", Value: 16},
		Silence:       quote{AuthorID: "u11", Content: "anyway thats my piece", Count: 157000},
		SilenceRoom:   "c11",
		Necromancer:   count{Key: "u13", Value: 2465280},
		Catchphrase:   count{Key: "hell yeah", Value: 748, Extra: 29},
		Jinx:          count{Key: "that is a lot of cheese", Value: 119},
		BusiestMinute: count{Key: "2026-05-28 16:19", Value: 49},
		PileOn:        quote{AuthorID: "u11", Content: "I have made a decision", Count: 10},
		Incident: incident{
			Channel: "c11", Day: "2026-09-21", Messages: 1338, Typical: 5.5,
			Opener: quote{AuthorID: "u2", Content: "has anybody else seen this"},
		},
		Argument: argument{
			Channel: "c2", A: "u8", B: "u14", Messages: 137, Minutes: 77,
		},
		CoverUp: coverUp{
			AuthorID: "u15", Versions: 4,
			First: "le coq au Chocolat",
			Last:  "le coq au Chocolat avec le sauce jack",
		},
		Topics: []topic{
			{Label: "message · discord · server", Share: 0.09},
			{Label: "days · sleep · hours", Share: 0.09},
			{Label: "money · credit · price", Share: 0.08},
			{Label: "logo · change · buttons", Share: 0.07},
			{Label: "funding · companies · company", Share: 0.06},
		},
	}
	return f
}

// series is a run of counts under a numeric key, which is what the month and
// hour queries come back as.
func series(format string, base, n int, top float64) []count {
	out := make([]count, n)
	for i := range out {
		// Keys are one-based: the month and hour queries return strftime
		// output, where January is "01" and midnight is "00" — so months start
		// at one and hours at zero.
		out[i] = count{Key: fmt.Sprintf(format, i+base), Value: top * float64(i+1) / float64(n)}
	}
	return out
}

func named(prefix string, n int, top float64) []count {
	out := make([]count, n)
	for i := range out {
		out[i] = count{Key: fmt.Sprintf("%s%d", prefix, i+1), Value: top / float64(i+1)}
	}
	return out
}

func resolver() *util.NameResolver { return util.NewNameResolver(nil, "") }

// TestFullYearFillsEveryCard is the test that catches a card quietly
// disappearing: the deck is built from facts that satisfy every condition, so
// anything missing is a bug in the condition rather than a thin year.
func TestFullYearFillsEveryCard(t *testing.T) {
	cards := deck(fullYear(), resolver())
	want := []string{
		"THE YEAR IN NUMBERS", "MONTH BY MONTH", "THE LOUDEST DAY",
		"THE SERVER CLOCK", "WHO DID THE TALKING", "THE LONGEST STREAK",
		"HOW THE SERVER SOUNDED", "EMOJI OF THE YEAR", "WHERE IT HAPPENED",
		"WORD OF THE YEAR", "THE MOST-LIKED MESSAGE",
		"WHAT THE SERVER KEPT COMING BACK TO", "TWO OF A KIND",
		"ROOMS THAT RHYME", "THE MONOLOGUE", "THE AWARDS", "ODDS AND ENDS",
		"STRANGE SCENES", "THE INCIDENT", "THE ARGUMENT", "THE COVER-UP",
		"AND THEN NOTHING", "WHAT THE SERVER KEPT SAYING",
	}
	var got []string
	for _, card := range cards {
		got = append(got, card.Eyebrow)
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("deck is\n  %v\nwant\n  %v", got, want)
	}
}

// TestEveryCardSaysSomething guards the failure that looks fine in code and
// renders as an empty rectangle: a card built with nothing in the body.
func TestEveryCardSaysSomething(t *testing.T) {
	for _, f := range []*facts{fullYear(), personalYear()} {
		for _, card := range deck(f, resolver()) {
			if card.Eyebrow == "" {
				t.Errorf("a card has no eyebrow: %+v", card)
			}
			if card.Headline == "" && card.Quote == "" &&
				len(card.Rows) == 0 && card.Image == "" {
				t.Errorf("the %q card has an empty body", card.Eyebrow)
			}
			if card.Accent == "" || card.Footer == "" {
				t.Errorf("the %q card is missing its accent or footer", card.Eyebrow)
			}
			if _, err := card.HTML(); err != nil {
				t.Errorf("the %q card does not render: %v", card.Eyebrow, err)
			}
		}
	}
}

func personalYear() *facts {
	f := fullYear()
	f.UserID = "u1"
	f.Rank, f.RankOf = 4, 63
	f.People = 1
	// The comparisons between people survive into a personal Wrapped as one
	// ranking of everybody else; the ones between channels do not survive at
	// all.
	f.Twins, f.Loner = pairing{}, count{}
	f.Rooms, f.OddRoom = pairing{}, count{}
	f.Counterparts = named("other", 12, 0.95)
	return f
}

// TestPersonalDeckDropsWhatIsNotAboutYou: the podium and the awards are
// comparisons between people, and both are meaningless in a Wrapped scoped to
// one of them — the queries behind them would be that person against
// themselves.
func TestPersonalDeckDropsWhatIsNotAboutYou(t *testing.T) {
	var light bool
	for _, card := range deck(personalYear(), resolver()) {
		switch card.Eyebrow {
		case "WHO DID THE TALKING", "THE AWARDS", "TWO OF A KIND", "ROOMS THAT RHYME":
			t.Errorf("a personal Wrapped should not have the %q card", card.Eyebrow)
		case "YOUR TRACK RECORD", "ODDS AND ENDS", "THE MONOLOGUE":
			light = true
		}
	}
	// It loses the comparisons, but it must not lose the jokes: a personal
	// Wrapped of nothing but its own totals is a performance review.
	if !light {
		t.Error("a personal Wrapped has none of the light cards")
	}
}

// TestPersonalDeckGivesTheRank: the headline count on its own says nothing in a
// personal Wrapped, because nobody knows whether 21,550 is a lot here.
func TestPersonalDeckGivesTheRank(t *testing.T) {
	cards := deck(personalYear(), resolver())
	if len(cards) == 0 || cards[0].Eyebrow != "YOUR YEAR IN NUMBERS" {
		t.Fatalf("expected the numbers card first, got %+v", cards)
	}
	if lines := strings.Join(cards[0].Lines, " "); !strings.Contains(lines, "4th of 63") {
		t.Errorf("numbers card does not place the person: %q", lines)
	}
}

// TestThinYearDropsCards: a server two weeks old has no streak, no second
// month and no mood worth a card, and must still get a Wrapped rather than a
// page of blanks or a crash.
func TestThinYearDropsCards(t *testing.T) {
	thin := &facts{
		Options:  Options{GuildID: "g", Year: 2026},
		Messages: 240, People: 4, Channels: 2, Days: 11,
		ByMonth:    series("%02d", 1, 1, 240),
		Posters:    named("poster", 2, 120),
		BusiestDay: count{Key: "2026-01-09", Value: 60},
		Streak:     count{Key: "u1", Value: 3},
	}
	cards := deck(thin, resolver())
	if len(cards) == 0 {
		t.Fatal("a thin year produced no cards at all")
	}
	for _, card := range cards {
		switch card.Eyebrow {
		case "MONTH BY MONTH", "THE SERVER CLOCK", "THE LONGEST STREAK",
			"HOW THE SERVER SOUNDED", "EMOJI OF THE YEAR", "WORD OF THE YEAR",
			"THE MOST-LIKED MESSAGE", "THE AWARDS", "TWO OF A KIND",
			"ROOMS THAT RHYME", "WHAT THE SERVER KEPT COMING BACK TO",
			"THE MONOLOGUE", "ODDS AND ENDS":
			t.Errorf("a year with no %s data still drew that card", card.Eyebrow)
		}
	}
}

// TestNoYearAtAll: every helper indexes into a slice the queries may have
// returned empty, and the first run of a brand-new guild is exactly that.
func TestNoYearAtAll(t *testing.T) {
	bare := &facts{Options: Options{GuildID: "g", Year: 2026}, Messages: 1, Days: 1, People: 1}
	for _, card := range deck(bare, resolver()) {
		if _, err := card.HTML(); err != nil {
			t.Errorf("the %q card does not render: %v", card.Eyebrow, err)
		}
	}
}

// TestBarsLeaveAFloor: a column of zero height is a hole in the chart rather
// than a quiet hour, and the server clock has four of them every night.
func TestBarsLeaveAFloor(t *testing.T) {
	drawn := bars([]count{{Value: 100}, {Value: 0}, {Value: 50}}, 0,
		func(int, count) string { return "" })
	if drawn[1].Share <= 0 {
		t.Errorf("an empty column has no height: %v", drawn[1])
	}
	if drawn[0].Share != 1 {
		t.Errorf("the tallest column is %v, want a full 1", drawn[0].Share)
	}
	if !drawn[0].Peak || drawn[2].Peak {
		t.Errorf("the peak is on the wrong column: %v", drawn)
	}
}

func TestOrdinal(t *testing.T) {
	for n, want := range map[int]string{
		1: "1st", 2: "2nd", 3: "3rd", 4: "4th",
		11: "11th", 12: "12th", 13: "13th",
		21: "21st", 22: "22nd", 23: "23rd",
		111: "111th", 1021: "1,021st",
	} {
		if got := ordinal(n); got != want {
			t.Errorf("ordinal(%d) = %q, want %q", n, got, want)
		}
	}
}

// TestPersonalDeckRanksEverybodyElse: the server's closest-pair card has no
// meaning scoped to one person, so it becomes a ranking of everyone against
// them, and the nearest one is the headline rather than the first row.
func TestPersonalDeckRanksEverybodyElse(t *testing.T) {
	for _, card := range deck(personalYear(), resolver()) {
		if card.Eyebrow != "YOU SOUND LIKE" {
			continue
		}
		if card.Headline != "other1" {
			t.Errorf("headline is %q, want the nearest person", card.Headline)
		}
		if len(card.Rows) == 0 || card.Rows[0].Rank != 2 {
			t.Errorf("runners-up start at %+v, want rank 2", card.Rows)
		}
		for _, row := range card.Rows {
			if row.Label == card.Headline {
				t.Error("the nearest person is both the headline and a row")
			}
			// A bar here would be four identical bars or a hairsbreadth
			// stretched to look like a landslide; see the card.
			if row.Share != 0 {
				t.Errorf("row %q was given a bar: %v", row.Label, row.Share)
			}
		}
		return
	}
	t.Error("a personal Wrapped has no counterpart card")
}

// TestDefaultYear: the command ran for the first time at 00:49 on the first of
// January and reported that nothing had been posted, because the year it
// defaulted to was forty-nine minutes old.
func TestDefaultYear(t *testing.T) {
	for _, c := range []struct {
		when time.Time
		want int
	}{
		{time.Date(2027, time.January, 1, 0, 49, 0, 0, time.UTC), 2026},
		{time.Date(2027, time.January, 31, 23, 59, 0, 0, time.UTC), 2026},
		{time.Date(2027, time.February, 1, 0, 0, 0, 0, time.UTC), 2027},
		{time.Date(2027, time.December, 31, 23, 0, 0, 0, time.UTC), 2027},
	} {
		if got := DefaultYear(c.when); got != c.want {
			t.Errorf("on %s the default year is %d, want %d",
				c.when.Format("2 Jan 15:04"), got, c.want)
		}
	}
}

// TestDaysSoFar: a year in progress has fewer days in it than the calendar
// says, and counting against 365 in March reports a busy server as having been
// quiet for ten months.
func TestDaysSoFar(t *testing.T) {
	if got := (Options{Year: 2024}).daysSoFar(); got != 366 {
		t.Errorf("a finished leap year has %d days so far, want 366", got)
	}
	if got := (Options{Year: 1999}).daysSoFar(); got != 365 {
		t.Errorf("a finished year has %d days so far, want 365", got)
	}
	// A year that has not started cannot have had none of it elapse, because a
	// zero would be divided by somewhere else.
	if got := (Options{Year: time.Now().Year() + 5}).daysSoFar(); got != 1 {
		t.Errorf("an unstarted year has %d days so far, want 1", got)
	}
	now := (Options{Year: time.Now().Year()}).daysSoFar()
	if now < 1 || now > 366 {
		t.Errorf("this year has %d days so far, which is not a number of days", now)
	}
}

// TestYearLength: one year in four has 366 days, and a card that says "on 366
// of the year's 365 days" is a card nobody trusts again.
func TestYearLength(t *testing.T) {
	if got := (Options{Year: 2024}).yearLength(); got != 366 {
		t.Errorf("2024 had %d days, want 366", got)
	}
	if got := (Options{Year: 2026}).yearLength(); got != 365 {
		t.Errorf("2026 had %d days, want 365", got)
	}
}
