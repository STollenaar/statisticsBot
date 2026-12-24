package charts

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-echarts/snapshot-chromedp/render"
	"github.com/stollenaar/statisticsbot/internal/database"
	"github.com/stollenaar/statisticsbot/internal/embeddings"
)

// These tests need a writable DUCKDB_PATH, because importing the database
// package opens and migrates a database in its init.
//
// Give each package its own DUCKDB_PATH. `go test ./...` with one shared value
// fails: DuckDB allows a single writer, and the test binaries run in parallel.
//
//	DUCKDB_PATH=$(mktemp -d) go test ./internal/backup/
//	DUCKDB_PATH=$(mktemp -d) go test ./internal/util/charts/
//
// The screenshot tests also
// need a browser and skip without one; headless Chrome is present in the
// deployment image, so running them there exercises the real renderer:
//
//	go test -c -o /tmp/charts.test ./internal/util/charts/
//	docker run --rm -v /tmp/charts.test:/charts.test:ro -e DUCKDB_PATH=/tmp \
//	  --entrypoint /charts.test chromedp/headless-shell:<tag> -test.v

const testGuild = "497544520695808000"

// seed writes a small corpus: three users across two channels, every message
// carrying a mood and an embedding whose direction depends on the channel, so
// similarity and clustering have something real to find.
func seed(t *testing.T) {
	t.Helper()
	emotions := []string{"joy", "annoyance", "curiosity", "gratitude"}
	reactions := []string{"pepega", "dab", "\U0001F3AE"}
	channels := []string{"111", "222"}
	users := []string{"u1", "u2", "u3"}
	rng := rand.New(rand.NewPCG(7, 8))
	model := embeddings.ModelName()

	for i := range 120 {
		id := fmt.Sprintf("m%d", i)
		channel, user := channels[i%len(channels)], users[i%len(users)]
		date := time.Now().AddDate(0, 0, -(i % 25))

		exec(t, `INSERT INTO messages (id, guild_id, channel_id, author_id, content, date, version)
			VALUES (?, ?, ?, ?, ?, ?, 1) ON CONFLICT DO NOTHING`,
			id, testGuild, channel, user, fmt.Sprintf("message %d about topic %s", i, channel), date)
		exec(t, `INSERT INTO reactions (id, guild_id, channel_id, author_id, reaction, date)
			VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
			id, testGuild, channel, user, reactions[i%len(reactions)], date)

		// A bot reply, so the interaction metrics have something to group.
		// interaction_author_id is who invoked it; author_id is the bot.
		exec(t, `INSERT INTO bot_messages
			(id, guild_id, channel_id, author_id, interaction_author_id, content, date, version)
			VALUES (?, ?, ?, ?, ?, ?, ?, 1) ON CONFLICT DO NOTHING`,
			"bot-"+id, testGuild, channel, "bot-"+users[i%len(users)], user,
			fmt.Sprintf("reply %d", i), date)

		if err := database.SaveMessageMood(id, "test-mood", emotions[i%len(emotions)],
			float32(0.5+rng.Float64()*0.4), []float32{0.1, 0.2}); err != nil {
			t.Fatalf("seeding mood: %v", err)
		}

		// Two separated directions in 8-d space, one per channel, plus noise.
		vec := make([]float32, 8)
		for d := range vec {
			vec[d] = float32(rng.NormFloat64() * 0.1)
		}
		if channel == "111" {
			vec[0] += 1
		} else {
			vec[4] += 1
		}
		if err := database.SaveMessageEmbedding(id, model, vec); err != nil {
			t.Fatalf("seeding embedding: %v", err)
		}
	}
}

func exec(t *testing.T, query string, params ...any) {
	t.Helper()
	rows, err := database.QueryDuckDB(query, params)
	if err != nil {
		t.Fatalf("seeding: %v", err)
	}
	rows.Close()
}

// Every grouping must produce SQL DuckDB accepts and labels that are not blank.
// A typo would otherwise only surface when somebody picked that option in
// Discord.
func TestQueriesExecute(t *testing.T) {
	seed(t)
	cases := []struct {
		name    string
		metric  MetricType
		groupBy MetricType
	}{
		{"mood by emotion", MetricType{"mood", "count", false}, MetricType{"mood", "label", false}},
		{"mood intensity", MetricType{"mood", "intensity", false}, MetricType{"mood", "label", false}},
		{"mood by user", MetricType{"mood", "count", false}, MetricType{"mood", "user", true}},
		{"mood by channel", MetricType{"mood", "count", false}, MetricType{"mood", "channel", true}},
		{"mood by hour", MetricType{"mood", "count", false}, MetricType{"mood", "hour", true}},
		{"mood by date", MetricType{"mood", "count", false}, MetricType{"mood", "date", true}},
		{"reaction by emoji", MetricType{"reaction", "count", false}, MetricType{"single", "reaction", false}},
		{"message by user", MetricType{"message", "count", false}, MetricType{"single", "user", false}},
		{"message by month", MetricType{"message", "count", false}, MetricType{"single", "month", false}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &ChartTracker{GuildID: testGuild, Metric: tc.metric, GroupBy: tc.groupBy, DateRange: "30d"}
			data, err := c.getData(nil)
			if err != nil {
				t.Fatalf("query failed: %v", err)
			}
			if len(data) == 0 {
				t.Fatal("no rows returned from seeded data")
			}
			if data[0].XLabel == "" {
				t.Error("first row has no display label, so the axis would be blank")
			}
			for _, d := range data {
				// A doubled %% in a select expression reaches DuckDB as an
				// escaped percent, collapsing every row into one bucket named
				// after the format string.
				if strings.Contains(d.Xaxes, "%") || strings.Contains(d.Yaxes, "%") {
					t.Fatalf("label looks like an unformatted template: %q / %q", d.Xaxes, d.Yaxes)
				}
			}
		})
	}
}

func TestSemanticData(t *testing.T) {
	seed(t)
	t.Run("user similarity", func(t *testing.T) {
		data := semanticRows(t, "similarity", MetricType{"semantic", "user", true})
		var diagonals int
		for _, d := range data {
			if d.Xaxes == d.Yaxes {
				diagonals++
				// A centroid is identical to itself by construction.
				if math.Abs(d.Value-100) > 0.01 {
					t.Errorf("self-similarity of %s was %.2f, want 100", d.Xaxes, d.Value)
				}
			}
		}
		if diagonals != 3 {
			t.Errorf("got %d diagonal cells, want 3 users", diagonals)
		}
	})

	// The scatter's series are topics, found by clustering the same vectors
	// the projection is of. They used to be channels, which is a property of
	// the message the projection knows nothing about, so the colours and the
	// arrangement disagreed and the chart read as a cloud of unrelated dots.
	t.Run("topic scatter", func(t *testing.T) {
		data := semanticRows(t, "cluster", MetricType{"semantic", "message", true})

		// seed() writes two separated directions, one per channel, and gives
		// the messages alternating ids, so a message's number says which
		// direction it was drawn from.
		direction := func(id string) int {
			var n int
			fmt.Sscanf(id, "m%d", &n)
			return n % 2
		}

		byTopic := map[string][]*ChartData{}
		var byDirection [2][]float64
		for _, d := range data {
			if d.Point == nil {
				t.Fatal("scatter row has no projected point")
			}
			byTopic[d.XLabel] = append(byTopic[d.XLabel], d)
			byDirection[direction(d.Yaxes)] = append(byDirection[direction(d.Yaxes)], d.Point.X)
		}

		if len(byTopic) != topicClusters {
			t.Errorf("got %d topics, want %d", len(byTopic), topicClusters)
		}
		for topic, rows := range byTopic {
			if topic == "" {
				t.Error("a topic has no name")
			}
			var counts [2]int
			for _, d := range rows {
				counts[direction(d.Yaxes)]++
			}
			// The two directions are far enough apart that no cluster should
			// straddle them: a cluster that does means the colours are not
			// following the arrangement, which is the whole point.
			if minor := min(counts[0], counts[1]); minor*10 > len(rows) {
				t.Errorf("topic %q mixes the two seeded subjects: %v", topic, counts)
			}
		}

		// And the leading component has to separate them too, or the clusters
		// would be coloured correctly and drawn on top of each other.
		if a, b := avg(byDirection[0]), avg(byDirection[1]); math.Abs(a-b) < 0.5 {
			t.Errorf("projection did not separate the subjects: %.3f vs %.3f", a, b)
		}
	})

	t.Run("topic drift", func(t *testing.T) {
		names := map[string]bool{}
		for _, d := range semanticRows(t, "cluster", MetricType{"semantic", "date", true}) {
			if d.YLabel == "" {
				t.Error("cluster with an empty name")
			}
			names[d.YLabel] = true
		}
		if len(names) < 2 {
			t.Errorf("expected several topics, got %d", len(names))
		}
	})

	t.Run("novelty", func(t *testing.T) {
		for _, d := range semanticRows(t, "novelty", MetricType{"single", "date", false}) {
			// Cosine distance is in [0,2], scaled here by 100.
			if d.Value < 0 || d.Value > 200 {
				t.Errorf("novelty %.3f outside the cosine-distance range", d.Value)
			}
		}
	})
}

func semanticRows(t *testing.T, metric string, groupBy MetricType) []*ChartData {
	t.Helper()
	c := &ChartTracker{
		GuildID: testGuild, DateRange: "30d",
		Metric:  MetricType{Category: "semantic", Metric: metric},
		GroupBy: groupBy,
	}
	// A nil client is fine: nameLookup falls back to raw ids.
	data, err := c.semanticData(nil)
	if err != nil {
		t.Fatalf("semanticData: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("no rows")
	}
	return data
}

func avg(xs []float64) float64 {
	var s float64
	for _, x := range xs {
		s += x
	}
	return s / float64(len(xs))
}

// Each renderer must emit the series type it claims, with its data in it.
func TestRenderersEmitSeries(t *testing.T) {
	river := []*ChartData{
		{XLabel: "2026-01", YLabel: "joy", Value: 5},
		{XLabel: "2026-01", YLabel: "annoyance", Value: 2},
		{XLabel: "2026-02", YLabel: "joy", Value: 9},
		{XLabel: "2026-02", YLabel: "annoyance", Value: 1},
	}
	matrix := []*ChartData{
		{Xaxes: "a", Yaxes: "a", XLabel: "alice", YLabel: "alice", Value: 100},
		{Xaxes: "a", Yaxes: "b", XLabel: "alice", YLabel: "bob", Value: 80},
		{Xaxes: "b", Yaxes: "a", XLabel: "bob", YLabel: "alice", Value: 80},
		{Xaxes: "b", Yaxes: "b", XLabel: "bob", YLabel: "bob", Value: 100},
	}
	points := []*ChartData{
		{XLabel: "general", Point: &Point{X: 1, Y: 2}},
		{XLabel: "general", Point: &Point{X: 1.5, Y: 2.5}},
		{XLabel: "offtopic", Point: &Point{X: -3, Y: -1}},
	}

	c := &ChartTracker{Metric: MetricType{Category: "mood", Metric: "count"}}
	for _, tc := range []struct {
		name  string
		html  string
		wants []string
	}{
		{"themeriver", content(t, c, ThemeRiverChart, river), []string{`"type":"themeRiver"`, `"joy"`, `"2026-02"`}},
		{"radar", content(t, c, RadarChart, river), []string{`"type":"radar"`, `"indicator"`, `"joy"`}},
		{"scatter", content(t, c, ScatterChart, points), []string{`"type":"scatter"`, `"general"`, `"offtopic"`}},
		{"network", content(t, c, NetworkChart, matrix), []string{`"type":"graph"`, `"links"`, `"alice"`}},
		{"heatmap", content(t, c, HeatmapChart, matrix), []string{`"type":"heatmap"`, `"alice"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, want := range tc.wants {
				if !strings.Contains(tc.html, want) {
					t.Errorf("rendered option missing %s", want)
				}
			}
		})
	}

	// opts.ThemeRiverData tags Value omitempty, so a zero would serialize to a
	// point with no value at all; those rows are dropped instead.
	withZero := append(river, &ChartData{XLabel: "2026-03", YLabel: "joy", Value: 0})
	bands, _ := genThemeRiver(withZero)
	if n := len(bands); n != 4 {
		t.Errorf("genThemeRiver kept %d of 5 rows, want 4 with the zero dropped", n)
	}

	_, links := genNetwork(matrix)
	for _, l := range links {
		if l.Source == l.Target {
			t.Errorf("self-edge on %v", l.Source)
		}
	}
	if len(links) != 1 {
		t.Errorf("got %d links for one distinct pair, want 1", len(links))
	}
}

