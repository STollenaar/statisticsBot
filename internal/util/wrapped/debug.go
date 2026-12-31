package wrapped

import (
	"fmt"
	"strings"
)

// DebugNames turns stand-in names on or off, for a Wrapped rendered outside
// the bot.
//
// The tool has no Discord client, so the resolver hands back the raw snowflake
// for every user and channel. A card that reads "497544520695808000 did not
// miss a day" is not what the bot produces and not what the layout has to
// cope with: nineteen digits overflow a headline that a real name fits, so a
// page of them misleads about exactly the thing the tool exists to show.
func DebugNames(on bool) { standInNames = on }

var (
	standInNames bool
	standIns     = map[string]string{}
	standInCount = map[string]int{}
)

// standIn gives an id a short name, the same one every time it is seen, so the
// same person can be followed from one card to the next.
func standIn(noun, id, name string) string {
	if !standInNames || name != id || !looksLikeID(id) {
		return name
	}
	if stood, ok := standIns[id]; ok {
		return stood
	}
	standInCount[noun]++
	stood := fmt.Sprintf("%s %d", noun, standInCount[noun])
	standIns[id] = stood
	return stood
}

// looksLikeID reports whether a key is a Discord snowflake rather than
// something already readable.
func looksLikeID(key string) bool {
	if len(key) < 17 {
		return false
	}
	return strings.IndexFunc(key, func(r rune) bool { return r < '0' || r > '9' }) < 0
}
