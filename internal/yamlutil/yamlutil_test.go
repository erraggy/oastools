package yamlutil

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

func TestUnmarshalRefusesARepeatedKey(t *testing.T) {
	tests := []struct {
		name, doc string
		want      []DuplicateKey
	}{
		{"in a small mapping", `
a: 1
b: 2
a: 3
`, []DuplicateKey{{"a", 4, 2}}},
		{"in a nested mapping", `
paths:
  /a: {get: {}, get: {}}
`, []DuplicateKey{{"get", 3, 3}}},
		{"in a mapping inside a list", `
- {k: 1}
- {k: 1, k: 2}
`, []DuplicateKey{{"k", 3, 3}}},
		{"written three times", `
k: 1
k: 2
k: 3
`, []DuplicateKey{{"k", 3, 2}, {"k", 4, 2}}},
		{"in JSON", `{"a": 1, "a": 2}`, []DuplicateKey{{"a", 1, 1}}},
		{"a quoted and a plain spelling of one text", `
a: 1
"a": 2
`, []DuplicateKey{{"a", 3, 2}}},
		{"an alias of the text another key spells", `
x: &k foo
m: {foo: 1, *k : 2}
`, []DuplicateKey{{"foo", 3, 3}}},
		{"two aliases of scalars with one text", `
x: [&a 1, &b 1]
m:
  *a : v
  *b : v
`, []DuplicateKey{{"1", 5, 4}}},
		{"a merge key written twice", `
base: &base {x: 1}
m:
  <<: *base
  <<: *base
`, []DuplicateKey{{"<<", 5, 4}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out any
			err := Unmarshal([]byte(tt.doc), &out)
			var dup *DuplicateKeyError
			require.ErrorAs(t, err, &dup)
			assert.Equal(t, tt.want, dup.Keys)
			assert.False(t, dup.More)
			assert.Nil(t, out)

		})
	}
}

func TestUnmarshalReadsWhatTheLibraryReads(t *testing.T) {
	for name, doc := range map[string]string{
		"an empty document": ``,
		"a scalar":          `text`,
		"the same key in two mappings": `
a: {k: 1}
b: {k: 2}
`,
		"a key a merge brings in, written again": `
base: &base {x: 1, y: 2}
m:
  <<: *base
  x: 3
`,
		"keys that differ in case": `
Get: 1
get: 2
`,
		"a mapping larger than the small form": manyKeys(3*smallMapping, -1),
	} {
		t.Run(name, func(t *testing.T) {
			var got, want any
			require.NoError(t, yaml.Unmarshal([]byte(doc), &want))
			require.NoError(t, Unmarshal([]byte(doc), &got))
			assert.Equal(t, want, got)
		})
	}
}

// Keys of different kinds are different keys even when neither has text, as an
// empty string and an empty list have none.
func TestUniqueKeysTellsKindsApart(t *testing.T) {
	for name, doc := range map[string]string{
		"in a small mapping": "\"\": 1\n[]: 2\n",
		"in a large mapping": "\"\": 1\n[]: 2\n" + manyKeys(3*smallMapping, -1),
	} {
		t.Run(name, func(t *testing.T) {
			var root yaml.Node
			require.NoError(t, yaml.Unmarshal([]byte(doc), &root))
			assert.NoError(t, UniqueKeys(&root))
		})
	}
}

// A mapping of every size around the switch from comparing keys to indexing
// them reports a repeat wherever it is.
func TestUniqueKeysFindsARepeatAtEverySize(t *testing.T) {
	for size := 2; size <= 2*smallMapping+2; size++ {
		for _, at := range []int{1, size / 2, size - 1} {
			var out any
			err := Unmarshal([]byte(manyKeys(size, at)), &out)
			var dup *DuplicateKeyError
			require.ErrorAs(t, err, &dup, "size %d, repeat at %d", size, at)
			assert.Equal(t, []DuplicateKey{{"k0", at + 1, 1}}, dup.Keys, "size %d, repeat at %d", size, at)
		}
	}
}

func TestErrorNamesTheFirstRepeatsAndStops(t *testing.T) {
	doc := "a:\n" + strings.Repeat("  k: 1\n", repeats)
	var out any
	err := Unmarshal([]byte(doc), &out)
	var dup *DuplicateKeyError
	require.ErrorAs(t, err, &dup)
	assert.Len(t, dup.Keys, maxReportedKeys)
	assert.True(t, dup.More)
	assert.Equal(t, DuplicateKey{"k", 3, 2}, dup.Keys[0])
	assert.Equal(t, DuplicateKey{"k", 4, 2}, dup.Keys[1])
	assert.Less(t, len(err.Error()), 1000)
	assert.Contains(t, err.Error(), `line 3: mapping key "k" already defined at line 2`)
	assert.Contains(t, err.Error(), "no further keys were checked")

	small := "k: 1\nk: 2\n"
	require.Error(t, Unmarshal([]byte(small), &out))
	assert.EqualError(t, Unmarshal([]byte(small), &out), "yaml: a mapping holds a key more than once:\n  line 2: mapping key \"k\" already defined at line 1")
}

// Refusing a mapping that repeats a key costs memory in proportion to the
// document, where the library's own check costs the square of it.
func TestRepeatedKeysAreRefusedCheaply(t *testing.T) {
	doc := []byte("a:\n" + strings.Repeat("  k: 1\n", repeats))
	allocated := testing.AllocsPerRun(3, func() {
		var out any
		_ = Unmarshal(doc, &out)
	})
	assert.Less(t, allocated, float64(20*repeats), "allocations for %d repeats of one key", repeats)
}

// A document with no repeated key is checked without allocating for a mapping
// of up to smallMapping keys.
func TestUniqueKeysAllocatesNothingForSmallMappings(t *testing.T) {
	var root yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(manyKeys(smallMapping, -1)), &root))
	assert.Zero(t, testing.AllocsPerRun(10, func() { checked = UniqueKeys(&root) }))
	assert.NoError(t, checked)
}

// checked keeps a result where the compiler cannot prove it unused, as a caller
// that returns it does.
var checked error

// A mapping of keys that all differ costs time in proportion to their number.
// The library's own check compares every pair, which for these keys is 800
// million comparisons and takes seconds.
func TestDecodeDoesNotCompareEveryPairOfKeys(t *testing.T) {
	const keys = 40000
	doc := []byte(manyKeys(keys, -1))
	var out map[string]any
	start := time.Now()
	require.NoError(t, Unmarshal(doc, &out))
	assert.Len(t, out, keys)
	assert.Less(t, time.Since(start), time.Second)
}

// repeats is how often the tests of cost write one key. It is small enough that
// the YAML library's own check, which costs the square of it, fails a test
// instead of exhausting memory.
const repeats = 500

func BenchmarkUniqueKeys(b *testing.B) {
	var root yaml.Node
	require.NoError(b, yaml.Unmarshal([]byte(manyKeys(2000, -1)), &root))
	b.ReportAllocs()
	for b.Loop() {
		require.NoError(b, UniqueKeys(&root))
	}
}

// manyKeys returns a mapping of size keys, one per line, in which the key on
// line repeat+1 is the first key again; no key repeats when repeat is negative.
func manyKeys(size, repeat int) string {
	var b strings.Builder
	for i := range size {
		if i == repeat {
			b.WriteString("k0: x\n")
			continue
		}
		fmt.Fprintf(&b, "k%d: {v: %d}\n", i, i)
	}
	return b.String()
}
