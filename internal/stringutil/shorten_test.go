package stringutil

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

func TestShorten(t *testing.T) {
	assert.Equal(t, "", Shorten("", 4))
	assert.Equal(t, "abcd", Shorten("abcd", 4))
	assert.Equal(t, "abcd...", Shorten("abcde", 4))
	// The cut falls inside the second character, which is left out whole.
	assert.Equal(t, "é...", Shorten("ééé", 3))
	// A text that was not valid before the cut loses only what the cut broke.
	assert.True(t, utf8.ValidString(Shorten(strings.Repeat("日", 100), 100)))

	long := strings.Repeat("a", 1<<20)
	assert.Len(t, Quoted(long), MaxQuoted+3)
	assert.Equal(t, "short", Quoted("short"))
}

func TestShortenMiddle(t *testing.T) {
	assert.Equal(t, "paths./a.get", ShortenMiddle("paths./a.get", 12))
	assert.Equal(t, "paths...a.get", ShortenMiddle("paths./long/one.a.get", 10))
	assert.Equal(t, "é...é", ShortenMiddle("ééééé", 6))
	assert.True(t, utf8.ValidString(ShortenMiddle(strings.Repeat("日", 100), 100)))

	path := "paths./" + strings.Repeat("a", 1<<20) + ".get.responses"
	short := QuotedPath(path)
	assert.Len(t, short, MaxQuotedPath+3)
	assert.True(t, strings.HasPrefix(short, "paths./aaa"))
	assert.True(t, strings.HasSuffix(short, ".get.responses"))
	assert.Equal(t, "paths./pets.get", QuotedPath("paths./pets.get"))
}
