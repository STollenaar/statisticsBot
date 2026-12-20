package database

import (
	"fmt"
	"log/slog"
	"strings"
)

// Scope narrows a query to particular authors and channels — the two optional
// filters on the /plot form.
//
// It travels as one value because every analytics query needs the same pair,
// and because threading two string slices through each of them invites exactly
// the mistake that was there before: a query that quietly ignored both.
type Scope struct {
	Users    []string
	Channels []string
}

// Empty reports whether the scope narrows anything.
func (s Scope) Empty() bool {
	return len(s.Users) == 0 && len(s.Channels) == 0
}

// Clause renders the scope as SQL predicates to append to a WHERE clause,
// beginning with AND, or "" when nothing is selected.
//
// alias is the table qualifier, "" for an unaliased table. userColumn is the
// column holding the person the filter means: on bot_messages that is
// interaction_author_id, because author_id there is the bot that answered.
// Filtering a bot-interaction chart by author_id matched the bot against a list
// of people and returned nothing at all, every time.
func (s Scope) Clause(alias, userColumn string) string {
	predicates := s.Predicates(alias, userColumn)
	if len(predicates) == 0 {
		return ""
	}
	return " AND " + strings.Join(predicates, " AND ")
}

// Predicates is Clause as its separate conditions, for callers assembling a
// WHERE clause of their own.
func (s Scope) Predicates(alias, userColumn string) []string {
	if userColumn == "" {
		userColumn = "author_id"
	}
	if alias != "" {
		alias += "."
	}
	var predicates []string
	if p := in(alias+userColumn, s.Users); p != "" {
		predicates = append(predicates, p)
	}
	if p := in(alias+"channel_id", s.Channels); p != "" {
		predicates = append(predicates, p)
	}
	return predicates
}

// in renders one IN predicate, or "" when nothing was selected for it.
//
// If ids were selected and none of them survive validation, the predicate is
// FALSE rather than absent: the only way that happens is a bug upstream of
// here, and a filter that silently widens to everything would answer a
// different question than the one asked, with nothing on screen to say so. An
// empty chart at least reports itself.
func in(column string, ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	list := idList(ids)
	if list == "" {
		slog.Warn("none of the selected ids are snowflakes; filtering everything out",
			slog.String("column", column), slog.Int("count", len(ids)))
		return "FALSE"
	}
	return fmt.Sprintf("%s IN (%s)", column, list)
}

// idList renders Discord ids as a quoted SQL list.
//
// Quoted, because the id columns are VARCHAR: an unquoted snowflake is an
// integer literal, which makes DuckDB cast the column on every row to compare
// it, and makes the query fail outright against any id that is not all digits.
//
// Anything that is not a snowflake is dropped rather than escaped. These come
// from Discord's own user and channel pickers, so a non-snowflake means
// something is wrong rather than that someone typed oddly, and dropping it
// keeps the interpolation provably free of anything that could close a quote.
func idList(ids []string) string {
	quoted := make([]string, 0, len(ids))
	for _, id := range ids {
		if !isSnowflake(id) {
			continue
		}
		quoted = append(quoted, "'"+id+"'")
	}
	return strings.Join(quoted, ", ")
}

// isSnowflake reports whether an id is a plain run of digits of the length
// Discord issues.
func isSnowflake(id string) bool {
	if len(id) < 17 || len(id) > 20 {
		return false
	}
	for _, r := range id {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
