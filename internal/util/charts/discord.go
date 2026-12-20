package charts

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"
	"github.com/stollenaar/statisticsbot/internal/util"
)

// getDateRange returns the start and end timestamps based on the selected date range
func (c *ChartTracker) getDateRange() (time.Time, time.Time, error) {
	now := time.Now()
	switch c.DateRange {
	case "7d":
		return now.AddDate(0, 0, -7), now, nil
	case "30d":
		return now.AddDate(0, 0, -30), now, nil
	case "year":
		yearStart := time.Date(now.Year(), 1, 1, 0, 0, 0, 0, now.Location())
		return yearStart, now, nil
	case "custom":
		return *c.CustomDateRange.Start, *c.CustomDateRange.End, nil
	default:
		return time.Time{}, time.Time{}, errors.New("unsupported date range selection")
	}
}

func (c *ChartTracker) getSelectMenuDefaultValue(st discord.SelectMenuDefaultValueType) (response []discord.SelectMenuDefaultValue) {
	switch st {
	case discord.SelectMenuDefaultValueTypeUser:
		for _, i := range c.Users {
			response = append(response, discord.SelectMenuDefaultValue{
				ID:   snowflake.MustParse(i),
				Type: discord.SelectMenuDefaultValueTypeUser,
			})
		}
	case discord.SelectMenuDefaultValueTypeChannel:
		for _, i := range c.Channels {
			response = append(response, discord.SelectMenuDefaultValue{
				ID:   snowflake.MustParse(i),
				Type: discord.SelectMenuDefaultValueTypeChannel,
			})
		}
	}
	return
}

func (c *ChartTracker) BuildComponents(errors map[string][]discord.LayoutComponent) []discord.LayoutComponent {
	var components []discord.LayoutComponent
	components = append(components,
		discord.TextDisplayComponent{
			Content: "Required Settings",
		},
		discord.ActionRowComponent{
			Components: []discord.InteractiveComponent{
				discord.StringSelectMenuComponent{
					CustomID:    "chart_type",
					Placeholder: "Select chart type",
					Options:     c.chartTypeOptions(),
				},
			},
		},
		discord.ActionRowComponent{
			Components: []discord.InteractiveComponent{
				discord.StringSelectMenuComponent{
					CustomID:    "metric_type",
					Placeholder: "Choose a metric to chart...",
					Options:     c.metricOptions(),
				},
			},
		},
	)

	groupedBy := c.getGroupBy()

	if groupedBy != nil {
		components = append(components, *groupedBy)
	}

	components = append(components, c.getDate()...)
	if c.DateRange == "custom" {
		components = append(components, errors["custom_date"]...)
		components = append(components, c.getCustomDate()...)
	}

	components = append(components, c.getOptionalSettings()...)

	components = append(components, discord.ActionRowComponent{
		Components: []discord.InteractiveComponent{
			discord.ButtonComponent{
				Label:    "Submit",
				Style:    discord.ButtonStylePrimary,
				CustomID: "submit_chart_form",
			},
		},
	})

	return components
}

// metricOptions lists the metrics the chosen chart type can present, and clears
// the current selection when it is not among them.
//
// The mirror of chartTypeOptions: between them the two menus never offer a pair
// that does not work. Filtering only one way left the other order of picking
// broken — choose Network first and the menu still offered all ten metrics,
// nine of which silently un-picked the chart type on the next redraw.
func (c *ChartTracker) metricOptions() []discord.StringSelectMenuOption {
	var options []discord.StringSelectMenuOption
	var offered []MetricType
	for _, entry := range metricCatalog {
		if c.ChartType != "" && !compatible(c.ChartType, entry.Type) {
			continue
		}
		offered = append(offered, entry.Type)
		options = append(options, discord.StringSelectMenuOption{
			Label:       entry.Name,
			Value:       entry.Type.ToString(),
			Description: entry.Description,
			Default:     c.Metric == entry.Type,
		})
	}
	if (c.Metric != MetricType{}) && !slices.Contains(offered, c.Metric) {
		c.Metric = MetricType{}
	}
	return options
}

