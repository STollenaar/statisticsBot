package wrapped

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/stollenaar/statisticsbot/internal/database"
	"github.com/stollenaar/statisticsbot/internal/embeddings"
	"github.com/stollenaar/statisticsbot/internal/util/vector"
)

// The part of a Wrapped that comes from the embeddings rather than from
// counting rows.
//
// Counting answers how much and when. These answer what about and who with,
// which is the half a year in review is actually remembered by: the two people
// who turned out to be writing the same messages all year, the channel nothing
// else sounds like, the five things the server kept coming back to.

const (
	// semanticFloor is how many analysed messages a person or a channel needs
	// before its mean embedding means anything. Below about this, a centroid
	// is one conversation rather than a summary of somebody.
	semanticFloor = 50

	// semanticSample is how many message vectors the topic sampling asks for.
	// Most of them are thrown away by topicMinLength, so this is several times
	// the number actually clustered.
	semanticSample = 6000

	// topicMinLength is how long a message has to be to be clustered at all.
	//
	// A chat log is mostly "lol", "same" and "this is true", and those carry
	// no topic: clustered with everything else they are the overwhelming
	// majority and the answer comes back as two enormous clusters of filler
	// with the actual conversations as rounding error. Dropping them is what
	// turns this card from a bug into a finding.
	topicMinLength = 60

	// topicsFloor is how few clustered messages makes the answer meaningless.
	topicsFloor = 200

	// topicDominance is the share above which the clustering has plainly
	// failed to find structure, and the card is dropped rather than shown.
	topicDominance = 0.6

	// topicCount is how many clusters the year is split into, which is not how
	// many the card shows.
	//
	// Asked for five, the clustering returns five registers rather than five
	// subjects — venting, small talk, logistics — and none of them has any
	// vocabulary of its own to be named after. Asked for twelve it finds the
	// actual conversations, several of which name themselves immediately, and
	// the card takes the best-named five of those.
	topicCount = 12

	// topicsShown is how many make the card.
	topicsShown = 5

	// topicWords is how many words name a topic, and topicWordsMin how few it
	// can be named by: one distinctive word is a coincidence as often as it is
	// a subject.
	topicWords    = 3
	topicWordsMin = 2

	// wordMax is the longest a word can be and still be a word. Without it a
	// cluster of one person's keysmashing is named after the keysmash, which
	// is both the most distinctive token in the year and the least useful.
	wordMax = 20

	// topicWordScore is how much more common inside a cluster than outside it
	// a word has to be before it is allowed to name one. Below this the word
	// is simply English, and three of them in a row name nothing.
	topicWordScore = 1.5
)

// pairing is two groups and how alike they write.
type pairing struct {
	A, B       string
	Similarity float64
	// Of is how many pairs were compared, which is what makes "the closest"
	// worth saying.
	Of int
}

// Found reports whether there was anything to compare.
func (p pairing) Found() bool { return p.A != "" && p.B != "" }

// topic is one of the things the year was about.
type topic struct {
	// Label is the handful of words that set this cluster apart from the rest
	// of the year.
	//
	// The obvious labelling — the real message nearest the middle — was tried
	// first and is much worse. The centre of a cluster of chat messages is the
	// most ordinary thing in it, so every topic came out named something like
	// "I just don't think you end up that w…": a true sentence that tells the
	// reader nothing and has to be truncated to fit. Words that are common
	// inside the cluster and rare outside it name the subject instead, and
	// they quote nobody, which takes a whole class of worry off this card.
	Label string
	Share float64
	// strength is how far the label's words stand out, used to pick which
	// clusters make the card and then thrown away.
	strength float64
}

