package summarizecommand

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/google/uuid"
	"github.com/stollenaar/statisticsbot/internal/database"
	"github.com/stollenaar/statisticsbot/internal/util"
)

var (
	SummarizeCmd = SummarizeCommand{
		Name:        "summarize",
		Description: "summarize past messages from a period of time",
	}
	pastMessages = `
	SELECT author_id, content
	FROM latest_messages
	WHERE guild_id = ?
	AND channel_id = ?
	AND date BETWEEN ? AND ?;
	`
)

type SummarizeCommand struct {
	Name        string
	Description string
}

// CommandParsed parsed struct for count command
type CommandParsed struct {
	Unit string
}

type SummaryRequest struct {
	SummaryBodies []util.SummaryBody `json:"messages"`
}

func (s SummarizeCommand) Handler(event *events.ApplicationCommandInteractionCreate) {
	err := event.DeferCreateMessage(util.ConfigFile.SetEphemeral() == discord.MessageFlagEphemeral)
	if err != nil {
		slog.Error("Error deferring: ", slog.Any("err", err))
		return
	}

	sub := event.SlashCommandInteractionData()

	unit, err := util.ParseTimeArg(sub.Options["unit"].String())
	if err != nil {
		eString := err.Error()
		_, err = event.Client().Rest.UpdateInteractionResponse(event.ApplicationID(), event.Token(), discord.MessageUpdate{
			Content: &eString,
		})
		if err != nil {
			slog.Error("Error editing the response:", slog.Any("err", err))
		}
		return
	}

	now := time.Now()

	// Get all messages in the time frame
	rs, err := database.QueryDuckDB(pastMessages, []interface{}{event.GuildID().String(), event.Channel().ID().String(), now.Add(-unit), now})

	if err != nil {
		eString := "error happened while trying to fetch the messages"
		slog.Error("summarize duckDB error", slog.Any("err", err))
		_, err = event.Client().Rest.UpdateInteractionResponse(event.ApplicationID(), event.Token(), discord.MessageUpdate{
			Content: &eString,
		})
		if err != nil {
			slog.Error("Error editing the response:", slog.Any("err", err))
		}
		return
	}
	defer rs.Close()

	var messages []util.SummaryBody

	// The summary reads better, and the model distinguishes speakers far more
	// reliably, when the authors are named. Nick alone used to leave everyone
	// without a server nickname identified by their raw snowflake.
	names := util.NewNameResolver(event.Client(), event.GuildID().String())

	for rs.Next() {
		var author_id, content string
		err := rs.Scan(&author_id, &content)
		if err != nil {
			eString := "error happened while trying to build summary body"
			slog.Error("summarize duckDB error", slog.Any("err", err))
			_, err = event.Client().Rest.UpdateInteractionResponse(event.ApplicationID(), event.Token(), discord.MessageUpdate{
				Content: &eString,
			})
			if err != nil {
				slog.Error("Error editing the response:", slog.Any("err", err))
			}
			return
		}
		messages = append(messages, util.SummaryBody{
			Author:  names.User(author_id),
			Message: content,
		})
	}

	// Save the invocation so it can be retried if the summary fails
	messagesJSON, _ := json.Marshal(messages)
	invID := uuid.New().String()
	if saveErr := database.SaveSummaryInvocation(invID, event.GuildID().String(), event.Channel().ID().String(), sub.Options["unit"].String(), string(messagesJSON)); saveErr != nil {
		slog.Warn("Failed to save summary invocation", slog.Any("err", saveErr))
	}

	// Get and create the summary
	summaries, rawResponse, err := GetSummary(messages)
	if err != nil {
		// Recorded against the invocation, not just logged: the admin view and
		// its JSON export are where a failure is looked at, often days later and
		// after the pod that logged it is gone.
		if saveErr := database.UpdateSummaryInvocation(invID, rawResponse, "failed", err); saveErr != nil {
			slog.Error("Failed to record the summary failure", slog.String("invocation", invID), slog.Any("err", saveErr))
		}
		eString := "error happened while trying to generate the summaries"
		slog.Error("summarize error", slog.String("invocation", invID), slog.Any("err", err))
		_, err = event.Client().Rest.UpdateInteractionResponse(event.ApplicationID(), event.Token(), discord.MessageUpdate{
			Content: &eString,
		})
		if err != nil {
			slog.Error("Error editing the response:", slog.Any("err", err))
		}
		return
	}
	if len(summaries.Summaries) == 0 {
		if saveErr := database.UpdateSummaryInvocation(invID, rawResponse, "empty", nil); saveErr != nil {
			slog.Error("Failed to record the empty summary", slog.String("invocation", invID), slog.Any("err", saveErr))
		}
		eString := "summarize returned empty, clanker likely had an oopsie"
		_, err = event.Client().Rest.UpdateInteractionResponse(event.ApplicationID(), event.Token(), discord.MessageUpdate{
			Content: &eString,
		})
		if err != nil {
			slog.Error("Error editing the response:", slog.Any("err", err))
		}
		return
	}
	if saveErr := database.UpdateSummaryInvocation(invID, rawResponse, "success", nil); saveErr != nil {
		slog.Error("Failed to record the summary success", slog.String("invocation", invID), slog.Any("err", saveErr))
	}

	embed := discord.Embed{
		Title: fmt.Sprintf("Summary of the past %s", sub.Options["unit"].String()),
	}

	for _, summary := range summaries.Summaries {
		embed.Fields = append(embed.Fields, discord.EmbedField{
			Name:  summary.Topic,
			Value: summary.Summary,
		})
	}
	message, err := event.Client().Rest.UpdateInteractionResponse(event.ApplicationID(), event.Token(), discord.MessageUpdate{
		Embeds: &[]discord.Embed{embed},
	})
	if err != nil {
		slog.Error("Error editing the response:", slog.Any("err", err))
		return
	}

	// Track where the summary landed so the admin command can link back to it
	if saveErr := database.SetSummaryInvocationMessage(invID, message.ID.String()); saveErr != nil {
		slog.Warn("Failed to save summary message ID", slog.Any("err", saveErr))
	}
}

