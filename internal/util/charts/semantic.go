package charts

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/stollenaar/statisticsbot/internal/database"
	"github.com/stollenaar/statisticsbot/internal/embeddings"
	"github.com/stollenaar/statisticsbot/internal/util"
	"github.com/stollenaar/statisticsbot/internal/util/vector"
)

const (
	// semanticSampleSize is how many messages the projection and clustering
	// charts work from. A few thousand points is already past what a 784px plot
	// can show as distinct marks, and it keeps the vector maths well under a
	// second.
	semanticSampleSize = 1500

	// topicClusters is how many groups the topic charts split the sample into.
	// Six fits the ThemeRiver legend and the default colour palette without
	// repeating a colour.
	topicClusters = 6

	// semanticSubjects caps how many users or channels a similarity matrix
	// covers, taking the most talkative. The matrix is square, so this is 144
	// cells at the limit; much more and the axis labels stop being readable.
	semanticSubjects = 12

	// topicNameRunes is how much of a cluster's most central message is used to
	// name it. Enough to recognise a topic, short enough for a legend.
	topicNameRunes = 32
)

// semanticData builds the chart rows for the embedding-backed metrics.
//
// These do not go through buildQuery. Every other metric is a GROUP BY that
// DuckDB can answer on its own, whereas these need either pairwise comparisons
// between aggregates or a projection of individual vectors, so the shape of the
// work is different enough that sharing the query builder would obscure both.
func (c *ChartTracker) semanticData(client *bot.Client) ([]*ChartData, error) {
	start, end, err := c.getDateRange()
	if err != nil {
		return nil, err
	}
	model := embeddings.ModelName()

	switch c.Metric.Metric {
	case "similarity":
		return c.similarityData(client, start, end, model)
	case "cluster":
		if c.GroupBy.Metric == "date" {
			return c.topicDriftData(start, end, model)
		}
		return c.topicScatterData(start, end, model)
	case "novelty":
		return c.noveltyData(start, end, model)
	default:
		return nil, fmt.Errorf("unknown semantic metric %q", c.Metric.Metric)
	}
}

// similarityData returns how alike every pair of users (or channels) talks, as
// the cosine similarity of their mean embeddings.
//
// A mean embedding is a crude summary of a person — it blends every topic they
// ever raised into one point — but it is the summary that makes the comparison
// cheap, and in practice it separates people who talk about different things.
// The diagonal is included and is 1 by construction, which gives the heatmap a
// reference for what "identical" looks like.
func (c *ChartTracker) similarityData(client *bot.Client, start, end time.Time, model string) ([]*ChartData, error) {
	group := c.GroupBy.Metric
	if group != "user" && group != "channel" {
		return nil, fmt.Errorf("semantic similarity cannot group by %q", group)
	}

	centroids, err := database.GroupCentroids(c.GuildID, group, start, end, model, c.scope())
	if err != nil {
		return nil, err
	}
	if len(centroids) < 2 {
		return nil, selectionErrorf(
			"only %d %s%s with analysed messages in this selection; at least 2 are needed to compare",
			len(centroids), group, plural(len(centroids)))
	}

	// Most talkative first, then truncate: a matrix is only readable at a dozen
	// or so subjects, and the long tail is people with three messages whose
	// centroid means nothing anyway.
	sort.SliceStable(centroids, func(i, j int) bool { return centroids[i].Count > centroids[j].Count })
	if len(centroids) > semanticSubjects {
		centroids = centroids[:semanticSubjects]
	}

	names := util.NewNameResolver(client, c.GuildID)
	kind := kindUser
	if group == "channel" {
		kind = kindChannel
	}
	var data []*ChartData
	for _, a := range centroids {
		for _, b := range centroids {
			data = append(data, &ChartData{
				Xaxes:  a.Label,
				Yaxes:  b.Label,
				XLabel: label(names, kind, a.Label),
				YLabel: label(names, kind, b.Label),
				// Scaled to 0-100 so the heatmap's visual map and the network's
				// edge weights both read as percentages rather than as a
				// fraction that rounds to nothing.
				Value: vector.Cosine(a.Vector, b.Vector) * 100,
			})
		}
	}
	return data, nil
}

// topicScatterData projects a sample of messages onto two dimensions and
// colours each point by the topic it belongs to.
//
// The colour used to be the channel, which made the chart a cloud of dots with
// no structure in it: channels are not what the projection separates, and a
// legend of thirty-six of them said nothing. The topics are — they are found
// by clustering the same vectors the projection is of — so the colours now
// agree with the arrangement, and the legend names each one after the message
// nearest its centre, exactly as the other Topic Clusters charts do.
//
// Individual message identity is deliberately dropped: 1500 labelled points
// would be unreadable, and the shape of the cloud is the finding.
func (c *ChartTracker) topicScatterData(start, end time.Time, model string) ([]*ChartData, error) {
	sample, err := database.SampleEmbeddings(c.GuildID, start, end, model, semanticSampleSize, c.scope())
	if err != nil {
		return nil, err
	}
	if len(sample) < topicClusters {
		return nil, selectionErrorf(
			"only %d analysed messages in this selection, too few to place on a map", len(sample))
	}

	vectors := make([][]float32, len(sample))
	for i, s := range sample {
		vectors[i] = s.Vector
	}
	points, explained := projectTo2D(vectors)
	if len(points) != len(sample) {
		return nil, fmt.Errorf("projection returned %d points for %d messages", len(points), len(sample))
	}

	assignments, centroids := vector.KMeans(vectors, topicClusters)
	labels := topicLabels(sample, assignments, centroids)

	c.note(fmt.Sprintf("%d messages · the two axes carry %.0f%% of the variation",
		len(sample), explained*100))

	data := make([]*ChartData, 0, len(sample))
	for i, s := range sample {
		topic := labels[assignments[i]]
		data = append(data, &ChartData{
			Xaxes:  topic,
			XLabel: topic,
			Yaxes:  s.ID,
			Point:  &points[i],
		})
	}
	return data, nil
}

