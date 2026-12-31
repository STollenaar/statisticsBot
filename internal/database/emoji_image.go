package database

import "strings"

// Custom emoji are drawn into charts and Wrapped cards as data URIs rather
// than fetched over the network. A rendered page is written to a temporary
// file and opened as a file:// page, so a cdn.discordapp.com URL would be a
// network fetch racing the screenshot. CustomEmojiCache already holds the
// bytes base64-encoded (fetched once by FetchDiscordEmojiImage and persisted
// in the emojis table), so a data URI costs nothing at render time.

// EmojiDataURI returns a data URI for a guild custom emoji, and reports whether
// the guild has one by that name. Surrounding colons are optional: the
// reactions table stores a bare name, message content stores :name:.
func EmojiDataURI(name string) (string, bool) {
	encoded, ok := CustomEmojiCache[strings.Trim(name, ":")]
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
