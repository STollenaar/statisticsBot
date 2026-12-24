// Command charts draws every chart the /plot form can produce onto one HTML
// page, from the live database, so a change to the renderers can be looked at
// rather than guessed at.
//
//	DUCKDB_PATH=/path/to/db go run ./tools/charts -guild 497544520695808000
//
// It needs the same DUCKDB_PATH the bot uses, and opens the database directly:
// DuckDB allows a single writer, so stop the bot first or point it at a copy.
//
// Nothing is drawn through Discord, so there is no client to resolve ids with.
// Rather than print nineteen-digit snowflakes, which crowd an axis in a way no
// real name does and so misrepresent the layout, each id is given a stable
// stand-in: "user 3", "channel 7". Pass -ids to see the real ones. Everything
// else — the queries, the groupings, the layout, the labels — is what the bot
// would produce.
package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/stollenaar/statisticsbot/internal/util/charts"
)

func main() {
	var (
		guild = flag.String("guild", "497544520695808000", "guild id to draw")
		// A year rather than the form's own default of thirty days: a page
		// meant to show what every chart looks like is no use when most of
		// them say "no data for that selection", and a quiet month leaves the
		// mood and embedding charts with nothing to draw.
		dateRange = flag.String("range", "year", "date range: 7d, 30d or year")
		out       = flag.String("out", "charts.html", "file to write")
		only      = flag.String("only", "", "comma-separated chart types to draw, e.g. radar,network")
		metric    = flag.String("metric", "", "comma-separated metrics to draw, e.g. mood;count")
		list      = flag.Bool("list", false, "list the combinations and exit, drawing nothing")
		ids       = flag.Bool("ids", false, "label axes with raw ids instead of stand-in names")
	)
	flag.Parse()

	combos := filter(charts.Combinations(), split(*only), split(*metric))
	if len(combos) == 0 {
		fmt.Fprintln(os.Stderr, "no combinations match those filters")
		os.Exit(1)
	}

	if *list {
		for _, combo := range combos {
			fmt.Println(combo.Label())
		}
		return
	}

	file, err := os.Create(*out)
	if err != nil {
		slog.Error("creating the page", slog.Any("err", err))
		os.Exit(1)
	}
	defer file.Close()

	fmt.Fprintf(os.Stderr, "drawing %d charts for guild %s over %s\n",
		len(combos), *guild, *dateRange)
	charts.DebugNames(!*ids)
	if err := charts.DebugPage(file, *guild, *dateRange, combos); err != nil {
		slog.Error("rendering the page", slog.Any("err", err))
		os.Exit(1)
	}

	path, err := filepath.Abs(*out)
	if err != nil {
		path = *out
	}
	fmt.Fprintf(os.Stderr, "wrote file://%s\n", path)
}

// filter narrows the combinations to the chart types and metrics asked for.
// An empty filter means everything, so the two are independent.
func filter(all []charts.Combination, types, metrics []string) []charts.Combination {
	var kept []charts.Combination
	for _, combo := range all {
		if len(types) > 0 && !matchesType(combo, types) {
			continue
		}
		if len(metrics) > 0 && !matchesMetric(combo, metrics) {
			continue
		}
		kept = append(kept, combo)
	}
	return kept
}

// matchesType accepts a chart type either by its name in the code ("line") or
// by the one the /plot menu shows ("graph"), because the menu's word is the
// one anyone reading the page has in front of them.
func matchesType(combo charts.Combination, types []string) bool {
	for _, want := range types {
		if strings.EqualFold(want, string(combo.ChartType)) ||
			strings.EqualFold(want, combo.ChartName()) {
			return true
		}
	}
	return false
}

// matchesMetric accepts a metric either as the form's own value
// ("mood;count") or as just its category ("mood"), because the first is exact
// and the second is what anyone actually types.
func matchesMetric(combo charts.Combination, metrics []string) bool {
	for _, want := range metrics {
		if want == combo.Metric.Category ||
			want == fmt.Sprintf("%s;%s", combo.Metric.Category, combo.Metric.Metric) {
			return true
		}
	}
	return false
}

func split(csv string) []string {
	if strings.TrimSpace(csv) == "" {
		return nil
	}
	parts := strings.Split(csv, ",")
	for i, p := range parts {
		parts[i] = strings.TrimSpace(p)
	}
	return parts
}