// similarityBand builds a matrix shaped like a real one: everybody fairly alike,
// with two groups who are a little more alike within themselves. An absolute
// cutoff cannot separate these, which is why the graph used to link everyone to
// everyone.
func similarityBand(groups [][]string) []*ChartData {
	groupOf := map[string]int{}
	var all []string
	for i, group := range groups {
		for _, name := range group {
			groupOf[name] = i
			all = append(all, name)
		}
	}
	var data []*ChartData
	for i, a := range all {
		for j, b := range all {
			value := 100.0
			if a != b {
				// 0.74 across groups, 0.88 within, nudged so no two pairs tie.
				value = 74
				if groupOf[a] == groupOf[b] {
					value = 88
				}
				value += float64((i*7+j*3)%9) / 10
			}
			data = append(data, &ChartData{
				Xaxes: a, Yaxes: b, XLabel: a, YLabel: b, Value: value,
			})
		}
	}
	return data
}

// A similarity graph has to be a ranking, not a threshold: in embedding space
// everyone in one server is broadly alike, so the old absolute floor kept every
// pair and drew a complete graph, which has the same shape whatever the data.
func TestNetworkIsNotComplete(t *testing.T) {
	groups := [][]string{
		{"ana", "ben", "cara", "dan", "eve", "finn"},
		{"gia", "hal", "ida", "jon", "kay", "lou"},
	}
	data := similarityBand(groups)
	nodes, links := genNetwork(data)

	if len(nodes) != 12 {
		t.Fatalf("got %d nodes, want 12", len(nodes))
	}
	complete := 12 * 11 / 2
	if len(links) >= complete {
		t.Fatalf("drew %d links for 12 subjects: that is the complete graph", len(links))
	}
	if len(links) > 12*networkNeighbours {
		t.Errorf("drew %d links, more than %d subjects times %d neighbours each",
			len(links), 12, networkNeighbours)
	}
	t.Logf("%d subjects, %d links (complete would be %d)", len(nodes), len(links), complete)

	// Every edge must join two members of the same group: within-group pairs are
	// uniformly more alike, so a cross-group edge would mean the shortlist is
	// not sorted by similarity.
	groupOf := map[string]int{}
	for i, group := range groups {
		for _, name := range group {
			groupOf[name] = i
		}
	}
	for _, l := range links {
		if groupOf[l.Source.(string)] != groupOf[l.Target.(string)] {
			t.Errorf("edge %v-%v crosses the two groups", l.Source, l.Target)
		}
	}

	// Nobody may be left out: "talks like nobody here" is a finding, but it is
	// not what this data says.
	seen := map[string]bool{}
	for _, l := range links {
		seen[l.Source.(string)] = true
		seen[l.Target.(string)] = true
	}
	for _, n := range nodes {
		if !seen[n.Name] {
			t.Errorf("%s has no edges at all", n.Name)
		}
		if n.SymbolSize == nil {
			t.Errorf("%s has no size", n.Name)
		}
	}

	// Similar subjects have to end up adjacent on the circle, which is where
	// the ordering of the node list lands them.
	var crossings int
	for i := range nodes {
		next := nodes[(i+1)%len(nodes)]
		if groupOf[nodes[i].Name] != groupOf[next.Name] {
			crossings++
		}
	}
	if crossings > 2 {
		t.Errorf("the ring crosses between the groups %d times, want 2", crossings)
	}

	// The same matrix must always produce the same picture.
	for range 3 {
		again, againLinks := genNetwork(data)
		if len(againLinks) != len(links) {
			t.Fatal("link count changed between runs")
		}
		for i := range nodes {
			if again[i].Name != nodes[i].Name {
				t.Fatalf("node order changed between runs at %d", i)
			}
		}
	}
}