// chartTypeOptions lists the chart types that suit the chosen metric, and
// clears the current selection when it is not among them.
//
// Filtering here rather than refusing at submit time: a form that offers Pie
// for "Avg. Message Length" and then will not generate it is worse than one
// that does not offer it, because nothing says why. With no metric chosen yet
// every type is offered, and the selection is re-checked once there is one.
func (c *ChartTracker) chartTypeOptions() []discord.StringSelectMenuOption {
	types := []struct {
		label, value, description string
		kind                      ChartType
	}{
		{"Pie", "pie", "Shares of a total", PieChart},
		{"Graph", "graph", "A value over a sequence", LineChart},
		{"Histogram", "histogram", "Compare values side by side", BarChart},
		{"Sunburst", "sunburst", "Shares of a total, nested", SunburstChart},
		{"Heatmap", "heatmap", "Two groupings against each other", HeatmapChart},
		{"River", "themeriver", "How a mix shifted over time", ThemeRiverChart},
		{"Radar", "radar", "Compare a few subjects on shared axes", RadarChart},
		{"Scatter", "scatter", "Messages placed by what they are about", ScatterChart},
		{"Network", "network", "Who resembles whom, as a web", NetworkChart},
	}

	var options []discord.StringSelectMenuOption
	var offered []ChartType
	for _, t := range types {
		if (c.Metric != MetricType{}) && !compatible(t.kind, c.Metric) {
			continue
		}
		offered = append(offered, t.kind)
		options = append(options, discord.StringSelectMenuOption{
			Label:       t.label,
			Value:       t.value,
			Description: t.description,
			Default:     c.ChartType == t.kind,
		})
	}
	if c.ChartType != "" && !slices.Contains(offered, c.ChartType) {
		c.ChartType = ""
	}
	return options
}

// compatible reports whether a chart type can present a metric. Both menus are
// filtered through it, so neither can offer half of a pair the other refuses.
//
// Two reasons a pair fails. The first is honesty: a pie, a sunburst and a river
// are claims that the pieces add up to a total, so a mean or a rate in one
// states something false. The second is that the pair has no grouping — a
// scatter is the semantic projection and nothing else, a river needs time on
// its axis — and the grouping is required, so such a pair is a dead end:
// submitting reported "not all required options have been selected" about a
// menu that was not on screen.
//
// Asked of a tracker of its own, never of the form's: getGroupBy pins the
// grouping as a side effect wherever there is only one choice, and a
// hypothetical question must not answer itself for the real form. Which
// groupings exist depends on nothing else.
func compatible(kind ChartType, metric MetricType) bool {
	if !metric.Additive() && kind.partOfWhole() {
		return false
	}
	probe := ChartTracker{ChartType: kind, Metric: metric}
	return probe.getGroupBy() != nil
}

func (c *ChartTracker) getOptionalSettings() []discord.LayoutComponent {
	return []discord.LayoutComponent{
		discord.TextDisplayComponent{
			Content: "Optional Settings",
		},
		discord.ActionRowComponent{
			Components: []discord.InteractiveComponent{
				discord.UserSelectMenuComponent{
					CustomID:      "user_select",
					Placeholder:   "Select users for the chart",
					MaxValues:     5, // or however many users you want to allow
					DefaultValues: c.getSelectMenuDefaultValue(discord.SelectMenuDefaultValueTypeUser),
				},
			},
		},
		discord.ActionRowComponent{
			Components: []discord.InteractiveComponent{
				discord.ChannelSelectMenuComponent{
					CustomID:      "channel_select",
					Placeholder:   "Select channels for the chart",
					MaxValues:     5, // or however many users you want to allow
					DefaultValues: c.getSelectMenuDefaultValue(discord.SelectMenuDefaultValueTypeChannel),
					ChannelTypes: []discord.ChannelType{
						discord.ChannelTypeGuildText,
					},
				},
			},
		},
		util.GetSeparator(),
	}
}

