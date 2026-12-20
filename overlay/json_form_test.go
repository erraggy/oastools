package overlay

import (
	"encoding/json"
	"errors"
	"math"
	"runtime/debug"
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

// A typed document placed by an update becomes its JSON form, which a later
// action can navigate.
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
}

// The update of an action whose target matches is checked before anything is
// placed: a typed document in it that JSON cannot hold, or a map or list that
// holds itself, makes the action fail, and the document is left as it was. An
// action whose target matches nothing places nothing, so its update is not
// read.
func TestOverlayRefusesAnUpdateJSONCannotHold(t *testing.T) {
	// A value that holds itself is followed without end by a copy that does
	// not check for it, so the stack is kept small enough to fail at once.
	defer debug.SetMaxStack(debug.SetMaxStack(1 << 20))

	selfHoldingMap := map[string]any{}
	selfHoldingMap["self"] = selfHoldingMap
	selfHoldingList := []any{nil}
	selfHoldingList[0] = selfHoldingList
	shared := map[string]any{"type": "string"}

	tests := []struct {
		name    string
		update  any
		refused string
		// previewed is whether a dry run reports the refusal. It does not
		// write a typed document as JSON, so it reports only what it can see
		// without doing so.
		previewed bool
	}{
		{
			name: "an OAS 3 document holding an infinity",
			update: &parser.OAS3Document{
				OpenAPI: "3.0.3",
				Info:    &parser.Info{Title: "template", Version: "1", Extra: map[string]any{"x-limit": math.Inf(1)}},
				Paths:   parser.Paths{},
			},
			refused: "+Inf",
		},
		{
			name: "an OAS 2.0 document holding an infinity",
			update: &parser.OAS2Document{
				Swagger: "2.0",
				Info:    &parser.Info{Title: "template", Version: "1", Extra: map[string]any{"x-limit": math.Inf(-1)}},
				Paths:   parser.Paths{},
			},
			refused: "-Inf",
		},
		{
			name: "an OAS 3 document holding a map that holds itself",
			update: &parser.OAS3Document{
				OpenAPI: "3.0.3",
				Info:    &parser.Info{Title: "template", Version: "1"},
				Paths:   parser.Paths{},
				Extra:   map[string]any{"x-loop": selfHoldingMap},
			},
			refused: "cycle",
		},
		{
			name:      "a map that holds itself",
			update:    selfHoldingMap,
			refused:   "holds itself",
			previewed: true,
		},
		{
			name:      "a list that holds itself",
			update:    selfHoldingList,
			refused:   "holds itself",
			previewed: true,
		},
		{
			name:   "one map placed twice",
			update: []any{shared, shared, map[string]any{"again": shared}},
		},
	}

	newSpec := func() *parser.ParseResult {
		return &parser.ParseResult{
			Document: map[string]any{
				"openapi": "3.0.3",
				"info":    map[string]any{"title": "t", "version": "1"},
				"tags":    []any{},
			},
			SourceFormat: parser.SourceFormatYAML,
		}
	}
	// Each case is placed under a key of the root, appended to a list and
	// written over a scalar, the three ways an update is placed, and once at a
	// target nothing matches.
	placements := []struct {
		name      string
		target    string
		wrap      bool
		unmatched bool
	}{
		{name: "merged", target: "$", wrap: true},
		{name: "appended", target: "$.tags"},
		{name: "replacing", target: "$.info.title"},
		{name: "unmatched", target: "$.nothing", unmatched: true},
	}

	for _, tt := range tests {
		for _, placement := range placements {
			t.Run(tt.name+"/"+placement.name, func(t *testing.T) {
				update := tt.update
				if placement.wrap {
					update = map[string]any{"x-placed": tt.update}
				}
				o := &Overlay{
					Version: "1.0.0",
					Info:    Info{Title: "o", Version: "1"},
					Actions: []Action{
						{Target: placement.target, Update: update},
						{Target: "$.info", Update: map[string]any{"description": "still applied"}},
					},
				}
				applied, err := NewApplier().ApplyParsed(newSpec(), o)
				require.NoError(t, err)
				// A dry run reports a warning and no error, strict or not.
				preview, err := (&Applier{StrictTargets: true}).DryRun(newSpec(), o)
				require.NoError(t, err)

				if placement.unmatched {
					require.Len(t, applied.StructuredWarnings, 1)
					assert.Equal(t, WarnNoMatch, applied.StructuredWarnings[0].Category)
					require.Len(t, preview.StructuredWarnings, 1)
					assert.Equal(t, WarnNoMatch, preview.StructuredWarnings[0].Category)
					return
				}
				if tt.refused == "" {
					for _, warning := range applied.StructuredWarnings {
						assert.NotEqual(t, WarnActionError, warning.Category, warning.String())
					}
					for _, warning := range preview.StructuredWarnings {
						assert.NotEqual(t, WarnActionError, warning.Category, warning.String())
					}
					return
				}

				require.Len(t, applied.StructuredWarnings, 1)
				warning := applied.StructuredWarnings[0]
				assert.Equal(t, WarnActionError, warning.Category)
				assert.Equal(t, 0, warning.ActionIndex)
				require.Error(t, warning.Cause)
				assert.Contains(t, warning.Cause.Error(), "the update cannot be written as JSON")
				assert.Contains(t, warning.Cause.Error(), tt.refused)
				assert.Equal(t, 1, applied.ActionsApplied)
				assert.Equal(t, 1, applied.ActionsSkipped)

				document := applied.Document.(map[string]any)
				assert.NotContains(t, document, "x-placed")
				assert.Empty(t, document["tags"])
				info := requireMember(t, applied.Document, "info")
				assert.Equal(t, "t", requireMember(t, info, "title"))
				assert.Equal(t, "still applied", requireMember(t, info, "description"))

				if tt.previewed {
					require.Len(t, preview.StructuredWarnings, 1)
					assert.Equal(t, WarnActionError, preview.StructuredWarnings[0].Category)
					require.Error(t, preview.StructuredWarnings[0].Cause)
					assert.Contains(t, preview.StructuredWarnings[0].Cause.Error(), "the update cannot be written as JSON")
					assert.Contains(t, preview.StructuredWarnings[0].Cause.Error(), tt.refused)
					assert.Equal(t, 1, preview.WouldApply)
					assert.Equal(t, 1, preview.WouldSkip)
				} else {
					assert.Empty(t, preview.StructuredWarnings)
					assert.Equal(t, 2, preview.WouldApply)
				}

				strict := &Applier{StrictTargets: true}
				_, err = strict.ApplyParsed(newSpec(), o)
				var applyErr *ApplyError
				require.ErrorAs(t, err, &applyErr)
				assert.Equal(t, 0, applyErr.ActionIndex)
				assert.Contains(t, err.Error(), tt.refused)
			})
		}
	}
}