func (s SummarizeCommand) ParseArguments(bot *discordgo.Session, interaction *discordgo.InteractionCreate) interface{} {
	parsedArguments := new(CommandParsed)

	// Access options in the order provided by the user.
	options := interaction.ApplicationCommandData().Options
	// Or convert the slice into a map
	optionMap := make(map[string]*discordgo.ApplicationCommandInteractionDataOption, len(options))
	for _, opt := range options {
		optionMap[opt.Name] = opt
	}

	if option, ok := optionMap["unit"]; ok {
		// Option values must be type asserted from interface{}.
		// Discordgo provides utility functions to make this simple.
		parsedArguments.Unit = option.StringValue()
	}
	return parsedArguments
}

func (s SummarizeCommand) CreateCommandArguments() []discord.ApplicationCommandOption {
	return []discord.ApplicationCommandOption{
		discord.ApplicationCommandOptionString{
			Name:        "unit",
			Description: "How far back to summarize the messages",
			Required:    true,
		},
	}
}

func GetSummary(messages []util.SummaryBody) (out util.SummaryResponse, rawResponse string, err error) {
	data, err := json.Marshal(messages)
	if err != nil {
		return util.SummaryResponse{}, "", err
	}
	if util.ConfigFile.DEBUG {
		d, _ := json.MarshalIndent(messages, "", "    ")
		os.WriteFile("summary.json", d, 0644)
	}
	prompt := fmt.Sprintf(
		"You are an AI that outputs valid JSON only.\n"+
			"Summarize and group the following Discord messages by topic.\n"+
			"Use the exact author names provided in the input.\n"+
			"Return a JSON object with a \"messages\" array where each element has a \"topic\" and \"summary\" field.\n\n"+
			"Input:\n%s",
		string(data))
	resp, err := util.CreateOllamaGeneration(util.OllamaGenerateRequest{
		Model:            util.ConfigFile.OLLAMA_MODEL,
		Temperature:      0.2,
		FrequencePenalty: 1.8,
		PresencePenalty:  1.2,
		MaxTokens:        len(data) + 1000,
		Messages:         []map[string]string{{"role": "user", "content": prompt}},
		ResponseFormat: map[string]interface{}{
			"type": "json_object",
			"properties": map[string]interface{}{
				"messages": map[string]interface{}{
					"type":     "array",
					"minItems": 1,
					"maxItems": 20,
					"items": map[string]interface{}{
						"type": "json_object",
						"properties": map[string]interface{}{
							"topic": map[string]interface{}{
								"type": "string",
							},
							"summary": map[string]interface{}{
								"type": "string",
							},
						},
						"required": []string{"topic", "summary"},
					},
				},
			},
			"required": []string{"messages"},
		},
		Stream: false,
	})
	if err != nil {
		return util.SummaryResponse{}, "", err
	}

	// An empty choices array is a valid json response from the endpoint, so this
	// has to be checked rather than indexed.
	if len(resp.Choices) == 0 {
		return util.SummaryResponse{}, "", errors.New("ollama returned no choices")
	}

	rawResponse = resp.Choices[0].Message.Content
	slog.Debug("Raw response for summarize", slog.String("rawResponse", rawResponse))
	if err = json.Unmarshal([]byte(rawResponse), &out); err != nil {
		// rawResponse is returned alongside this, so the stored invocation keeps
		// what the model actually said. Named so that reading the error alone
		// tells you to go and look at it.
		err = fmt.Errorf("the model did not return the requested JSON (see raw_response): %w", err)
		return
	}

	// Members without a nickname are passed to the model by ID, so any that come
	// back have to be turned into mentions before they reach Discord.
	for i, summary := range out.Summaries {
		out.Summaries[i].Topic = util.MentionifyIDs(summary.Topic)
		out.Summaries[i].Summary = util.MentionifyIDs(summary.Summary)
	}
	return
}
