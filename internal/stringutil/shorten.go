package stringutil

import "strings"

const (
	// MaxQuoted is how much of a value from a document a message quotes.
	MaxQuoted = 128
	// MaxQuotedPath is about how much of a path from a document a message
	// quotes, half of it from each end.
	MaxQuotedPath = 512
)

// Shorten returns text as a message may quote it: whole when it is at most max
// bytes, and otherwise its first max bytes, less any character the cut falls
// inside, with "..." after them.
//
// The author of a document chooses how long a name or a value is and how many
// messages quote it, so a message that quotes one whole is as large as the
// author likes.
func Shorten(text string, max int) string {
	if len(text) <= max {
		return text
	}
	return strings.ToValidUTF8(text[:max], "") + "..."
}

// ShortenMiddle returns a path as a message may quote it: whole when it is at
// most max bytes, and otherwise about the first and the last max/2 bytes with
// "..." between them, since the start of a path says which part of the
// document it is in and the end says what it names.
func ShortenMiddle(path string, max int) string {
	if len(path) <= max {
		return path
	}
	half := max / 2
	return strings.ToValidUTF8(path[:half], "") + "..." + strings.ToValidUTF8(path[len(path)-half:], "")
}

// Quoted is Shorten at MaxQuoted.
func Quoted(text string) string { return Shorten(text, MaxQuoted) }

// QuotedPath is ShortenMiddle at MaxQuotedPath.
func QuotedPath(path string) string { return ShortenMiddle(path, MaxQuotedPath) }
