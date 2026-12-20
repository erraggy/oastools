package overlay

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// YAML can hold numbers JSON has no spelling for. The actions are applied to the
// document's JSON form, so a document holding one is refused, whatever the
// actions target.
func TestOverlayRefusesADocumentJSONCannotHold(t *testing.T) {
	tests := []struct {
		name     string
		document string
		value    string
	}{
		{
			name: "a schema example that is not a number",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {type: number, example: .nan}
`,
			value: "NaN",
		},
		{
			name: "an infinite maximum",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {type: number, maximum: .inf}
`,
			value: "+Inf",
		},
		{
			name: "a negative infinite default",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {type: number, default: -.inf}
`,
			value: "-Inf",
		},
		{
			name: "an infinite const",
			document: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {type: number, const: .inf}
`,
			value: "+Inf",
		},
		{
			name: "an enum member that is not a number",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {type: number, enum: [1, .nan]}
`,
			value: "NaN",
		},
		{
			name: "an extension on info",
			document: `
openapi: 3.0.3
info: {title: t, version: "1", x-limit: .inf}
paths: {}
`,
			value: "+Inf",
		},
		{
			name: "a nested extension value",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
x-limits: {readings: [{highest: .inf}]}
`,
			value: "+Inf",
		},
		{
			name: "a parameter example",
			document: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: limit, in: query, schema: {type: number}, example: .nan}
      responses:
        "200": {description: ok}
`,
			value: "NaN",
		},
		{
			name: "an OAS 2.0 definition",
			document: `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Reading: {type: number, default: .nan}
`,
			value: "NaN",
		},
	}

	targets := []struct {
		name   string
		action Action
	}{
		{"an object in the document", Action{Target: "$.info", Update: map[string]any{"description": "d"}}},
		{"the document root", Action{Target: "$", Update: map[string]any{"x-note": "added"}}},
		{"a removal", Action{Target: "$.info.title", Remove: true}},
	}

	for _, tt := range tests {
		for _, target := range targets {
			t.Run(tt.name+", "+target.name, func(t *testing.T) {
				parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.document)))
				require.NoError(t, err)
				require.Empty(t, parsed.Errors)
				o := &Overlay{
					Version: "1.0.0",
					Info:    Info{Title: "o", Version: "1"},
					Actions: []Action{target.action},
				}

				applied, err := NewApplier().ApplyParsed(parsed, o)
				requireJSONFormRefusal(t, err, tt.value)
				assert.Nil(t, applied)

				previewed, err := NewApplier().DryRun(parsed, o)
				requireJSONFormRefusal(t, err, tt.value)
				assert.Nil(t, previewed)

				viaOptions, err := ApplyWithOptions(WithSpecParsed(*parsed), WithOverlayParsed(o))
				requireJSONFormRefusal(t, err, tt.value)
				assert.Nil(t, viaOptions)

				previewedViaOptions, err := DryRunWithOptions(WithSpecParsed(*parsed), WithOverlayParsed(o))
				requireJSONFormRefusal(t, err, tt.value)
				assert.Nil(t, previewedViaOptions)
			})
		}
	}
}

func requireJSONFormRefusal(t *testing.T, err error, value string) {
	t.Helper()
	require.ErrorContains(t, err, "overlay: cannot apply: the document cannot be written as JSON")
	var unsupported *json.UnsupportedValueError
	require.ErrorAs(t, err, &unsupported)
	assert.Equal(t, value, unsupported.Str)
}

// A document built in Go can hold a value of a type JSON has no form for.
func TestOverlayRefusesADocumentBuiltInGoThatJSONCannotHold(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.0.3",
		Info:    &parser.Info{Title: "t", Version: "1", Extra: map[string]any{"x-notify": make(chan int)}},
		Paths:   parser.Paths{},
	}
	spec := &parser.ParseResult{Document: doc, SourceFormat: parser.SourceFormatYAML}
	o := &Overlay{
		Version: "1.0.0",
		Info:    Info{Title: "o", Version: "1"},
		Actions: []Action{{Target: "$.info", Update: map[string]any{"description": "d"}}},
	}

	applied, err := NewApplier().ApplyParsed(spec, o)
	require.ErrorContains(t, err, "overlay: cannot apply: the document cannot be written as JSON")
	var unsupported *json.UnsupportedTypeError
	require.ErrorAs(t, err, &unsupported)
	assert.Nil(t, applied)

	previewed, err := NewApplier().DryRun(spec, o)
	require.ErrorAs(t, err, &unsupported)
	assert.Nil(t, previewed)
}

// Which of several such values the refusal names does not change between runs.
func TestOverlayRefusalNamesOneValueEveryRun(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1", x-a: .nan, x-b: .inf, x-c: -.inf}
paths: {}
components:
  schemas:
    A: {type: number, example: .inf, x-low: -.inf}
    B: {type: number, default: .nan, x-high: .inf}
    C: {type: number, enum: [-.inf, .nan, .inf]}
x-first: .nan
x-second: -.inf
`)))
	require.NoError(t, err)
	o := &Overlay{
		Version: "1.0.0",
		Info:    Info{Title: "o", Version: "1"},
		Actions: []Action{{Target: "$.info", Update: map[string]any{"description": "d"}}},
	}

	messages := make(map[string]struct{})
	for range 50 {
		_, err := NewApplier().ApplyParsed(parsed, o)
		require.Error(t, err)
		messages[err.Error()] = struct{}{}
	}
	assert.Len(t, messages, 1)
}

