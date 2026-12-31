package charts

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/go-echarts/go-echarts/v2/charts"
	"github.com/go-echarts/go-echarts/v2/opts"
	"github.com/stollenaar/statisticsbot/internal/database"
)

// The canvas is a fixed pixel size rather than "100%".
//
// A percentage width makes the image as wide as whatever window headless Chrome
// happened to open, because the snapshot is the canvas itself — getDataURL
// exports at the canvas's own size. That produced a very wide, short picture
// which Discord then scaled down to fit its embed width, shrinking the axis text
// with it. Worse, every percentage in the layout below meant a different number
// of pixels depending on the browser, so a layout that fit on one machine
// clipped on another.
//
// 960x620 is about 3:2, which Discord shows inline without downscaling.
const (
	canvasWidth  = "960px"
	canvasHeight = "620px"
)

const (
	// labelRunes is the longest a category label may be before it is cut short.
	//
	// Fifteen rotated labels of a username's full length do not fit along a
	// 960px axis however the grid is arranged, and ECharts responds to labels
	// that do not fit by drawing them anyway, outside the canvas, where they are
	// cropped mid-word. Cutting them here is the honest version of the same
	// compromise: the chart says "annoyingly_lo…" rather than showing the first
	// half of a name and implying nothing follows.
	labelRunes = 16

	// titleFontSize and labelFontSize keep the text legible once Discord has
	// scaled the image into a message.
	titleFontSize = 16
	labelFontSize = 11
)

// baseOptions are the global options every chart shares: the canvas, a centred
// title, and no animation.
//
// Animation has to stay off for every chart, not just most: the snapshot is
// taken as soon as the chart div is visible, so an animating chart is
// photographed mid-transition.
func baseOptions(title, subtitle string) []charts.GlobalOpts {
	return []charts.GlobalOpts{
		charts.WithInitializationOpts(opts.Initialization{
			BackgroundColor: "#FFFFFF",
			Width:           canvasWidth,
			Height:          canvasHeight,
		}),
		charts.WithAnimation(false),
		charts.WithTitleOpts(opts.Title{
			// Centred, so a long title grows symmetrically instead of running
			// off one edge. The previous Right: "40%" pinned the title's right
			// edge four tenths in from the right, which put anything longer
			// than about thirty characters partly off the left of the canvas.
			Title:         title,
			Subtitle:      subtitle,
			Left:          "center",
			Top:           "10px",
			TitleStyle:    &opts.TextStyle{FontSize: titleFontSize},
			SubtitleStyle: &opts.TextStyle{FontSize: labelFontSize, Color: "#888888"},
		}),
	}
}

// cartesianGrid is the plotting area for the charts drawn on x and y axes.
//
// ContainLabel is what stops the clipping: with it set, the margins below are
// measured to the outside of the axis labels, so ECharts shrinks the plot until
// the labels fit rather than letting them run off the canvas. The top margin
// leaves room for the title, and more of it when a legend sits underneath.
func cartesianGrid(withLegend bool) charts.GlobalOpts {
	top := "16%"
	if withLegend {
		top = "24%"
	}
	return charts.WithGridOpts(opts.Grid{
		Left:         "4%",
		Right:        "5%",
		Bottom:       "4%",
		Top:          top,
		ContainLabel: opts.Bool(true),
	})
}

// namedAxisGrid is the plotting area for a chart whose axes carry names rather
// than tick labels.
//
// ContainLabel measures to the outside of the labels, and an axis name is not
// one: with the ticks unlabelled the plot ran to within a few pixels of the
// bottom edge and "component 1", drawn below it, was cut in half. The extra
// bottom margin is the room that name needs.
func namedAxisGrid() charts.GlobalOpts {
	return charts.WithGridOpts(opts.Grid{
		Left:         "5%",
		Right:        "5%",
		Bottom:       "8%",
		Top:          "24%",
		ContainLabel: opts.Bool(true),
	})
}

// topLegend is the legend for the charts whose series are only distinguishable
// by colour. Width keeps it inside the canvas, where ECharts wraps it onto a
// second row instead of running the last entries off the edge.
func topLegend() charts.GlobalOpts {
	return charts.WithLegendOpts(opts.Legend{
		Show:      opts.Bool(true),
		Top:       "40px",
		Left:      "center",
		Width:     "88%",
		ItemWidth: 14,
		TextStyle: &opts.TextStyle{FontSize: labelFontSize},
	})
}

// noLegend hides the legend, for the charts that label their data in place.
func noLegend() charts.GlobalOpts {
	return charts.WithLegendOpts(opts.Legend{Show: opts.Bool(false)})
}

// denseAxis is the number of categories past which the axis stops trying to
// label all of them.
//
// A year grouped by day is 365 categories. Forced to show every one, ECharts
// draws 365 labels two pixels apart — an illegible smear — and, with
// ContainLabel on, reserves enough height for them, squashing the plot above
// into a strip. Past this many it labels as many as fit instead, which for
// dates is no loss: the reader needs the scale, not every tick.
const denseAxis = 20

// denseAxisLabels is how many labels a dense axis keeps. A date at 11px drawn
// at 45 degrees takes about 50px of the axis, and the plot is about 900px wide.
const denseAxisLabels = 15

// categoryAxisLabel is the label configuration for a category axis holding n
// categories, angled by rotate so neighbours do not collide.
func categoryAxisLabel(n int, rotate float64) *opts.AxisLabel {
	// An explicit stride, rather than ECharts' "auto" or its hideOverlap. Both
	// were tried against a year of daily labels and both still drew them on top
	// of each other, and the layout should not depend on which ECharts build
	// the assets host happens to serve. Arithmetic here always holds.
	step := 1
	if n > denseAxis {
		step = (n + denseAxisLabels - 1) / denseAxisLabels
	}
	return &opts.AxisLabel{
		Show:     opts.Bool(true),
		Interval: rawNumber(step - 1),
		Rotate:   rotate,
		FontSize: labelFontSize,
	}
}

