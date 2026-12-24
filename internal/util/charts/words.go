package charts

import (
	"fmt"
	"strings"
)

// wordGrouping puts individual words on the axis instead of a user, a channel
// or a date.
//
// It is a grouping rather than a metric of its own, so it inherits everything
// the message metrics already have — the date range, the user and channel
// filters — and so that every chart type that can draw one category axis can
// draw it. The value is how many messages contain the word, not how many times
// it was said: "Message Count by Word" then means what it says, and a single
// message repeating a word forty times cannot carry the chart on its own.
var wordGrouping = MetricType{Category: "single", Metric: "word"}

const (
	// wordMinLength drops the short words that survive the stopword list by
	// being fragments rather than words: "ok" is a word but tells nobody
	// anything, and splitting on letters leaves plenty of one- and two-letter
	// debris behind urls and markup.
	wordMinLength = 3

	// wordLimit is how many words the query returns. Condense cuts further,
	// down to what each chart can draw, but it can only cut what it was given,
	// and a word cloud wants far more words than a pie wants slices.
	wordLimit = 400
)

// WordQuery counts the messages each word appears in.
//
// The splitting is deliberately crude: the content is lowercased, curly
// apostrophes are folded onto straight ones, and the text is cut on every run
// of characters that is not a letter or an apostrophe. That throws away digits,
// punctuation and the whole of any url or custom-emoji markup except the words
// inside it — "https://github.com/foo" leaves "https", "github", "com" and
// "foo", and the first three are stopwords. Keeping the apostrophe is what
// holds "don't" together; trimming it afterwards is what stops a quoted word
// from counting separately from the same word unquoted.
//
// The placeholders are guild id, start and end, in the order getData binds
// them.
const WordQuery = `
	SELECT word AS xaxes, COUNT(DISTINCT id) AS value
	FROM (
		SELECT id, trim(token, '''') AS word
		FROM (
			SELECT id, unnest(regexp_split_to_array(lower(replace(content, '’', '''')), '[^a-z'']+')) AS token
			FROM latest_messages
			WHERE guild_id = ?
			AND date BETWEEN ? AND ?
			%s
		)
	)
	WHERE length(word) >= %d
	AND word NOT IN (%s)
	GROUP BY word
	ORDER BY value DESC
	LIMIT %d;
`

// buildWordQuery is the query for the word grouping.
//
// Separate from buildQuery because it is not a GROUP BY over the messages
// table: one message becomes as many rows as it has words before anything is
// counted, so the grouping happens a level up from the filtering. Slotting that
// shape into buildQuery's select/group/order template would have meant three
// more format verbs that only one grouping ever uses.
func (c *ChartTracker) buildWordQuery() string {
	filters := c.scope().Predicates("", "author_id")
	whereClause := ""
	if len(filters) > 0 {
		whereClause = "AND " + strings.Join(filters, " AND ")
	}
	return fmt.Sprintf(WordQuery, whereClause, wordMinLength, stopwordList(), wordLimit)
}

// stopwordList renders the stopwords as a quoted SQL list.
func stopwordList() string {
	quoted := make([]string, len(stopwords))
	for i, word := range stopwords {
		quoted[i] = "'" + strings.ReplaceAll(word, "'", "''") + "'"
	}
	return strings.Join(quoted, ", ")
}

