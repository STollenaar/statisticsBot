package charts

import (
	"encoding/json"
	"fmt"
	"strings"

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