// gatherSemantic fills in everything that comes from the embeddings.
//
// A failure here is reported, not swallowed: the caller drops the cards it
// cannot fill, and a guild with no analysed messages simply comes back with
// nothing in these fields.
func (f *facts) gatherSemantic(_ string, _ func(...any) []any) error {
	model := embeddings.ModelName()

	// People are compared unscoped even in one person's Wrapped: the question
	// there is who else sounds like them, which cannot be answered from their
	// own messages alone.
	people, err := database.GroupCentroids(f.GuildID, "user", f.start(), f.end(), model, database.Scope{})
	if err != nil {
		return fmt.Errorf("reading what people sound like: %w", err)
	}
	people = substantial(people)
	if f.Personal() {
		f.Counterparts = counterparts(people, f.UserID)
	} else {
		f.Twins = closest(people)
		f.Loner = loner(people)
	}

	// Rooms are a fact about the server, so they are not gathered for one
	// person: scoped they would compare a person to themselves in two places,
	// and unscoped they would be a card about somebody else's year.
	if !f.Personal() {
		rooms, err := database.GroupCentroids(f.GuildID, "channel", f.start(), f.end(), model, database.Scope{})
		if err != nil {
			return fmt.Errorf("reading what channels sound like: %w", err)
		}
		rooms = substantial(rooms)
		f.Rooms = closest(rooms)
		f.OddRoom = loner(rooms)
	}

	return f.gatherTopics(model)
}

// substantial drops the groups too small to have a meaningful centroid, which
// on any real server is most of them: people who posted twice and channels
// opened for one conversation.
func substantial(groups []database.LabeledVector) []database.LabeledVector {
	kept := groups[:0]
	for _, g := range groups {
		if g.Count >= semanticFloor && len(g.Vector) > 0 {
			kept = append(kept, g)
		}
	}
	return kept
}

// closest finds the two groups that write most alike.
func closest(groups []database.LabeledVector) pairing {
	var best pairing
	for i := range groups {
		for j := i + 1; j < len(groups); j++ {
			best.Of++
			if s := vector.Cosine(groups[i].Vector, groups[j].Vector); s > best.Similarity {
				best.A, best.B, best.Similarity = groups[i].Label, groups[j].Label, s
			}
		}
	}
	if !best.Found() {
		return pairing{}
	}
	return best
}

// loner finds the group least like any other: the one whose best match is the
// worst best match there is.
//
// Measured against its nearest neighbour rather than against the average of
// everyone, so that a person who happens to share a niche with one other
// person is not called a loner for being unlike the remaining sixty.
func loner(groups []database.LabeledVector) count {
	if len(groups) < 3 {
		return count{}
	}
	out := count{Value: 2}
	for i := range groups {
		nearest := -1.0
		for j := range groups {
			if i == j {
				continue
			}
			if s := vector.Cosine(groups[i].Vector, groups[j].Vector); s > nearest {
				nearest = s
			}
		}
		if nearest < out.Value {
			out = count{Key: groups[i].Label, Value: nearest}
		}
	}
	return out
}

// counterparts ranks everybody else by how much like the subject they write,
// closest first, with the least alike kept on the end.
func counterparts(groups []database.LabeledVector, subject string) []count {
	var me []float32
	var others []count
	for _, g := range groups {
		if g.Label == subject {
			me = g.Vector
		}
	}
	if me == nil {
		return nil
	}
	for _, g := range groups {
		if g.Label == subject {
			continue
		}
		others = append(others, count{Key: g.Label, Value: vector.Cosine(me, g.Vector)})
	}
	if len(others) < 2 {
		return nil
	}
	sort.SliceStable(others, func(i, j int) bool { return others[i].Value > others[j].Value })
	return others
}

