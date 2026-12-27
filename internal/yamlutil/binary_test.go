package yamlutil

import (
	"encoding/base64"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// A `!!binary` value is what the library decodes it to, in a value of the same
// Go type, and one that is not base64 is refused where the library refuses it.
func TestBinaryIsReadAsTheLibraryReadsIt(t *testing.T) {
	for name, doc := range map[string]string{
		"one byte":                    `a: !!binary YQ==`,
		"two bytes":                   `a: !!binary YWI=`,
		"three bytes":                 `a: !!binary YWJj`,
		"bytes that are not UTF-8":    `a: [&b !!binary /wD+gA==, *b]`,
		"nothing":                     `a: [&b !!binary "", *b, !!binary , !!binary '']`,
		"text that reads as a number": `a: [&b !!binary NDA0, *b]`,
		"text that reads as null":     `a: [&b !!binary bnVsbA==, *b]`,
		"text that is a merge key":    `a: {!!binary PDw=: {b: 1}}`,
		"a block of lines": `
a: &b !!binary |
  YWJj
  ZGVm

  Z2hp
b: *b
`,
		"lines in quotes": `
a: &b !!binary "YWJj\n\r\nZGVm"
b: *b
`,
		"no padding":               `a: !!binary YQ`,
		"padding inside":           `a: !!binary YQ==YQ==`,
		"a space inside":           `a: &b !!binary YWJj ZGVm`,
		"the URL alphabet":         `a: [&b !!binary _-8=, *b]`,
		"the tag in full":          `a: [&b !<tag:yaml.org,2002:binary> YQ==, *b]`,
		"a list with the tag":      `a: !!binary [YQ==]`,
		"a tag of another":         `a: !binary YQ==`,
		"an object named":          `{a: &b {c: !!binary YQ==}, d: *b, e: [*b]}`,
		"an object merged":         `{a: &b {c: !!binary YQ==, d: 1}, e: {<<: *b, d: 2}}`,
		"a merged value unread":    `{a: 1, <<: {a: !!binary "?"}}`,
		"a key":                    `a: {!!binary YQ==: 1}`,
		"a key an alias names":     `a: {&b !!binary YQ==: *b, c: 1}`,
		"an alias as a key":        `{a: &b !!binary YQ==, c: {*b : *b}, d: {*b : 1, e: 2}}`,
		"two keys of one text":     `a: {!!binary YQ==: 1, !!binary "Y\nQ==": 2, a: 3}`,
		"a key of the root":        `{!!binary YQ==: 1, b: 2}`,
		"a key that is not base64": `a: {!!binary "?": 1}`,
	} {
		t.Run(name, func(t *testing.T) {
			var got, want map[string]any
			wantErr := yaml.Unmarshal([]byte(doc), &want)
			err := Unmarshal([]byte(doc), &got)
			if wantErr != nil {
				require.EqualError(t, err, wantErr.Error())
				return
			}
			require.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}
}

// The library decodes a `!!binary` value again for each alias that leads to it,
// and keeps each copy.
func TestBinaryIsDecodedOnceForItsAliases(t *testing.T) {
	long := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 75_000)))
	repeat := func(entry string) string { return "[" + strings.Repeat(entry+",", 500) + "]" }
	for name, doc := range map[string]string{
		"of the value":                     "l: &l !!binary " + long + "\na: " + repeat("*l"),
		"of an object around it":           "l: &l {b: [!!binary " + long + "]}\na: " + repeat("*l"),
		"of an object with an alias of it": "l: &l !!binary " + long + "\nm: &m [*l]\na: " + repeat("*m"),
		"of a key":                         "l:\n  ? &l !!binary " + long + "\n  : 1\na: " + repeat("*l"),
		"of an object with it as a key":    "l: &l\n  ? !!binary " + long + "\n  : 1\na: " + repeat("*l"),
		"as keys":                          "l: &l !!binary " + long + "\na: " + repeat("{*l : 1}"),
	} {
		t.Run(name, func(t *testing.T) {
			data := []byte(doc)
			var out map[string]any
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			err := Unmarshal(data, &out)
			runtime.ReadMemStats(&after)
			require.NoError(t, err)
			require.Len(t, out["a"], 500)
			assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(20*len(data)))
		})
	}
}

// ShareBinary looks at a value once however many aliases name it, also when it
// is not base64, and follows an alias to an object that holds the alias.
func TestShareBinaryVisitsEachAnchorOnce(t *testing.T) {
	bad := strings.Repeat("a", 100_001)
	var root yaml.Node
	doc := "l: &l !!binary " + bad + "\na: [" + strings.Repeat("*l,", 500) + "]\nb: &b [*b, {c: *b}]\n"
	require.NoError(t, ReadNode([]byte(doc), &root))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	ShareBinary(&root, true)
	runtime.ReadMemStats(&after)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(5*len(doc)))
	assert.Equal(t, bad, root.Content[0].Content[1].Value, "the library refuses it")
	assert.Equal(t, "!!binary", root.Content[0].Content[1].Tag)
}

// The tag says nothing about a list, which keeps it.
func TestShareBinaryLeavesAListAsItIs(t *testing.T) {
	var root yaml.Node
	require.NoError(t, ReadNode([]byte(`!!binary [a]`), &root))
	ShareBinary(&root, true)
	assert.Equal(t, "!!binary", root.Content[0].Tag)
}

// A document with no `!!binary` value and no anchor costs nothing to look through.
func TestShareBinaryAllocatesNothingForOrdinaryDocuments(t *testing.T) {
	var root yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(manyKeys(100, -1)), &root))
	assert.Zero(t, testing.AllocsPerRun(10, func() { ShareBinary(&root, true) }))
}
