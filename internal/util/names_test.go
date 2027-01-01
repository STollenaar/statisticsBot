package util

import (
	"testing"
	"time"
)

// A resolver is often built before the work that will need it. /wrapped spends
// twenty seconds in the database between constructing one and asking it for the
// first name, and while the clock started at construction that whole budget was
// gone before a single request could leave the process: every lookup fell
// through to the raw snowflake, silently, with nothing in the logs.
func TestFetchClockStartsAtFirstFetch(t *testing.T) {
	r := NewNameResolver(nil, "1")
	r.budget = 50 * time.Millisecond

	time.Sleep(60 * time.Millisecond)

	if !r.mayFetch() {
		t.Fatal("a resolver that has not fetched anything refused its first fetch")
	}
	if !r.mayFetch() {
		t.Fatal("refused a second fetch inside the budget")
	}

	time.Sleep(60 * time.Millisecond)

	if r.mayFetch() {
		t.Error("kept fetching past the budget")
	}
}

func TestFetchCountIsCapped(t *testing.T) {
	r := NewNameResolver(nil, "1").Budget(3, time.Minute)

	for i := range 3 {
		if !r.mayFetch() {
			t.Fatalf("refused fetch %d of an allowance of 3", i+1)
		}
	}
	if r.mayFetch() {
		t.Error("allowed a fourth fetch against an allowance of 3")
	}
}

// Budget has to restart the clock as well as widen the allowance, or chaining it
// onto a resolver built earlier inherits the problem it exists to solve.
func TestBudgetRestartsTheClock(t *testing.T) {
	r := NewNameResolver(nil, "1")
	r.budget = time.Millisecond
	if !r.mayFetch() {
		t.Fatal("refused the first fetch")
	}
	time.Sleep(5 * time.Millisecond)
	if r.mayFetch() {
		t.Fatal("setup failed: the resolver was still inside its budget")
	}

	r.Budget(maxNameFetches, time.Minute)

	if !r.mayFetch() {
		t.Error("a widened budget did not restart the clock")
	}
}