func content(t *testing.T, c *ChartTracker, kind ChartType, data []*ChartData) string {
	t.Helper()
	c.ChartType = kind
	chart, err := c.renderer(data, "test")
	if err != nil {
		t.Fatalf("building %s: %v", kind, err)
	}
	return string(chart.RenderContent())
}

// A heatmap whose cells all hold the same value used to divide by a zero range,
// and the resulting NaN broke the whole option: go-echarts cannot marshal it, so
// ECharts received a malformed option and the snapshot came back blank with the
// error visible only inside the browser.
func TestHeatmapDegenerateData(t *testing.T) {
	// Every input a cosine similarity can produce, scaled to -100..100, plus
	// the degenerate ranges. None of them may give NaN: go-echarts drops a NaN
	// when marshalling, so ECharts receives a malformed option and draws
	// nothing at all, with the error only in the browser console.
	for _, tc := range []struct{ value, min, max float64 }{
		{10, 10, 10},      // no range at all
		{100, -2.85, 100}, // a pair of channels that talk about opposite things
		{-2.85, -2.85, 100},
		{-100, -100, 100},
		{0, -100, 0},
		{50, 0, 100},
	} {
		got := normalizeLog(tc.value, tc.min, tc.max)
		if math.IsNaN(got) || math.IsInf(got, 0) {
			t.Errorf("normalizeLog(%v, %v, %v) = %v", tc.value, tc.min, tc.max, got)
		}
		if got < 0 || got > 1 {
			t.Errorf("normalizeLog(%v, %v, %v) = %v, outside 0..1",
				tc.value, tc.min, tc.max, got)
		}
	}
	// The smallest value sits at the bottom of the scale and the largest at the
	// top, whatever the signs.
	if got := normalizeLog(-2.85, -2.85, 100); got != 0 {
		t.Errorf("the minimum mapped to %v, want 0", got)
	}
	if got := normalizeLog(100, -2.85, 100); math.Abs(got-1) > 1e-9 {
		t.Errorf("the maximum mapped to %v, want 1", got)
	}

	// And through the whole renderer: a similarity matrix with a negative cell
	// used to serialize cells with no value in them.
	negative := []*ChartData{
		{Xaxes: "a", Yaxes: "a", XLabel: "a", YLabel: "a", Value: 100},
		{Xaxes: "a", Yaxes: "b", XLabel: "a", YLabel: "b", Value: -2.85},
		{Xaxes: "b", Yaxes: "a", XLabel: "b", YLabel: "a", Value: -2.85},
		{Xaxes: "b", Yaxes: "b", XLabel: "b", YLabel: "b", Value: 100},
	}
	cells, _, _, _, _ := genHeatMap(negative)
	if len(cells) != 4 {
		t.Fatalf("got %d cells, want 4", len(cells))
	}
	for _, cell := range cells {
		values, ok := cell.Value.([3]any)
		if !ok {
			t.Fatalf("unexpected cell shape %T", cell.Value)
		}
		v, ok := values[2].(float64)
		if !ok || math.IsNaN(v) {
			t.Errorf("cell %v has no usable value", values)
		}
	}
	c := &ChartTracker{Metric: MetricType{Category: "mood", Metric: "count"}}
	uniform := []*ChartData{
		{Xaxes: "u1", Yaxes: "joy", XLabel: "u1", YLabel: "joy", Value: 10},
		{Xaxes: "u2", Yaxes: "joy", XLabel: "u2", YLabel: "joy", Value: 10},
	}
	if html := content(t, c, HeatmapChart, uniform); strings.Contains(html, "NaN") {
		t.Error("heatmap option contains NaN")
	}
	// And an empty result set must not panic on element zero.
	if _, _, _, _, _ = genHeatMap(nil); false {
		t.Fatal("unreachable")
	}
	content(t, c, HeatmapChart, nil)
}

