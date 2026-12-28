package overlay

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"reflect"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/yamlutil"
	"github.com/erraggy/oastools/parser"
)

// An object in an update is read with each key as the text the overlay wrote,
// however YAML would resolve that text, so it is a map[string]any at every depth.
func TestParseOverlayReadsUpdateKeysAsText(t *testing.T) {
	notFound := map[string]any{"description": "nf"}
	tests := []struct {
		name    string
		overlay string
		want    any
	}{
		{
			name: "an unquoted status code",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.paths['/a'].get.responses
    update: {404: {description: nf}}
`,
			want: map[string]any{"404": notFound},
		},
		{
			name: "one level down",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.paths['/a'].get
    update:
      responses:
        404: {description: nf}
`,
			want: map[string]any{"responses": map[string]any{"404": notFound}},
		},
		{
			name: "inside a list",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.x-list
    update: [{404: {description: nf}}]
`,
			want: []any{map[string]any{"404": notFound}},
		},
		{
			name: "each spelling stays as written",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.x-map
    update:
      0x1F: hex
      1.10: decimal
      1: one
      1.0: one point zero
      true: yes
      2001-01-01: date
      !!binary aGk=: binary
      !!int "7": tagged
`,
			want: map[string]any{
				"0x1F": "hex", "1.10": "decimal", "1": "one", "1.0": "one point zero",
				"true": "yes", "2001-01-01": "date", "hi": "binary", "7": "tagged",
			},
		},
		{
			name: "an object named by an alias, written outside the update",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
x-shared:
  codes: &codes {404: {description: nf}}
actions:
  - target: $.paths['/a'].get
    update: {responses: *codes}
`,
			want: map[string]any{"responses": map[string]any{"404": notFound}},
		},
		{
			name: "the whole update named by an alias",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
x-shared: &codes {404: {description: nf}}
actions:
  - target: $.paths['/a'].get.responses
    update: *codes
`,
			want: map[string]any{"404": notFound},
		},
		{
			name: "a key named by an alias",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
x-code: &code 404
actions:
  - target: $.paths['/a'].get.responses
    update:
      *code : {description: nf}
`,
			want: map[string]any{"404": notFound},
		},
		{
			name: "a merge key",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
x-shared: &codes {404: {description: nf}}
actions:
  - target: $.paths['/a'].get.responses
    update:
      <<: *codes
      500: {description: bad}
`,
			want: map[string]any{"404": notFound, "500": map[string]any{"description": "bad"}},
		},
		{
			name: "an action named by an alias",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
x-action: &action
  target: $.paths['/a'].get.responses
  update: {404: {description: nf}}
actions:
  - *action
`,
			want: map[string]any{"404": notFound},
		},
		{
			name: "an object that is also the overlay's info",
			overlay: `
overlay: 1.0.0
info: &info {title: t, version: "1", 404: x}
actions:
  - target: $.info
    update: *info
`,
			want: map[string]any{"title": "t", "version": "1", "404": "x"},
		},
		{
			name: "JSON",
			overlay: `{
  "overlay": "1.0.0",
  "info": {"title": "t", "version": "1"},
  "actions": [{"target": "$.paths['/a'].get.responses", "update": {"404": {"description": "nf"}}}]
}`,
			want: map[string]any{"404": notFound},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o, err := ParseOverlay([]byte(tc.overlay))
			require.NoError(t, err)
			require.Len(t, o.Actions, 1)
			assert.Equal(t, tc.want, o.Actions[0].Update)
		})
	}
}

// An update whose keys YAML does not read as strings is merged into the object
// it targets, in a specification of either format and one level down.
func TestUpdateWithUnquotedKeysMerges(t *testing.T) {
	specs := map[string]string{
		"YAML": `
openapi: 3.0.3
info: {title: ok, version: "1"}
paths:
  /a:
    get:
      responses:
        "200": {description: ok}
        "500": {description: bad}
`,
		"JSON": `{
  "openapi": "3.0.3",
  "info": {"title": "ok", "version": "1"},
  "paths": {"/a": {"get": {"responses": {"200": {"description": "ok"}, "500": {"description": "bad"}}}}}
}`,
	}
	overlays := map[string]string{
		"at the target": `
overlay: 1.0.0
info: {title: add 404, version: "1"}
actions:
  - target: $.paths['/a'].get.responses
    update: {404: {description: nf}}
`,
		"one level down": `
overlay: 1.0.0
info: {title: add 404, version: "1"}
actions:
  - target: $.paths['/a'].get
    update:
      responses:
        404: {description: nf}
`,
	}
	want := map[string]any{
		"200": map[string]any{"description": "ok"},
		"404": map[string]any{"description": "nf"},
		"500": map[string]any{"description": "bad"},
	}
	for format, specText := range specs {
		for where, overlayText := range overlays {
			t.Run(format+" "+where, func(t *testing.T) {
				spec, err := parser.ParseWithOptions(parser.WithBytes([]byte(specText)))
				require.NoError(t, err)
				o, err := ParseOverlay([]byte(overlayText))
				require.NoError(t, err)

				preview, err := NewApplier().DryRun(spec, o)
				require.NoError(t, err)
				require.Len(t, preview.Changes, 1)
				assert.Equal(t, "update", preview.Changes[0].Operation)

				result, err := NewApplier().ApplyParsed(spec, o)
				require.NoError(t, err)
				require.Len(t, result.Changes, 1)
				assert.Equal(t, "update", result.Changes[0].Operation)

				written, err := json.Marshal(result.Document)
				require.NoError(t, err, "the result is written as JSON")
				var doc struct {
					Paths map[string]map[string]struct {
						Responses map[string]any `json:"responses"`
					} `json:"paths"`
				}
				require.NoError(t, json.Unmarshal(written, &doc))
				assert.Equal(t, want, doc.Paths["/a"]["get"].Responses)
			})
		}
	}
}

// JSON writes every byte that is not UTF-8 as one replacement character, so two
// such keys would be written as one member name twice. An update holding one is
// refused, at any depth, and such a key outside an update is no concern of the
// overlay.
func TestParseOverlayRefusesAnUpdateKeyThatIsNotUTF8(t *testing.T) {
	for name, update := range map[string]string{
		"at the top":     `{!!binary /w==: 1}`,
		"one level down": `{a: {!!binary /w==: 1}}`,
		"in a list":      `{a: [{!!binary /w==: 1}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseOverlay([]byte(`
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.info
    update: ` + update + `
`))
			var parseErr *ParseError
			require.ErrorAs(t, err, &parseErr)
			assert.ErrorContains(t, err, "actions[0]: update holds an object with a key that is not text")
		})
	}

	o, err := ParseOverlay([]byte(`
overlay: 1.0.0
info: {title: t, version: "1"}
x-other: {!!binary /w==: 1}
actions:
  - target: $.info
    update: {a: 1}
`))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"a": 1}, o.Actions[0].Update)
}

