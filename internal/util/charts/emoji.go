package charts

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/go-echarts/go-echarts/v2/opts"
	"github.com/stollenaar/statisticsbot/internal/database"
)

// emojiLabelSize is the rendered size, in pixels, of a custom emoji standing in
// for an axis or series label. Discord serves these at 128px; 20 matches the
// surrounding 10-12px label text closely enough to sit on the same line without
// pushing the axis area out.
const emojiLabelSize = 20

// Custom emoji cannot be drawn as text: a Discord emoji is an image, and the
// name is only a handle for it. ECharts can draw an image inside a label through
// its rich-text styles, where a `{key|}` marker in the label text is filled by a
// named style whose background is an image:
//
//	axisLabel: {
//	  formatter: '{e0|}',
//	  rich: { e0: { backgroundColor: { image: <url> }, width: 20, height: 20 } }
//	}
//
// Two things make this awkward from Go, and both are handled here rather than at
// the call sites:
//
// go-echarts has no field for it. opts.AxisLabel carries Formatter and
// BackgroundColor but no Rich, and opts.Label has neither, so the typed API
// cannot express the image form (BackgroundColor is a string, ECharts wants an
// object). What it does offer is AddJSFuncs: those run in the page after
// setOption, with %MY_ECHARTS% replaced by the chart instance. A second
// setOption merges into the existing option, so the formatter and rich styles
// can be attached to an axis that was otherwise configured normally.
//
// The image itself has to be inline. The renderer is headless Chrome loading a
// file:// page, so a cdn.discordapp.com URL would be a network fetch racing the
// screenshot. database.CustomEmojiCache already holds the bytes base64-encoded
// (fetched once by FetchDiscordEmojiImage and persisted in the emojis table), so
// a data URI costs nothing at render time.

// emojiDataURI returns a data URI for a guild custom emoji, and reports whether
// the guild has one by that name.
func emojiDataURI(name string) (string, bool) {
	encoded, ok := database.CustomEmojiCache[strings.Trim(name, ":")]
	if !ok || encoded == "" {
		return "", false
	}
	return "data:" + sniffImageMIME(encoded) + ";base64," + encoded, true
}

// sniffImageMIME identifies an image from the start of its base64 encoding.
//
// The cache stores bytes without recording a type, and animated emoji are GIFs
// while the rest are PNGs. Chrome will often sniff a mislabelled data URI
// anyway, but not dependably, so the type is taken from the payload. Base64
// encodes three bytes to four characters, so a fixed prefix of the bytes is a
// fixed prefix of the encoding, and these magic numbers are all long enough to
// survive that alignment.
func sniffImageMIME(encoded string) string {
	switch {
	case strings.HasPrefix(encoded, "R0lGOD"): // GIF87a / GIF89a
		return "image/gif"
	case strings.HasPrefix(encoded, "iVBORw0KGgo"): // \x89PNG\r\n\x1a\n
		return "image/png"
	case strings.HasPrefix(encoded, "/9j/"): // JPEG SOI + JFIF
		return "image/jpeg"
	case strings.HasPrefix(encoded, "UklGR"): // RIFF (WebP)
		return "image/webp"
	default:
		return "image/png"
	}
}

// richImageStyle is one ECharts rich-text style holding a single image.
type richImageStyle struct {
	BackgroundColor richImage `json:"backgroundColor"`
	Width           int       `json:"width"`
	Height          int       `json:"height"`
}

type richImage struct {
	Image string `json:"image"`
}

// emojiRich maps each label that names a custom emoji to a rich-text style
// holding that emoji's image, keyed by a short marker name.
//
// Returns the label -> marker map and the marker -> style map, or ok=false when
// none of the labels name a custom emoji, in which case the caller leaves the
// chart alone. Labels are visited in order and keyed by position so the output
// is stable for a given chart, which keeps the generated JS diffable.
func emojiRich(labels []string) (markers map[string]string, styles map[string]richImageStyle, ok bool) {
	markers, styles = map[string]string{}, map[string]richImageStyle{}
	for _, label := range labels {
		if _, seen := markers[label]; seen {
			continue
		}
		uri, found := emojiDataURI(label)
		if !found {
			continue
		}
		marker := fmt.Sprintf("e%d", len(styles))
		markers[label] = marker
		styles[marker] = richImageStyle{
			BackgroundColor: richImage{Image: uri},
			Width:           emojiLabelSize,
			Height:          emojiLabelSize,
		}
	}
	if len(styles) == 0 {
		return nil, nil, false
	}
	return markers, styles, true
}