// A map nested far deeper than the depth at which the check starts to
// remember what it is inside is not mistaken for one that holds itself.
func TestOverlayPlacesADeeplyNestedUpdate(t *testing.T) {
	const depth = 3000
	// One map or list held twice side by side is not one that holds itself,
	// and neither is a list holding a shorter list that begins where it does.
	shared := map[string]any{"type": "string"}
	sharedList := []any{"a", "b"}
	prefixed := make([]any, 2, 4)
	prefixed[0] = "x"
	prefixed[1] = prefixed[:1]
	innermost := map[string]any{
		"leaf":     true,
		"twice":    []any{shared, shared},
		"lists":    []any{sharedList, []any{sharedList}},
		"prefixed": prefixed,
	}
	update := innermost
	for range depth {
		update = map[string]any{"in": update}
	}
	o := &Overlay{
		Version: "1.0.0",
		Info:    Info{Title: "o", Version: "1"},
		Actions: []Action{{Target: "$", Update: map[string]any{"x-deep": update}}},
	}
	spec := &parser.ParseResult{
		Document:     map[string]any{"openapi": "3.0.3", "info": map[string]any{"title": "t", "version": "1"}},
		SourceFormat: parser.SourceFormatYAML,
	}

	applied, err := NewApplier().ApplyParsed(spec, o)
	require.NoError(t, err)
	assert.Empty(t, applied.StructuredWarnings)
	assert.Equal(t, 1, applied.ActionsApplied)

	placed := requireMember(t, applied.Document, "x-deep")
	for range depth {
		placed = requireMember(t, placed, "in")
	}
	assert.Equal(t, map[string]any{
		"leaf":     true,
		"twice":    []any{shared, shared},
		"lists":    []any{sharedList, []any{sharedList}},
		"prefixed": []any{"x", []any{"x"}},
	}, placed)
}