func (c *ChartTracker) getDate() []discord.LayoutComponent {
	return []discord.LayoutComponent{
		discord.ActionRowComponent{
			Components: []discord.InteractiveComponent{
				discord.StringSelectMenuComponent{
					CustomID:    "date_range_select",
					Placeholder: "Select a Date Range",
					Options: []discord.StringSelectMenuOption{
						{
							Label:   "Last 7 days",
							Value:   "7d",
							Default: c.DateRange == "7d",
						},
						{
							Label:   "Last 30 days",
							Value:   "30d",
							Default: c.DateRange == "30d",
						},
						{
							Label:   "This Year",
							Value:   "year",
							Default: c.DateRange == "year",
						},
						{
							Label:   "Custom Range",
							Value:   "custom",
							Default: c.DateRange == "custom",
						},
					},
				},
			},
		},
		util.GetSeparator(),
	}
}

func (c *ChartTracker) getCustomDate() []discord.LayoutComponent {
	startDate, endDate := "Not Set", "Not Set"
	if c.CustomDateRange.Start != nil {
		startDate = c.CustomDateRange.Start.Format("2006-01-02")
	}
	if c.CustomDateRange.End != nil {
		endDate = c.CustomDateRange.End.Format("2006-01-02")
	}

	return []discord.LayoutComponent{
		discord.SectionComponent{
			Components: []discord.SectionSubComponent{
				discord.TextDisplayComponent{
					Content: fmt.Sprintf("### Start Date: %s", startDate),
				},
				discord.TextDisplayComponent{
					Content: fmt.Sprintf("### End Date: %s", endDate),
				},
			},
			Accessory: discord.ButtonComponent{
				Label:    "Set Date Range",
				CustomID: "custom_date_range",
				Style:    discord.ButtonStylePrimary,
			},
		},
		util.GetSeparator(),
	}
}

func (c *ChartTracker) getGroupBy() *discord.ActionRowComponent {

	var options []discord.StringSelectMenuOption

	switch c.ChartType {
	default:
		fallthrough
	case PieChart:
		fallthrough
	case BarChart:
		fallthrough
	case LineChart:
		options = c.getSingleGroupBy()
		// The grouping outlives the metric it was chosen for. Picking "Reaction
		// Count" grouped by Emoji and then switching to "Message Count" left
		// single;reaction selected, which is not among the options any more and
		// sends buildQuery looking for a reaction column on the messages table.
		if !isOption(c.GroupBy, options) {
			c.GroupBy = MetricType{}
		}
	case SunburstChart:
		fallthrough
	case ThemeRiverChart:
		fallthrough
	case RadarChart:
		fallthrough
	case ScatterChart:
		fallthrough
	case NetworkChart:
		fallthrough
	case HeatmapChart:
		options = c.getMultiGroupBy()
		if !isOption(c.GroupBy, options) {
			c.GroupBy = MetricType{}
		}
	}
	if len(options) == 0 {
		return nil
	}

	return &discord.ActionRowComponent{
		Components: []discord.InteractiveComponent{
			discord.StringSelectMenuComponent{
				CustomID:    "group_by",
				Placeholder: "Group chart data by...",
				Options:     options,
			},
		},
	}
}

