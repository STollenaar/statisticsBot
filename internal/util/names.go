package util

import (
	"context"
	"log/slog"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
)

const (
	// maxNameFetches bounds how many ids one resolver will go to the API for.
	// The caches answer almost everything; the fetches are for people who left
	// the guild and channels the bot can no longer see. A chart shows at most
	// fifteen subjects, so this is roughly double the worst honest case and
	// stops a malformed grouping from turning into hundreds of requests.
	maxNameFetches = 40

	// nameFetchTimeout bounds the whole set of fetches for one resolver. An
	// interaction has fifteen minutes, but a chart that spends ten of them
	// looking up usernames has already failed at its job.
	//
	// The clock starts at the first fetch, not when the resolver is built: a
	// caller that gathers its data first and labels it afterwards would
	// otherwise hand every lookup an already-expired deadline and get raw
	// snowflakes back without a single request leaving the process.
	nameFetchTimeout = 10 * time.Second
)

// NameResolver turns Discord ids into the names a person recognises, memoizing
// every answer — including the failures, so a departed user is looked up once
// rather than once per row.
//
// Resolution order for a user is nickname, then display name, then username,
// which is what Member.EffectiveName gives. Falling back to the raw id is the
// last resort: it is ugly, but an id at least identifies who the row is about,
// whereas "unknown" would merge every departed member into one bar.
//
// A resolver is not safe for concurrent use and is meant to be built per
// request: the cached names are only as fresh as the caches it read them from.
type NameResolver struct {
	client  *bot.Client
	guildID snowflake.ID

	users    map[string]string
	channels map[string]string

	maxFetches int
	budget     time.Duration

	fetches int
	// deadline is zero until the first fetch, at which point it becomes
	// now plus budget.
	deadline time.Time
}

// NewNameResolver builds a resolver for one guild. A nil client, or a guild id
// that does not parse, yields a resolver that returns ids unchanged rather than
// nil — the chart renderers have no sensible behaviour for a missing resolver,
// and tests pass no client at all.
func NewNameResolver(client *bot.Client, guildID string) *NameResolver {
	r := &NameResolver{
		client:     client,
		users:      map[string]string{},
		channels:   map[string]string{},
		maxFetches: maxNameFetches,
		budget:     nameFetchTimeout,
	}
	if id, err := snowflake.Parse(guildID); err == nil {
		r.guildID = id
	}
	return r
}

// Budget replaces the limits on how much work this resolver will do and
// restarts its clock, for a caller whose honest worst case is bigger than a
// chart's. A year in review names sixty-odd people and rooms across seventeen
// cards and has fifteen minutes of interaction to do it in, so the chart
// budget would silently truncate it to snowflakes partway down the deck.
//
// It returns the resolver so it can be chained onto NewNameResolver.
func (r *NameResolver) Budget(fetches int, within time.Duration) *NameResolver {
	r.maxFetches = fetches
	r.budget = within
	r.deadline = time.Time{}
	return r
}

// User returns the display name for a user id.
func (r *NameResolver) User(id string) string {
	if name, ok := r.users[id]; ok {
		return name
	}
	name := r.lookupUser(id)
	r.users[id] = name
	return name
}

// Channel returns the name for a channel or thread id.
func (r *NameResolver) Channel(id string) string {
	if name, ok := r.channels[id]; ok {
		return name
	}
	name := r.lookupChannel(id)
	r.channels[id] = name
	return name
}

// Users resolves several ids at once. Only a convenience: the per-id memo does
// the real work.
func (r *NameResolver) Users(ids []string) map[string]string {
	out := make(map[string]string, len(ids))
	for _, id := range ids {
		out[id] = r.User(id)
	}
	return out
}

// Channels resolves several channel ids at once.
func (r *NameResolver) Channels(ids []string) map[string]string {
	out := make(map[string]string, len(ids))
	for _, id := range ids {
		out[id] = r.Channel(id)
	}
	return out
}

func (r *NameResolver) lookupUser(id string) string {
	userID, ok := r.parse(id)
	if !ok {
		return id
	}
	if member, found := r.client.Caches.Member(r.guildID, userID); found {
		return member.EffectiveName()
	}
	// Not in the cache. Either the member cache is cold, or they have left the
	// guild — the second is common on a server with years of history, and their
	// messages are still in the database.
	if !r.mayFetch() {
		return id
	}
	opt, cancel := r.requestOpt()
	defer cancel()
	if member, err := r.client.Rest.GetMember(r.guildID, userID, opt); err == nil {
		return member.EffectiveName()
	}
	// A 404 from GetMember means they left, not that they never existed: the
	// user object itself is still fetchable and still carries a name.
	if user, err := r.client.Rest.GetUser(userID, opt); err == nil {
		return user.EffectiveName()
	} else {
		slog.Debug("could not resolve user id", slog.String("id", id), slog.Any("err", err))
	}
	return id
}

func (r *NameResolver) lookupChannel(id string) string {
	channelID, ok := r.parse(id)
	if !ok {
		return id
	}
	// Threads live in the same cache as channels, so this covers both.
	if channel, found := r.client.Caches.Channel(channelID); found {
		return channel.Name()
	}
	if !r.mayFetch() {
		return id
	}
	opt, cancel := r.requestOpt()
	defer cancel()
	channel, err := r.client.Rest.GetChannel(channelID, opt)
	if err != nil {
		slog.Debug("could not resolve channel id", slog.String("id", id), slog.Any("err", err))
		return id
	}
	return channel.Name()
}

// parse reports whether an id is usable, which also covers the two "no Discord
// here" cases: no client, and a guild id that did not parse.
func (r *NameResolver) parse(id string) (snowflake.ID, bool) {
	if r.client == nil || r.guildID == 0 {
		return 0, false
	}
	parsed, err := snowflake.Parse(id)
	if err != nil {
		return 0, false
	}
	return parsed, true
}

// mayFetch reports whether another API call is within this resolver's budget.
func (r *NameResolver) mayFetch() bool {
	if r.fetches >= r.maxFetches {
		return false
	}
	if r.deadline.IsZero() {
		r.deadline = time.Now().Add(r.budget)
	} else if time.Now().After(r.deadline) {
		return false
	}
	r.fetches++
	return true
}

func (r *NameResolver) requestOpt() (rest.RequestOpt, func()) {
	ctx, cancel := context.WithDeadline(context.Background(), r.deadline)
	return rest.WithCtx(ctx), cancel
}
