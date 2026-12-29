package overlay

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// An overlay the YAML library would spend the product of two of its parts on is
// refused before it does, from bytes and from a file. A long tag written once
// is one of these: each action that is an alias of the tagged value would be an
// error holding the tag.
func TestCostlyOverlayIsRefused(t *testing.T) {
	const head = "overlay: 1.0.0\ninfo: {title: t, version: '1'}\n"
	long := strings.Repeat("a", 100_000)
	for name, tt := range map[string]struct{ doc, refusal string }{
		"a list as a key": {
			head + "x-l: &l " + long + "\nactions:\n  - target: $\n    update:\n      ? [" + strings.Repeat("*l,", 500) + "]\n      : 1\n",
			"line 7, column 9: a list or an object is used as a key",
		},
		"a long number by alias": {
			head + "actions:\n  - target: $\n    update: {a: &l 0." + strings.Repeat("1", 100_000) + ", b: [" + strings.Repeat("*l,", 500) + "]}\n",
			"line 5, column 17: a number or a date that an alias can name is 100002 bytes long",
		},
		"a tag prefix": {
			"%TAG !e! " + long + "\n---\n" + head + "actions:\n  - target: $\n    update: [" + strings.Repeat("!e!a 1,", 500) + "]\n",
			"a %TAG directive declares a prefix of 100000 bytes",
		},
		"a long tag by alias": {
			head + "x-l: &l !" + long + " 1\nactions: [" + strings.Repeat("*l,", 500) + "]\n",
			"line 3, column 6: a tag is 100001 bytes long",
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "overlay.yaml")
			require.NoError(t, os.WriteFile(path, []byte(tt.doc), 0o600))
			for entry, parse := range map[string]func() (*Overlay, error){
				"bytes": func() (*Overlay, error) { return ParseOverlay([]byte(tt.doc)) },
				"file":  func() (*Overlay, error) { return ParseOverlayFile(path) },
			} {
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				_, err := parse()
				runtime.ReadMemStats(&after)
				var refused *ParseError
				require.ErrorAs(t, err, &refused, entry)
				assert.ErrorContains(t, err, tt.refusal, entry)
				assert.Less(t, len(refused.Cause.Error()), 300, entry)
				assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(8<<20), entry)
			}
		})
	}
}

// A `!!binary` value in an update is decoded once however many aliases name it,
// and one the overlay has no field for need not be base64.
func TestParseOverlayDecodesBinaryOnceForItsAliases(t *testing.T) {
	long := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 75_000)))
	list := "[" + strings.Repeat("*l,", 500) + "]"
	doc := []byte("overlay: 1.0.0\ninfo: {title: t, version: '1'}\nx-bad: &bad !!binary " + long + "!\nx-unread: " +
		strings.ReplaceAll(list, "*l", "*bad") + "\nx-l: &l !!binary " + long + "\nactions: [{target: $, update: " + list + "}]\n")
	var o *Overlay
	var err error
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	o, err = ParseOverlay(doc)
	runtime.ReadMemStats(&after)
	require.NoError(t, err)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(20*len(doc)))
	assert.Equal(t, strings.Repeat("a", 75_000), o.Actions[0].Update.([]any)[499])
}

// The error for a value that fits no field names the first ten places, each of
// which can be an alias of three bytes, and counts the rest.
func TestParseOverlayNamesTheFirstTypeErrors(t *testing.T) {
	const head = "overlay: 1.0.0\ninfo: {title: t, version: '1'}\nx-b: &b zzzzzzzzzz\nactions: ["
	message := func(n int) string {
		return "overlay: failed to parse: yaml: construct errors: " +
			strings.TrimSuffix(strings.Repeat("line 3: cannot construct !!str `zzzzzzzzzz` into overlay.Action; ", n), "; ")
	}
	for aliases, want := range map[int]string{
		1:      message(1),
		10:     message(10),
		11:     message(10) + "; and 1 more",
		10_000: message(10) + "; and 9990 more",
	} {
		_, err := ParseOverlay([]byte(head + strings.Repeat("*b,", aliases) + "]\n"))
		require.EqualError(t, err, want)
		var all *yaml.LoadErrors
		require.ErrorAs(t, err, &all)
		assert.Len(t, all.Errors, min(aliases, 10))
	}
}