// An anchored `!!binary` scalar named by many keys is decoded once, wherever
// the keys are: the YAML library never reads a part of the file the overlay has
// no field for.
func TestParseOverlayDecodesABinaryScalarOnceForItsAliasKeys(t *testing.T) {
	const aliases = 2000
	long := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("k"), 30000))
	for name, scalar := range map[string]string{"base64": long, "not base64": long + "!"} {
		t.Run(name, func(t *testing.T) {
			doc := []byte(`overlay: 1.0.0
info: {title: t, version: "1"}
x-long: &long !!binary ` + scalar + `
x-unread:
` + strings.Repeat("  - {*long : 1}\n", aliases) + `actions:
  - target: $.info
    update: {a: 1}
`)
			_, err := ParseOverlay(doc)
			require.NoError(t, err)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, _ = ParseOverlay(doc)
			runtime.ReadMemStats(&after)
			assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(400*len(scalar)),
				"bytes allocated for %d alias keys of a %d byte scalar", aliases, len(scalar))
		})
	}
}

func TestParseOverlayPreservesNullKeySpellings(t *testing.T) {
	o, err := ParseOverlay([]byte(`
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $
    update: {null: a, Null: b, NULL: c, ~: d}
`))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"null": "a", "Null": "b", "NULL": "c", "~": "d"}, o.Actions[0].Update)
}