// The same check guards a document given as a map: one deepCopyValue cannot
// copy is refused before any action runs.
func TestOverlayRefusesAMapDocumentJSONCannotHold(t *testing.T) {
	defer debug.SetMaxStack(debug.SetMaxStack(1 << 20))

	selfHolding := map[string]any{"openapi": "3.0.3"}
	selfHolding["x-self"] = selfHolding

	tests := []struct {
		name     string
		document map[string]any
		refused  string
	}{
		{
			name:     "a map that holds itself",
			document: selfHolding,
			refused:  "holds itself",
		},
		{
			name: "a typed document holding NaN",
			document: map[string]any{
				"openapi": "3.0.3",
				"x-template": &parser.OAS3Document{
					OpenAPI: "3.0.3",
					Info:    &parser.Info{Title: "template", Version: "1", Extra: map[string]any{"x-limit": math.NaN()}},
					Paths:   parser.Paths{},
				},
			},
			refused: "NaN",
		},
	}
	o := &Overlay{
		Version: "1.0.0",
		Info:    Info{Title: "o", Version: "1"},
		Actions: []Action{{Target: "$", Update: map[string]any{"x-added": true}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := &parser.ParseResult{Document: tt.document, SourceFormat: parser.SourceFormatYAML}

			const refusal = "overlay: cannot apply: the document cannot be written as JSON"
			_, err := NewApplier().ApplyParsed(spec, o)
			require.ErrorContains(t, err, refusal)
			assert.ErrorContains(t, err, tt.refused)
			_, err = NewApplier().DryRun(spec, o)
			require.ErrorContains(t, err, refusal)
			assert.ErrorContains(t, err, tt.refused)
			assert.NotContains(t, tt.document, "x-added")
		})
	}
}

// An update with several values at fault names the same one every run: the
// first in key order.
func TestOverlayUpdateRefusalNamesOneValueEveryRun(t *testing.T) {
	holding := func(value any) *parser.OAS3Document {
		return &parser.OAS3Document{
			OpenAPI: "3.0.3",
			Info:    &parser.Info{Title: "template", Version: "1", Extra: map[string]any{"x-value": value}},
			Paths:   parser.Paths{},
		}
	}
	update := map[string]any{
		"x-a": map[string]any{"ok": true},
		"x-b": map[string]any{"nested": holding(math.Inf(-1))},
		"x-c": holding(math.NaN()),
		"x-d": holding(math.Inf(1)),
		"x-e": holding(make(chan int)),
		"x-f": []any{holding(func() {})},
		"x-g": holding(complex(1, 1)),
	}
	o := &Overlay{
		Version: "1.0.0",
		Info:    Info{Title: "o", Version: "1"},
		Actions: []Action{{Target: "$", Update: update}},
	}

	messages := make(map[string]struct{})
	for range 50 {
		spec := &parser.ParseResult{
			Document:     map[string]any{"openapi": "3.0.3"},
			SourceFormat: parser.SourceFormatYAML,
		}
		applied, err := NewApplier().ApplyParsed(spec, o)
		require.NoError(t, err)
		require.Len(t, applied.StructuredWarnings, 1)
		messages[applied.StructuredWarnings[0].Cause.Error()] = struct{}{}
	}
	require.Len(t, messages, 1)
	for message := range messages {
		assert.Contains(t, message, "-Inf")
	}
}

// Checking an update that holds nothing at fault allocates nothing.
func TestOverlayUpdateCheckAllocatesNothing(t *testing.T) {
	update := map[string]any{
		"description": "text",
		"tags":        []any{map[string]any{"name": "a"}, map[string]any{"name": "b"}},
		"x-nested":    map[string]any{"list": []any{1, 2.5, true, nil, []any{}}, "object": map[string]any{}},
	}
	// More maps side by side than the depth at which the check starts to
	// remember: only nesting counts toward it.
	wide := make([]any, 3000)
	for i := range wide {
		wide[i] = map[string]any{"name": "tag"}
	}
	update["x-wide"] = wide

	allocations := testing.AllocsPerRun(100, func() {
		if _, err := jsonForm(update); err != nil {
			panic(err)
		}
	})
	assert.Zero(t, allocations)
}