// PCA and k-means on data whose answer is known by construction.
func TestVectorMath(t *testing.T) {
	if got := cosine([]float32{1, 0}, []float32{1, 0}); math.Abs(got-1) > 1e-6 {
		t.Errorf("cosine of a vector with itself = %v, want 1", got)
	}
	if got := cosine([]float32{1, 0}, []float32{0, 1}); math.Abs(got) > 1e-6 {
		t.Errorf("cosine of orthogonal vectors = %v, want 0", got)
	}
	if got := cosine([]float32{1, 0}, []float32{1, 0, 0}); got != 0 {
		t.Errorf("cosine of mismatched lengths = %v, want 0", got)
	}

	// Collinear points: the leading component must recover the line, so the
	// projection has to preserve their ordering. Either sign is correct, since
	// an eigenvector is only defined up to direction.
	var line [][]float32
	for i := range 20 {
		line = append(line, []float32{float32(i), 0, 0})
	}
	pts, explained := projectTo2D(line)
	// The points lie on a line, so one component accounts for all of them.
	if explained < 0.999 {
		t.Errorf("two axes carry %.3f of the spread of collinear points, want all of it", explained)
	}
	ascending, descending := true, true
	for i := 1; i < len(pts); i++ {
		if pts[i].X <= pts[i-1].X {
			ascending = false
		}
		if pts[i].X >= pts[i-1].X {
			descending = false
		}
	}
	if !ascending && !descending {
		t.Error("projection did not preserve the ordering of collinear points")
	}

	// Two tight, well-separated blobs must split exactly.
	var blobs [][]float32
	for range 15 {
		blobs = append(blobs, []float32{0, 0})
	}
	for range 15 {
		blobs = append(blobs, []float32{50, 50})
	}
	assignments, centroids := kmeans(blobs, 2)
	if len(centroids) != 2 {
		t.Fatalf("got %d centroids, want 2", len(centroids))
	}
	for i := 1; i < 15; i++ {
		if assignments[i] != assignments[0] {
			t.Fatal("split the first blob across clusters")
		}
	}
	for i := 16; i < 30; i++ {
		if assignments[i] != assignments[15] {
			t.Fatal("split the second blob across clusters")
		}
	}
	if assignments[0] == assignments[15] {
		t.Fatal("merged two separated blobs into one cluster")
	}
}