// An update value JSON has no spelling for is placed in a YAML document as the
// overlay wrote it.
func TestOverlayKeepsAnUpdateValueJSONCannotHold(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Reading: {type: number, enum: [1, 2], example: 1}
`)))
	require.NoError(t, err)
	o, err := ParseOverlay([]byte(`
overlay: 1.0.0
info: {title: o, version: "1"}
actions:
  - target: $.components.schemas.Reading
    update: {default: .nan, x-lowest: -.inf, x-limits: {highest: .inf}}
  - target: $.components.schemas.Reading.enum
    update: .inf
  - target: $.components.schemas.Reading.example
    update: -.inf
`))
	require.NoError(t, err)

	applied, err := NewApplier().ApplyParsed(parsed, o)
	require.NoError(t, err)
	assert.Equal(t, 3, applied.ActionsApplied)

	reading := requireMember(t, requireMember(t, requireMember(t, applied.Document, "components"), "schemas"), "Reading")
	require.IsType(t, map[string]any{}, reading)
	assertNaN(t, requireMember(t, reading, "default"))
	assert.Equal(t, math.Inf(-1), requireMember(t, reading, "x-lowest"))
	assert.Equal(t, map[string]any{"highest": math.Inf(1)}, requireMember(t, reading, "x-limits"))
	assert.Equal(t, []any{float64(1), float64(2), math.Inf(1)}, requireMember(t, reading, "enum"))
	assert.Equal(t, math.Inf(-1), requireMember(t, reading, "example"))

	reparsed, err := ReparseDocument(parsed, applied.Document)
	require.NoError(t, err)
	reparsedDocument, ok := reparsed.Document.(*parser.OAS3Document)
	require.True(t, ok)
	require.NotNil(t, reparsedDocument.Components)
	schema := reparsedDocument.Components.Schemas["Reading"]
	require.NotNil(t, schema)
	assertNaN(t, schema.Default)
	assert.Equal(t, math.Inf(-1), schema.Example)
	assert.Equal(t, []any{1, 2, math.Inf(1)}, schema.Enum)
}

// requireMember returns the value object holds under key.
func requireMember(t *testing.T, object any, key string) any {
	t.Helper()
	members, ok := object.(map[string]any)
	require.True(t, ok, "%T is not an object", object)
	require.Contains(t, members, key)
	return members[key]
}

func assertNaN(t *testing.T, value any) {
	t.Helper()
	number, ok := value.(float64)
	require.True(t, ok, "%T is not a float64", value)
	assert.True(t, math.IsNaN(number))
}

// A typed document placed by an update is navigable by a later action when it
// can be written as JSON, and is placed as a copy of itself when it cannot.
func TestOverlayPlacesATypedDocumentGivenAsAnUpdateValue(t *testing.T) {
	newSpec := func() *parser.ParseResult {
		return &parser.ParseResult{
			Document:     map[string]any{"openapi": "3.0.3", "info": map[string]any{"title": "t", "version": "1"}},
			SourceFormat: parser.SourceFormatYAML,
		}
	}
	template := func(extra map[string]any) *parser.OAS3Document {
		return &parser.OAS3Document{
			OpenAPI: "3.0.3",
			Info:    &parser.Info{Title: "template", Version: "1", Extra: extra},
			Paths:   parser.Paths{},
		}
	}

	t.Run("one JSON can hold", func(t *testing.T) {
		o := &Overlay{
			Version: "1.0.0",
			Info:    Info{Title: "o", Version: "1"},
			Actions: []Action{
				{Target: "$", Update: map[string]any{"x-template": template(nil)}},
				{Target: "$['x-template'].info", Update: map[string]any{"title": "renamed"}},
			},
		}
		applied, err := NewApplier().ApplyParsed(newSpec(), o)
		require.NoError(t, err)
		assert.Equal(t, 2, applied.ActionsApplied)
		info := requireMember(t, requireMember(t, applied.Document, "x-template"), "info")
		assert.Equal(t, "renamed", requireMember(t, info, "title"))
	})

	t.Run("an OAS 2.0 one JSON can hold", func(t *testing.T) {
		given := &parser.OAS2Document{
			Swagger: "2.0",
			Info:    &parser.Info{Title: "template", Version: "1"},
			Paths:   parser.Paths{},
		}
		o := &Overlay{
			Version: "1.0.0",
			Info:    Info{Title: "o", Version: "1"},
			Actions: []Action{
				{Target: "$", Update: map[string]any{"x-template": given}},
				{Target: "$['x-template'].info", Update: map[string]any{"title": "renamed"}},
			},
		}
		applied, err := NewApplier().ApplyParsed(newSpec(), o)
		require.NoError(t, err)
		assert.Equal(t, 2, applied.ActionsApplied)
		info := requireMember(t, requireMember(t, applied.Document, "x-template"), "info")
		assert.Equal(t, "renamed", requireMember(t, info, "title"))
	})

	t.Run("an OAS 2.0 one JSON cannot hold", func(t *testing.T) {
		given := &parser.OAS2Document{
			Swagger: "2.0",
			Info:    &parser.Info{Title: "template", Version: "1", Extra: map[string]any{"x-limit": math.Inf(-1)}},
			Paths:   parser.Paths{},
		}
		o := &Overlay{
			Version: "1.0.0",
			Info:    Info{Title: "o", Version: "1"},
			Actions: []Action{{Target: "$", Update: map[string]any{"x-template": given}}},
		}
		applied, err := NewApplier().ApplyParsed(newSpec(), o)
		require.NoError(t, err)
		placed := requireMember(t, applied.Document, "x-template")
		assert.Equal(t, given, placed)
		assert.NotSame(t, given, placed)
	})

	t.Run("one JSON cannot hold", func(t *testing.T) {
		given := template(map[string]any{"x-limit": math.Inf(1)})
		o := &Overlay{
			Version: "1.0.0",
			Info:    Info{Title: "o", Version: "1"},
			Actions: []Action{{Target: "$", Update: map[string]any{"x-template": given}}},
		}
		applied, err := NewApplier().ApplyParsed(newSpec(), o)
		require.NoError(t, err)
		placed := requireMember(t, applied.Document, "x-template")
		assert.Equal(t, given, placed)
		assert.NotSame(t, given, placed)
	})
}
