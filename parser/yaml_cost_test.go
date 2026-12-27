package parser

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// costlyYAML returns documents that are small to send and that the YAML library
// would spend the product of two of their parts on, each with a piece of the
// error it is refused with. Each holds the name Pet, for a $ref to lead to.
func costlyYAML() map[string]struct{ doc, refusal string } {
	const head = "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths: {}\nPet: {type: object}\n"
	long := strings.Repeat("a", 100_000)
	tagged := "%TAG !e! tag:" + long + "\n---\n" + head + "x-k: [" + strings.Repeat("!e!a 1,", 500) + "]\n"
	inUTF16 := binary.LittleEndian.AppendUint16(nil, 0xFEFF)
	for _, unit := range utf16.Encode([]rune(tagged)) {
		inUTF16 = binary.LittleEndian.AppendUint16(inUTF16, unit)
	}
	return map[string]struct{ doc, refusal string }{
		"a list as a key": {
			head + "x-l: &l " + long + "\nx-k:\n  ? [" + strings.Repeat("*l,", 500) + "]\n  : 1\n",
			"line 7, column 5: a list or an object is used as a key",
		},
		"an alias of a list as a key": {
			head + "x-l: &l " + long + "\nx-m: &m [" + strings.Repeat("*l,", 500) + "]\nx-k: {*m : 1}\n",
			"line 7, column 7: a list or an object is used as a key",
		},
		"a long number by alias": {
			head + "x-l: &l 0." + strings.Repeat("1", 100_000) + "\nx-k: [" + strings.Repeat("*l,", 500) + "]\n",
			"line 5, column 6: a number or a date that an alias can name is 100002 bytes long",
		},
		"a tag prefix":           {tagged, "a %TAG directive declares a prefix of 100004 bytes"},
		"a tag prefix in UTF-16": {string(inUTF16), "a %TAG directive declares a prefix of 100004 bytes"},
	}
}

// allocatedBy returns how many bytes f allocated.
func allocatedBy(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// Every way a document reaches the parse refuses it before the library spends
// anything on it, and says so in a few words.
func TestCostlyYAMLIsRefusedByEveryParse(t *testing.T) {
	entries := map[string]func(t *testing.T, doc string) []Option{
		"bytes":  func(_ *testing.T, doc string) []Option { return []Option{WithBytes([]byte(doc))} },
		"reader": func(_ *testing.T, doc string) []Option { return []Option{WithReader(strings.NewReader(doc))} },
		"file": func(t *testing.T, doc string) []Option {
			path := filepath.Join(t.TempDir(), "openapi.yaml")
			require.NoError(t, os.WriteFile(path, []byte(doc), 0o600))
			return []Option{WithFilePath(path)}
		},
		"with a source map": func(_ *testing.T, doc string) []Option {
			return []Option{WithBytes([]byte(doc)), WithSourceMap(true)}
		},
		"in its order": func(_ *testing.T, doc string) []Option {
			return []Option{WithBytes([]byte(doc)), WithPreserveOrder(true)}
		},
	}
	for name, costly := range costlyYAML() {
		for entry, options := range entries {
			t.Run(name+"/"+entry, func(t *testing.T) {
				opts := options(t, costly.doc)
				var result *ParseResult
				var err error
				allocated := allocatedBy(func() { result, err = ParseWithOptions(opts...) })
				require.ErrorContains(t, err, costly.refusal)
				assert.Nil(t, result)
				assert.Less(t, len(err.Error()), 300)
				assert.Less(t, allocated, uint64(8<<20))
			})
		}
	}
}

// A file or URL a $ref names is refused as the document itself is, and the
// warning about it is as short.
func TestCostlyYAMLIsRefusedBehindARef(t *testing.T) {
	const spec = `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Pet: {$ref: "WHERE#/Pet"}
`
	for name, costly := range costlyYAML() {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "pet.yaml"), []byte(costly.doc), 0o600))
		srv := httptest.NewServer(http.FileServer(http.Dir(dir)))
		t.Cleanup(srv.Close)
		for source, where := range map[string]string{"file": "./pet.yaml", "URL": srv.URL + "/pet.yaml"} {
			t.Run(name+"/"+source, func(t *testing.T) {
				var result *ParseResult
				var err error
				allocated := allocatedBy(func() {
					result, err = ParseWithOptions(WithBytes([]byte(strings.Replace(spec, "WHERE", where, 1))),
						WithBaseDir(dir), WithResolveRefs(true), WithResolveHTTPRefs(true), WithSourceMap(true))
				})
				require.NoError(t, err)
				require.Len(t, result.Warnings, 1)
				assert.Contains(t, result.Warnings[0], costly.refusal)
				assert.Less(t, len(result.Warnings[0]), 500)
				assert.Less(t, allocated, uint64(8<<20))
			})
		}
	}
}

// A tag with a short prefix, a merge key and a key written as an alias of text
// are YAML an author may write.
func TestTagsMergeKeysAndAliasKeysAreRead(t *testing.T) {
	for name, order := range map[string]bool{"read": false, "read in its order": true} {
		t.Run(name, func(t *testing.T) {
			result, err := ParseWithOptions(WithPreserveOrder(order), WithSourceMap(order), WithBytes([]byte(`%TAG !y! tag:yaml.org,2002:
---
openapi: !y!str 3.0.3
info: {title: &t title, version: !y!str 1}
paths: {}
x-base: &base {a: 1}
x-merged: {<<: *base, *t : 2}
`)))
			require.NoError(t, err)
			require.Empty(t, result.Errors)
			assert.Equal(t, "1", result.Document.(*OAS3Document).Info.Version)
			assert.Equal(t, map[string]any{"a": 1, "title": 2}, result.Document.(*OAS3Document).Extra["x-merged"])
		})
	}
}

