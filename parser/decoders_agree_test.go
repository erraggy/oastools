package parser

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/erraggy/oastools/internal/yamlutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// decodeBothWays builds the typed document twice from the same bytes: with the
// types' own UnmarshalJSON or UnmarshalYAML methods, which a caller decoding
// into OAS2Document or OAS3Document reaches, and with decodeFromMap, which every
// parse uses. ok is false for bytes that are no OpenAPI document or that carry a
// wrong-typed value, since such a document is only ever built from the map. err
// is an unmarshal method refusing a document the parse reads without a fault.
func decodeBothWays(data []byte) (fromStruct, fromMap any, ok bool, err error) {
	raw, ver, isJSON, ok := checkedDocument(data)
	if !ok {
		return nil, nil, false, nil
	}
	fromMap, oasVersion, err := decodeDocumentFromMap(raw, ver)
	if err != nil {
		return nil, nil, false, err
	}
	unmarshal := yaml.Unmarshal
	if isJSON {
		unmarshal = json.Unmarshal
	}
	if oasVersion == OASVersion20 {
		doc := &OAS2Document{OASVersion: oasVersion}
		fromStruct, err = doc, unmarshal(data, doc)
	} else {
		doc := &OAS3Document{OASVersion: oasVersion}
		fromStruct, err = doc, unmarshal(data, doc)
	}
	return fromStruct, fromMap, true, err
}

// checkedDocument decodes data into the generic map and runs the type check, as
// a parse does. ok is false when data is no document of a version the parser
// reads, or holds a value of the wrong type.
func checkedDocument(data []byte) (raw map[string]any, version string, isJSON, ok bool) {
	p := New()
	var root *yaml.Node
	isJSON = detectFormatFromContent(data) == SourceFormatJSON
	if isJSON {
		if json.Unmarshal(data, &raw) != nil {
			return raw, "", isJSON, false
		}
	} else {
		var err error
		if raw, root, err = decodeYAMLMap(data); err != nil {
			return raw, "", isJSON, false
		}
	}
	version, err := p.detectVersion(raw)
	if err != nil {
		return raw, "", isJSON, false
	}
	if _, known := ParseVersion(version); !known {
		return raw, "", isJSON, false
	}
	tc := checkDocumentTypes(raw, version, root, data)
	return raw, version, isJSON, len(tc.faults) == 0
}

// differences lists up to limit places where a and b differ, each as a path
// into the value. It reads unexported fields too, since a presence flag such as
// ServerVariable.DefaultAbsent is part of what a decoder decides.
func differences(a, b any, limit int) []string {
	d := &valueDiff{limit: limit}
	d.walk(reflect.ValueOf(a), reflect.ValueOf(b), "")
	return d.found
}

type valueDiff struct {
	found []string
	limit int
}

func (d *valueDiff) add(path, format string, args ...any) {
	if len(d.found) < d.limit {
		d.found = append(d.found, path+": "+fmt.Sprintf(format, args...))
	}
}

// isDateAndItsText reports whether a is the time the library reads from the
// unquoted date b holds the text of. A parse reads such a date as its text, and
// an unmarshal method, which cannot change how the library reads it, as a time.
func isDateAndItsText(a, b reflect.Value) bool {
	if !a.CanInterface() || b.Kind() != reflect.String {
		return false
	}
	date, ok := a.Interface().(time.Time)
	if !ok {
		return false
	}
	var read any
	if yaml.Unmarshal([]byte(b.String()), &read) != nil {
		return false
	}
	want, ok := read.(time.Time)
	return ok && want.Equal(date)
}