// magentaPNG is a solid #FF00FF square, a colour no ECharts palette uses, so
// finding it in a screenshot proves an emoji image actually painted.
func magentaPNG(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			img.Set(x, y, color.RGBA{R: 255, G: 0, B: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func barWithEmoji(t *testing.T) []byte {
	t.Helper()
	database.CustomEmojiCache["pepega"] = magentaPNG(t)
	t.Cleanup(func() { delete(database.CustomEmojiCache, "pepega") })

	c := &ChartTracker{
		ChartType: BarChart,
		Metric:    MetricType{Category: "reaction", Metric: "count"},
		GroupBy:   MetricType{Category: "single", Metric: "reaction"},
	}
	return c.generateBarChart([]*ChartData{
		{Xaxes: "pepega", XLabel: "pepega", Value: 42},
		{Xaxes: "alice", XLabel: "alice", Value: 17},
	}, "test", nil).RenderContent()
}

func TestEmojiOptionIsWellFormed(t *testing.T) {
	html := string(barWithEmoji(t))

	if !strings.Contains(html, "data:image/png;base64,iVBORw0KGgo") {
		t.Error("data URI missing, or the image type was sniffed wrong")
	}
	for _, want := range []string{"rich:r", `"e0"`, `{'+m[v]+'|}`, "new Image()"} {
		if !strings.Contains(html, want) {
			t.Errorf("generated JS missing %q", want)
		}
	}
	// A leftover marker or placeholder means the JS was emitted as a quoted
	// string rather than as code, and the axis would render with no labels.
	if strings.Contains(html, "__f__") {
		t.Error("raw-JS markers survived rendering")
	}
	if strings.Contains(html, "%MY_ECHARTS%") {
		t.Error("instance placeholder was not substituted")
	}

	// A chart with no custom emoji must not carry injected JavaScript.
	c := &ChartTracker{ChartType: BarChart, Metric: MetricType{Category: "message", Metric: "count"}}
	plain := string(c.generateBarChart([]*ChartData{{XLabel: "bob", Value: 1}}, "t", nil).RenderContent())
	if strings.Contains(plain, "setOption({xAxis") {
		t.Error("injected emoji JS into a chart with no custom emoji")
	}
}

// browserTimeout bounds a screenshot attempt.
//
// The skips below rely on MakeChartSnapshot returning an error when no browser
// is usable, which it does for a missing binary. A browser that starts and then
// never reports the page ready instead leaves chromedp waiting — a broken snap
// install on the author's workstation does exactly that — and the test hung for
// the whole package timeout rather than skipping.
const browserTimeout = 90 * time.Second

// snapshot runs a screenshot attempt, skipping the test when no browser can
// produce one. Called from the test goroutine, so t.Skipf is legal here; the
// attempt itself runs alongside and is abandoned if it overruns.
func snapshot(t *testing.T, attempt func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- attempt() }()

	select {
	case err := <-done:
		if err != nil {
			t.Skipf("no usable browser for snapshot: %v", err)
		}
	case <-time.After(browserTimeout):
		t.Skipf("no screenshot within %s; treating the browser as unusable", browserTimeout)
	}
}

// colouredPixels counts strongly saturated pixels. ECharts draws series in
// saturated palette colours while titles and axis text are near-grey, so this
// separates "drew the data" from "drew only the chrome".
func colouredPixels(t *testing.T, path string) (coloured, w, h int) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			hi, lo := max(max(r, g), bl), min(min(r, g), bl)
			if hi > 0x4000 && hi-lo > 0x3000 {
				coloured++
			}
		}
	}
	return coloured, b.Dx(), b.Dy()
}

