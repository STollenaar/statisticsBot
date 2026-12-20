package database

import (
	"strings"
	"testing"
)

const (
	someUser    = "100000000000000001"
	otherUser   = "100000000000000002"
	someChannel = "200000000000000001"
)

func TestScopePredicates(t *testing.T) {
	for _, tc := range []struct {
		name       string
		scope      Scope
		alias      string
		userColumn string
		want       []string
	}{
		{
			name: "nothing selected narrows nothing",
		},
		{
			name:  "ids are quoted, because the columns are text",
			scope: Scope{Users: []string{someUser, otherUser}},
			want:  []string{"author_id IN ('100000000000000001', '100000000000000002')"},
		},
		{
			name:  "both filters",
			scope: Scope{Users: []string{someUser}, Channels: []string{someChannel}},
			want: []string{
				"author_id IN ('100000000000000001')",
				"channel_id IN ('200000000000000001')",
			},
		},
		{
			name:  "qualified by the table alias",
			scope: Scope{Channels: []string{someChannel}},
			alias: "m",
			want:  []string{"m.channel_id IN ('200000000000000001')"},
		},
		{
			// On bot_messages author_id is the bot, so the user filter has to
			// point at the column holding the person who invoked it.
			name:       "the user column can be named",
			scope:      Scope{Users: []string{someUser}},
			userColumn: "interaction_author_id",
			want:       []string{"interaction_author_id IN ('100000000000000001')"},
		},
		{
			// Fails closed: a selection that cannot be honoured must not widen
			// silently into "everyone".
			name:  "ids that are not snowflakes match nothing",
			scope: Scope{Users: []string{"'; DROP TABLE messages; --"}},
			want:  []string{"FALSE"},
		},
		{
			name:  "a partly valid selection keeps what is valid",
			scope: Scope{Users: []string{someUser, "not-an-id"}},
			want:  []string{"author_id IN ('100000000000000001')"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.scope.Predicates(tc.alias, tc.userColumn)
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("got %q, want %q", got[i], tc.want[i])
				}
			}
			for _, p := range got {
				// Whatever went in, nothing that could end a string literal
				// early may come out.
				if strings.Count(p, "'")%2 != 0 || strings.Contains(p, ";") {
					t.Errorf("predicate is not a closed expression: %q", p)
				}
			}
		})
	}
}

func TestScopeEmpty(t *testing.T) {
	if !(Scope{}).Empty() {
		t.Error("an unset scope is not empty")
	}
	if (Scope{Users: []string{someUser}}).Empty() {
		t.Error("a scope with a user is empty")
	}
}

func TestIsSnowflake(t *testing.T) {
	for _, id := range []string{someUser, "123456789012345678", "12345678901234567890"} {
		if !isSnowflake(id) {
			t.Errorf("%q rejected", id)
		}
	}
	for _, id := range []string{"", "123", "u1", "1234567890123456789012", "12345678901234567a"} {
		if isSnowflake(id) {
			t.Errorf("%q accepted", id)
		}
	}
}