func (d *valueDiff) walk(a, b reflect.Value, path string) {
	if len(d.found) >= d.limit {
		return
	}
	if a.IsValid() != b.IsValid() {
		d.add(path, "one side has no value (%s against %s)", describe(a), describe(b))
		return
	}
	if !a.IsValid() {
		return
	}
	if isDateAndItsText(a, b) {
		return
	}
	if a.Type() != b.Type() {
		d.add(path, "type %s against %s", a.Type(), b.Type())
		return
	}
	switch a.Kind() {
	case reflect.Pointer, reflect.Interface:
		if a.IsNil() != b.IsNil() {
			d.add(path, "%s against %s", describe(a), describe(b))
			return
		}
		if !a.IsNil() {
			d.walk(a.Elem(), b.Elem(), path)
		}
	case reflect.Struct:
		for i := range a.NumField() {
			d.walk(a.Field(i), b.Field(i), path+"."+a.Type().Field(i).Name)
		}
	case reflect.Map:
		if a.IsNil() != b.IsNil() {
			d.add(path, "%s against %s", describe(a), describe(b))
			return
		}
		keys := map[string]reflect.Value{}
		for _, k := range a.MapKeys() {
			keys[fmt.Sprint(k)] = k
		}
		for _, k := range b.MapKeys() {
			keys[fmt.Sprint(k)] = k
		}
		names := make([]string, 0, len(keys))
		for name := range keys {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			av, bv := a.MapIndex(keys[name]), b.MapIndex(keys[name])
			if av.IsValid() != bv.IsValid() {
				d.add(path+"["+name+"]", "key held by one side only (%s against %s)", describe(av), describe(bv))
				continue
			}
			d.walk(av, bv, path+"["+name+"]")
		}
	case reflect.Slice:
		if a.IsNil() != b.IsNil() || a.Len() != b.Len() {
			d.add(path, "%s against %s", describe(a), describe(b))
			return
		}
		for i := range a.Len() {
			d.walk(a.Index(i), b.Index(i), fmt.Sprintf("%s[%d]", path, i))
		}
	default:
		if !valuesEqual(a, b) {
			d.add(path, "%s against %s", describe(a), describe(b))
		}
	}
}

func valuesEqual(a, b reflect.Value) bool {
	switch a.Kind() {
	case reflect.Bool:
		return a.Bool() == b.Bool()
	case reflect.String:
		return a.String() == b.String()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return a.Int() == b.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return a.Uint() == b.Uint()
	case reflect.Float32, reflect.Float64:
		af, bf := a.Float(), b.Float()
		return af == bf || (af != af && bf != bf)
	default:
		return false
	}
}

func describe(v reflect.Value) string {
	if !v.IsValid() {
		return "absent"
	}
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return "nil"
		}
		return describe(v.Elem())
	case reflect.Map, reflect.Slice:
		if v.IsNil() {
			return "nil " + v.Kind().String()
		}
		return fmt.Sprintf("%s of %d", v.Kind(), v.Len())
	case reflect.Struct:
		return v.Type().String()
	case reflect.String:
		return fmt.Sprintf("%q", v.String())
	case reflect.Bool:
		return fmt.Sprint(v.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return fmt.Sprintf("%s %d", v.Type(), v.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return fmt.Sprintf("%s %d", v.Type(), v.Uint())
	case reflect.Float32, reflect.Float64:
		return fmt.Sprintf("%s %v", v.Type(), v.Float())
	default:
		return v.Kind().String()
	}
}

// committedDocuments returns every JSON and YAML file in the repository,
// including the corpus documents that have been downloaded.
func committedDocuments(t *testing.T) []string {
	t.Helper()
	root, err := filepath.Abs("..")
	require.NoError(t, err)
	var files []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			// A directory named with a dot holds tooling or another checkout, not
			// this repository's documents.
			if name := d.Name(); path != root && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "site") {
				return filepath.SkipDir
			}
			return nil
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".json", ".yaml", ".yml":
			files = append(files, path)
		}
		return nil
	})
	require.NoError(t, err)
	return files
}

// TestDecodersAgreeOnEveryCommittedDocument holds the types' own unmarshal
// methods to what a parse builds, over every document in the repository.
func TestDecodersAgreeOnEveryCommittedDocument(t *testing.T) {
	const largest = 4 << 20
	root, err := filepath.Abs("..")
	require.NoError(t, err)

	compared := 0
	for _, path := range committedDocuments(t) {
		info, err := os.Stat(path)
		require.NoError(t, err)
		if testing.Short() && info.Size() > largest {
			continue
		}
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		fromStruct, fromMap, ok, refused := decodeBothWays(data)
		if !ok {
			continue
		}
		compared++
		rel, err := filepath.Rel(root, path)
		require.NoError(t, err)
		require.NoError(t, refused, "%s: an unmarshal method refuses a document the parse reads", rel)
		assert.Empty(t, differences(fromStruct, fromMap, 5), "%s: the unmarshal methods (first) and decodeFromMap (second) disagree", rel)
	}
	assert.Greater(t, compared, 100, "too few documents were compared for the walk to have found the repository")
}