// The screenshot is taken by evaluating getDataURL() as soon as the chart div is
// visible, which races zrender's asynchronous image loading. This asserts the
// image wins that race.
func TestEmojiActuallyPaints(t *testing.T) {
	out := filepath.Join(t.TempDir(), "chart.png")
	html := barWithEmoji(t)
	snapshot(t, func() error { return render.MakeChartSnapshot(html, out) })
	magenta, w, h := magentaPixels(t, out)
	t.Logf("screenshot %dx%d, magenta pixels: %d", w, h, magenta)
	if magenta == 0 {
		t.Error("emoji image did not paint into the screenshot")
	}
}

// magentaPixels counts the pixels a magentaPNG emoji painted.
func magentaPixels(t *testing.T, path string) (magenta, w, h int) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := img.At(x, y).RGBA()
			if a > 0x8000 && r > 0xf000 && g < 0x1000 && bl > 0xf000 {
				magenta++
			}
		}
	}
	return magenta, b.Dx(), b.Dy()
}

// cloudWithEmoji is a word cloud of one custom emoji and one ordinary name.
func cloudWithEmoji(t *testing.T) *ChartTracker {
	t.Helper()
	database.CustomEmojiCache["pepega"] = magentaPNG(t)
	t.Cleanup(func() { delete(database.CustomEmojiCache, "pepega") })

	return &ChartTracker{
		ChartType: WordCloudChart,
		Metric:    MetricType{Category: "reaction", Metric: "count"},
		GroupBy:   MetricType{Category: "single", Metric: "reaction"},
	}
}

// cloudData is the rows cloudWithEmoji draws.
func cloudData() []*ChartData {
	return []*ChartData{
		{Xaxes: "pepega", XLabel: "pepega", Value: 42},
		{Xaxes: "alice", XLabel: "alice", Value: 17},
	}
}

// The word cloud plugin has no formatter to hang a rich-text image off, so the
// emoji are laid out as a placeholder and painted over afterwards. Both halves
// have to reach the page for either to be any use.
func TestWordCloudEmojiOptionIsWellFormed(t *testing.T) {
	c := cloudWithEmoji(t)
	html := string(c.generateWordCloudChart(cloudData(), "test", nil).RenderContent())

	if strings.Contains(html, `"pepega"`) {
		t.Error("the emoji was laid out under its own name: the plugin reserves a box the shape of the word")
	}
	for _, want := range []string{
		`"` + wordCloudEmojiPlaceholder + `"`, `"alice"`,
		"data:image/png;base64,iVBORw0KGgo",
		"getItemGraphicEl", "echarts.graphic.Image",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("generated page missing %q", want)
		}
	}
	if strings.Contains(html, "__f__") {
		t.Error("raw-JS markers survived rendering")
	}
	if strings.Contains(html, "%MY_ECHARTS%") {
		t.Error("instance placeholder was not substituted")
	}

	// The same name in a cloud of words rather than of emoji. A guild emoji
	// named after an ordinary word must not turn that word into a picture, for
	// the same reason an emoji called ":10:" must not turn hour 10 of a heatmap
	// into one.
	words := &ChartTracker{
		ChartType: WordCloudChart,
		Metric:    MetricType{Category: "message", Metric: "count"},
		GroupBy:   wordGrouping,
	}
	plain := string(words.generateWordCloudChart(cloudData(), "test", nil).RenderContent())
	if !strings.Contains(plain, `"pepega"`) || strings.Contains(plain, wordCloudEmojiPlaceholder) {
		t.Error("drew an emoji image in a cloud of words")
	}
}

// The screenshot is taken as soon as the chart div is visible. A word cloud is
// laid out in a timer that has not run by then, and the emoji are painted later
// still, once their images have decoded. This asserts they win that race, which
// no amount of reading the generated page can show.
func TestWordCloudEmojiActuallyPaints(t *testing.T) {
	c := cloudWithEmoji(t)
	out := filepath.Join(t.TempDir(), "cloud.png")
	html := c.generateWordCloudChart(cloudData(), "test", nil).RenderContent()
	snapshot(t, func() error { return render.MakeChartSnapshot(html, out) })
	magenta, w, h := magentaPixels(t, out)
	t.Logf("screenshot %dx%d, magenta pixels: %d", w, h, magenta)
	if magenta == 0 {
		t.Error("emoji image did not paint over its placeholder")
	}
}