// An update key with no text is refused.
func TestParseOverlayRefusesAnEmptyKeyInAnUpdate(t *testing.T) {
	tests := []struct {
		name    string
		overlay string
	}{
		{
			name: "at the top of the update",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.info
    remove: false
  - target: $.paths['/a'].get.responses
    update: {!!null "": {description: nf}}
`,
		},
		{
			name: "below it, inside a list",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.info
    remove: false
  - target: $.paths['/a'].get
    update:
      tags:
        - {!!null "": x}
`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseOverlay([]byte(tc.overlay))
			var parseErr *ParseError
			require.ErrorAs(t, err, &parseErr)
			assert.ErrorContains(t, err, "actions[1]: update holds an object with a key that is not text")
		})
	}
}

// A key with no text outside every update is ignored.
func TestParseOverlayIgnoresAnEmptyKeyOutsideAnUpdate(t *testing.T) {
	o, err := ParseOverlay([]byte(`
overlay: 1.0.0
info: {title: t, version: "1"}
x-notes: {!!null "": unused}
actions:
  - target: $.info
    update: {title: new}
`))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"title": "new"}, o.Actions[0].Update)
}

// A `!!binary` key is the text it encodes, as the YAML library reads it, so a
// second key for one field of the overlay's own objects is refused however it
// is spelled and however the object is reached.
func TestParseOverlayRefusesASecondKeyForAFieldOfEachObject(t *testing.T) {
	tests := []struct {
		name    string
		overlay string
		want    yamlutil.DuplicateKey
	}{
		{
			name: "the root",
			overlay: `
overlay: 1.0.0
!!binary b3ZlcmxheQ==: 9.9.9
info: {title: t, version: "1"}
actions:
  - target: $.info
    remove: true
`,
			want: yamlutil.DuplicateKey{Key: "overlay", Line: 3, First: 2},
		},
		{
			name: "info",
			overlay: `
overlay: 1.0.0
info:
  title: t
  !!binary dGl0bGU=: other
  version: "1"
actions:
  - target: $.info
    remove: true
`,
			want: yamlutil.DuplicateKey{Key: "title", Line: 5, First: 4},
		},
		{
			name: "info named by an alias",
			overlay: `
overlay: 1.0.0
x-info: &info
  title: t
  !!binary dGl0bGU=: other
  version: "1"
info: *info
actions:
  - target: $.info
    remove: true
`,
			want: yamlutil.DuplicateKey{Key: "title", Line: 5, First: 4},
		},
		{
			name: "info under a key named by an alias",
			overlay: `
overlay: 1.0.0
x-key: &key info
*key :
  title: t
  !!binary dGl0bGU=: other
  version: "1"
actions:
  - target: $.info
    remove: true
`,
			want: yamlutil.DuplicateKey{Key: "title", Line: 6, First: 5},
		},
		{
			name: "an action named by an alias",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
x-action: &action
  target: $.info
  !!binary dGFyZ2V0: $.paths
  remove: true
actions:
  - *action
`,
			want: yamlutil.DuplicateKey{Key: "target", Line: 6, First: 5},
		},
		{
			name: "a key named by an alias in an action",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
x-key: &key !!binary dGFyZ2V0
actions:
  - target: $.info
    *key : $.paths
    remove: true
`,
			want: yamlutil.DuplicateKey{Key: "target", Line: 7, First: 6},
		},
		{
			name: "an object in an update",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.info
    update: {hi: 1, !!binary aGk=: 2}
`,
			want: yamlutil.DuplicateKey{Key: "hi", Line: 6, First: 6},
		},
		{
			name: "the actions named by an alias",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
x-actions: &actions
  - target: $.info
    !!binary dGFyZ2V0: $.paths
    remove: true
actions: *actions
`,
			want: yamlutil.DuplicateKey{Key: "target", Line: 6, First: 5},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseOverlay([]byte(tc.overlay))
			require.Error(t, err)
			var repeated *yamlutil.DuplicateKeyError
			require.ErrorAs(t, err, &repeated)
			assert.Equal(t, []yamlutil.DuplicateKey{tc.want}, repeated.Keys)
		})
	}
}