// TestDifferencesReportsWhatDiffers checks the comparison itself, since a
// comparison that reports nothing would let every document pass.
func TestDifferencesReportsWhatDiffers(t *testing.T) {
	one, two := 1, 2
	date := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		a, b any
		want []string
	}{
		{"equal documents", &OAS3Document{OpenAPI: "3.0.3"}, &OAS3Document{OpenAPI: "3.0.3"}, nil},
		{"a string field", &OAS3Document{OpenAPI: "3.0.3"}, &OAS3Document{OpenAPI: "3.1.0"}, []string{`.OpenAPI: "3.0.3" against "3.1.0"`}},
		{"a key one side lacks", &Schema{Extra: map[string]any{"optional": true}}, &Schema{Extra: map[string]any{}}, []string{`.Extra[optional]: key held by one side only (true against absent)`}},
		{"a nil map against an empty one", &Schema{Extra: map[string]any{}}, &Schema{}, []string{`.Extra: map of 0 against nil map`}},
		{"a number behind a pointer", &Schema{MaxLength: &one}, &Schema{MaxLength: &two}, []string{`.MaxLength: int 1 against int 2`}},
		{"a date and its text", &Schema{Default: date}, &Schema{Default: "2024-01-02"}, nil},
		{"a date and another", &Schema{Default: date}, &Schema{Default: "2024-01-03"}, []string{`.Default: type time.Time against string`}},
		{"a number's Go type", &Schema{Default: 1}, &Schema{Default: 1.0}, []string{`.Default: type int against float64`}},
		{"an unexported field", &ParseResult{sourceNode: &yaml.Node{Value: "a"}}, &ParseResult{sourceNode: &yaml.Node{Value: "b"}}, []string{`.sourceNode.Value: "a" against "b"`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, differences(tt.a, tt.b, 5))
		})
	}
}