// countedValue counts how often it is written as JSON, and can be told to fail
// from one call on.
type countedValue struct {
	calls    int
	failFrom int
}

func (c *countedValue) MarshalJSON() ([]byte, error) {
	c.calls++
	if c.failFrom > 0 && c.calls >= c.failFrom {
		return nil, errors.New("written once too often")
	}
	return []byte(`"counted"`), nil
}

// failsOnce cannot be written as JSON the first time it is asked.
type failsOnce struct{ asked bool }

func (f *failsOnce) MarshalJSON() ([]byte, error) {
	if !f.asked {
		f.asked = true
		return nil, errors.New("the first writing fails")
	}
	return []byte(`"written"`), nil
}

// A typed document in an update is written as JSON once for the action, and
// what that gave is what every match receives. An action that matches nothing
// does not write it at all, and neither does a dry run.
func TestOverlayConvertsATypedUpdateOncePerAction(t *testing.T) {
	newSpec := func() *parser.ParseResult {
		return &parser.ParseResult{
			Document: map[string]any{
				"openapi": "3.0.3",
				"paths": map[string]any{
					"/a": map[string]any{},
					"/b": map[string]any{},
					"/c": map[string]any{},
				},
			},
			SourceFormat: parser.SourceFormatYAML,
		}
	}
	newOverlay := func(target string, counted *countedValue) *Overlay {
		template := &parser.OAS3Document{
			OpenAPI: "3.0.3",
			Info:    &parser.Info{Title: "template", Version: "1", Extra: map[string]any{"x-counted": counted}},
			Paths:   parser.Paths{},
		}
		return &Overlay{
			Version: "1.0.0",
			Info:    Info{Title: "o", Version: "1"},
			Actions: []Action{{Target: target, Update: map[string]any{"x-template": template}}},
		}
	}

	t.Run("three matches", func(t *testing.T) {
		// A second writing would fail, and a discarded failure would place nil.
		counted := &countedValue{failFrom: 2}
		applied, err := (&Applier{StrictTargets: true}).ApplyParsed(newSpec(), newOverlay("$.paths.*", counted))
		require.NoError(t, err)
		assert.Empty(t, applied.StructuredWarnings)
		assert.Equal(t, 1, counted.calls)

		paths := requireMember(t, applied.Document, "paths")
		placed := make([]any, 0, 3)
		for _, path := range []string{"/a", "/b", "/c"} {
			template := requireMember(t, requireMember(t, paths, path), "x-template")
			info := requireMember(t, template, "info")
			assert.Equal(t, "counted", requireMember(t, info, "x-counted"))
			placed = append(placed, template)
		}
		// Each match holds its own copy.
		placed[0].(map[string]any)["info"].(map[string]any)["title"] = "edited"
		assert.Equal(t, "template", requireMember(t, requireMember(t, placed[1], "info"), "title"))
		assert.Equal(t, "template", requireMember(t, requireMember(t, placed[2], "info"), "title"))
	})

	t.Run("previewed", func(t *testing.T) {
		counted := &countedValue{}
		preview, err := NewApplier().DryRun(newSpec(), newOverlay("$.paths.*", counted))
		require.NoError(t, err)
		assert.Equal(t, 1, preview.WouldApply)
		assert.Zero(t, counted.calls)
	})

	t.Run("no match", func(t *testing.T) {
		counted := &countedValue{}
		o := newOverlay("$.nothing", counted)
		applied, err := NewApplier().ApplyParsed(newSpec(), o)
		require.NoError(t, err)
		assert.Equal(t, 1, applied.ActionsSkipped)
		preview, err := NewApplier().DryRun(newSpec(), o)
		require.NoError(t, err)
		assert.Equal(t, 1, preview.WouldSkip)
		assert.Zero(t, counted.calls)
	})

	t.Run("at fault on the first writing only", func(t *testing.T) {
		counted := &failsOnce{}
		o := newOverlay("$.paths['/a']", nil)
		o.Actions[0].Update.(map[string]any)["x-template"].(*parser.OAS3Document).Info.Extra["x-counted"] = counted

		applied, err := NewApplier().ApplyParsed(newSpec(), o)
		require.NoError(t, err)
		require.Len(t, applied.StructuredWarnings, 1)
		assert.Equal(t, WarnActionError, applied.StructuredWarnings[0].Category)
		assert.ErrorContains(t, applied.StructuredWarnings[0].Cause, "the first writing fails")
		assert.Empty(t, requireMember(t, requireMember(t, applied.Document, "paths"), "/a"))
	})

	t.Run("each match of a list, a scalar and a replaced map holds its own copy", func(t *testing.T) {
		spec := &parser.ParseResult{
			Document: map[string]any{
				"openapi": "3.0.3",
				"lists":   map[string]any{"a": []any{}, "b": []any{}, "c": []any{}},
				"scalars": map[string]any{"a": 1, "b": 2, "c": 3},
				"maps":    map[string]any{"a": map[string]any{}, "b": map[string]any{}, "c": map[string]any{}},
			},
			SourceFormat: parser.SourceFormatYAML,
		}
		update := map[string]any{"nested": map[string]any{"name": "as written"}}
		o := &Overlay{
			Version: "1.0.0",
			Info:    Info{Title: "o", Version: "1"},
			Actions: []Action{
				{Target: "$.lists.*", Update: update},
				{Target: "$.scalars.*", Update: []any{update}},
				{Target: "$.maps.*", Update: []any{update}},
			},
		}
		applied, err := (&Applier{StrictTargets: true}).ApplyParsed(spec, o)
		require.NoError(t, err)

		lists := requireMember(t, applied.Document, "lists")
		requireMember(t, requireMember(t, lists, "a").([]any)[0], "nested").(map[string]any)["name"] = "edited"
		scalars := requireMember(t, applied.Document, "scalars")
		requireMember(t, requireMember(t, scalars, "a").([]any)[0], "nested").(map[string]any)["name"] = "edited"

		replaced := requireMember(t, applied.Document, "maps")
		requireMember(t, requireMember(t, replaced, "a").([]any)[0], "nested").(map[string]any)["name"] = "edited"

		for _, key := range []string{"b", "c"} {
			for _, placed := range []any{lists, scalars, replaced} {
				assert.Equal(t, []any{map[string]any{"nested": map[string]any{"name": "as written"}}}, requireMember(t, placed, key))
			}
		}
		assert.Equal(t, map[string]any{"nested": map[string]any{"name": "as written"}}, update)
	})

	t.Run("the update is the typed document", func(t *testing.T) {
		// A typed document that is the whole update replaces a map it is
		// placed on: it is not merged into it.
		counted := &countedValue{failFrom: 2}
		o := newOverlay("$.paths['/a']", counted)
		o.Actions[0].Update = o.Actions[0].Update.(map[string]any)["x-template"]
		spec := newSpec()
		spec.Document.(map[string]any)["paths"].(map[string]any)["/a"] = map[string]any{"get": map[string]any{}}

		applied, err := NewApplier().ApplyParsed(spec, o)
		require.NoError(t, err)
		require.Len(t, applied.Changes, 1)
		assert.Equal(t, "replace", applied.Changes[0].Operation)
		placed := requireMember(t, requireMember(t, applied.Document, "paths"), "/a")
		assert.NotContains(t, placed, "get")
		assert.Equal(t, "3.0.3", requireMember(t, placed, "openapi"))
	})
}

