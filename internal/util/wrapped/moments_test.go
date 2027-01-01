package wrapped

import (
	"strings"
	"testing"
)

func find(cards []Card, eyebrow string) (Card, bool) {
	for _, card := range cards {
		if card.Eyebrow == eyebrow {
			return card, true
		}
	}
	return Card{}, false
}

func TestSpanPicksItsUnit(t *testing.T) {
	for _, c := range []struct {
		minutes float64
		want    string
	}{
		{1, "1 minute"},
		{97, "97 minutes"},
		{120, "2 hours"},
		{47 * 60, "47 hours"},
		{48 * 60, "2 days"},
		{109 * 24 * 60, "109 days"},
		// Days all the way up, with the thousands marked: the point of the
		// necromancy line is how absurd the number is, and "4 years" buries it.
		{1712 * 24 * 60, "1,712 days"},
	} {
		if got := span(c.minutes); got != c.want {
			t.Errorf("span(%v) = %q, want %q", c.minutes, got, c.want)
		}
	}
}

func TestMinuteLabelDropsTheYear(t *testing.T) {
	if got := minuteLabel("2026-05-28 16:19"); got != "16:19 on 28 May" {
		t.Errorf("minuteLabel = %q", got)
	}
	// A key the parser does not recognise comes back untouched rather than
	// panicking or rendering as the zero time.
	if got := minuteLabel("whenever"); got != "whenever" {
		t.Errorf("minuteLabel of junk = %q", got)
	}
}

// The server's edition names who did each thing; scoped to one person the who
// is always the same, so the number has to take the value column instead.
func TestStrangeScenesTurnsAround(t *testing.T) {
	server, ok := find(deck(fullYear(), resolver()), "STRANGE SCENES")
	if !ok {
		t.Fatal("no strange scenes card on a full year")
	}
	if got := server.Rows[0].Value; got != "u13" {
		t.Errorf("the server's first row values %q, want the person", got)
	}
	if !strings.Contains(server.Rows[0].Label, "1,712 days") {
		t.Errorf("the server's first row reads %q", server.Rows[0].Label)
	}

	personal, ok := find(deck(personalYear(), resolver()), "STRANGE SCENES")
	if !ok {
		t.Fatal("no strange scenes card on a personal year")
	}
	if got := personal.Rows[0].Value; got != "1,712 days" {
		t.Errorf("the personal first row values %q, want the number", got)
	}
}

// A quote sitting above a list of statistics needs a line saying what it is.
func TestStrangeScenesExplainsItsQuote(t *testing.T) {
	card, _ := find(deck(fullYear(), resolver()), "STRANGE SCENES")
	if card.Quote == "" {
		t.Fatal("the jinx example did not make it onto the card")
	}
	if len(card.Lines) == 0 {
		t.Error("the card quotes somebody and never says who or why")
	}
}

// Three rows is the floor: two facts under a heading promising strange scenes
// is a card that should not have been built.
func TestStrangeScenesNeedsEnoughToSay(t *testing.T) {
	f := fullYear()
	f.Jinx, f.BusiestMinute = count{}, count{}
	if card, ok := find(deck(f, resolver()), "STRANGE SCENES"); ok {
		t.Errorf("built a card from two facts: %+v", card.Rows)
	}
}

func TestSilenceNeedsWordsAndASpan(t *testing.T) {
	card, ok := find(deck(fullYear(), resolver()), "AND THEN NOTHING")
	if !ok {
		t.Fatal("no silence card on a full year")
	}
	if card.Headline != "109 days" || card.Quote == "" {
		t.Errorf("silence card is %q / %q", card.Headline, card.Quote)
	}

	// A room that went quiet with nothing quotable said last is not a card:
	// the whole point is the last thing anybody said.
	f := fullYear()
	f.Silence.Content = ""
	if _, ok := find(deck(f, resolver()), "AND THEN NOTHING"); ok {
		t.Error("built a silence card with no last words")
	}
}

// How many people said it is what separates a running joke from one person
// with a habit, and on a personal Wrapped the answer is always one.
func TestCatchphraseCountsVoicesOnlyForTheServer(t *testing.T) {
	server, _ := find(deck(fullYear(), resolver()), "WHAT THE SERVER KEPT SAYING")
	if len(server.Lines) != 2 || !strings.Contains(server.Lines[1], "29") {
		t.Errorf("server catchphrase lines are %q", server.Lines)
	}

	personal, ok := find(deck(personalYear(), resolver()), "WHAT YOU KEPT SAYING")
	if !ok {
		t.Fatal("no catchphrase card on a personal year")
	}
	if len(personal.Lines) != 1 {
		t.Errorf("personal catchphrase lines are %q, want only the count",
			personal.Lines)
	}
}

// Short quotes are set larger, or a three-word catchphrase is a small sentence
// adrift in an otherwise empty card.
func TestShortQuotesAreSetLarger(t *testing.T) {
	if got := quoteSize("hell yeah"); got != "short" {
		t.Errorf("quoteSize of a catchphrase = %q", got)
	}
	if got := quoteSize("I'm never 100% sure if this is cabin or Gavin thread"); got != "" {
		t.Errorf("quoteSize of a sentence = %q", got)
	}
	if got := quoteSize(""); got != "" {
		t.Errorf("quoteSize of nothing = %q", got)
	}
}