// TestDecodersAgreeOnWhatNoCommittedDocumentHolds runs the comparison over
// spellings the repository's documents do not contain, each in both formats.
func TestDecodersAgreeOnWhatNoCommittedDocumentHolds(t *testing.T) {
	tests := []struct {
		name string
		yaml string
	}{
		{"blank component entries", `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas: {A: }
  responses: {A: }
  parameters: {A: }
  examples: {A: }
  requestBodies: {A: }
  headers: {A: }
  securitySchemes: {A: }
  links: {A: }
  callbacks: {A: }
  pathItems: {A: }
`},
		{"blank entries under paths", `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /blank:
  /a:
    get:
    post:
      parameters: [null]
      requestBody:
        content:
          application/json:
          text/plain:
            encoding: {a: }
            examples: {a: }
      responses:
        "200":
        "404":
          headers: {X-A: }
          content: {application/json: }
          links: {a: }
        default:
      callbacks:
        blank:
        cb:
          "{$request.body#/url}":
      security:
        - a:
        -
        - b: []
security: [null]
webhooks:
  hook:
`},
		{"blank entries in a schema", `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A:
      properties: {a: }
      patternProperties: {a: }
      $defs: {a: }
      dependentSchemas: {a: }
      dependentRequired: {a: }
      allOf: [null]
      items:
      discriminator:
        propertyName: p
        mapping: {a: }
`},
		{"blank server variables and scopes", `
openapi: 3.0.3
info: {title: t, version: "1"}
x-blank: &blank {b: }
servers:
  - url: https://{a}.example.com
    variables: {a: , <<: *blank}
paths: {}
components:
  securitySchemes:
    o:
      type: oauth2
      flows:
        implicit:
          authorizationUrl: https://example.com
          scopes: {a: }
`},
		{"blank entries in OAS 2.0", `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          headers: {X-A: }
          examples: {application/json: }
definitions: {A: }
parameters: {A: }
responses: {A: }
securityDefinitions: {A: }
`},
		{"keys the specification does not define", `
openapi: 3.0.3
info: {title: t, version: "1", undefined: 1, contact: {undefined: 1}, license: {name: n, undefined: 1}}
undefined: {a: 1}
blank:
tags: [{name: n, undefined: 1}]
externalDocs: {url: https://example.com, undefined: 1}
servers: [{url: /, undefined: 1, variables: {a: {default: d, undefined: 1}}}]
paths:
  /a:
    undefined: 1
    get:
      undefined: 1
      parameters: [{name: n, in: query, undefined: 1, schema: {undefined: 1, xml: {undefined: 1}}}]
      requestBody: {undefined: 1, content: {a/b: {undefined: 1, encoding: {a: {undefined: 1}}, examples: {a: {undefined: 1}}}}}
      responses:
        "200": {description: d, undefined: 1, headers: {X-A: {undefined: 1}}, links: {a: {undefined: 1}}}
components:
  undefined: 1
  schemas:
    A: {discriminator: {propertyName: p, undefined: 1}, items: {undefined: 1}}
  securitySchemes:
    o: {type: oauth2, undefined: 1, flows: {undefined: 1, implicit: {authorizationUrl: /, scopes: {}, undefined: 1}}}
`},
		{"numbers", `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {maxLength: 9007199254740993, minLength: 3, minimum: 9007199254740993, maximum: 1.5, default: 9007199254740993, enum: [1, 1.5]}
    B: {maxLength: 9223372036854775807, minItems: -9223372036854775808}
`},
	}
	run := func(name, document string) {
		var generic any
		require.NoError(t, yaml.Unmarshal([]byte(document), &generic), name)
		asJSON, err := json.Marshal(generic)
		require.NoError(t, err, name)
		for format, data := range map[string][]byte{"yaml": []byte(document), "json": asJSON} {
			t.Run(name+"/"+format, func(t *testing.T) {
				if strconv.IntSize == 32 && strings.Contains(document, "9007199254740993") {
					t.Skip("the document holds integers a 32-bit int cannot")
				}
				fromStruct, fromMap, ok, err := decodeBothWays(data)
				require.True(t, ok, "the document was not decoded")
				require.NoError(t, err)
				assert.Empty(t, differences(fromStruct, fromMap, 40), "the unmarshal methods (first) and decodeFromMap (second) disagree")
			})
		}
	}
	for _, tt := range tests {
		run(tt.name, tt.yaml)
	}
	for _, kind := range []string{"props", "allof", "not", "addl"} {
		run("nested "+kind, deepSchemaJSON(kind, 20))
	}
}

// TestResolveRefsDoesNotChangeWhatADocumentHolds parses documents holding no
// $ref with and without reference resolution, which must build the same
// document (#810).
func TestResolveRefsDoesNotChangeWhatADocumentHolds(t *testing.T) {
	tests := []struct {
		name  string
		spec  string
		check func(t *testing.T, doc *OAS3Document)
	}{
		{"a component written with no value keeps its key", `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  responses:
    A:
`, func(t *testing.T, doc *OAS3Document) {
			assert.Contains(t, doc.Components.Responses, "A")
			assert.Nil(t, doc.Components.Responses["A"])
		}},
		{"a JSON integer past 2^53 is read from its digits", `{"openapi":"3.0.3","info":{"title":"t","version":"1"},"paths":{},
 "components":{"schemas":{"A":{"type":"string","maxLength":9007199254740993,"minLength":-9007199254740993},
 "B":{"allOf":[{"maxItems":9223372036854775807}]}}}}`,
			func(t *testing.T, doc *OAS3Document) {
				a := doc.Components.Schemas["A"]
				require.NotNil(t, a.MaxLength)
				assert.EqualValues(t, int64(9007199254740993), *a.MaxLength)
				require.NotNil(t, a.MinLength)
				assert.EqualValues(t, int64(-9007199254740993), *a.MinLength)
				b := doc.Components.Schemas["B"].AllOf[0]
				require.NotNil(t, b.MaxItems)
				assert.EqualValues(t, int64(9223372036854775807), *b.MaxItems)
			}},
		{"a key the specification does not define is kept from JSON", `{"openapi":"3.0.3","info":{"title":"t","version":"1"},"paths":{},
 "components":{"schemas":{"A":{"type":"string","optional":true}}}}`,
			func(t *testing.T, doc *OAS3Document) {
				assert.Equal(t, map[string]any{"optional": true}, doc.Components.Schemas["A"].Extra)
			}},
		{"and from YAML", `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: string, optional: true}
`, func(t *testing.T, doc *OAS3Document) {
			assert.Equal(t, map[string]any{"optional": true}, doc.Components.Schemas["A"].Extra)
		}},
	}
	for _, tt := range tests {
		for _, resolve := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/resolve=%v", tt.name, resolve), func(t *testing.T) {
				if strconv.IntSize == 32 && strings.Contains(tt.spec, "9007199254740993") {
					t.Skip("the document holds integers a 32-bit int cannot")
				}
				result, err := ParseWithOptions(WithBytes([]byte(tt.spec)), WithResolveRefs(resolve))
				require.NoError(t, err)
				assert.Empty(t, result.Errors)
				doc, ok := result.Document.(*OAS3Document)
				require.True(t, ok)
				tt.check(t, doc)
			})
		}
	}
}

