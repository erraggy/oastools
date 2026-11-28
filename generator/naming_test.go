package generator

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTagLiteral(t *testing.T) {
	assert.Equal(t, "`json:\"name,omitempty\"`", tagLiteral(`json:"name,omitempty"`), "ordinary tags keep the raw string form")

	got := tagLiteral("json:\"a`b\"")
	assert.Equal(t, `"json:\"a`+"`"+`b\""`, got, "a backtick cannot sit in a raw string, so the tag is quoted")
	unquoted, err := strconv.Unquote(got)
	require.NoError(t, err)
	assert.Equal(t, "json:\"a`b\"", unquoted)
}

func TestOneLine(t *testing.T) {
	for _, in := range []string{"a\nb", "a\r\nb", "a\rb", "a\vb", "a\fb", "a\u0085b", "a b", "a b"} {
		assert.Equal(t, "a b", oneLine(in), "%q", in)
	}
	assert.Equal(t, "no breaks here", oneLine("no breaks here"))
	assert.Equal(t, "a b", cleanDescription("  a b\n"))
}