// Rendering a valid option is not the same as the renderer agreeing to lay it
// out: a series it cannot draw yields a blank canvas and no error anywhere.
func TestChartsRenderToImage(t *testing.T) {
	seed(t)
	dir := t.TempDir()

	cases := []struct {
		name    string
		chart   ChartType
		metric  MetricType
		groupBy MetricType
	}{
		{"mood_river", ThemeRiverChart, MetricType{"mood", "count", false}, MetricType{"mood", "date", true}},
		{"mood_radar", RadarChart, MetricType{"mood", "count", false}, MetricType{"mood", "user", true}},
		{"mood_heatmap", HeatmapChart, MetricType{"mood", "count", false}, MetricType{"mood", "user", true}},
		{"mood_bar", BarChart, MetricType{"mood", "count", false}, MetricType{"mood", "label", false}},
		{"emoji_bar", BarChart, MetricType{"reaction", "count", false}, MetricType{"single", "reaction", false}},
		{"topic_scatter", ScatterChart, MetricType{"semantic", "cluster", false}, MetricType{"semantic", "message", true}},
		{"topic_river", ThemeRiverChart, MetricType{"semantic", "cluster", false}, MetricType{"semantic", "date", true}},
		{"user_network", NetworkChart, MetricType{"semantic", "similarity", false}, MetricType{"semantic", "user", true}},
		{"user_similarity", HeatmapChart, MetricType{"semantic", "similarity", false}, MetricType{"semantic", "user", true}},
		{"novelty_line", LineChart, MetricType{"semantic", "novelty", false}, MetricType{"single", "date", false}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &ChartTracker{
				GuildID: testGuild, ChartType: tc.chart,
				Metric: tc.metric, GroupBy: tc.groupBy, DateRange: "30d",
			}
			data, err := c.getData(nil)
			if err != nil {
				t.Fatalf("building data: %v", err)
			}

			out := filepath.Join(dir, tc.name+".png")
			snapshot(t, func() error { return c.renderTo(data, tc.name, out) })
			coloured, w, h := colouredPixels(t, out)
			t.Logf("%dx%d, %d coloured pixels", w, h, coloured)
			// A chart that laid out nothing still carries its grey title;
			// anything with a drawn series clears this easily.
			if coloured < 500 {
				t.Errorf("only %d coloured pixels: the series probably did not draw", coloured)
			}
		})
	}
}

// Unicode emoji on an axis need a colour emoji font in the image; without one
// the glyphs are tofu boxes, which are grey. Values are zero so no bars are
// drawn and the only thing that can be coloured is the glyphs.
func TestUnicodeEmojiRender(t *testing.T) {
	c := &ChartTracker{
		ChartType: BarChart,
		Metric:    MetricType{Category: "reaction", Metric: "count"},
		GroupBy:   MetricType{Category: "single", Metric: "reaction"},
	}
	data := []*ChartData{
		{Xaxes: "\U0001F3AE", XLabel: "\U0001F3AE", Value: 0},
		{Xaxes: "\U0001F595", XLabel: "\U0001F595", Value: 0},
		{Xaxes: "\U0001F9DB", XLabel: "\U0001F9DB", Value: 0},
	}
	out := filepath.Join(t.TempDir(), "emoji.png")
	snapshot(t, func() error { return c.renderTo(data, "unicode emoji", out) })
	coloured, _, _ := colouredPixels(t, out)
	t.Logf("coloured pixels (no bars drawn, so emoji only): %d", coloured)
	if coloured == 0 {
		t.Error("unicode emoji did not render in colour: is fonts-noto-color-emoji installed?")
	}
}

// longLabels is a worst case for layout: the most categories a chart will show,
// each labelled with a name as long as Discord allows. Rotated usernames of this
// length were what ran off the bottom of the canvas.
func longLabels() []*ChartData {
	names := []string{
		"ThisIsAVeryLongUsername", "another_extremely_long_name", "short",
		"xX_DarkLordOfTheSith_Xx", "a_person_with_opinions", "mediumlength",
		"yet_another_long_handle", "concerned_citizen_1987", "bob",
		"the_one_who_posts_a_lot", "quietlurker", "emoji_enthusiast_42",
		"longestnameintheserverbyfar", "someone_else_entirely", "final_user",
	}
	data := make([]*ChartData, 0, len(names))
	for i, n := range names {
		data = append(data, &ChartData{
			Xaxes: n, XLabel: n,
			Yaxes: "joy", YLabel: "joy",
			Value: float64(100 - i*3),
		})
	}
	return data
}

// edgeInk counts non-background pixels in the outermost ring of the image.
//
// The snapshot is the ECharts canvas itself, painted on an opaque white
// background, so anything the layout pushed past the canvas edge is cropped
// exactly there and leaves ink on the border. A chart laid out inside its canvas
// leaves that ring white.
func edgeInk(t *testing.T, path string) (ink, w, h int) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	marked := func(x, y int) bool {
		r, g, bl, _ := img.At(x, y).RGBA()
		// Anti-aliased text against white starts well below this.
		return r < 0xe000 || g < 0xe000 || bl < 0xe000
	}
	for x := b.Min.X; x < b.Max.X; x++ {
		if marked(x, b.Min.Y) {
			ink++
		}
		if marked(x, b.Max.Y-1) {
			ink++
		}
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		if marked(b.Min.X, y) {
			ink++
		}
		if marked(b.Max.X-1, y) {
			ink++
		}
	}
	return ink, b.Dx(), b.Dy()
}