// shorten cuts a label to labelRunes, marking that it was cut.
//
// Measured in runes, not bytes: a label is cut for how wide it draws, and
// cutting bytes would also split a multi-byte character in half and leave
// invalid UTF-8 on the axis.
func shorten(label string) string {
	runes := []rune(label)
	if len(runes) <= labelRunes {
		return label
	}
	return strings.TrimSpace(string(runes[:labelRunes])) + "…"
}

// shortenLabels returns the rows with their display labels cut to length.
//
// Applied once before rendering rather than inside each generator, so every
// chart type gets it and a new one cannot forget to. The rows are copied: the
// caller's data is also what the debug HTML and the tests inspect, and a
// renderer must not rewrite its input.
//
// Labels naming a custom emoji are left alone. They are replaced by a 20px
// image at render time, so their length never reaches the canvas, and the
// substitution is keyed by the exact label text — cutting it would silently stop
// the emoji from being recognised.
func shortenLabels(data []*ChartData) []*ChartData {
	out := make([]*ChartData, len(data))
	for i, d := range data {
		row := *d
		if _, isEmoji := database.EmojiDataURI(row.XLabel); !isEmoji {
			row.XLabel = shorten(row.XLabel)
		}
		if _, isEmoji := database.EmojiDataURI(row.YLabel); !isEmoji {
			row.YLabel = shorten(row.YLabel)
		}
		// The third stage of a flow grouping, empty everywhere else. shorten
		// leaves an empty label empty, so this costs the other groupings
		// nothing.
		if _, isEmoji := database.EmojiDataURI(row.ZLabel); !isEmoji {
			row.ZLabel = shorten(row.ZLabel)
		}
		out[i] = &row
	}
	return out
}

// rawNumber writes an integer into a go-echarts string field so that it comes
// out of the template as a JSON number.
//
// axisLabel.interval has to be a number. opts.AxisLabel types it as a string,
// which JSON-encodes with quotes, and ECharts then does interval + 1 on it: for
// "24" that is the string "241", so a year of dates was labelled twice, at day
// 0 and day 241. The renderer strips these markers, which is how go-echarts
// passes raw JavaScript through — see emoji.go, which uses the same mechanism
// for functions.
func rawNumber(n int) string {
	return "__f__" + strconv.Itoa(n) + "__f__"
}

// seriesBoxJS confines a series to a box inside the canvas.
//
// For a graph there is nothing else that can: a force layout spreads to fill
// whatever it is given, and a graph has no grid to be laid out in. ECharts does
// take top/right/bottom/left on the series itself, but opts.GraphChart has no
// fields for them, so it goes the same way the emoji labels do — a second
// setOption after the first, which merges into the series already there. See
// emoji.go for why that mechanism exists.
//
// Without it the nodes drifted onto the title and off the top of the canvas,
// differently on every render, because the initial positions of a force layout
// are random.
func seriesBoxJS(top, right, bottom, left string) string {
	return fmt.Sprintf(
		`%%MY_ECHARTS%%.setOption({series:[{top:%q,right:%q,bottom:%q,left:%q}]});`,
		top, right, bottom, left)
}

// truncated describes a top-N cut as "6 of 14 users", or "" when nothing was
// cut.
//
// Every chart here keeps only the largest few of something — a radar would be
// unreadable with thirty shapes on it, a heatmap with a hundred columns — and
// until now it dropped the rest in silence. A reader has no way to tell a server
// of six people from the six busiest of thirty, and will reasonably assume the
// first. Saying so under the title costs one line of the picture.
func truncated(kept, total int, noun string) string {
	if kept >= total {
		return ""
	}
	return fmt.Sprintf("%d of %d %s", kept, total, noun)
}

// showing turns one or more truncation notes into the clause that announces
// them: "showing 6 of 64 subjects, 8 of 457 axes". Empty when nothing was cut.
//
// Separate from subtitle because the two cuts are announced by different
// parts of the pipeline and only this one shares a verb: condense's note
// ("by week") is a sentence of its own, while a chart that cut both of its
// axes should not say "showing" twice.
func showing(notes ...string) string {
	var kept []string
	for _, note := range notes {
		if note != "" {
			kept = append(kept, note)
		}
	}
	if len(kept) == 0 {
		return ""
	}
	return "showing " + strings.Join(kept, ", ")
}

// subtitle joins the notes that apply, dropping the empty ones.
//
// Each note stands on its own — "by week", "showing 6 of 27 bands" — because
// they come from two places that do not know about each other: condense cuts
// the rows down before the chart type sees them, and several chart types cut
// again while building. Joining them with a separator rather than a shared
// prefix is what lets either side say nothing.
func subtitle(notes ...string) string {
	var kept []string
	for _, note := range notes {
		if note != "" {
			kept = append(kept, note)
		}
	}
	return strings.Join(kept, " · ")
}

// heatmapGrid is the plotting area for a heatmap.
//
// A heatmap carries its colour bar between the title and the plot — it is the
// only chart here whose key is a gradient rather than a list of names — so the
// plot starts lower than the other cartesian charts.
func heatmapGrid() charts.GlobalOpts {
	return charts.WithGridOpts(opts.Grid{
		Left:         "4%",
		Right:        "5%",
		Bottom:       "4%",
		Top:          "22%",
		ContainLabel: opts.Bool(true),
	})
}