// A JSON integer that is too large for an int is still reported, and one
// written with an exponent is read as the integer it names.
func TestLargeJSONNumbersThatAreNoInt(t *testing.T) {
	if strconv.IntSize == 32 {
		t.Skip("the integers do not fit this platform's int")
	}
	result, err := ParseWithOptions(WithBytes([]byte(`{"openapi":"3.0.3","info":{"title":"t","version":"1"},"paths":{},
 "components":{"schemas":{"A":{"maxLength":9223372036854775808,"minLength":-9223372036854775809,"maxItems":1e16}}}}`)))
	require.NoError(t, err)
	require.Len(t, result.Errors, 2)
	assert.EqualError(t, result.Errors[0], "parser: invalid type at 'components.schemas.A.maxLength': expected integer, got number")
	assert.EqualError(t, result.Errors[1], "parser: invalid type at 'components.schemas.A.minLength': expected integer, got number")
	schema := result.Document.(*OAS3Document).Components.Schemas["A"]
	assert.Nil(t, schema.MaxLength)
	assert.Nil(t, schema.MinLength)
	require.NotNil(t, schema.MaxItems)
	assert.EqualValues(t, int64(10000000000000000), *schema.MaxItems)
}

// A security requirement written with no value still makes authentication
// optional, so it keeps its place in the list.
func TestBlankSecurityRequirementIsKept(t *testing.T) {
	for format, spec := range map[string]string{
		"json": `{"openapi":"3.0.3","info":{"title":"t","version":"1"},"security":[null,{"k":[]}],"paths":{}}`,
		"yaml": `
openapi: 3.0.3
info: {title: t, version: "1"}
security:
  -
  - k: []
paths: {}
`,
	} {
		for _, resolve := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/resolve=%v", format, resolve), func(t *testing.T) {
				result, doc := parseOAS3(t, spec, WithResolveRefs(resolve))
				assert.Empty(t, result.Errors)
				assert.Equal(t, []SecurityRequirement{nil, {"k": []string{}}}, doc.Security)
			})
		}
	}
}

// Paths and a Callback hold path items only, so an extension whose value is no
// object cannot be kept and is reported (#611).
func TestExtensionThatPathsCannotHoldIsReported(t *testing.T) {
	for format, spec := range map[string]string{
		"json": `{"openapi":"3.0.3","info":{"title":"t","version":"1"},"paths":{"x-p":1,"/a":{"post":{"responses":{"200":{"description":"d"}},
 "callbacks":{"c":{"x-cb":"text","{$request.body#/url}":{}}}}}}}`,
		"yaml": `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  x-p: 1
  /a:
    post:
      responses:
        "200": {description: d}
      callbacks:
        c:
          x-cb: text
          "{$request.body#/url}": {}
`,
	} {
		t.Run(format, func(t *testing.T) {
			result, doc := parseOAS3(t, spec)
			require.Len(t, result.Errors, 2)
			assert.EqualError(t, result.Errors[0], "parser: invalid type at 'paths./a.post.callbacks.c.x-cb': expected object, got string")
			assert.EqualError(t, result.Errors[1], "parser: invalid type at 'paths.x-p': expected object, got number")
			require.Error(t, result.InvalidTypeError())
			assert.Contains(t, doc.Paths, "/a")
		})
	}
}

