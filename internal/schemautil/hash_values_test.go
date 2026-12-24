package schemautil

import (
	"os"
	"os/exec"
	"runtime/debug"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

const cyclicHashEnv = "OASTOOLS_TEST_CYCLIC_HASH"

// A default that reaches itself, which only Go code can build, hashes, and one
// that says the same with a longer cycle hashes alike. It runs in its own
// process, since passing the stack limit ends the process.
func TestHashOfASelfReferencingValue(t *testing.T) {
	if os.Getenv(cyclicHashEnv) == "" {
		self, err := os.Executable()
		require.NoError(t, err)
		cmd := exec.Command(self, "-test.run=^TestHashOfASelfReferencingValue$", "-test.v")
		cmd.Env = append(os.Environ(), cyclicHashEnv+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%.2000s", out)
		assert.Contains(t, string(out), "--- PASS: TestHashOfASelfReferencingValue")
		return
	}
	debug.SetMaxStack(4 << 20)

	one := map[string]any{}
	one["a"] = one
	three := map[string]any{}
	three["a"] = map[string]any{"a": map[string]any{"a": three}}
	h := NewSchemaHasher()
	assert.Equal(t, h.Hash(&parser.Schema{Default: one}), h.Hash(&parser.Schema{Default: three}))
	assert.NotEqual(t, h.Hash(&parser.Schema{Default: one}), h.Hash(&parser.Schema{}))
}

// The label and the length before each value keep one keyword's value from being
// read as part of another's.
func TestHashKeepsValuesApart(t *testing.T) {
	bound := 1.0
	h := NewSchemaHasher()
	for name, pair := range map[string][2]*parser.Schema{
		"two bounds":  {{Minimum: &bound}, {Maximum: &bound}},
		"one longer":  {{Enum: []any{1, 11}}, {Enum: []any{11, 1}}},
		"two members": {{Enum: []any{1, 1}}, {Enum: []any{11}}},
	} {
		assert.NotEqual(t, h.Hash(pair[0]), h.Hash(pair[1]), name)
	}
}
