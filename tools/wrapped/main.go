// Command wrapped renders a Discord Wrapped from the live database, so a
// change to the cards can be looked at rather than guessed at.
//
//	DUCKDB_PATH=/path/to/db go run ./tools/wrapped -guild 497544520695808000
//
// It needs the same DUCKDB_PATH the bot uses, and opens the database directly:
// DuckDB allows a single writer, so stop the bot first or point it at a copy.
// Rendering needs the same headless Chrome the charts do.
//
// Nothing goes through Discord, so there is no client to resolve ids with and
// each one is given a stable stand-in: "user 3", "channel 7". Pass -ids to see
// the raw snowflakes. Everything else — the queries, the wording, the layout —
// is what the bot would produce.
//
// With -facts it prints the numbers and draws nothing, which is the fast way to
// check a query.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/stollenaar/statisticsbot/internal/util"
	"github.com/stollenaar/statisticsbot/internal/util/wrapped"
)

func main() {
	var (
		guild = flag.String("guild", "497544520695808000", "guild id to wrap")
		user  = flag.String("user", "", "user id for a personal Wrapped; empty wraps the server")
		// The same default the command uses, so the tool reproduces what the
		// bot would do rather than something close to it.
		year  = flag.Int("year", wrapped.DefaultYear(time.Now()), "year to wrap")
		out   = flag.String("out", "wrapped", "directory to write the cards to")
		facts = flag.Bool("facts", false, "print the cards as text and render nothing")
		ids   = flag.Bool("ids", false, "label cards with raw ids instead of stand-in names")
	)
	flag.Parse()

	wrapped.DebugNames(!*ids)
	cards, err := wrapped.Build(wrapped.Options{
		GuildID: *guild,
		UserID:  *user,
		Year:    *year,
		Name:    "this server",
		Offset:  util.ConfigFile.WRAPPED_UTC_OFFSET,
	}, util.NewNameResolver(nil, *guild))
	if err != nil {
		slog.Error("gathering the year", slog.Any("err", err))
		os.Exit(1)
	}
	if len(cards) == 0 {
		fmt.Fprintln(os.Stderr, "nothing happened that year")
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "built %d cards for %d\n", len(cards), *year)

	if *facts {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		for _, card := range cards {
			// The image is a base64 emoji a few kilobytes long, which would
			// bury everything else that is printed.
			if card.Image != "" {
				card.Image = "<image>"
			}
			for i := range card.Rows {
				if card.Rows[i].Image != "" {
					card.Rows[i].Image = "<image>"
				}
			}
			if err := encoder.Encode(card); err != nil {
				slog.Error("printing a card", slog.Any("err", err))
				os.Exit(1)
			}
		}
		return
	}

	if err := os.MkdirAll(*out, 0o755); err != nil {
		slog.Error("making the output directory", slog.Any("err", err))
		os.Exit(1)
	}
	images, err := wrapped.RenderAll(cards)
	if err != nil {
		slog.Error("rendering the cards", slog.Any("err", err))
		os.Exit(1)
	}
	for i, image := range images {
		name := filepath.Join(*out, fmt.Sprintf("%02d.png", i+1))
		if err := os.WriteFile(name, image, 0o644); err != nil {
			slog.Error("writing a card", slog.Any("err", err))
			os.Exit(1)
		}
	}
	path, err := filepath.Abs(*out)
	if err != nil {
		path = *out
	}
	fmt.Fprintf(os.Stderr, "wrote %d cards to %s\n", len(images), path)
}