// stopwords are the words a word cloud of a chat log has to drop to say
// anything.
//
// Three groups, and the list is one slice because SQL only needs one list.
// First the ordinary English function words, which are the whole of the top of
// any such count — "the" appeared in a tenth of this server's messages.
// Second the contractions, kept in their apostrophe form because the splitter
// holds them together. Third the few words that are function words of chat
// rather than of English: the pieces of a url, and the fillers that carry no
// subject.
//
// Deliberately not exhaustive. A longer list starts removing content — there is
// no agreed boundary, and "work", "people" and "time" are near the top here and
// are genuinely what gets talked about. The aim is only that the cloud is not
// made entirely of grammar.
var stopwords = []string{
	// Articles, pronouns, prepositions, conjunctions, auxiliaries.
	"the", "and", "that", "you", "for", "this", "not", "but", "they", "with",
	"have", "has", "had", "was", "were", "are", "its", "your", "yours",
	"his", "her", "hers", "she", "him", "them", "their", "theirs", "our",
	"ours", "who", "whom", "whose", "what", "when", "where", "which", "why",
	"how", "all", "any", "both", "each", "few", "more", "most", "other",
	"some", "such", "than", "then", "too", "very", "can", "will", "would",
	"should", "could", "shall", "may", "might", "must", "there", "here",
	"from", "about", "above", "after", "again", "against", "because", "been",
	"before", "being", "below", "between", "down", "during", "into", "once",
	"only", "over", "own", "same", "under", "until", "while", "does",
	"did", "doing", "done", "get", "got", "getting", "goes", "going", "gone",
	"just", "like", "make", "made", "making", "out", "off", "one", "two",
	"also", "even", "still", "back", "well", "way", "say", "says", "said",
	"see", "seen", "saw", "know", "known", "knew", "think", "thought",
	"want", "wanted", "need", "needed", "really", "actually", "probably",
	"maybe", "much", "many", "lot", "lots", "thing", "things", "something",
	"anything", "nothing", "everything", "someone", "anyone", "everyone",
	"now", "yet", "already", "always", "never", "ever", "every", "else",
	"sure", "yes", "yeah", "yep", "nope", "okay", "right", "good", "bad",
	"new", "old", "first", "last", "next", "time", "times", "day", "days",

	// Contractions, in the form the splitter leaves them in.
	"i'm", "i've", "i'll", "i'd", "it's", "that's", "there's", "here's",
	"what's", "who's", "he's", "she's", "we're", "they're", "you're",
	"we've", "they've", "you've", "we'll", "they'll", "you'll", "he'll",
	"she'll", "don't", "doesn't", "didn't", "isn't", "aren't", "wasn't",
	"weren't", "won't", "wouldn't", "can't", "couldn't", "shouldn't",
	"haven't", "hasn't", "hadn't", "ain't", "let's", "gonna", "gotta",
	"wanna", "kinda", "sorta",

	// Chat and url debris.
	"http", "https", "www", "com", "net", "org", "html", "discord", "gg",
	"cdn", "media", "tenor", "giphy", "imgur", "gif", "png", "jpg", "jpeg",
	"youtube", "youtu", "watch", "amp", "utm", "source",
}

// completeTail reports whether a grouping's rows are all of them.
//
// Every grouping but one is a GROUP BY over the whole selection, so the rows
// handed to condense are the complete set and anything cut from them can be
// added back as "Other". The word grouping is not: there are hundreds of
// thousands of distinct words in a chat log, nearly all of them typed once, so
// the query stops at wordLimit. Summing what condense then drops would give an
// "Other" that is the rest of the top four hundred rather than the rest of the
// words.
func (m MetricType) completeTail() bool {
	return m != wordGrouping
}

// wordCloudWords is how many names a word cloud draws.
//
// The plugin lays words out by trying positions until one is free, so past a
// few hundred it spends a long time finding room for words that end up drawn
// at the smallest size in the range, where they are a grey texture rather than
// words. Eighty fills the canvas with names that can all be read.
const wordCloudWords = 80

const (
	// wordCloudLegacyPlugin is the build go-echarts asks for, from its own
	// assets host. It registers the series through echarts.extendSeriesModel,
	// which ECharts 5 still exports but no longer honours: against 5.4 the
	// series produces no canvas at all, which is why go-echarts loads ECharts 4
	// alongside it.
	wordCloudLegacyPlugin = "echarts-wordcloud.min.js"

	// wordCloudPlugin is the same plugin's ECharts 5 build, which needs no
	// second copy of the library. Pinned to an exact version: the chart is a
	// picture taken in a browser, so an upstream change would show up as a
	// different image with nothing in this repository to explain it.
	//
	// Loaded from a CDN, like every other script on the page — the ECharts
	// build itself comes from go-echarts' assets host — so rendering a chart
	// already needs the network. It is a second host, which is the cost of
	// this; the alternative was shipping the whole of ECharts 4 to every page
	// that has a word cloud on it.
	wordCloudPlugin = "https://cdn.jsdelivr.net/npm/echarts-wordcloud@2.1.0/dist/echarts-wordcloud.min.js"
)