// A field of the overlay's own objects is read from a `!!binary` key, in the
// object itself and in one a merge key brings in.
func TestParseOverlayReadsAFieldFromABinaryKey(t *testing.T) {
	o, err := ParseOverlay([]byte(`
overlay: 1.0.0
!!binary aW5mbw==:
  !!binary dGl0bGU=: t
  version: "1"
x-common: &remove
  !!binary cmVtb3Zl: true
actions:
  - <<: *remove
    !!binary dGFyZ2V0: $.info.x-a
    update: {added: 1}
`))
	require.NoError(t, err)
	assert.Equal(t, Info{Title: "t", Version: "1"}, o.Info)
	assert.Equal(t, []Action{{Target: "$.info.x-a", Update: map[string]any{"added": 1}, Remove: true}}, o.Actions)
}

// A `!!binary` key that is not base64 is refused, as the YAML library reports it.
func TestParseOverlayRefusesABinaryKeyThatIsNotBase64(t *testing.T) {
	_, err := ParseOverlay([]byte(`
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.info
    update: {!!binary "not base64!": x}
`))
	var parseErr *ParseError
	require.ErrorAs(t, err, &parseErr)
	assert.ErrorContains(t, err, "invalid base64")
}

// What an update holds besides the keys of its objects is read as before.
func TestParseOverlayReadsOtherUpdateValuesAsBefore(t *testing.T) {
	tests := []struct {
		name   string
		update string
		want   any
	}{
		{"absent", ``, nil},
		{"null", `update: ~`, nil},
		{"an empty string", `update: ""`, ""},
		{"a string", `update: text`, "text"},
		{"a boolean", `update: true`, true},
		{"an empty object", `update: {}`, map[string]any{}},
		{"an empty list", `update: []`, []any{}},
		{"a list of values that are not strings", `update: [1, true, 2.5, [3]]`, []any{1, true, 2.5, []any{3}}},
		{"quoted keys", `update: {"404": a, b: [c, {d: e}]}`, map[string]any{"404": "a", "b": []any{"c", map[string]any{"d": "e"}}}},
		{"a null member", `update: {a: ~}`, map[string]any{"a": nil}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o, err := ParseOverlay([]byte(`
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.x
    description: d
    remove: true
    ` + tc.update + `
`))
			require.NoError(t, err)
			require.Len(t, o.Actions, 1)
			assert.Equal(t, Action{Target: "$.x", Description: "d", Remove: true, Update: tc.want}, o.Actions[0])
		})
	}
}

// Every field of an overlay is read from a document that writes it.
func TestParseOverlayReadsEveryField(t *testing.T) {
	o, err := ParseOverlay([]byte(`
overlay: 1.0.0
info: {title: t, version: "1"}
extends: openapi.yaml
actions:
  - target: $.info
    description: d
    update: {404: x}
    remove: true
`))
	require.NoError(t, err)
	requireEveryFieldSet(t, reflect.ValueOf(*o), "Overlay")
}

func requireEveryFieldSet(t *testing.T, v reflect.Value, path string) {
	t.Helper()
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			requireEveryFieldSet(t, v.Field(i), path+"."+v.Type().Field(i).Name)
		}
	case reflect.Slice:
		require.NotZero(t, v.Len(), path)
		for i := range v.Len() {
			requireEveryFieldSet(t, v.Index(i), path)
		}
	default:
		require.False(t, v.IsZero(), path)
	}
}