func (c *ChartTracker) getSingleGroupBy() []discord.StringSelectMenuOption {
	switch c.Metric.Category {
	case "interaction":
		return []discord.StringSelectMenuOption{
			{
				Label:       "User",
				Value:       "interaction;user",
				Description: "Group results by initiator (author)",
				Default:     c.GroupBy == MetricType{Category: "interaction", Metric: "user"},
			},
			{
				Label:       "Bot",
				Value:       "interaction;bot",
				Description: "Group results by the bot",
				Default:     c.GroupBy == MetricType{Category: "interaction", Metric: "bot"},
			},
		}
	case "mood":
		return []discord.StringSelectMenuOption{
			{
				Label:       "Emotion",
				Value:       "mood;label",
				Description: "Group results by emotion",
				Default:     c.GroupBy == MetricType{Category: "mood", Metric: "label"},
			},
		}
	case "semantic":
		// Novelty is a single series over time; the other semantic metrics need
		// two groupings and live in getMultiGroupBy.
		if c.Metric.Metric != "novelty" {
			return []discord.StringSelectMenuOption{}
		}
		return []discord.StringSelectMenuOption{
			{
				Label:       "Date",
				Value:       "single;date",
				Description: "Group results by individual day",
				Default:     c.GroupBy == MetricType{Category: "single", Metric: "date"},
			},
		}
	case "message":
		fallthrough
	case "reaction":
		options := []discord.StringSelectMenuOption{
			{
				Label:       "User",
				Value:       "single;user",
				Description: "Group results by user (author)",
				Default:     c.GroupBy == MetricType{Category: "single", Metric: "user"},
			},
			{
				Label:       "Date",
				Value:       "single;date",
				Description: "Group results by individual day",
				Default:     c.GroupBy == MetricType{Category: "single", Metric: "date"},
			},
			{
				Label:       "Channel",
				Value:       "single;channel",
				Description: "Group results by channel",
				Default:     c.GroupBy == MetricType{Category: "single", Metric: "channel"},
			},
		}
		if c.Metric.Category == "reaction" {
			options = append(options, discord.StringSelectMenuOption{
				Label:       "Emoji",
				Value:       "single;reaction",
				Description: "Group results by the emoji itself",
				Default:     c.GroupBy == MetricType{Category: "single", Metric: "reaction"},
			})
		}
		return options
	default:
		return []discord.StringSelectMenuOption{}
	}
}

func (c *ChartTracker) getMultiGroupBy() []discord.StringSelectMenuOption {
	// Three of the chart types only mean anything for one metric: a scatter is
	// the semantic projection, a network is the similarity matrix, and a river
	// needs a grouping with time on one axis. Offering no grouping leaves
	// CanGenerate false, so the form refuses to submit — better than rendering
	// an empty canvas and calling it a chart.
	switch c.ChartType {
	case ScatterChart:
		if c.Metric != (MetricType{Category: "semantic", Metric: "cluster"}) {
			return nil
		}
	case NetworkChart:
		if c.Metric != (MetricType{Category: "semantic", Metric: "similarity"}) {
			return nil
		}
	case ThemeRiverChart:
		if c.Metric.Category != "mood" && c.Metric.Category != "semantic" {
			return nil
		}
	}

	switch c.Metric.Category {
	case "message":
		c.GroupBy = MetricType{Category: "channel", Metric: "user", MultiAxes: true}
		return []discord.StringSelectMenuOption{
			{
				Label:       "Channel & User",
				Value:       "channel;user;true",
				Description: "Group results by channel and user (author)",
				Default:     true,
			},
		}
	case "reaction":
		return []discord.StringSelectMenuOption{
			{
				Label:       "Reaction & User",
				Value:       "reaction;user;true",
				Description: "Group results by emoji and user (author)",
				Default:     c.GroupBy == MetricType{Category: "reaction", Metric: "user", MultiAxes: true},
			},
			{
				Label:       "Reaction & Channelr",
				Value:       "reaction;channel;true",
				Description: "Group results by emoji and channel",
				Default:     c.GroupBy == MetricType{Category: "reaction", Metric: "channel", MultiAxes: true},
			},
		}
	case "interaction":
		c.GroupBy = MetricType{Category: "interaction", Metric: "user", MultiAxes: true}
		return []discord.StringSelectMenuOption{
			{
				Label:       "Bot & User",
				Value:       "interaction;user;true",
				Description: "Group results by bot and user (author)",
				Default:     true,
			},
		}
	case "mood":
		return c.moodGroupBy()
	case "semantic":
		return c.semanticGroupBy()
	default:
		return []discord.StringSelectMenuOption{}
	}
}