// topicDriftData clusters a sample of messages and returns each cluster's share
// of each month, for a ThemeRiver.
//
// Clusters are named after the message nearest their centre, which is a rough
// but surprisingly legible label — far better than "Topic 3" for reading the
// chart, and it costs only the content already fetched with the sample.
func (c *ChartTracker) topicDriftData(start, end time.Time, model string) ([]*ChartData, error) {
	sample, err := database.SampleEmbeddings(c.GuildID, start, end, model, semanticSampleSize, c.scope())
	if err != nil {
		return nil, err
	}
	if len(sample) < topicClusters {
		return nil, selectionErrorf(
			"only %d analysed messages in this selection, too few to group into topics", len(sample))
	}

	vectors := make([][]float32, len(sample))
	for i, s := range sample {
		vectors[i] = s.Vector
	}
	assignments, centroids := vector.KMeans(vectors, topicClusters)
	labels := topicLabels(sample, assignments, centroids)

	// month -> cluster -> count. Monthly rather than daily because a sample of
	// 1500 spread over a year leaves a handful of messages per day, which is
	// noise rather than a trend.
	counts := map[string]map[int]int{}
	var months []string
	for i, s := range sample {
		month := s.Date.Format("2006-01")
		if _, seen := counts[month]; !seen {
			counts[month] = map[int]int{}
			months = append(months, month)
		}
		counts[month][assignments[i]]++
	}
	slices.Sort(months)

	var data []*ChartData
	for _, month := range months {
		for cluster := range centroids {
			// Zeroes are emitted on purpose: ThemeRiver draws a band per name
			// across the whole time axis, and a missing point leaves a gap in
			// the band rather than a pinch to nothing.
			data = append(data, &ChartData{
				Xaxes:  month,
				XLabel: month,
				Yaxes:  labels[cluster],
				YLabel: labels[cluster],
				Value:  float64(counts[month][cluster]),
			})
		}
	}
	return data, nil
}

// topicLabels names each cluster after the sampled message closest to its
// centre.
func topicLabels(sample []database.SampledEmbedding, assignments []int, centroids [][]float32) []string {
	labels := make([]string, len(centroids))
	best := make([]float64, len(centroids))
	for i := range best {
		best[i] = -1
	}
	for i, s := range sample {
		c := assignments[i]
		if sim := vector.Cosine(s.Vector, centroids[c]); sim > best[c] {
			best[c] = sim
			labels[c] = snippet(s.Content)
		}
	}
	for i, l := range labels {
		if l == "" {
			labels[i] = fmt.Sprintf("Topic %d", i+1)
		}
	}
	return dedupeLabels(labels)
}

// snippet flattens a message to a single short line fit for a legend.
func snippet(content string) string {
	flat := strings.Join(strings.Fields(content), " ")
	runes := []rune(flat)
	if len(runes) > topicNameRunes {
		return strings.TrimSpace(string(runes[:topicNameRunes])) + "…"
	}
	return flat
}

// dedupeLabels makes cluster names unique. Two clusters can land on the same
// central message when the sample has near-duplicates, and ThemeRiver keys its
// bands by name, so a collision would silently merge two bands into one.
func dedupeLabels(labels []string) []string {
	seen := map[string]int{}
	for i, l := range labels {
		seen[l]++
		if n := seen[l]; n > 1 {
			labels[i] = fmt.Sprintf("%s (%d)", l, n)
		}
	}
	return labels
}

// noveltyData returns how far each day's messages sat from the guild's usual
// subject matter, as a mean cosine distance from the overall centroid.
//
// The centroid comes from a sample rather than every message: it is an average
// of hundreds of thousands of vectors either way, and a sample of a thousand
// pins it to several decimal places.
func (c *ChartTracker) noveltyData(start, end time.Time, model string) ([]*ChartData, error) {
	sample, err := database.SampleEmbeddings(c.GuildID, start, end, model, semanticSampleSize, c.scope())
	if err != nil {
		return nil, err
	}
	if len(sample) == 0 {
		return nil, ErrNoData
	}
	vectors := make([][]float32, len(sample))
	for i, s := range sample {
		vectors[i] = s.Vector
	}

	days, err := database.DailySemanticNovelty(c.GuildID, start, end, model, vector.Mean(vectors), c.scope())
	if err != nil {
		return nil, err
	}
	data := make([]*ChartData, 0, len(days))
	for _, d := range days {
		data = append(data, &ChartData{
			Xaxes:  d.Day,
			XLabel: d.Day,
			// Distances cluster in a narrow band near the centroid, so a
			// percentage keeps the axis readable without a unit nobody wants.
			Value: d.Value * 100,
		})
	}
	return data, nil
}

// scope is the form's optional user and channel filters, as the analytics
// queries take them.
func (c *ChartTracker) scope() database.Scope {
	return database.Scope{Users: c.Users, Channels: c.Channels}
}

// plural is the "s" on a count that is not one.
func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
