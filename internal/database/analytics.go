package database

import (
	"fmt"
	"strings"
	"time"
)

// maxAnalyticsRows caps how many embeddings one chart pulls out of DuckDB.
//
// A full guild is over a million vectors of 384 float32s, which is more than 1.5
// GiB on the wire and far more than this process should hold to draw a picture.
// Every chart is scoped to a date range, so in practice the cap only bites on a
// very wide custom range, and when it does the most recent messages are the ones
// kept — a projection of the last 200k messages is a fair answer to a question
// about the whole history, where being killed is not.
const maxAnalyticsRows = 200000

// groupColumns are the columns a vector may be grouped by. The grouping column
// is interpolated into the query text rather than bound, because a column name
// cannot be a parameter, so it is resolved through this map and never taken from
// the caller verbatim.
var groupColumns = map[string]string{
	"user":    "author_id",
	"channel": "channel_id",
}

// LabeledVector is the mean embedding of one group of messages, with the number
// of messages that went into it.
type LabeledVector struct {
	// Label is the raw grouping key: an author or channel id, not a display name.
	Label  string
	Count  int
	Vector []float32
}

// SampledEmbedding is one message's vector with the fields a chart groups or
// annotates it by.
type SampledEmbedding struct {
	ID        string
	AuthorID  string
	ChannelID string
	Content   string
	Date      time.Time
	Vector    []float32
}

