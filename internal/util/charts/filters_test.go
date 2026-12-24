package charts

import (
	"fmt"
	"testing"
	"time"

	"github.com/stollenaar/statisticsbot/internal/database"
	"github.com/stollenaar/statisticsbot/internal/embeddings"
)

// The /plot form's two optional filters. Seeded with real snowflakes, because
// the ids used to be interpolated into the SQL unquoted and so only worked for
// values that happened to parse as integers.
const (
	filterGuild = "900000000000000001"
	filterUserA = "100000000000000001"
	filterUserB = "100000000000000002"
	filterBot   = "300000000000000009"
	filterChanA = "200000000000000001"
	filterChanB = "200000000000000002"
)

// seedFiltered writes 40 messages: 20 per user, 20 per channel, 10 in each
// combination, with each user posting only on alternate days. Every message has
// a reaction, a mood, a bot reply, and an embedding pointing one of two ways
// depending on who wrote it.
func seedFiltered(t *testing.T) {
	t.Helper()
	users := []string{filterUserA, filterUserB}
	channels := []string{filterChanA, filterChanB}
	for i := range 40 {
		id := fmt.Sprintf("f%d", i)
		user, channel := users[i%2], channels[(i/2)%2]
		date := time.Now().AddDate(0, 0, -(i % 10))

		exec(t, `INSERT INTO messages (id, guild_id, channel_id, author_id, content, date, version)
			VALUES (?, ?, ?, ?, ?, ?, 1) ON CONFLICT DO NOTHING`,
			id, filterGuild, channel, user, fmt.Sprintf("filtered %d", i), date)
		exec(t, `INSERT INTO reactions (id, guild_id, channel_id, author_id, reaction, date)
			VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
			id, filterGuild, channel, user, "thumbsup", date)
		// author_id is the bot; interaction_author_id is the person.
		exec(t, `INSERT INTO bot_messages
			(id, guild_id, channel_id, author_id, interaction_author_id, content, date, version)
			VALUES (?, ?, ?, ?, ?, ?, ?, 1) ON CONFLICT DO NOTHING`,
			"fb"+id, filterGuild, channel, filterBot, user, "reply", date)
		if err := database.SaveMessageMood(id, "test-mood", "joy", 0.9, []float32{0.1}); err != nil {
			t.Fatalf("seeding mood: %v", err)
		}
		vec := []float32{0.1, 0.2, 0.3, 0.4}
		if user == filterUserA {
			vec[0] += 1
		} else {
			vec[2] += 1
		}
		if err := database.SaveMessageEmbedding(id, embeddings.ModelName(), vec); err != nil {
			t.Fatalf("seeding embedding: %v", err)
		}
	}
}

func filteredRows(t *testing.T, c *ChartTracker) ([]*ChartData, error) {
	t.Helper()
	// A nil client is what the debug paths use too: the name resolver falls
	// back to raw ids, which is what these assertions are written against.
	return c.getData(nil)
}

func total(data []*ChartData) float64 {
	var sum float64
	for _, d := range data {
		sum += d.Value
	}
	return sum
}

func keys(data []*ChartData) []string {
	var out []string
	for _, d := range data {
		if !contains(out, d.Xaxes) {
			out = append(out, d.Xaxes)
		}
	}
	return out
}

func contains(haystack []string, needle string) bool {
	for _, s := range haystack {
		if s == needle {
			return true
		}
	}
	return false
}

// Selecting users or channels has to actually narrow the chart.
func TestFiltersNarrowTheData(t *testing.T) {
	seedFiltered(t)

	for _, tc := range []struct {
		name            string
		metric, groupBy string
		users, channels []string
		wantTotal       float64
		wantKeys        []string
	}{
		{
			name: "no filter sees everyone", metric: "message;count", groupBy: "single;user",
			wantTotal: 40, wantKeys: []string{filterUserA, filterUserB},
		},
		{
			name: "one user", metric: "message;count", groupBy: "single;user",
			users: []string{filterUserA}, wantTotal: 20, wantKeys: []string{filterUserA},
		},
		{
			name: "one channel", metric: "message;count", groupBy: "single;channel",
			channels: []string{filterChanA}, wantTotal: 20, wantKeys: []string{filterChanA},
		},
		{
			name: "both filters intersect", metric: "message;count", groupBy: "single;user",
			users: []string{filterUserA}, channels: []string{filterChanA},
			wantTotal: 10, wantKeys: []string{filterUserA},
		},
		{
			name: "reactions by the chosen user", metric: "reaction;count", groupBy: "single;user",
			users: []string{filterUserA}, wantTotal: 20, wantKeys: []string{filterUserA},
		},
		{
			name: "moods of the chosen user", metric: "mood;count", groupBy: "mood;label",
			users: []string{filterUserA}, wantTotal: 20, wantKeys: []string{"joy"},
		},
		{
			name: "moods in the chosen channel", metric: "mood;count", groupBy: "mood;label",
			channels: []string{filterChanA}, wantTotal: 20, wantKeys: []string{"joy"},
		},
		{
			// The regression this test exists for: on bot_messages author_id is
			// the bot, so filtering it by a list of people matched nothing and
			// the chart came back empty whenever a user was selected.
			name: "bot interactions by the chosen user", metric: "interaction;count",
			groupBy: "interaction;user", users: []string{filterUserA},
			wantTotal: 20, wantKeys: []string{filterUserA},
		},
		{
			name: "bot interactions in the chosen channel", metric: "interaction;count",
			groupBy: "interaction;user", channels: []string{filterChanA},
			wantTotal: 20, wantKeys: []string{filterUserA, filterUserB},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &ChartTracker{
				GuildID: filterGuild, ChartType: BarChart,
				Metric: GetMetricType(tc.metric), GroupBy: GetMetricType(tc.groupBy),
				DateRange: "30d", Users: tc.users, Channels: tc.channels,
			}
			data, err := filteredRows(t, c)
			if err != nil {
				t.Fatalf("query failed: %v", err)
			}
			if got := total(data); got != tc.wantTotal {
				t.Errorf("total %v, want %v", got, tc.wantTotal)
			}
			got := keys(data)
			if len(got) != len(tc.wantKeys) {
				t.Fatalf("keys %v, want %v", got, tc.wantKeys)
			}
			for _, want := range tc.wantKeys {
				if !contains(got, want) {
					t.Errorf("keys %v, want %v among them", got, want)
				}
			}
		})
	}
}

// The embedding-backed charts build their rows in Go rather than through
// buildQuery, and used to drop the filters on the floor: every one of them
// charted the whole guild however the form was set.
func TestFiltersReachTheSemanticCharts(t *testing.T) {
	seedFiltered(t)

	t.Run("novelty", func(t *testing.T) {
		all := &ChartTracker{
			GuildID: filterGuild, DateRange: "30d",
			Metric: GetMetricType("semantic;novelty"), GroupBy: GetMetricType("single;date"),
		}
		everyone, err := filteredRows(t, all)
		if err != nil {
			t.Fatal(err)
		}
		// Each user posts on alternate days only, so one user is half the days.
		one := *all
		one.Users = []string{filterUserA}
		filtered, err := filteredRows(t, &one)
		if err != nil {
			t.Fatal(err)
		}
		if len(everyone) != 10 {
			t.Fatalf("got %d days unfiltered, want 10", len(everyone))
		}
		if len(filtered) != 5 {
			t.Errorf("got %d days for one user, want 5: the filter did not reach the query",
				len(filtered))
		}
	})

	t.Run("clusters", func(t *testing.T) {
		c := &ChartTracker{
			GuildID: filterGuild, DateRange: "30d", ChartType: ScatterChart,
			Metric:  GetMetricType("semantic;cluster"),
			GroupBy: GetMetricType("semantic;message;true"),
			Users:   []string{filterUserA},
		}
		data, err := filteredRows(t, c)
		if err != nil {
			t.Fatal(err)
		}
		if len(data) != 20 {
			t.Errorf("projected %d messages for a user with 20, so the filter was ignored", len(data))
		}
	})

	t.Run("similarity of one user is reported, not crashed", func(t *testing.T) {
		c := &ChartTracker{
			GuildID: filterGuild, DateRange: "30d", ChartType: NetworkChart,
			Metric:  GetMetricType("semantic;similarity"),
			GroupBy: GetMetricType("semantic;user;true"),
			Users:   []string{filterUserA},
		}
		_, err := filteredRows(t, c)
		if err == nil {
			t.Fatal("comparing one user against nobody succeeded")
		}
		if !IsSelection(err) {
			t.Errorf("%q is not reported as the user's to fix, so the form hides it", err)
		}
		t.Logf("reported as: %v", err)
	})
}