// A long number that no alias can name is read, also where its text is wanted.
func TestALongNumberIsRead(t *testing.T) {
	long := "0." + strings.Repeat("1", 5000)
	result, err := ParseWithOptions(WithSourceMap(true), WithPreserveOrder(true), WithBytes([]byte(
		"openapi: 3.0.3\ninfo: {title: t, version: "+long+"}\npaths: {}\nx-n: "+long+"\n")))
	require.NoError(t, err)
	require.Empty(t, result.Errors)
	doc := result.Document.(*OAS3Document)
	assert.Equal(t, long, doc.Info.Version)
	assert.InDelta(t, 0.1111, doc.Extra["x-n"], 0.001)
}

// A `!!binary` value is decoded once however many aliases name it, and what the
// result keeps is one text.
func TestBinaryIsDecodedOnceForItsAliases(t *testing.T) {
	long := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 75_000)))
	list := "[" + strings.Repeat("*l,", 500) + "]"
	doc := []byte("openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths: {}\nx-l: &l !!binary " + long + "\nx-a: " + list + "\n" +
		"null: &n [!!binary " + long + "]\nx-n: [" + strings.Repeat("*n,", 500) + "]\n")
	var result *ParseResult
	var err error
	allocated := allocatedBy(func() { result, err = ParseWithOptions(WithBytes(doc), WithSourceMap(true), WithPreserveOrder(true)) })
	require.NoError(t, err)
	assert.Less(t, allocated, uint64(20*len(doc)))
	extra := result.Document.(*OAS3Document).Extra
	assert.Equal(t, strings.Repeat("a", 75_000), extra["x-a"].([]any)[499])
	assert.Equal(t, []any{strings.Repeat("a", 75_000)}, extra["x-n"].([]any)[499])

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pet.yaml"),
		[]byte("l: &l !!binary "+long+"\nPet: {x-a: "+list+"}\n"), 0o600))
	allocated = allocatedBy(func() {
		result, err = ParseWithOptions(WithBaseDir(dir), WithResolveRefs(true), WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components: {schemas: {Pet: {$ref: "pet.yaml#/Pet"}}}
`)))
	})
	require.NoError(t, err)
	require.Empty(t, result.Warnings)
	assert.Less(t, allocated, uint64(8<<20))
	assert.Equal(t, strings.Repeat("a", 75_000), result.Document.(*OAS3Document).Components.Schemas["Pet"].Extra["x-a"].([]any)[499])
}

// The tree an ordered write and the source map are made from holds a `!!binary`
// value as it was written, on its own and as a key.
func TestBinaryIsWrittenInItsOrderAsItWasRead(t *testing.T) {
	result, err := ParseWithOptions(WithPreserveOrder(true), WithSourceMap(true), WithBytes([]byte(`openapi: 3.0.3
info: {title: &t !!binary dGl0bGU=, version: "1"}
paths: {}
x-z: *t
x-k: {&k !!binary YQ==: *k}
x-b: 1
`)))
	require.NoError(t, err)
	doc := result.Document.(*OAS3Document)
	assert.Equal(t, "title", doc.Info.Title)
	assert.Equal(t, "title", doc.Extra["x-z"])
	assert.Equal(t, map[string]any{"YQ==": "a"}, doc.Extra["x-k"], "a key is its text as written")
	assert.Equal(t, 5, result.SourceMap.Get("$.x-k").Line)
	assert.Equal(t, "!!binary", result.sourceNode.Content[0].Content[3].Content[1].Tag)
	assert.Equal(t, "dGl0bGU=", result.sourceNode.Content[0].Content[3].Content[1].Value)
	written, err := result.MarshalOrderedJSON()
	require.NoError(t, err)
	assert.JSONEq(t, `{"openapi":"3.0.3","info":{"title":"title","version":"1"},"paths":{},"x-z":"title","x-k":{"YQ==":"a"},"x-b":1}`, string(written))
}

// Two keys written as aliases of one name are two keys where the name was given
// to another scalar between them, in the document and in a file a $ref names.
func TestAliasKeysOfARenamedAnchorAreReadInAReferencedFile(t *testing.T) {
	dir := t.TempDir()
	var keys strings.Builder
	want := map[string]any{"k": "k0"}
	for i := range 500 {
		fmt.Fprintf(&keys, "*a : &a k%d, ", i)
		want[fmt.Sprintf("k%d", i)] = fmt.Sprintf("k%d", i+1)
	}
	want["k499"] = "last"
	doc := "x: &a k\nPet: {x-a: {" + keys.String() + "*a : last}}\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pet.yaml"), []byte(doc), 0o600))
	var result *ParseResult
	var err error
	allocated := allocatedBy(func() {
		result, err = ParseWithOptions(WithBaseDir(dir), WithResolveRefs(true), WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components: {schemas: {Pet: {$ref: "pet.yaml#/Pet"}}}
`)))
	})
	require.NoError(t, err)
	require.Empty(t, result.Warnings)
	assert.Less(t, allocated, uint64(8<<20))
	assert.Equal(t, want, result.Document.(*OAS3Document).Components.Schemas["Pet"].Extra["x-a"])
}
