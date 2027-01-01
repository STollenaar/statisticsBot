// Package wrappedcommand serves /wrapped, the server's year in review.
package wrappedcommand

import (
	"bytes"
	"fmt"
	"log/slog"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/stollenaar/statisticsbot/internal/util"
	"github.com/stollenaar/statisticsbot/internal/util/wrapped"
)

var WrappedCmd = WrappedCommand{
	Name:        "wrapped",
	Description: "The server's year in review, as a stack of cards",
}

const (
	// firstYear is the year Discord opened. Anything earlier is a typo, and
	// bounding the option means the empty answer is never a surprise.
	firstYear = 2015

	// attachmentsPerMessage is Discord's limit on files in one message.
	attachmentsPerMessage = 10

	// A full deck names the top posters and rooms, a dozen award winners, the
	// twins, the loner, the paired rooms, the monologuist and their room, and
	// the oddities — comfortably past the budget a single chart needs. These
	// are once-a-year numbers against a fifteen-minute interaction, and a card
	// that reads "821150..." instead of a name has wasted the whole exercise.
	nameFetches = 120
	nameBudget  = 60 * time.Second
)

type WrappedCommand struct {
	Name        string
	Description string
}

func (w WrappedCommand) CreateCommandArguments() []discord.ApplicationCommandOption {
	// Named rather than inlined because MinValue and MaxValue are pointers,
	// and not min and max, which are builtins worth not shadowing.
	// The upper bound is the calendar year rather than the default one, so
	// that somebody can still ask for a year in progress on purpose.
	earliest, latest := firstYear, time.Now().Year()
	return []discord.ApplicationCommandOption{
		discord.ApplicationCommandOptionUser{
			Name:        "user",
			Description: "Wrap one person's year instead of the whole server",
			Required:    false,
		},
		discord.ApplicationCommandOptionInt{
			Name:        "year",
			Description: "Which year to wrap, defaulting to the one just gone",
			Required:    false,
			MinValue:    &earliest,
			MaxValue:    &latest,
		},
	}
}

func (w WrappedCommand) Handler(event *events.ApplicationCommandInteractionCreate) {
	if event.Data.Type() != discord.ApplicationCommandTypeSlash {
		return
	}
	if event.GuildID() == nil {
		return
	}
	// Deferred first and without exception. Gathering a year is a dozen
	// queries over every message in it and drawing the cards is a dozen trips
	// through a browser, which together take far longer than the three seconds
	// Discord allows before it calls the interaction failed.
	if err := event.DeferCreateMessage(util.ConfigFile.SetEphemeral() == discord.MessageFlagEphemeral); err != nil {
		slog.Error("wrapped: deferring", slog.Any("err", err))
		return
	}

	data := event.SlashCommandInteractionData()
	options := wrapped.Options{
		GuildID: event.GuildID().String(),
		Year:    wrapped.DefaultYear(time.Now()),
		Offset:  util.ConfigFile.WRAPPED_UTC_OFFSET,
		Name:    guildName(event),
	}
	// Both options are optional, so they have to be read with the two-value
	// form: indexing a missing one yields a zero option whose accessors panic.
	if user, ok := data.Options["user"]; ok {
		options.UserID = user.Snowflake().String()
	}
	if year, ok := data.Options["year"]; ok {
		options.Year = year.Int()
	}

	names := util.NewNameResolver(event.Client(), options.GuildID).Budget(nameFetches, nameBudget)

	cards, err := wrapped.Build(options, names)
	if err != nil {
		slog.Error("wrapped: gathering the year", slog.Any("err", err))
		w.fail(event, "Something went wrong working out the year.")
		return
	}
	if len(cards) == 0 {
		w.fail(event, emptyYear(options))
		return
	}

	images, err := wrapped.RenderAll(cards)
	if err != nil {
		slog.Error("wrapped: drawing the cards", slog.Any("err", err))
		w.fail(event, "The cards could not be drawn.")
		return
	}

	// The first batch replaces the deferred response and the rest follow it, so
	// the cards arrive in order under the command the user ran.
	for i, batch := range batches(images, options.Year) {
		if i == 0 {
			_, err = event.Client().Rest.UpdateInteractionResponse(event.ApplicationID(), event.Token(),
				discord.MessageUpdate{Files: batch})
		} else {
			_, err = event.Client().Rest.CreateFollowupMessage(event.ApplicationID(), event.Token(),
				discord.MessageCreate{Files: batch, Flags: util.ConfigFile.SetEphemeral()})
		}
		if err != nil {
			slog.Error("wrapped: sending the cards", slog.Any("err", err))
			return
		}
	}
}

// batches splits the cards into messages Discord will accept, naming each file
// for its place in the deck so the client shows them in order.
func batches(images [][]byte, year int) [][]*discord.File {
	var out [][]*discord.File
	for i, image := range images {
		if i%attachmentsPerMessage == 0 {
			out = append(out, nil)
		}
		name := fmt.Sprintf("wrapped-%d-%02d.png", year, i+1)
		last := len(out) - 1
		out[last] = append(out[last], discord.NewFile(name, "", bytes.NewReader(image)))
	}
	return out
}

// emptyYear says what was looked for, because "nothing found" on a command with
// two optional arguments is otherwise impossible to act on.
func emptyYear(o wrapped.Options) string {
	if o.Personal() {
		return fmt.Sprintf("<@%s> did not post anything here in %d. Try another with `year:`.",
			o.UserID, o.Year)
	}
	return fmt.Sprintf("Nothing was posted here in %d. Try another with `year:`.", o.Year)
}

func (w WrappedCommand) fail(event *events.ApplicationCommandInteractionCreate, message string) {
	if _, err := event.Client().Rest.UpdateInteractionResponse(event.ApplicationID(), event.Token(),
		discord.MessageUpdate{Content: &message}); err != nil {
		slog.Error("wrapped: reporting a failure", slog.Any("err", err))
	}
}

// guildName is what the footer of every card calls the server. The cache is
// warm for any guild the bot is in; the fallback is only reached if it is not.
func guildName(event *events.ApplicationCommandInteractionCreate) string {
	if guild, ok := event.Client().Caches.Guild(*event.GuildID()); ok {
		return guild.Name
	}
	return "this server"
}