// moodGroupBy offers the second grouping for the emotion metrics, narrowed to
// what the chosen chart can actually draw: a river has to have time on its one
// axis, and a radar compares subjects rather than plotting a sequence.
func (c *ChartTracker) moodGroupBy() []discord.StringSelectMenuOption {
	option := func(label, value, description string, group MetricType) discord.StringSelectMenuOption {
		return discord.StringSelectMenuOption{
			Label:       label,
			Value:       value,
			Description: description,
			Default:     c.GroupBy == group,
		}
	}
	byDate := option("Emotion & Date", "mood;date;true", "How the mix of emotions shifted",
		MetricType{Category: "mood", Metric: "date", MultiAxes: true})
	byUser := option("Emotion & User", "mood;user;true", "Which emotions belong to whom",
		MetricType{Category: "mood", Metric: "user", MultiAxes: true})
	byChannel := option("Emotion & Channel", "mood;channel;true", "Which channels carry which mood",
		MetricType{Category: "mood", Metric: "channel", MultiAxes: true})
	byHour := option("Emotion & Hour", "mood;hour;true", "Which hour of the day carries which mood",
		MetricType{Category: "mood", Metric: "hour", MultiAxes: true})

	switch c.ChartType {
	case ThemeRiverChart:
		return []discord.StringSelectMenuOption{byDate}
	case RadarChart:
		return []discord.StringSelectMenuOption{byUser, byChannel}
	default:
		return []discord.StringSelectMenuOption{byUser, byChannel, byHour, byDate}
	}
}

// semanticGroupBy offers the second grouping for the embedding metrics. Unlike
// the others these are constrained by the metric as much as by the chart: a
// similarity matrix is always between subjects, and a projection is always of
// individual messages.
func (c *ChartTracker) semanticGroupBy() []discord.StringSelectMenuOption {
	option := func(label, value, description string, group MetricType) discord.StringSelectMenuOption {
		return discord.StringSelectMenuOption{
			Label:       label,
			Value:       value,
			Description: description,
			Default:     c.GroupBy == group,
		}
	}

	switch c.Metric.Metric {
	case "similarity":
		return []discord.StringSelectMenuOption{
			option("Between Users", "semantic;user;true", "How alike each pair of people talks",
				MetricType{Category: "semantic", Metric: "user", MultiAxes: true}),
			option("Between Channels", "semantic;channel;true", "How alike each pair of channels reads",
				MetricType{Category: "semantic", Metric: "channel", MultiAxes: true}),
		}
	case "cluster":
		byMessage := option("Messages", "semantic;message;true", "Every message placed by subject matter",
			MetricType{Category: "semantic", Metric: "message", MultiAxes: true})
		byDate := option("Topics & Date", "semantic;date;true", "How the topic mix shifted",
			MetricType{Category: "semantic", Metric: "date", MultiAxes: true})
		if c.ChartType == ScatterChart {
			return []discord.StringSelectMenuOption{byMessage}
		}
		// Only a scatter can place individual messages; on any other chart the
		// projected points have no value to plot and would come out blank.
		return []discord.StringSelectMenuOption{byDate}
	default:
		return []discord.StringSelectMenuOption{}
	}
}

// isOption reports whether a grouping is among the options offered.
//
// Compared as parsed values, not as strings. ToString always writes three
// fields, while the single-axis options are written with two — "single;user",
// not "single;user;false" — so comparing the text claimed that no single
// grouping was ever on offer.
func isOption(selected MetricType, options []discord.StringSelectMenuOption) bool {
	for _, option := range options {
		if GetMetricType(option.Value) == selected {
			return true
		}
	}
	return false
}