// A typed document becomes its JSON form wherever an update places it, and in
// a document given as a map. What the caller gave still holds the typed
// document afterwards.
func TestOverlayPlacesTheJSONFormOfATypedDocumentEverywhere(t *testing.T) {
	newTemplate := func() *parser.OAS3Document {
		return &parser.OAS3Document{
			OpenAPI: "3.0.3",
			Info:    &parser.Info{Title: "template", Version: "1"},
			Paths:   parser.Paths{},
		}
	}
	newSpec := func() *parser.ParseResult {
		return &parser.ParseResult{
			Document: map[string]any{
				"openapi": "3.0.3",
				"info":    map[string]any{"title": "t", "version": "1"},
				"tags":    []any{},
			},
			SourceFormat: parser.SourceFormatYAML,
		}
	}
	apply := func(t *testing.T, spec *parser.ParseResult, actions ...Action) any {
		t.Helper()
		o := &Overlay{Version: "1.0.0", Info: Info{Title: "o", Version: "1"}, Actions: actions}
		applied, err := (&Applier{StrictTargets: true}).ApplyParsed(spec, o)
		require.NoError(t, err)
		return applied.Document
	}
	requireJSONForm := func(t *testing.T, placed any) {
		t.Helper()
		assert.Equal(t, "template", requireMember(t, requireMember(t, placed, "info"), "title"))
	}

	t.Run("appended to a list", func(t *testing.T) {
		template := newTemplate()
		document := apply(t, newSpec(), Action{Target: "$.tags", Update: template})
		tags, ok := requireMember(t, document, "tags").([]any)
		require.True(t, ok)
		require.Len(t, tags, 1)
		requireJSONForm(t, tags[0])
	})

	t.Run("written over a scalar", func(t *testing.T) {
		document := apply(t, newSpec(), Action{Target: "$.info.title", Update: newTemplate()})
		requireJSONForm(t, requireMember(t, requireMember(t, document, "info"), "title"))
	})

	t.Run("inside a list and a map of the update", func(t *testing.T) {
		template := newTemplate()
		list := []any{"first", template}
		update := map[string]any{"x-nested": map[string]any{"list": list, "kept": "as written"}}
		document := apply(t, newSpec(), Action{Target: "$", Update: update})

		nested := requireMember(t, document, "x-nested")
		assert.Equal(t, "as written", requireMember(t, nested, "kept"))
		placed, ok := requireMember(t, nested, "list").([]any)
		require.True(t, ok)
		require.Len(t, placed, 2)
		assert.Equal(t, "first", placed[0])
		requireJSONForm(t, placed[1])

		// The overlay's own update is as the caller built it.
		assert.Same(t, template, list[1])
		assert.Equal(t, map[string]any{"x-nested": map[string]any{"list": []any{"first", template}, "kept": "as written"}}, update)
	})

	t.Run("in a document given as a map", func(t *testing.T) {
		template := newTemplate()
		spec := newSpec()
		given := spec.Document.(map[string]any)
		given["x-template"] = template

		document := apply(t, spec, Action{Target: "$['x-template'].info", Update: map[string]any{"title": "renamed"}})
		info := requireMember(t, requireMember(t, document, "x-template"), "info")
		assert.Equal(t, "renamed", requireMember(t, info, "title"))

		assert.Same(t, template, given["x-template"])
		assert.Equal(t, "template", template.Info.Title)
	})
}