// An anchor that holds itself is refused by the YAML library, after a pass over
// the keys that ends.
func TestParseOverlayRefusesAnAnchorHoldingItself(t *testing.T) {
	defer debug.SetMaxStack(debug.SetMaxStack(1 << 20))
	_, err := ParseOverlay([]byte(`
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.info
    update: &u {404: *u}
`))
	require.Error(t, err)
	assert.ErrorContains(t, err, "contains itself")
}

// So is an object that holds itself as a key.
func TestParseOverlayRefusesAnObjectHoldingItselfAsAKey(t *testing.T) {
	defer debug.SetMaxStack(debug.SetMaxStack(1 << 20))
	_, err := ParseOverlay([]byte(`
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.info
    update: &u {*u : 1}
`))
	var parseErr *ParseError
	require.ErrorAs(t, err, &parseErr)
}

// An overlay that names one anchored value from many actions is held to the
// YAML library's limit on aliases over the whole file, not once per action.
func TestParseOverlayKeepsTheAliasLimitOverTheWholeFile(t *testing.T) {
	var doc strings.Builder
	doc.WriteString("overlay: 1.0.0\ninfo: {title: t, version: \"1\"}\nx-shared: &big\n")
	for i := range 200 {
		fmt.Fprintf(&doc, "  k%d: 1\n", i)
	}
	doc.WriteString("actions:\n")
	doc.WriteString(strings.Repeat("  - {target: $.info, update: *big}\n", 2000))
	_, err := ParseOverlay([]byte(doc.String()))
	require.Error(t, err)
	assert.ErrorContains(t, err, "excessive aliasing")
}

// An overlay written back is read as the same overlay.
func TestMarshalledOverlayIsReadBack(t *testing.T) {
	o, err := ParseOverlay([]byte(`
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.paths['/a'].get.responses
    update: {404: {description: nf}, 0x1F: hex}
`))
	require.NoError(t, err)
	require.Equal(t, map[string]any{"404": map[string]any{"description": "nf"}, "0x1F": "hex"}, o.Actions[0].Update)
	written, err := MarshalOverlay(o)
	require.NoError(t, err)
	again, err := ParseOverlay(written)
	require.NoError(t, err)
	assert.Equal(t, o, again)
}

// A document that holds nothing is read as an overlay with nothing set.
func TestParseOverlayReadsAnEmptyDocument(t *testing.T) {
	for _, doc := range []string{"", "\n", "# nothing\n", "---\n", "~\n"} {
		o, err := ParseOverlay([]byte(doc))
		require.NoError(t, err, "%q", doc)
		assert.Equal(t, &Overlay{}, o, "%q", doc)
	}
}

// A root that is no object is refused, as a document of the wrong shape.
func TestParseOverlayRefusesARootThatIsNoObject(t *testing.T) {
	for _, doc := range []string{"- info\n- {404: x}\n", "text\n", "[]\n"} {
		_, err := ParseOverlay([]byte(doc))
		var parseErr *ParseError
		require.ErrorAs(t, err, &parseErr, "%q", doc)
	}
}

// A `!!binary` key beside a plain key of the same text is reported at its own
// line, with the line of the first.
func TestParseOverlayNamesTheLinesOfARepeatedBinaryKey(t *testing.T) {
	_, err := ParseOverlay([]byte(`overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.info
    update:
      hi: 1
      other: 2
      !!binary aGk=: 3
`))
	require.Error(t, err)
	assert.ErrorContains(t, err, `line 8: mapping key "hi" already defined at line 6`)
}

// A repeat written as an alias is named at the line of the alias, not at the
// line of the scalar it names.
func TestParseOverlayNamesTheLineOfARepeatedAliasKey(t *testing.T) {
	_, err := ParseOverlay([]byte(`overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.info
    update:
      x: &code 404
      "404": 1
      *code : 2
`))
	var repeated *yamlutil.DuplicateKeyError
	require.ErrorAs(t, err, &repeated)
	assert.Equal(t, []yamlutil.DuplicateKey{{Key: "404", Line: 8, First: 7}}, repeated.Keys)
}

