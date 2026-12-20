package charts

import (
	"log/slog"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/stollenaar/statisticsbot/internal/database"
	"github.com/stollenaar/statisticsbot/internal/util"
)

func (c *ChartTracker) getData(client *bot.Client) (data []*ChartData, err error) {
	// Start tracking execution time
	startTime := time.Now()

	defer func() {
		// Calculate total execution time
		duration := time.Since(startTime)
		if util.ConfigFile.DEBUG {
			slog.Debug("getData total execution time", slog.Duration("duration", duration))
		}
	}()

	// The embedding metrics are not a GROUP BY: they compare aggregates against
	// each other or project individual vectors, so they build their rows in Go.
	if c.Metric.Category == "semantic" {
		return c.semanticData(client)
	}

	start, end, err := c.getDateRange()
	if err != nil {
		slog.Error("error getting date range", slog.Any("err", err))
		return nil, err
	}

	query, err := c.buildQuery(start, end)
	if err != nil {
		return nil, err
	}

	// Track execution time for the database query
	queryStartTime := time.Now()
	rs, err := database.QueryDuckDB(query, []interface{}{c.GuildID, start, end})
	defer rs.Close()

	if err != nil {
		return nil, err
	}
	if util.ConfigFile.DEBUG {
		slog.Debug("Database query execution time", slog.Duration("duration", time.Since(queryStartTime)))
	}

	// Names are resolved through one memoizing resolver rather than by
	// pre-loading the whole member list: the caches answer nearly everything,
	// and the ids that are left are people who have since left the guild, whom
	// no amount of pre-loading would have covered.
	names := util.NewNameResolver(client, c.GuildID)
	xKind, yKind := c.GroupBy.axisKinds()

	var allData []*ChartData

	// Track execution time for scanning the data
	scanStartTime := time.Now()
	for rs.Next() {
		var xaxes, yaxes string
		var value float64

		if !c.GroupBy.MultiAxes {
			err = rs.Scan(&xaxes, &value)
		} else {
			err = rs.Scan(&yaxes, &xaxes, &value)
		}
		if err != nil {
			break
		}
		allData = append(allData, &ChartData{
			Xaxes:  xaxes,
			XLabel: label(names, xKind, xaxes),
			Yaxes:  yaxes,
			YLabel: label(names, yKind, yaxes),
			Value:  value,
		})
	}
	if util.ConfigFile.DEBUG {
		slog.Debug("Data scanning execution time", slog.Duration("duration", time.Since(scanStartTime)))
	}

	// Process top 14 and "Other" category
	if !c.GroupBy.MultiAxes &&
		c.GroupBy.Metric != "date" && len(allData) > 14 {
		topData := allData[:14]
		otherValue := 0.0
		for _, d := range allData[14:] {
			otherValue += d.Value
		}
		topData = append(topData, &ChartData{
			Xaxes:  "other",
			XLabel: "Other",
			Yaxes:  "other",
			YLabel: "Other",
			Value:  otherValue,
		})
		data = topData
	} else {
		data = allData
	}

	return
}
