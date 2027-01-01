package wrapped

import (
	"strings"
	"testing"
)

func TestLeaderPicksTheTop(t *testing.T) {
	stats := []stat{
		{author: "a", shouted: 3, laughed: 90},
		{author: "b", shouted: 12, laughed: 1},
		{author: "c", shouted: 12, laughed: 40},
	}
	if got := leader(stats, func(s stat) float64 { return s.laughed }); got.Key != "a" {
		t.Errorf("the biggest laugher is %q, want a", got.Key)
	}
	// A tie keeps the first, so the answer does not depend on row order
	// coming back from DuckDB.
	if got := leader(stats, func(s stat) float64 { return s.shouted }); got.Key != "b" {
		t.Errorf("a tie went to %q, want the first of them, b", got.Key)
	}
	// Nobody did it at all: the row is left out rather than awarded to
	// whoever happens to be first with a zero.
	if got := leader(stats, func(s stat) float64 { return s.edited }); got.Key != "" {
		t.Errorf("awarded something nobody did to %q", got.Key)
	}
	if got := leader(nil, func(s stat) float64 { return s.asked }); got.Key != "" {
		t.Errorf("awarded something out of an empty year to %q", got.Key)
	}
}

// TestOddsAndEndsTurnsAround: on the server's card the answer is who, and
// scoped to one person the who is always the same and the number is the point,
// so the two halves of every row swap over.
func TestOddsAndEndsTurnsAround(t *testing.T) {
	server := builder{facts: fullYear(), names: resolver()}.oddsAndEnds()
	if server == nil {
		t.Fatal("a full year produced no odds and ends")
	}
	for _, row := range server.Rows {
		if row.Rank != -1 {
			t.Errorf("row %q is numbered; these are not a ranking", row.Label)
		}
		if row.Value == "" || row.Label == "" {
			t.Errorf("half-empty row: %+v", row)
		}
	}
	if server.Rows[0].Value != "u2" {
		t.Errorf("the server card answers %q, want the person", server.Rows[0].Value)
	}

	personal := builder{facts: personalYear(), names: resolver()}.oddsAndEnds()
	if personal == nil {
		t.Fatal("a personal year produced no odds and ends")
	}
	if personal.Rows[0].Value != "286" {
		t.Errorf("the personal card answers %q, want the number", personal.Rows[0].Value)
	}
}

// TestMonologueNeedsToBeOne: three messages in a row is somebody finishing a
// thought, and a card about it is a card about nothing.
func TestMonologueNeedsToBeOne(t *testing.T) {
	short := fullYear()
	short.Monologue = count{Key: "u4", Value: minMonologue - 1}
	if card := (builder{facts: short, names: resolver()}).monologue(); card != nil {
		t.Errorf("drew a monologue card for %v messages", short.Monologue.Value)
	}
	long := fullYear()
	card := (builder{facts: long, names: resolver()}).monologue()
	if card == nil || card.Headline != "80" {
		t.Fatalf("monologue card is %+v, want a headline of 80", card)
	}
	if len(card.Lines) != 1 || card.Lines[0] != "u4 in #c10, with nobody answering" {
		t.Errorf("monologue reads %q", card.Lines)
	}
}

// The three list cards were, at one point, visually identical: a sentence
// about a deed on the left and a name on the right, three times, with nothing
// telling a reader why any given row had landed on one card rather than
// another. The awards now carry titles, which is the difference.
func TestAwardsAreTitledAndTheOthersAreNot(t *testing.T) {
	cards := deck(fullYear(), resolver())

	awards, ok := find(cards, "THE AWARDS")
	if !ok {
		t.Fatal("no awards card on a full year")
	}
	for _, row := range awards.Rows {
		title, _, found := strings.Cut(row.Label, " · ")
		if !found {
			t.Errorf("award %q has no title", row.Label)
			continue
		}
		if !strings.HasPrefix(title, "THE ") || title != strings.ToUpper(title) {
			t.Errorf("award title %q is not a title", title)
		}
	}

	for _, eyebrow := range []string{"ODDS AND ENDS", "STRANGE SCENES"} {
		card, ok := find(cards, eyebrow)
		if !ok {
			t.Fatalf("no %s card on a full year", eyebrow)
		}
		for _, row := range card.Rows {
			if strings.Contains(row.Label, " · ") {
				t.Errorf("%s row %q is formatted like an award", eyebrow, row.Label)
			}
		}
	}
}

// Two cards for one fact: the cover-up card is the most-rewritten message with
// the before and after shown, so the odds-and-ends row counting that same
// message's versions is the worse telling of it and steps aside.
func TestRewriteRowYieldsToTheCoverUp(t *testing.T) {
	withCard, ok := find(deck(fullYear(), resolver()), "ODDS AND ENDS")
	if !ok {
		t.Fatal("no odds and ends card")
	}
	if labels := rowLabels(withCard); strings.Contains(labels, "Rewrote one message") {
		t.Errorf("the rewrite row survived alongside the cover-up card:\n%s", labels)
	}

	// Without a cover-up to defer to, the count is the only telling there is
	// and the row comes back.
	f := fullYear()
	f.CoverUp = coverUp{}
	without, ok := find(deck(f, resolver()), "ODDS AND ENDS")
	if !ok {
		t.Fatal("no odds and ends card without a cover-up")
	}
	if labels := rowLabels(without); !strings.Contains(labels, "Rewrote one message 8 times") {
		t.Errorf("the rewrite row went missing with no cover-up to replace it:\n%s", labels)
	}
}

// "Collected" was the awards card's word for the person who drew the most
// reactions all year. Reusing it for one message drawing many different ones
// made two unrelated rows read as the same fact.
func TestReactionRowsDoNotShareTheirWording(t *testing.T) {
	cards := deck(fullYear(), resolver())
	scenes, _ := find(cards, "STRANGE SCENES")
	if strings.Contains(rowLabels(scenes), "Collected") {
		t.Errorf("strange scenes reuses the awards card's wording:\n%s",
			rowLabels(scenes))
	}
}

func rowLabels(card Card) string {
	var out []string
	for _, row := range card.Rows {
		out = append(out, row.Label)
	}
	return strings.Join(out, "\n")
}