// A mapping that repeats a key is refused before the YAML library builds an
// error for each pair of repeats, which costs the square of their number.
func TestRepeatedKeyIsRefusedCheaply(t *testing.T) {
	doc := []byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
x-a:
` + strings.Repeat("  k: 1\n", 500))
	for _, opts := range [][]Option{nil, {WithSourceMap(true)}, {WithResolveRefs(true)}} {
		_, err := ParseWithOptions(append([]Option{WithBytes(doc)}, opts...)...)
		require.Error(t, err)
		assert.ErrorContains(t, err, `line 7: mapping key "k" already defined at line 6`)
		assert.Less(t, len(err.Error()), 2000)
	}
	allocated := testing.AllocsPerRun(3, func() { _, _ = ParseWithOptions(WithBytes(doc)) })
	assert.Less(t, allocated, float64(20*500), "allocations for 500 repeats of one key")
}

// A file a $ref names is read with the same check.
func TestRepeatedKeyInAReferencedFileIsRefusedCheaply(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "shared.yaml"), []byte("Pet:\n"+strings.Repeat("  type: object\n", 500)), 0o600))
	main := filepath.Join(dir, "openapi.yaml")
	require.NoError(t, os.WriteFile(main, []byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Pet: {$ref: "shared.yaml#/Pet"}
`), 0o600))
	var result *ParseResult
	allocated := testing.AllocsPerRun(1, func() {
		var err error
		result, err = ParseWithOptions(WithFilePath(main), WithResolveRefs(true))
		require.NoError(t, err)
	})
	assert.Less(t, allocated, float64(40*500))
	require.NotEmpty(t, result.Warnings)
	assert.Contains(t, strings.Join(result.Warnings, "\n"), `mapping key "type" already defined at line 2`)
}