// A dry run reads a typed document in an update without writing it as JSON,
// so it completes for one whose schemas hold each other, which the JSON
// encoder follows without end (#837).
func TestOverlayDryRunDoesNotWriteATypedUpdateAsJSON(t *testing.T) {
	defer debug.SetMaxStack(debug.SetMaxStack(1 << 20))

	node := &parser.Schema{Type: "object"}
	node.Properties = map[string]*parser.Schema{"next": node}
	template := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		Info:       &parser.Info{Title: "template", Version: "1"},
		Paths:      parser.Paths{},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{"Node": node}},
	}
	o := &Overlay{
		Version: "1.0.0",
		Info:    Info{Title: "o", Version: "1"},
		Actions: []Action{
			{Target: "$", Update: map[string]any{"x-template": template}},
			{Target: "$.info.title", Update: template},
			{Target: "$.nothing", Update: template},
		},
	}
	spec := &parser.ParseResult{
		Document:     map[string]any{"openapi": "3.0.3", "info": map[string]any{"title": "t", "version": "1"}},
		SourceFormat: parser.SourceFormatYAML,
	}

	preview, err := NewApplier().DryRun(spec, o)
	require.NoError(t, err)
	assert.Equal(t, 2, preview.WouldApply)
	assert.Equal(t, 1, preview.WouldSkip)
	require.Len(t, preview.StructuredWarnings, 1)
	assert.Equal(t, WarnNoMatch, preview.StructuredWarnings[0].Category)
}