// GroupCentroids returns the mean embedding per user or per channel over a date
// range.
//
// The mean is accumulated as rows stream in rather than by collecting the
// vectors first, so the memory held is proportional to the number of groups
// (tens) rather than the number of messages (up to maxAnalyticsRows). Only
// embeddings from the given model are included, since vectors from different
// models are not comparable and may not even share a dimension.
func GroupCentroids(guildID, group string, start, end time.Time, model string, scope Scope) ([]LabeledVector, error) {
	column, ok := groupColumns[group]
	if !ok {
		return nil, fmt.Errorf("cannot group embeddings by %q", group)
	}

	query := fmt.Sprintf(`
		SELECT m.%s, e.embedding
		FROM message_embeddings e
		JOIN latest_messages m ON m.id = e.id
		WHERE m.guild_id = ? AND e.model = ?
		  AND m.date BETWEEN ? AND ?
		  AND m.%s IS NOT NULL AND m.%s != ''%s
		ORDER BY m.date DESC
		LIMIT %d`, column, column, column, scope.Clause("m", ""), maxAnalyticsRows)

	rows, err := duckdbClient.Query(query, guildID, model, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	// Insertion order is kept so the output does not reshuffle between runs of
	// the same chart, which a bare map iteration would do.
	sums := map[string][]float64{}
	counts := map[string]int{}
	var order []string

	for rows.Next() {
		var label string
		var raw any
		if err := rows.Scan(&label, &raw); err != nil {
			return nil, err
		}
		vec, err := toFloat32Slice(raw)
		if err != nil {
			return nil, err
		}
		sum, seen := sums[label]
		if !seen {
			sum = make([]float64, len(vec))
			order = append(order, label)
		}
		// A model change mid-range would land here with a different dimension.
		// Skipping is right: the WHERE already pins one model, so this can only
		// mean a malformed row, and one bad row should not fail the chart.
		if len(sum) != len(vec) {
			continue
		}
		for i, v := range vec {
			sum[i] += float64(v)
		}
		sums[label], counts[label] = sum, counts[label]+1
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	centroids := make([]LabeledVector, 0, len(order))
	for _, label := range order {
		sum, count := sums[label], counts[label]
		mean := make([]float32, len(sum))
		for i, v := range sum {
			mean[i] = float32(v / float64(count))
		}
		centroids = append(centroids, LabeledVector{Label: label, Count: count, Vector: mean})
	}
	return centroids, nil
}

// SampleEmbeddings returns up to limit message vectors from a date range, for
// the charts that project or cluster individual messages rather than aggregates.
//
// DuckDB's reservoir sampling is used instead of ORDER BY random(), which would
// sort the whole table to throw almost all of it away. The consequence is that
// the sample differs between renders of the same chart; for a cloud of points
// that is immaterial, and it avoids pinning the result to whichever messages
// happen to be newest.
//
// The sample is taken from a subquery rather than written at the end of the
// filtered SELECT, because in DuckDB a USING SAMPLE written there is applied
// before the WHERE clause, not after it. Asking for 1500 rows of one guild's
// last year took 1500 rows of the whole table first and then filtered them,
// which left 247 — a sixth of what every chart downstream was told it had, and
// far less again once a user or channel filter was added. The subquery makes
// the sample the last thing that happens.
func SampleEmbeddings(guildID string, start, end time.Time, model string, limit int, scope Scope) ([]SampledEmbedding, error) {
	return sampleEmbeddings(guildID, start, end, model, limit, scope, "")
}

// RepeatableSampleEmbeddings takes the same sample every time it is asked the
// same question, which SampleEmbeddings deliberately does not.
//
// For a cloud of points the difference does not matter and a fresh sample is
// better. For a Wrapped it does: the sample is reduced to five topics written
// out in words, and a reader who runs the command twice and gets two different
// answers about their own year has every reason to believe neither.
//
// Not reservoir sampling with REPEATABLE, which was tried first and is only
// repeatable inside one session: the scan runs on several threads and which
// rows reach the reservoir in which order differs between processes, so two
// runs of the bot sampled differently however the seed was set. Ordering by a
// hash of the message id is deterministic everywhere, is as arbitrary a choice
// of messages as a random one, and on a year of this size costs under a
// second — the sort is a top-N heap, not a sort of the table.
func RepeatableSampleEmbeddings(guildID string, start, end time.Time, model string, limit int, scope Scope, seed int) ([]SampledEmbedding, error) {
	return sampleEmbeddings(guildID, start, end, model, limit, scope, fmt.Sprint(seed))
}

func sampleEmbeddings(guildID string, start, end time.Time, model string, limit int, scope Scope, seed string) ([]SampledEmbedding, error) {
	if limit <= 0 || limit > maxAnalyticsRows {
		limit = maxAnalyticsRows
	}
	// Seeded callers get a stable, arbitrary slice; everyone else gets a fresh
	// reservoir sample, for the reasons in the two doc comments above.
	pick := fmt.Sprintf(") USING SAMPLE reservoir(%d ROWS)", limit)
	if seed != "" {
		pick = fmt.Sprintf(" ORDER BY hash(m.id || '%s') LIMIT %d)",
			strings.ReplaceAll(seed, "'", "''"), limit)
	}
	query := fmt.Sprintf(`
		SELECT * FROM (
			SELECT m.id, COALESCE(m.author_id, '') AS author_id,
			       COALESCE(m.channel_id, '') AS channel_id,
			       COALESCE(m.content, '') AS content, m.date, e.embedding
			FROM message_embeddings e
			JOIN latest_messages m ON m.id = e.id
			WHERE m.guild_id = ? AND e.model = ?
			  AND m.date BETWEEN ? AND ?
			  AND m.content IS NOT NULL AND m.content != ''%s
		%s`, scope.Clause("m", ""), pick)

	rows, err := duckdbClient.Query(query, guildID, model, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sampled []SampledEmbedding
	for rows.Next() {
		var s SampledEmbedding
		var raw any
		if err := rows.Scan(&s.ID, &s.AuthorID, &s.ChannelID, &s.Content, &s.Date, &raw); err != nil {
			return nil, err
		}
		if s.Vector, err = toFloat32Slice(raw); err != nil {
			return nil, err
		}
		sampled = append(sampled, s)
	}
	return sampled, rows.Err()
}

// toFloat32Slice converts a scanned DuckDB FLOAT[] into a vector.
//
// The driver hands a LIST column back as []any of float32; there is no scan
// target that takes it directly, so the conversion is explicit.
func toFloat32Slice(raw any) ([]float32, error) {
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("expected a list for an embedding, got %T", raw)
	}
	vec := make([]float32, len(list))
	for i, v := range list {
		f, ok := v.(float32)
		if !ok {
			return nil, fmt.Errorf("expected float32 in an embedding, got %T", v)
		}
		vec[i] = f
	}
	return vec, nil
}

// DayValue is one day's aggregate, with the day as a YYYY-MM-DD string so it can
// go straight onto a category axis.
type DayValue struct {
	Day   string
	Value float64
}

// DailySemanticNovelty returns, per day, how far that day's messages sat from
// the given reference vector on average, as a cosine distance in [0, 2].
//
// The reference is normally the guild's overall centroid, so a high day is one
// where the conversation went somewhere it does not usually go. The vector is
// inlined as a literal because DuckDB cannot bind a list parameter; it is built
// from float32s by floatSliceToList, so nothing caller-controlled reaches the
// query text.
func DailySemanticNovelty(guildID string, start, end time.Time, model string, reference []float32, scope Scope) ([]DayValue, error) {
	if len(reference) == 0 {
		return nil, fmt.Errorf("no reference vector to measure novelty against")
	}
	query := fmt.Sprintf(`
		SELECT strftime('%%Y-%%m-%%d', m.date) AS day,
		       AVG(1 - list_cosine_similarity(e.embedding, %s::FLOAT[])) AS novelty
		FROM message_embeddings e
		JOIN latest_messages m ON m.id = e.id
		WHERE m.guild_id = ? AND e.model = ?
		  AND m.date BETWEEN ? AND ?%s
		GROUP BY day
		ORDER BY day ASC`, floatSliceToList(reference), scope.Clause("m", ""))

	rows, err := duckdbClient.Query(query, guildID, model, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []DayValue
	for rows.Next() {
		var d DayValue
		if err := rows.Scan(&d.Day, &d.Value); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
