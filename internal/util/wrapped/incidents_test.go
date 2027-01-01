package wrapped

import (
	"strings"
	"testing"
)

func TestIncidentMultiple(t *testing.T) {
	i := incident{Messages: 1338, Typical: 5.5}
	if got := i.Multiple(); got != 243.27272727272728 {
		t.Errorf("Multiple = %v", got)
	}
	// A room with no ordinary day to compare against reports no multiple
	// rather than dividing by zero and rendering "+Inf× an ordinary day".
	if got := (incident{Messages: 100}).Multiple(); got != 0 {
		t.Errorf("Multiple with no baseline = %v", got)
	}
}

func TestIncidentNeedsADate(t *testing.T) {
	card, ok := find(deck(fullYear(), resolver()), "THE INCIDENT")
	if !ok {
		t.Fatal("no incident card on a full year")
	}
	if !strings.Contains(card.Unit, "21 September") {
		t.Errorf("incident unit is %q", card.Unit)
	}
	if !strings.Contains(card.Lines[0], "243×") {
		t.Errorf("incident lines are %q", card.Lines)
	}

	f := fullYear()
	f.Incident.Day = "the autumn"
	if _, ok := find(deck(f, resolver()), "THE INCIDENT"); ok {
		t.Error("built an incident card from a date that does not parse")
	}
}

// Whoever the Wrapped is about goes first, so the card reads as something they
// did rather than something that happened near them. The subject can be on
// either side of the stored pair.
func TestArgumentPutsYouFirst(t *testing.T) {
	server, ok := find(deck(fullYear(), resolver()), "THE ARGUMENT")
	if !ok {
		t.Fatal("no argument card on a full year")
	}
	if !strings.Contains(server.Unit, "u8 and u14") {
		t.Errorf("server argument unit is %q", server.Unit)
	}

	for _, id := range []string{"u8", "u14"} {
		f := personalYear()
		f.UserID = id
		card, ok := find(deck(f, resolver()), "YOUR LONGEST EXCHANGE")
		if !ok {
			t.Fatalf("no exchange card for %s", id)
		}
		if !strings.HasPrefix(card.Unit, "messages between you and ") {
			t.Errorf("as %s the unit reads %q", id, card.Unit)
		}
		if strings.Contains(card.Unit, "you and you") {
			t.Errorf("as %s the card has you arguing with yourself", id)
		}
	}
}

// Both versions have to make it onto the card: the number of edits without the
// before and after is a statistic, and the before and after is the joke.
func TestCoverUpShowsBothVersions(t *testing.T) {
	card, ok := find(deck(fullYear(), resolver()), "THE COVER-UP")
	if !ok {
		t.Fatal("no cover-up card on a full year")
	}
	if card.Quote != "le coq au Chocolat" {
		t.Errorf("cover-up quotes %q", card.Quote)
	}
	if !strings.Contains(strings.Join(card.Lines, "|"), "avec le sauce jack") {
		t.Errorf("the rewritten version is missing: %q", card.Lines)
	}
	// Versions counts rows, edits counts changes, and a card that says "4
	// edits later" about four versions has counted the original as an edit.
	if !strings.HasPrefix(card.Lines[0], "3 edits later") {
		t.Errorf("cover-up first line is %q", card.Lines[0])
	}

	f := fullYear()
	f.CoverUp.Last = ""
	if _, ok := find(deck(f, resolver()), "THE COVER-UP"); ok {
		t.Error("built a cover-up card with nothing to compare against")
	}
}

// Every card that reprints somebody's words goes through the same filters.
// Missing one of them on one card is the failure this guards: the mood labels
// and the two patterns all have to be in the predicate.
func TestQuotableAppliesEveryFilter(t *testing.T) {
	got := quotable("m.content", "m.id")
	for _, want := range []string{
		"m.content NOT LIKE '%http%'",
		"m.content NOT LIKE '%<@%'",
		"m.content NOT LIKE '%<:%'",
		selfHarm,
		slurs,
		"mm.id = m.id",
		"'grief'",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("quotable is missing %q:\n%s", want, got)
		}
	}
}
