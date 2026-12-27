package overlay

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