// gatherTopics clusters a sample of the year's messages and names each cluster
// after the message closest to its middle.
func (f *facts) gatherTopics(model string) error {
	scope := database.Scope{}
	if f.Personal() {
		scope.Users = []string{f.UserID}
	}
	// Seeded on the year, so the same Wrapped asked for twice is the same
	// Wrapped, and two different years do not get the same slice of messages.
	sample, err := database.RepeatableSampleEmbeddings(
		f.GuildID, f.start(), f.end(), model, semanticSample, scope, f.Year)
	if err != nil {
		return fmt.Errorf("sampling the year's messages: %w", err)
	}
	// Only the messages long enough to be about something, and each scaled to
	// unit length so the clustering separates subject rather than emphasis.
	var vectors [][]float32
	var clustered []database.SampledEmbedding
	for _, m := range sample {
		// Links are excluded outright. A Tenor embed is sixty characters of
		// URL that clusters beautifully with every other Tenor embed, and the
		// topic it names is "tenor · view".
		if len(m.Content) < topicMinLength || strings.Contains(m.Content, "http") {
			continue
		}
		unit := vector.Unit(m.Vector)
		if unit == nil {
			continue
		}
		vectors = append(vectors, unit)
		clustered = append(clustered, m)
	}
	// Too little to cluster is not an error, it is a quiet year.
	if len(clustered) < topicsFloor {
		return nil
	}
	assignments, centroids := vector.KMeans(vectors, topicCount)

	members := make([][]string, len(centroids))
	for i, m := range clustered {
		c := assignments[i]
		members[c] = append(members[c], m.Content)
	}

	var topics []topic
	for _, group := range members {
		label, strength := distinctive(group, members)
		if label == "" {
			continue
		}
		topics = append(topics, topic{
			Label:    label,
			Share:    float64(len(group)) / float64(len(clustered)),
			strength: strength,
		})
	}
	// The best-named clusters, not the biggest: a cluster's size says how much
	// of the year sounded like it, and says nothing at all about whether it is
	// a subject anybody would recognise. Then back into size order, because
	// that is the order a reader expects a list of shares to be in.
	sort.SliceStable(topics, func(i, j int) bool { return topics[i].strength > topics[j].strength })
	if len(topics) > topicsShown {
		topics = topics[:topicsShown]
	}
	sort.SliceStable(topics, func(i, j int) bool { return topics[i].Share > topics[j].Share })
	// One cluster holding most of the year means the clustering found no
	// structure, not that the server had one topic; too few clusters with
	// anything distinctive to say means the same. Better no card than a card
	// that names the year after the word "been".
	if len(topics) < 3 || topics[0].Share > topicDominance {
		return nil
	}
	f.Topics = topics
	return nil
}

// wordPattern splits a message into words the way the word-of-the-year query
// does, so the two halves of a Wrapped agree about what a word is.
var wordPattern = regexp.MustCompile(`[^a-z\']+`)

// words is the distinct, countable words of one message.
func words(content string) map[string]bool {
	out := map[string]bool{}
	for _, token := range wordPattern.Split(strings.ToLower(content), -1) {
		word := strings.Trim(token, "'")
		if len(word) >= 4 && len(word) <= wordMax && !stopword[word] {
			out[word] = true
		}
	}
	return out
}

// stopword is the package's stopword list as a set.
var stopword = func() map[string]bool {
	set := make(map[string]bool, len(stopwords))
	for _, w := range stopwords {
		set[w] = true
	}
	return set
}()

// distinctive names a cluster by the words that are common inside it and rare
// everywhere else.
//
// The measure is the ratio of a word's share of this cluster's messages to its
// share of all of them, which is the simplest thing that works and does not
// need a corpus. A floor on how many messages a word has to appear in keeps
// the label off one person's typo, which would otherwise score infinitely well
// for being unique.
func distinctive(group []string, all [][]string) (string, float64) {
	if len(group) == 0 {
		return "", 0
	}
	here, everywhere := map[string]int{}, map[string]int{}
	var total int
	for _, cluster := range all {
		for _, content := range cluster {
			for word := range words(content) {
				everywhere[word]++
			}
			total++
		}
	}
	for _, content := range group {
		for word := range words(content) {
			here[word]++
		}
	}
	floor := max(len(group)/20, 3)

	type scored struct {
		word  string
		score float64
		count int
	}
	var candidates []scored
	for word, n := range here {
		if n < floor {
			continue
		}
		share := float64(n) / float64(len(group))
		overall := float64(everywhere[word]) / float64(total)
		if score := share / overall; score >= topicWordScore {
			candidates = append(candidates, scored{word, score, n})
		}
	}
	// Ties are broken all the way down to the word itself, because the
	// candidates are collected by ranging over a map: without a total order
	// the same cluster of the same messages can come back with a different
	// name on the next run, which looks like the data changed.
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		if candidates[i].count != candidates[j].count {
			return candidates[i].count > candidates[j].count
		}
		return candidates[i].word < candidates[j].word
	})
	if len(candidates) < topicWordsMin {
		return "", 0
	}
	if len(candidates) > topicWords {
		candidates = candidates[:topicWords]
	}
	var out []string
	var strength float64
	for _, c := range candidates {
		out = append(out, c.word)
		strength += c.score
	}
	return strings.Join(out, " · "), strength
}