// Nothing a chart draws may fall outside the image.
//
// Long category labels, a long title and a crowded legend all used to overflow:
// the canvas was sized to the browser window rather than to a fixed size, and the
// plotting area had fixed margins that took no account of how much room the axis
// labels needed, so ECharts drew them past the edge and the snapshot cropped them
// mid-word.
func TestChartFitsCanvas(t *testing.T) {
	longTitle := "Semantic Similarity By Semantic User Over The Selected Range"
	matrix := []*ChartData{}
	for _, a := range longLabels()[:8] {
		for _, b := range longLabels()[:8] {
			matrix = append(matrix, &ChartData{
				Xaxes: a.Xaxes, XLabel: a.XLabel,
				Yaxes: b.Xaxes, YLabel: b.XLabel,
				Value: a.Value + b.Value,
			})
		}
	}
	river := []*ChartData{}
	for _, month := range []string{"2026-01", "2026-02", "2026-03"} {
		for _, topic := range longLabels()[:6] {
			river = append(river, &ChartData{
				XLabel: month, YLabel: topic.XLabel, Value: topic.Value,
			})
		}
	}

	// A year grouped by day: the single biggest axis the form can produce, and
	// the one where every label is shown by default.
	year := []*ChartData{}
	for d := range 365 {
		day := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, d).Format("2006-01-02")
		year = append(year, &ChartData{Xaxes: day, XLabel: day, Value: float64(d % 40)})
	}

	// Every hour of the day against every emotion: the tallest heatmap the
	// form can produce, since an axis of hours is kept whole rather than cut
	// down to the ten busiest.
	hours := []*ChartData{}
	for hour := range 24 {
		for _, emotion := range longLabels()[:8] {
			hours = append(hours, &ChartData{
				Xaxes:  emotion.Xaxes,
				XLabel: emotion.XLabel,
				Yaxes:  fmt.Sprintf("%02d", hour),
				YLabel: fmt.Sprintf("%02d", hour),
				Value:  emotion.Value + float64(hour),
			})
		}
	}

	// Ten channels flowing into ten people, all of them named at length: the
	// widest a sankey gets, and the layout that has to leave room for a column
	// of names on each side.
	flow := []*ChartData{}
	for i, channel := range longLabels()[:10] {
		for j, user := range longLabels()[:10] {
			flow = append(flow, &ChartData{
				Yaxes: "c" + channel.Xaxes, YLabel: "#" + channel.XLabel,
				Xaxes: "u" + user.Xaxes, XLabel: user.XLabel,
				Value: float64(100 - i*7 - j*3),
			})
		}
	}

	// The same at three columns: hours into channels into people, with a column
	// of names in the middle that ECharts draws over the bands leaving it. More
	// of each stage than the caps allow, so the picture is the full one.
	deepFlow := []*ChartData{}
	for hour := range 12 {
		for i, channel := range longLabels()[:8] {
			for j, user := range longLabels()[:8] {
				deepFlow = append(deepFlow, &ChartData{
					Yaxes: fmt.Sprintf("%02d", hour), YLabel: fmt.Sprintf("%02d", hour),
					Xaxes: "c" + channel.Xaxes, XLabel: "#" + channel.XLabel,
					Zaxes: "u" + user.Xaxes, ZLabel: user.XLabel,
					Value: float64(100 - hour*3 - i*5 - j*3),
				})
			}
		}
	}

	dir := t.TempDir()
	for _, tc := range []struct {
		name  string
		chart ChartType
		data  []*ChartData
	}{
		{"bar", BarChart, longLabels()},
		{"heatmap_hours", HeatmapChart, hours},
		{"line", LineChart, longLabels()},
		{"line_year", LineChart, year},
		{"bar_year", BarChart, year},
		{"pie", PieChart, longLabels()},
		{"heatmap", HeatmapChart, matrix},
		{"sunburst", SunburstChart, matrix},
		{"river", ThemeRiverChart, river},
		{"radar", RadarChart, matrix},
		{"network", NetworkChart, matrix},
		{"sankey", SankeyChart, flow},
		{"sankey_flow", SankeyChart, deepFlow},
		{"wordcloud", WordCloudChart, longLabels()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &ChartTracker{
				ChartType: tc.chart,
				Metric:    MetricType{Category: "message", Metric: "count"},
				GroupBy:   MetricType{Category: "single", Metric: "user"},
			}
			out := filepath.Join(dir, tc.name+".png")
			snapshot(t, func() error { return c.renderTo(tc.data, longTitle, out) })

			ink, w, h := edgeInk(t, out)
			t.Logf("%dx%d, %d pixels of ink on the border", w, h, ink)
			if w != 960 || h != 620 {
				t.Errorf("canvas is %dx%d, want a fixed 960x620", w, h)
			}
			// A handful of anti-aliased pixels would be tolerable; a clipped
			// label leaves dozens.
			if ink > 8 {
				t.Errorf("%d pixels of ink on the border: something was drawn outside the canvas", ink)
			}
		})
	}
}