// emojiAxisLabelJS returns JavaScript that redraws one axis's labels as emoji
// images, or "" when none of the labels name a custom emoji.
//
// axis is "xAxis" or "yAxis". Labels with no custom emoji fall through the
// formatter unchanged, so a mixed axis of usernames and emoji renders both.
func emojiAxisLabelJS(axis string, labels []string) string {
	markers, styles, ok := emojiRich(labels)
	if !ok {
		return ""
	}
	return fmt.Sprintf(
		`(function(){var m=%s,r=%s;%s%%MY_ECHARTS%%.setOption({%s:{axisLabel:{formatter:function(v){return m[v]?'{'+m[v]+'|}':v;},rich:r}}});})();`,
		mustJSON(markers), mustJSON(styles), preloadJS, axis,
	)
}

// emojiSeriesLabelJS is emojiAxisLabelJS for charts whose labels come from the
// series data rather than an axis, such as pie and sunburst. Their formatter is
// handed the whole parameter object instead of a bare value.
func emojiSeriesLabelJS(labels []string) string {
	markers, styles, ok := emojiRich(labels)
	if !ok {
		return ""
	}
	return fmt.Sprintf(
		`(function(){var m=%s,r=%s;%s%%MY_ECHARTS%%.setOption({series:[{label:{formatter:function(p){return m[p.name]?'{'+m[p.name]+'|}':p.name;},rich:r}}]});})();`,
		mustJSON(markers), mustJSON(styles), preloadJS,
	)
}

// A word cloud cannot take the rich-text route above. The cloud is not an
// ECharts series but a plugin that lays words out itself: it measures the glyphs
// it is about to paint, finds each word a free box of that size, and then draws
// it as a bare zrender Text whose content it assigns itself. There is no
// formatter to intercept, and a `{e0|}` marker handed to it as a word would be
// measured and painted literally, braces and all. Both halves of the problem
// have to be solved where the plugin leaves them: the box, before layout, and
// the image, after it.

// wordCloudEmojiPlaceholder is the word a custom emoji is laid out as.
//
// The names cannot be laid out as themselves. The plugin sizes each word's box
// by measuring its text, so ":mitchsurprise:" reserves a box seven times wider
// than it is tall; an emoji image centred in that box is both tiny — it can be
// no taller than the line — and surrounded by a hole the size of the word it
// replaced. A cloud of twenty custom emoji came out as a scattering of dots.
//
// U+2B1B BLACK LARGE SQUARE is drawn from the same colour-emoji font that draws
// the unicode emoji sharing this cloud — the Dockerfile installs it for them —
// so the plugin reserves the same square box for it that it reserves for a 😂 of
// equal value, measuring a little wider than the font size. Dropping the image
// into that box at the font size therefore leaves it inside the space the layout
// set aside, and at the size a unicode emoji of the same count is drawn, which is
// the only way the two kinds of emoji in one cloud can be compared by eye.
//
// The name is lost by this, which costs nothing while the cloud has no tooltip
// and no legend: nothing reads a word back out.
const wordCloudEmojiPlaceholder = "\u2B1B"

// swapWordCloudEmoji rewrites the names of the words that are custom emoji to
// the placeholder, and returns the JavaScript that paints each one's image over
// its placeholder once the layout has put it somewhere. Returns "" when no word
// is a custom emoji, leaving the cloud free of injected JavaScript.
//
// allowed is the grouping's own axis labels, which is empty unless the axis
// holds emoji — the same gate the other chart types use, and for the same
// reason: a guild emoji named after an ordinary word must not turn that word
// into a picture.
func swapWordCloudEmoji(words []opts.WordCloudData, allowed []string) string {
	onAxis := make(map[string]bool, len(allowed))
	for _, label := range allowed {
		onAxis[label] = true
	}

	// Keyed by position in the series data, because every emoji is laid out
	// under the same placeholder and the name can no longer tell them apart.
	images := map[int]string{}
	for i, word := range words {
		if !onAxis[word.Name] {
			continue
		}
		uri, found := emojiDataURI(word.Name)
		if !found {
			continue
		}
		images[i] = uri
		words[i].Name = wordCloudEmojiPlaceholder
	}
	if len(images) == 0 {
		return ""
	}
	return fmt.Sprintf(wordCloudEmojiJS, mustJSON(images),
		wordCloudEmojiTries, wordCloudEmojiWait)
}

