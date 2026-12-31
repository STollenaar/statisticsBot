package wrapped

import (
	"fmt"
	"strings"
	"testing"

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
		"WORD OF THE YEAR", "THE MOST-LIKED MESSAGE", "THE AWARDS",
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
	return f
}

// TestPersonalDeckDropsWhatIsNotAboutYou: the podium and the awards are
// comparisons between people, and both are meaningless in a Wrapped scoped to
// one of them — the queries behind them would be that person against
// themselves.
func TestPersonalDeckDropsWhatIsNotAboutYou(t *testing.T) {
	for _, card := range deck(personalYear(), resolver()) {
		switch card.Eyebrow {
		case "WHO DID THE TALKING", "THE AWARDS":
			t.Errorf("a personal Wrapped should not have the %q card", card.Eyebrow)
		}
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
			"THE MOST-LIKED MESSAGE", "THE AWARDS":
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