// Keys written as aliases of scalars with one text are one key, which the check
// has to see before the keys are read as their text.
func TestKeysThatAreAliasesOfOneTextAreRefused(t *testing.T) {
	var anchors, keys strings.Builder
	for i := range 500 {
		fmt.Fprintf(&anchors, "  - &a%d 1\n", i)
		fmt.Fprintf(&keys, "  *a%d : v\n", i)
	}
	doc := []byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
x-anchors:
` + anchors.String() + "x-m:\n" + keys.String())
	_, err := ParseWithOptions(WithBytes(doc))
	var dup *yamlutil.DuplicateKeyError
	require.ErrorAs(t, err, &dup)
	assert.Equal(t, "1", dup.Keys[0].Key)
	assert.Less(t, len(err.Error()), 2000)
}

// Two keys that are aliases of one anchor name are different keys when the
// anchor is named again between them. The parse makes its own check for a
// repeated key and reads these as written, on the first read and on the second
// read a date in a string field causes.
func TestAliasKeysOfARenamedAnchorAreDifferentKeys(t *testing.T) {
	for name, title := range map[string]string{"read once": "t", "read again for a date": "2020-01-02"} {
		t.Run(name, func(t *testing.T) {
			result, doc := parseOAS3(t, `
openapi: 3.0.3
info: {title: `+title+`, version: "1"}
paths: {}
x-s: [&a p]
x-m: {*a : v, k: &a q, *a : w}
`)
			assert.Empty(t, result.Errors)
			assert.Equal(t, title, doc.Info.Title)
			assert.Equal(t, map[string]any{"p": "v", "k": "q", "q": "w"}, doc.Extra["x-m"])
		})
	}
}

// A document with a circular reference is decoded again before it is resolved,
// and with a date in a string field that second decode reads the nodes again.
func TestAliasKeysOfARenamedAnchorSurviveTheReadForACircularReference(t *testing.T) {
	result, doc := parseOAS3(t, `
openapi: 3.0.3
info: {title: 2020-01-02, version: "1"}
paths: {}
x-s: [&a p]
x-m: {*a : v, k: &a q, *a : w}
components:
  schemas:
    Node:
      type: object
      properties:
        next: {$ref: "#/components/schemas/Node"}
`, WithResolveRefs(true))
	assert.Empty(t, result.Errors)
	assert.Equal(t, "2020-01-02", doc.Info.Title)
	assert.Equal(t, map[string]any{"p": "v", "k": "q", "q": "w"}, doc.Extra["x-m"])
}

// A large integer at every level of a deeply nested schema is read exactly, at
// a cost in proportion to the document: the positions share what they have in
// common instead of each holding its whole path.
func TestLargeIntegersAtEveryDepthAreReadCheaply(t *testing.T) {
	if strconv.IntSize == 32 {
		t.Skip("the document holds integers a 32-bit int cannot")
	}
	const depth = 1000
	doc := []byte(`{"openapi":"3.0.3","info":{"title":"t","version":"1"},"paths":{},"components":{"schemas":{"A":` +
		strings.Repeat(`{"maxLength":9007199254740993,"properties":{"p":`, depth) + `{}` + strings.Repeat(`}}`, depth) + `}}}`)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	result, err := ParseWithOptions(WithBytes(doc))
	runtime.ReadMemStats(&after)
	require.NoError(t, err)
	require.Empty(t, result.Errors)
	schema := result.Document.(*OAS3Document).Components.Schemas["A"]
	for range depth - 1 {
		require.NotNil(t, schema.MaxLength)
		require.EqualValues(t, int64(9007199254740993), *schema.MaxLength)
		schema = schema.Properties["p"]
	}
	// A path held for each of the numbers would be 48 MB of positions alone.
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(16<<20), "bytes allocated for %d nested schemas", depth)
}

// An object under an extension key of Paths or of a Callback is read as a Path
// Item, so it is checked as one: a value of the wrong type in it is reported,
// and a large integer in it is read from its digits (#611).
func TestExtensionObjectUnderPathsIsCheckedAsAPathItem(t *testing.T) {
	if strconv.IntSize == 32 {
		t.Skip("the document holds integers a 32-bit int cannot")
	}
	result, doc := parseOAS3(t, `{"openapi":"3.0.3","info":{"title":"t","version":"1"},"paths":{
 "x-meta":{"summary":5,"other":"kept","get":{"responses":{"200":{"description":"d"}},
   "parameters":[{"name":"a","in":"query","schema":{"type":"string","maxLength":9007199254740993}}],
   "callbacks":{"cb":{"x-inner":{"description":["a"]}}}}}}}`)
	faults := make([]string, 0, len(result.Errors))
	for _, err := range result.Errors {
		faults = append(faults, err.Error())
	}
	assert.Contains(t, faults, "parser: invalid type at 'paths.x-meta.get.callbacks.cb.x-inner.description': expected string, got array")
	assert.Contains(t, faults, "parser: invalid type at 'paths.x-meta.summary': expected string, got number")
	item := doc.Paths["x-meta"]
	require.NotNil(t, item)
	assert.Equal(t, map[string]any{"other": "kept"}, item.Extra)
	require.NotNil(t, item.Get)
	assert.EqualValues(t, int64(9007199254740993), *item.Get.Parameters[0].Schema.MaxLength)
}

// encoding/json places a key spelled in another case in the field, so the
// types' own UnmarshalJSON does not keep that key in Extra as well: a second
// copy would be written back beside the field and could replace it on the next
// read.
func TestUnmarshalJSONDoesNotKeepAKeyItPlacedInAField(t *testing.T) {
	var info Info
	require.NoError(t, json.Unmarshal([]byte(`{"title":"t","version":"1","termsOfservice":"old","toKen":1,"x-Title":2}`), &info))
	assert.Equal(t, "old", info.TermsOfService)
	assert.Equal(t, map[string]any{"toKen": 1.0, "x-Title": 2.0}, info.Extra)

	info.TermsOfService = "new"
	written, err := json.Marshal(&info)
	require.NoError(t, err)
	var again Info
	require.NoError(t, json.Unmarshal(written, &again))
	assert.Equal(t, "new", again.TermsOfService)

	var flow OAuthFlow
	require.NoError(t, json.Unmarshal([]byte(`{"toKenUrl":"https://example.com/token","SCOPES":{}}`), &flow))
	assert.Equal(t, "https://example.com/token", flow.TokenURL)
	assert.Nil(t, flow.Extra)
}