const (
	// wordCloudEmojiTries and wordCloudEmojiWait bound the wait for the layout.
	//
	// The plugin lays the cloud out in a timer rather than during setOption, so
	// when this script runs not one word has been placed yet and there is
	// nothing to paint over. Waiting by polling, rather than by wrapping the
	// per-word callback the plugin hangs off its series model, keeps this out
	// of the plugin's internals at the cost of painting up to one interval
	// after the layout finishes — and the interval has to stay short, because
	// the screenshot is taken on a timer of its own. Five seconds in total,
	// which is far longer than a cloud takes to lay out; the loop stops as soon
	// as the last emoji is painted, so the ceiling is only ever reached when a
	// word was dropped for want of room and its element never appears.
	wordCloudEmojiTries = 200
	wordCloudEmojiWait  = 25
)

// wordCloudEmojiJS paints each emoji's image over the placeholder the plugin
// laid out for it.
//
// The word is a zrender Text centred on the box the layout found for it, so an
// image of the font size centred on the same point lands exactly where the word
// was, and the word itself is then hidden. The image is added only once it has
// decoded: zrender draws an image that is not ready as nothing and has nothing
// to repaint on when it becomes ready, and the screenshot is taken as soon as
// the chart is visible. Until then the placeholder stays on screen, so losing
// that race costs a square rather than a hole.
const wordCloudEmojiJS = `(function(){
var uris=%[1]s,chart=%%MY_ECHARTS%%,images={},placed={},want=Object.keys(uris).length,done=0;
Object.keys(uris).forEach(function(key){
	var image=new Image();
	image.onload=function(){images[key]=image;paint();};
	image.src=uris[key];
});
function paint(){
	var data;
	try{data=chart.getModel().getSeriesByIndex(0).getData();}catch(e){return false;}
	var drew=false;
	Object.keys(uris).forEach(function(key){
		if(placed[key]||!images[key]){return;}
		var el=data.getItemGraphicEl(+key);
		if(!el){return;}
		var size=el.style.fontSize;
		el.parent.add(new echarts.graphic.Image({
			x:el.x,y:el.y,rotation:el.rotation,scaleX:el.scaleX,scaleY:el.scaleY,
			style:{image:images[key],x:-size/2,y:-size/2,width:size,height:size}
		}));
		el.ignore=true;placed[key]=true;done++;drew=true;
	});
	if(drew){chart.getZr().refresh();}
	return done===want;
}
var tries=0;
(function wait(){if(paint()||++tries>%[2]d){return;}setTimeout(wait,%[3]d);})();
})();`

// preloadJS starts decoding every emoji before the option that references them
// is applied.
//
// The screenshot is taken by evaluating getDataURL() as soon as the chart div
// becomes visible, and zrender draws an image that has not finished loading as
// nothing, repainting only once its onload fires. Touching each src first gives
// the decode a head start on the round trip from the snapshot driver. It is a
// head start and not a guarantee, which is why the emoji tests assert on a real
// screenshot rather than on the generated option alone.
const preloadJS = `Object.keys(r).forEach(function(k){var i=new Image();i.src=r[k].backgroundColor.image;});`

// mustJSON marshals values that cannot fail to marshal: plain maps of strings
// and of a local struct of strings and ints.
func mustJSON(v any) string {
	out, err := json.Marshal(v)
	if err != nil {
		// Unreachable for the types this is called with; a panic here would be a
		// programming error, not a runtime condition.
		panic(fmt.Sprintf("charts: marshalling emoji label styles: %v", err))
	}
	return string(out)
}