// An anchor's name may be given to one scalar after another, and an alias key
// is the scalar the name stands for where the alias is written.
func TestParseOverlayReadsAliasKeysOfARenamedAnchor(t *testing.T) {
	o, err := ParseOverlay([]byte(`overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.info
    update:
      first: &name "one"
      *name : 1
      second: &name "two"
      *name : 2
`))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"first": "one", "one": 1, "second": "two", "two": 2}, o.Actions[0].Update)
}

// An alias of a `<<` scalar is the key "<<", as the YAML library reads it, and
// only a key written as `<<` merges.
func TestParseOverlayReadsAnAliasOfAMergeKeyAsText(t *testing.T) {
	o, err := ParseOverlay([]byte(`overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.info
    update:
      x: &m <<
      *m : {b: 2}
  - target: $.info
    update:
      <<: {b: 2}
`))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"x": "<<", "<<": map[string]any{"b": 2}}, o.Actions[0].Update)
	assert.Equal(t, map[string]any{"b": 2}, o.Actions[1].Update)
}

// The YAML library compares two alias keys by the anchor's name alone, and
// builds an error for each pair it calls the same, so an alias key is cheap
// whatever kind of scalar the name stands for.
func TestParseOverlayReadsManyAliasKeysOfARenamedAnchorCheaply(t *testing.T) {
	const renames = 500
	for name, scalar := range map[string]string{
		"a string":             `"v%d"`,
		"a number":             `%d`,
		"binary":               `!!binary "a2Vl%04d"`,
		"binary not in base64": `!!binary "!%d"`,
		"a merge key":          `!!merge m%d`,
	} {
		t.Run(name, func(t *testing.T) {
			var doc strings.Builder
			doc.WriteString("overlay: 1.0.0\ninfo: {title: t, version: \"1\"}\nactions:\n  - target: $.info\n    update:\n")
			for i := range renames {
				fmt.Fprintf(&doc, "      k%d: &name "+scalar+"\n      *name : {z: %d}\n", i, i, i)
			}
			text := []byte(doc.String())
			allocated := testing.AllocsPerRun(3, func() { _, _ = ParseOverlay(text) })
			assert.Less(t, allocated, float64(60*renames), "allocations for %d alias keys of one anchor name", renames)
		})
	}
}

// A key that is a list or an object is refused, whatever its tag.
func TestParseOverlayRefusesAKeyThatIsNoScalar(t *testing.T) {
	for _, key := range []string{"[a, b]", "!!binary [a, b]", "{a: b}"} {
		_, err := ParseOverlay([]byte(`
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.info
    update:
      ? ` + key + `
      : x
`))
		var parseErr *ParseError
		require.ErrorAs(t, err, &parseErr, key)
		assert.ErrorContains(t, err, "line 7, column 9: a list or an object is used as a key", key)
	}
}

// `!!binary` keys spelled differently that encode one text are a repeated key,
// refused before the YAML library compares every pair.
func TestParseOverlayRefusesBinaryKeysOfOneTextCheaply(t *testing.T) {
	const repeats = 500
	var doc strings.Builder
	doc.WriteString("overlay: 1.0.0\ninfo: {title: t, version: \"1\"}\nactions:\n  - target: $.info\n    update:\n")
	for i := range repeats {
		// Base64 decoding passes over a line break, so each key is spelled
		// differently and encodes "keep".
		fmt.Fprintf(&doc, "      ? !!binary \"a2Vl%scA==\"\n      : %d\n", strings.Repeat("\\n", i+1), i)
	}
	text := []byte(doc.String())
	_, err := ParseOverlay(text)
	var repeated *yamlutil.DuplicateKeyError
	require.ErrorAs(t, err, &repeated)
	assert.Equal(t, yamlutil.DuplicateKey{Key: "keep", Line: 8, First: 6}, repeated.Keys[0])
	assert.Less(t, len(err.Error()), 2000)
	allocated := testing.AllocsPerRun(3, func() { _, _ = ParseOverlay(text) })
	assert.Less(t, allocated, float64(40*repeats), "allocations for %d spellings of one key", repeats)
}
