package wrapped

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stollenaar/statisticsbot/internal/database"
)

// group is a centroid with a label, built big enough to clear semanticFloor.
func group(label string, vector ...float32) database.LabeledVector {
	return database.LabeledVector{Label: label, Count: semanticFloor, Vector: vector}
}

// TestSubstantialDropsTheTail: on any real server most people and most
// channels have a handful of messages, and a centroid over a handful of
// messages is one conversation rather than a summary of anybody.
func TestSubstantialDropsTheTail(t *testing.T) {
	kept := substantial([]database.LabeledVector{
		{Label: "busy", Count: semanticFloor, Vector: []float32{1, 0}},
		{Label: "quiet", Count: semanticFloor - 1, Vector: []float32{1, 0}},
		{Label: "empty", Count: semanticFloor + 100},
	})
	if len(kept) != 1 || kept[0].Label != "busy" {
		t.Errorf("kept %v, want only the busy one", labels(kept))
	}
}

func labels(groups []database.LabeledVector) []string {
	var out []string
	for _, g := range groups {
		out = append(out, g.Label)
	}
	return out
}

func TestClosestFindsThePair(t *testing.T) {
	// b and c point almost the same way; a is off at a right angle.
	got := closest([]database.LabeledVector{
		group("a", 1, 0),
		group("b", 0, 1),
		group("c", 0.02, 1),
	})
	if got.A != "b" || got.B != "c" {
		t.Errorf("closest pair is %s and %s, want b and c", got.A, got.B)
	}
	// Three groups make three pairs, which is the number the card quotes.
	if got.Of != 3 {
		t.Errorf("compared %d pairs, want 3", got.Of)
	}
	if !got.Found() {
		t.Error("a pair that was found reports itself as not found")
	}
}

// TestClosestWithNothingToCompare: a guild where only one person clears the
// floor has no pairs at all, and the card is dropped rather than drawn with
// one name in it.
func TestClosestWithNothingToCompare(t *testing.T) {
	if got := closest(nil); got.Found() {
		t.Errorf("found a pair in an empty set: %+v", got)
	}
	if got := closest([]database.LabeledVector{group("a", 1, 0)}); got.Found() {
		t.Errorf("found a pair among one group: %+v", got)
	}
}

// TestLonerIsMeasuredAgainstItsNearest, not against the average: somebody who
// shares a niche with exactly one other person is not the odd one out, however
// unlike the remaining sixty they are.
func TestLonerIsMeasuredAgainstItsNearest(t *testing.T) {
	got := loner([]database.LabeledVector{
		group("crowd1", 1, 0),
		group("crowd2", 1, 0.01),
		group("pair1", 0, 1),
		group("pair2", 0.01, 1),
		group("alone", 0.7, 0.71),
	})
	if got.Key != "alone" {
		t.Errorf("the odd one out is %q, want \"alone\"", got.Key)
	}
}

func TestLonerNeedsACrowd(t *testing.T) {
	if got := loner([]database.LabeledVector{group("a", 1, 0), group("b", 0, 1)}); got.Key != "" {
		t.Errorf("called %q a loner out of two", got.Key)
	}
}

func TestCounterpartsAreRankedAndExcludeYou(t *testing.T) {
	got := counterparts([]database.LabeledVector{
		group("me", 1, 0),
		group("near", 0.99, 0.1),
		group("far", 0, 1),
		group("middle", 0.7, 0.7),
	}, "me")
	var names []string
	for _, c := range got {
		names = append(names, c.Key)
	}
	if strings.Join(names, ",") != "near,middle,far" {
		t.Errorf("ranked %v, want near, middle, far", names)
	}
}

// TestCounterpartsOfAStranger: somebody below the floor has no centroid, so
// there is nothing to compare them against and the card has to be dropped
// rather than ranking the server against a nil vector.
func TestCounterpartsOfAStranger(t *testing.T) {
	if got := counterparts([]database.LabeledVector{group("a", 1, 0), group("b", 0, 1)}, "nobody"); got != nil {
		t.Errorf("ranked %v against somebody who is not there", got)
	}
}

// TestDistinctiveNamesACluster: the label has to come from what sets a cluster
// apart, not from what is simply common.
func TestDistinctiveNamesACluster(t *testing.T) {
	// Every message mentions "server", so it says nothing about any one
	// cluster. Only one cluster talks about money.
	money := repeat("the server went down talking money credit price", 40)
	chat := repeat("the server went down talking weather outside today", 40)

	label, strength := distinctive(money, [][]string{money, chat})
	for _, want := range []string{"money", "credit", "price"} {
		if !strings.Contains(label, want) {
			t.Errorf("label %q does not mention %q", label, want)
		}
	}
	if strings.Contains(label, "server") {
		t.Errorf("label %q is named after a word every cluster uses", label)
	}
	if strength <= 0 {
		t.Errorf("strength is %v, want more than nothing", strength)
	}
}

// TestDistinctiveRefusesABlandCluster: a cluster with no vocabulary of its own
// gets no label, and the card drops it rather than naming the year after a
// function word.
func TestDistinctiveRefusesABlandCluster(t *testing.T) {
	same := repeat("they went down there again and again today", 40)
	other := repeat("they went down there again and again today", 40)
	if label, _ := distinctive(same, [][]string{same, other}); label != "" {
		t.Errorf("named an undistinguished cluster %q", label)
	}
}

// TestWordsFilters keeps the two halves of a Wrapped agreeing on what a word
// is: long enough to matter, short enough to be real, and not a stopword.
func TestWordsFilters(t *testing.T) {
	got := words("The SERVER CREDIT is " + strings.Repeat("fa", 20) + " and that")
	for _, want := range []string{"server", "credit"} {
		if !got[want] {
			t.Errorf("%q was not picked out of the message", want)
		}
	}
	for _, unwanted := range []string{"the", "that", "and", strings.Repeat("fa", 20)} {
		if got[unwanted] {
			t.Errorf("%q should not count as a word", unwanted)
		}
	}
}

func repeat(line string, n int) []string {
	out := make([]string, n)
	for i := range out {
		// Varied slightly so a cluster is not literally one string n times.
		out[i] = fmt.Sprintf("%s %d", line, i)
	}
	return out
}
