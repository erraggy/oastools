package overlay

import (
	"fmt"
	"math/rand/v2"
	"runtime/debug"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// nullUpdateSpec holds an object, a list and a primitive for a null to meet.
const nullUpdateSpec = `
openapi: 3.0.3
info: {title: Pets, version: "1"}
tags:
  - name: pets
paths:
  /pets:
    get:
      tags: [pets]
      responses:
        "200": {description: ok}
  /owners:
    get:
      responses:
        "200": {description: ok}
components:
  schemas:
    Pet: {type: object}
`

func parseNullUpdateSpec(t *testing.T) *parser.ParseResult {
	t.Helper()
	spec, err := parser.ParseWithOptions(parser.WithBytes([]byte(nullUpdateSpec)))
	require.NoError(t, err)
	return spec
}

func applyNullUpdate(t *testing.T, overlayText string) (map[string]any, *ApplyResult) {
	t.Helper()
	o, err := ParseOverlay([]byte(overlayText))
	require.NoError(t, err)
	result, err := NewApplier().ApplyParsed(parseNullUpdateSpec(t), o)
	require.NoError(t, err)
	assert.Equal(t, len(o.Actions), result.ActionsApplied, "an action that keeps a value is still applied")
	assert.Zero(t, result.ActionsSkipped)
	doc, ok := result.Document.(map[string]any)
	require.True(t, ok, "the result is %T", result.Document)
	return doc, result
}

// A null in an update that meets an object or a list leaves it as it is and is
// reported (#929). The first case is the Structured Overlay example of the
// Overlay 1.0.0 text, with the paths this document has.
func TestNullInUpdateKeepsAnObjectOrAList(t *testing.T) {
	tests := []struct {
		name     string
		overlay  string
		check    func(t *testing.T, doc map[string]any)
		warnings []string
	}{
		{
			name: "the specification's structured overlay example",
			overlay: `
overlay: 1.0.0
info:
  title: Structured Overlay
  version: 1.0.0
actions:
  - target: '$'
    update:
      info:
        x-overlay-applied: structured-overlay
      paths:
        '/pets':
          get:
            summary: 'Retrieve a list of pets'
            x-rate-limit: 100
      components:
      tags:
`,
			check: func(t *testing.T, doc map[string]any) {
				assert.Equal(t, map[string]any{"schemas": map[string]any{"Pet": map[string]any{"type": "object"}}}, doc["components"])
				assert.Equal(t, []any{map[string]any{"name": "pets"}}, doc["tags"])
				assert.Equal(t, "structured-overlay", doc["info"].(map[string]any)["x-overlay-applied"])
				get := doc["paths"].(map[string]any)["/pets"].(map[string]any)["get"].(map[string]any)
				assert.Equal(t, "Retrieve a list of pets", get["summary"])
				assert.Equal(t, 100, get["x-rate-limit"])
			},
			warnings: []string{
				`action[0] target "$": update['components'] is null where the target holds an object, so the target's value is kept`,
				`action[0] target "$": update['tags'] is null where the target holds a list, so the target's value is kept`,
			},
		},
		{
			name: "written as null and as a tilde, below other keys",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $
    update:
      paths:
        /pets:
          get:
            responses: null
            tags: ~
            summary: s
`,
			check: func(t *testing.T, doc map[string]any) {
				get := doc["paths"].(map[string]any)["/pets"].(map[string]any)["get"].(map[string]any)
				assert.Equal(t, map[string]any{"200": map[string]any{"description": "ok"}}, get["responses"])
				assert.Equal(t, []any{"pets"}, get["tags"])
				assert.Equal(t, "s", get["summary"])
			},
			warnings: []string{
				`action[0] target "$": update['paths']['/pets']['get']['responses'] is null where the target holds an object, so the target's value is kept`,
				`action[0] target "$": update['paths']['/pets']['get']['tags'] is null where the target holds a list, so the target's value is kept`,
			},
		},
		{
			name: "a JSON overlay",
			overlay: `{
  "overlay": "1.0.0",
  "info": {"title": "t", "version": "1"},
  "actions": [{"target": "$", "update": {"components": null}}]
}`,
			check: func(t *testing.T, doc map[string]any) {
				assert.Contains(t, doc["components"], "schemas")
			},
			warnings: []string{
				`action[0] target "$": update['components'] is null where the target holds an object, so the target's value is kept`,
			},
		},
		{
			name: "several matches are reported once for each key and kind",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.info
    update: {description: d}
  - target: $.paths.*
    update: {get: }
`,
			check: func(t *testing.T, doc map[string]any) {
				paths := doc["paths"].(map[string]any)
				assert.Contains(t, paths["/pets"].(map[string]any)["get"], "responses")
				assert.Contains(t, paths["/owners"].(map[string]any)["get"], "responses")
			},
			warnings: []string{
				`action[1] target "$.paths.*": update['get'] is null where the target holds an object, so the target's value is kept`,
			},
		},
		{
			name: "a key holding a quote and a backslash",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.info
    update: {"x-it's\\": {a: 1}}
  - target: $.info
    update: {"x-it's\\": }
`,
			check: func(t *testing.T, doc map[string]any) {
				assert.Equal(t, map[string]any{"a": 1}, doc["info"].(map[string]any)[`x-it's\`])
			},
			warnings: []string{
				`action[1] target "$.info": update['x-it\'s\\'] is null where the target holds an object, so the target's value is kept`,
			},
		},
		{
			name: "a key holding control characters",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.info
    update: {"x-a\tb\nc\u001f\b\f\r": [1]}
  - target: $.info
    update: {"x-a\tb\nc\u001f\b\f\r": }
`,
			check: func(t *testing.T, doc map[string]any) {
				assert.Equal(t, []any{1}, doc["info"].(map[string]any)["x-a\tb\nc\x1f\b\f\r"])
			},
			warnings: []string{
				`action[1] target "$.info": update['x-a\tb\nc\u001f\b\f\r'] is null where the target holds a list, so the target's value is kept`,
			},
		},
		{
			name: "a null that meets a primitive replaces it",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.info
    update: {title: }
`,
			check: func(t *testing.T, doc map[string]any) {
				info := doc["info"].(map[string]any)
				assert.Contains(t, info, "title")
				assert.Nil(t, info["title"])
			},
		},
		{
			name: "a null for a key the target lacks is added",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $.info
    update: {x-none: , x-deep: {x-none: }}
`,
			check: func(t *testing.T, doc map[string]any) {
				info := doc["info"].(map[string]any)
				assert.Contains(t, info, "x-none")
				assert.Nil(t, info["x-none"])
				assert.Equal(t, map[string]any{"x-none": nil}, info["x-deep"])
			},
		},
		{
			name: "an empty object and an empty list are not null",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $
    update: {tags: {}, components: []}
`,
			check: func(t *testing.T, doc map[string]any) {
				assert.Equal(t, map[string]any{}, doc["tags"])
				assert.Equal(t, []any{}, doc["components"])
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, result := applyNullUpdate(t, tt.overlay)
			tt.check(t, doc)
			if tt.warnings == nil {
				assert.Empty(t, result.Warnings)
				assert.Empty(t, result.StructuredWarnings)
			} else {
				assert.Equal(t, tt.warnings, result.Warnings)
				assert.Equal(t, tt.warnings, result.StructuredWarnings.Strings())
			}
			for _, w := range result.StructuredWarnings {
				assert.Equal(t, WarnNullKeepsTarget, w.Category)
				assert.NoError(t, w.Cause)
			}
		})
	}
}

// The warnings come in the order of the keys, whatever order the update's map
// is ranged in.
func TestNullInUpdateIsReportedInKeyOrder(t *testing.T) {
	const overlayText = `
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $
    update:
      tags:
      paths: {/pets: {get: {tags: , responses: }}, /owners: {get: }}
      info:
      components: {schemas: {Pet: }}
`
	want := []string{
		`action[0] target "$": update['components']['schemas']['Pet'] is null where the target holds an object, so the target's value is kept`,
		`action[0] target "$": update['info'] is null where the target holds an object, so the target's value is kept`,
		`action[0] target "$": update['paths']['/owners']['get'] is null where the target holds an object, so the target's value is kept`,
		`action[0] target "$": update['paths']['/pets']['get']['responses'] is null where the target holds an object, so the target's value is kept`,
		`action[0] target "$": update['paths']['/pets']['get']['tags'] is null where the target holds a list, so the target's value is kept`,
		`action[0] target "$": update['tags'] is null where the target holds a list, so the target's value is kept`,
	}
	for range 50 {
		_, result := applyNullUpdate(t, overlayText)
		require.Equal(t, want, result.Warnings)
	}
}

// One key can meet an object in one match and a list in another.
func TestNullInUpdateNamesEachKindItMeets(t *testing.T) {
	spec := parser.ParseResult{Document: map[string]any{
		"a": map[string]any{"k": map[string]any{"x": 1}},
		"b": map[string]any{"k": []any{1}},
		"c": map[string]any{"k": "text"},
	}}
	o := &Overlay{
		Version: "1.0.0",
		Info:    Info{Title: "t", Version: "1"},
		Actions: []Action{{Target: "$.*", Update: map[string]any{"k": nil}}},
	}
	want := []string{
		`action[0] target "$.*": update['k'] is null where the target holds a list, so the target's value is kept`,
		`action[0] target "$.*": update['k'] is null where the target holds an object, so the target's value is kept`,
	}
	for range 50 {
		result, err := NewApplier().ApplyParsed(&spec, o)
		require.NoError(t, err)
		require.Equal(t, want, result.Warnings)
		assert.Equal(t, map[string]any{
			"a": map[string]any{"k": map[string]any{"x": 1}},
			"b": map[string]any{"k": []any{1}},
			"c": map[string]any{"k": nil},
		}, result.Document)
	}
}

// A nil map and a nil list in an update built in Go are written as null, so
// they are read as one.
func TestNilMapOrListInUpdateIsANull(t *testing.T) {
	spec := parser.ParseResult{Document: map[string]any{
		"object": map[string]any{"x": 1},
		"list":   []any{1},
	}}
	tests := []struct {
		name   string
		update map[string]any
	}{
		{"a nil map", map[string]any{"object": map[string]any(nil), "list": map[string]any(nil)}},
		{"a nil list", map[string]any{"object": []any(nil), "list": []any(nil)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := &Overlay{
				Version: "1.0.0",
				Info:    Info{Title: "t", Version: "1"},
				Actions: []Action{{Target: "$", Update: tt.update}},
			}
			result, err := NewApplier().ApplyParsed(&spec, o)
			require.NoError(t, err)
			assert.Equal(t, map[string]any{"object": map[string]any{"x": 1}, "list": []any{1}}, result.Document)
			assert.Equal(t, []string{
				`action[0] target "$": update['list'] is null where the target holds a list, so the target's value is kept`,
				`action[0] target "$": update['object'] is null where the target holds an object, so the target's value is kept`,
			}, result.Warnings)
		})
	}
}

// A dry run reports the nulls an apply would.
func TestDryRunReportsNullInUpdate(t *testing.T) {
	o, err := ParseOverlay([]byte(`
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $
    update:
      info: {x-new: 1}
      paths: {/pets: {get: {responses: }}}
      components:
      tags:
`))
	require.NoError(t, err)
	result, err := NewApplier().DryRun(parseNullUpdateSpec(t), o)
	require.NoError(t, err)
	want := []string{
		`action[0] target "$": update['components'] is null where the target holds an object, so the target's value is kept`,
		`action[0] target "$": update['paths']['/pets']['get']['responses'] is null where the target holds an object, so the target's value is kept`,
		`action[0] target "$": update['tags'] is null where the target holds a list, so the target's value is kept`,
	}
	assert.Equal(t, want, result.Warnings)
	assert.Equal(t, want, result.StructuredWarnings.Strings())
	assert.Equal(t, 1, result.WouldApply)
	assert.Zero(t, result.WouldSkip)
}

// Strict targets make a failed or unmatched action an error; a kept value is
// neither, so it stays a warning.
func TestNullInUpdateIsAWarningUnderStrictTargets(t *testing.T) {
	o, err := ParseOverlay([]byte(`
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $
    update: {components: }
`))
	require.NoError(t, err)
	result, err := (&Applier{StrictTargets: true}).ApplyParsed(parseNullUpdateSpec(t), o)
	require.NoError(t, err)
	assert.Len(t, result.Warnings, 1)
	assert.Contains(t, result.Document.(map[string]any)["components"], "schemas")
}

// A document built in Go can hold a nil map, which is written as null. An
// object in an update replaces it, as it replaces any other null.
func TestObjectInUpdateReplacesANilMapInTheTarget(t *testing.T) {
	spec := parser.ParseResult{Document: map[string]any{
		"a": map[string]any(nil),
		"b": map[string]any{"c": map[string]any(nil)},
	}}
	update := map[string]any{
		"a": map[string]any{"x": 1},
		"b": map[string]any{"c": map[string]any{"y": 2}},
	}
	o := &Overlay{
		Version: "1.0.0",
		Info:    Info{Title: "t", Version: "1"},
		Actions: []Action{{Target: "$", Update: update}},
	}
	result, err := NewApplier().ApplyParsed(&spec, o)
	require.NoError(t, err)
	assert.Equal(t, update, result.Document)
	assert.Empty(t, result.Warnings)
	assert.Nil(t, spec.Document.(map[string]any)["a"], "the caller's document is not changed")

	dry, err := NewApplier().DryRun(&spec, o)
	require.NoError(t, err)
	assert.Empty(t, dry.Warnings)
	assert.Equal(t, 1, dry.WouldApply)
}

// One match can hold another, and an apply merges into the inner one first, so
// the outer merge meets what the same action wrote. A dry run of the action
// reports what the apply reports.
func TestDryRunAndApplyAgreeWhenOneMatchHoldsAnother(t *testing.T) {
	tests := []struct {
		name   string
		doc    map[string]any
		update map[string]any
		want   []string
		after  map[string]any
	}{
		{
			name:   "the inner merge writes the object the null then meets",
			doc:    map[string]any{"p": map[string]any{"a": map[string]any{}}},
			update: map[string]any{"a": map[string]any{"b": nil}, "b": map[string]any{"x": 1}},
			want: []string{
				`action[0] target "$..*": update['a']['b'] is null where the target holds an object, so the target's value is kept`,
			},
			after: map[string]any{"p": map[string]any{
				"a": map[string]any{"a": map[string]any{"b": nil}, "b": map[string]any{"x": 1}},
				"b": map[string]any{"x": 1},
			}},
		},
		{
			name:   "the inner merge replaces the object before the null meets it",
			doc:    map[string]any{"p": map[string]any{"a": map[string]any{"b": map[string]any{"y": 1}}}},
			update: map[string]any{"a": map[string]any{"b": nil}, "b": 5},
			after: map[string]any{"p": map[string]any{
				"a": map[string]any{"a": map[string]any{"b": nil}, "b": nil},
				"b": 5,
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := parser.ParseResult{Document: tt.doc}
			o := &Overlay{
				Version: "1.0.0",
				Info:    Info{Title: "t", Version: "1"},
				Actions: []Action{{Target: "$..*", Update: tt.update}},
			}
			before := deepCopyValue(tt.doc)
			for range 50 {
				dry, err := NewApplier().DryRun(&spec, o)
				require.NoError(t, err)
				applied, err := NewApplier().ApplyParsed(&spec, o)
				require.NoError(t, err)
				if tt.want == nil {
					require.Empty(t, applied.Warnings)
					require.Empty(t, dry.Warnings)
				} else {
					require.Equal(t, tt.want, applied.Warnings)
					require.Equal(t, tt.want, dry.Warnings)
				}
				require.Equal(t, tt.after, applied.Document)
				require.Equal(t, before, tt.doc, "the caller's document is not changed")
			}
		})
	}
}

// A target can select a nil map in a document built in Go. The update replaces
// it, as it replaces any other null.
func TestUpdateReplacesANilMapItsTargetSelects(t *testing.T) {
	spec := parser.ParseResult{Document: map[string]any{"c": map[string]any(nil)}}
	o := &Overlay{
		Version: "1.0.0",
		Info:    Info{Title: "t", Version: "1"},
		Actions: []Action{{Target: "$.c", Update: map[string]any{"x": 1, "y": nil}}},
	}
	result, err := NewApplier().ApplyParsed(&spec, o)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"c": map[string]any{"x": 1, "y": nil}}, result.Document)
	assert.Empty(t, result.Warnings)
	require.Len(t, result.Changes, 1)
	assert.Equal(t, "replace", result.Changes[0].Operation)

	dry, err := NewApplier().DryRun(&spec, o)
	require.NoError(t, err)
	assert.Empty(t, dry.Warnings)
	require.Len(t, dry.Changes, 1)
	assert.Equal(t, "replace", dry.Changes[0].Operation)
}

// A dry run previews each action against the document as it is, so finding
// what one action would keep leaves nothing behind for the next to match,
// with a recursive descent in the target and without one.
func TestDryRunOfANullInUpdateLeavesTheDocumentForTheNextAction(t *testing.T) {
	tests := []struct {
		name    string
		overlay string
		want    []string
	}{
		{
			name: "no recursive descent",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $
    update: {x-added: {a: 1}, components: }
  - target: $.x-added
    update: {b: 2}
`,
			want: []string{
				`action[0] target "$": update['components'] is null where the target holds an object, so the target's value is kept`,
				`action[1] target "$.x-added": target would match no nodes`,
			},
		},
		{
			name: "a recursive descent",
			overlay: `
overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: $..get
    update: {x-added: {a: 1}, responses: }
  - target: $.paths['/pets'].get.x-added
    update: {b: 2}
`,
			want: []string{
				`action[0] target "$..get": update['responses'] is null where the target holds an object, so the target's value is kept`,
				`action[1] target "$.paths['/pets'].get.x-added": target would match no nodes`,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o, err := ParseOverlay([]byte(tt.overlay))
			require.NoError(t, err)
			result, err := NewApplier().DryRun(parseNullUpdateSpec(t), o)
			require.NoError(t, err)
			assert.Equal(t, tt.want, result.Warnings)
			assert.Equal(t, 1, result.WouldApply)
			assert.Equal(t, 1, result.WouldSkip)
		})
	}
}

// A nil map or a nil list in the target is a null, not an object or a list, so
// a null in the update replaces it like any other value and nothing is reported.
func TestNullInUpdateMeetingANilMapOrListIsNotReported(t *testing.T) {
	spec := parser.ParseResult{Document: map[string]any{
		"object": map[string]any(nil),
		"list":   []any(nil),
	}}
	o := &Overlay{
		Version: "1.0.0",
		Info:    Info{Title: "t", Version: "1"},
		Actions: []Action{{Target: "$", Update: map[string]any{"object": nil, "list": nil}}},
	}
	result, err := NewApplier().ApplyParsed(&spec, o)
	require.NoError(t, err)
	assert.Empty(t, result.Warnings)
	assert.Equal(t, map[string]any{"object": nil, "list": nil}, result.Document)
}

// A read-only merge reports what a merge would keep and changes nothing, at
// any depth.
func TestReadOnlyMergeChangesNothing(t *testing.T) {
	newTarget := func() map[string]any {
		return map[string]any{
			"kept":   map[string]any{"x": 1},
			"scalar": "old",
			"nested": map[string]any{"list": []any{1}, "scalar": "old"},
		}
	}
	source := map[string]any{
		"kept":   nil,
		"scalar": "new",
		"added":  map[string]any{"y": 2},
		"nested": map[string]any{"list": nil, "scalar": "new", "added": 3},
	}
	target := newTarget()
	m := merger{reports: true, readOnly: true}
	m.merge(target, source)
	assert.Equal(t, newTarget(), target)
	assert.Equal(t, []string{
		`action[0] target "$": update['kept'] is null where the target holds an object, so the target's value is kept`,
		`action[0] target "$": update['nested']['list'] is null where the target holds a list, so the target's value is kept`,
	}, ApplyWarnings(m.warnings(0, "$")).Strings())
}

// nullCostDocument is a document with n path items, for the cost tests.
func nullCostDocument(n int) *parser.ParseResult {
	paths := make(map[string]any, n)
	for i := range n {
		paths[fmt.Sprintf("/p%d", i)] = map[string]any{
			"get": map[string]any{"responses": map[string]any{"200": map[string]any{"description": "ok"}}},
		}
	}
	return &parser.ParseResult{Document: map[string]any{
		"openapi": "3.0.3",
		"info":    map[string]any{"title": "t", "version": "1", "contact": map[string]any{"name": "n"}},
		"paths":   paths,
	}}
}

// nullCostOverlay holds n actions on target, each with the same update.
func nullCostOverlay(n int, target string, update map[string]any) *Overlay {
	o := &Overlay{Version: "1.0.0", Info: Info{Title: "t", Version: "1"}}
	for range n {
		o.Actions = append(o.Actions, Action{Target: target, Update: update})
	}
	return o
}

// A dry run of an action whose target has no recursive descent does not copy
// the document to find the nulls it would keep: 50 more such actions cost far
// less than one copy of the document's 500 path items.
func TestDryRunOfANullInUpdateDoesNotCopyTheDocument(t *testing.T) {
	spec := nullCostDocument(500)
	update := map[string]any{"contact": nil, "title": nil}
	for _, target := range []string{"$.info", "$.*"} {
		t.Run(target, func(t *testing.T) {
			dryRun := func(actions int) float64 {
				o := nullCostOverlay(actions, target, update)
				return testing.AllocsPerRun(5, func() {
					result, err := NewApplier().DryRun(spec, o)
					if err != nil || len(result.Warnings) != actions {
						panic(fmt.Sprintf("dry run: %v, %d warnings", err, len(result.Warnings)))
					}
				})
			}
			one, many := dryRun(1), dryRun(51)
			assert.Less(t, many-one, 50*60.0, "50 more actions: %v allocations against %v", many, one)
		})
	}
	t.Run("a recursive descent and no null", func(t *testing.T) {
		dryRun := func(actions int) float64 {
			// A null in a list, or in an object a list holds, is none a merge
			// can meet.
			o := nullCostOverlay(actions, "$..info", map[string]any{
				"contact": map[string]any{"name": "m"},
				"x-list":  []any{nil, map[string]any{"contact": nil}},
			})
			return testing.AllocsPerRun(5, func() {
				if _, err := NewApplier().DryRun(spec, o); err != nil {
					panic(err)
				}
			})
		}
		one, many := dryRun(1), dryRun(51)
		assert.Less(t, many-one, 50*60.0, "50 more actions: %v allocations against %v", many, one)
	})
}

// A null kept in every one of an action's matches is spelled once: the cost of
// reporting it does not grow with the matches.
func TestNullKeptInManyMatchesIsSpelledOnce(t *testing.T) {
	apply := func(update map[string]any) float64 {
		spec := nullCostDocument(500)
		o := nullCostOverlay(1, "$.paths.*", update)
		return testing.AllocsPerRun(5, func() {
			if _, err := NewApplier().ApplyParsed(spec, o); err != nil {
				panic(err)
			}
		})
	}
	without := apply(map[string]any{"x-absent": map[string]any{"a": 1}})
	with := apply(map[string]any{"x-absent": map[string]any{"a": 1}, "get": nil})
	assert.Less(t, with-without, 100.0, "a null kept in 500 matches: %v allocations against %v", with, without)
}

// randomNullValue builds a small value of nested objects, lists, primitives
// and nulls, over a few keys so that an update often meets what a document
// holds.
func randomNullValue(r *rand.Rand, depth int) any {
	keys := []string{"a", "b", "c"}
	switch n := r.IntN(8); {
	case depth > 0 && n < 3:
		m := map[string]any{}
		for range r.IntN(4) {
			m[keys[r.IntN(len(keys))]] = randomNullValue(r, depth-1)
		}
		return m
	case depth > 0 && n == 3:
		l := []any{}
		for range r.IntN(3) {
			l = append(l, randomNullValue(r, depth-1))
		}
		return l
	case n < 6:
		return nil
	default:
		return r.IntN(3)
	}
}

// For one action, a dry run reports the warnings an apply reports, whatever
// the target selects: one node, several side by side, nodes inside nodes, or
// (under a recursive descent) a node the action itself added.
func TestDryRunAndApplyReportTheSameKeptNulls(t *testing.T) {
	targets := []string{"$", "$.a", "$.a.b", "$.*", "$.*.*", "$.a[0]", "$.a[*]", "$..a", "$..b", "$..*", "$.a..b", "$..a.b", "$..a[*]"}
	r := rand.New(rand.NewPCG(929, 1))
	kept := 0
	for i := range 20000 {
		doc := map[string]any{}
		for _, key := range []string{"a", "b", "c"} {
			if r.IntN(4) > 0 {
				doc[key] = randomNullValue(r, 4)
			}
		}
		update := map[string]any{}
		for _, key := range []string{"a", "b", "c"} {
			if r.IntN(3) > 0 {
				update[key] = randomNullValue(r, 3)
			}
		}
		target := targets[r.IntN(len(targets))]
		o := &Overlay{
			Version: "1.0.0",
			Info:    Info{Title: "t", Version: "1"},
			Actions: []Action{{Target: target, Update: update}},
		}
		spec := parser.ParseResult{Document: doc}
		dry, err := NewApplier().DryRun(&spec, o)
		require.NoError(t, err)
		applied, err := NewApplier().ApplyParsed(&spec, o)
		require.NoError(t, err)
		dryKept := dry.StructuredWarnings.ByCategory(WarnNullKeepsTarget).Strings()
		applyKept := applied.StructuredWarnings.ByCategory(WarnNullKeepsTarget).Strings()
		require.Equal(t, applyKept, dryKept, "case %d: target %s, document %v, update %v", i, target, doc, update)
		kept += len(applyKept)
	}
	assert.Greater(t, kept, 1000, "the cases reach kept nulls")
}

// An update built in Go can hold itself, through an object or through a list.
// Applying one to a copy would follow it without end, so under a target with a
// recursive descent the dry run previews no kept null for it. A read-only
// merge goes no deeper than the target does, so elsewhere it is previewed.
func TestDryRunReturnsForAnUpdateThatHoldsItself(t *testing.T) {
	defer debug.SetMaxStack(debug.SetMaxStack(16 << 20))
	once := map[string]any{"schemas": nil}
	once["x-self"] = once
	twice := map[string]any{"schemas": nil}
	twice["x-self"], twice["x-again"] = twice, twice
	deep := map[string]any{"schemas": map[string]any{"Pet": nil}}
	deep["schemas"].(map[string]any)["x-outer"] = deep
	throughList := map[string]any{"schemas": nil}
	throughList["x-list"] = []any{"a", throughList}
	list := []any{nil}
	list[0] = list
	listInItself := map[string]any{"schemas": nil, "x-list": list}
	late := map[string]any{"schemas": nil}
	bottom := late
	for range 2 * updateScanBudget {
		next := map[string]any{}
		bottom["x-next"] = next
		bottom = next
	}
	bottom["x-next"] = bottom
	top := `action[0] target "$.components": update['schemas'] is null where the target holds an object, so the target's value is kept`
	inner := `action[0] target "$.components": update['schemas']['Pet'] is null where the target holds an object, so the target's value is kept`
	updates := []struct {
		name   string
		update map[string]any
		want   string
	}{
		{"once", once, top},
		{"twice", twice, top},
		{"through a member", deep, inner},
		{"through a list", throughList, top},
		{"a list in itself", listInItself, top},
		{"far below the top", late, top},
	}
	for _, u := range updates {
		t.Run(u.name+" at $.components", func(t *testing.T) {
			o := &Overlay{
				Version: "1.0.0",
				Info:    Info{Title: "t", Version: "1"},
				Actions: []Action{{Target: "$.components", Update: u.update}},
			}
			result, err := NewApplier().DryRun(parseNullUpdateSpec(t), o)
			require.NoError(t, err)
			assert.Equal(t, []string{u.want}, result.Warnings)
			assert.Equal(t, 1, result.WouldApply)
		})
		for _, target := range []string{"$..components", "$..*"} {
			t.Run(u.name+" at "+target, func(t *testing.T) {
				o := &Overlay{
					Version: "1.0.0",
					Info:    Info{Title: "t", Version: "1"},
					Actions: []Action{{Target: target, Update: u.update}},
				}
				result, err := NewApplier().DryRun(parseNullUpdateSpec(t), o)
				require.NoError(t, err)
				assert.Empty(t, result.Warnings)
				assert.Equal(t, 1, result.WouldApply)
			})
		}
	}
}

// Sharing is not holding itself: an update far larger than the scan's budget
// that reaches one object by many keys, or a null only through an object it
// also holds in a list, is previewed under a recursive descent as it is
// applied, whatever order its keys are ranged in.
func TestDryRunPreviewsALargeUpdateThatSharesObjects(t *testing.T) {
	want := []string{
		`action[0] target "$..components": update['schemas'] is null where the target holds an object, so the target's value is kept`,
	}
	manyKeys := func() map[string]any {
		shared := map[string]any{"x-n": 1}
		update := map[string]any{"schemas": nil}
		for i := range 2 * updateScanBudget {
			update[fmt.Sprintf("x-%d", i)] = shared
		}
		return update
	}
	sharedAfterBudget := func() map[string]any {
		shared := map[string]any{"x-n": 1}
		update := map[string]any{"schemas": nil, "x-a": shared, "x-b": shared}
		for i := range 2 * updateScanBudget {
			update[fmt.Sprintf("x-%d", i)] = map[string]any{}
		}
		return update
	}
	doubling := func() map[string]any {
		level := map[string]any{"x-n": 1}
		for range 14 {
			level = map[string]any{"x-l": level, "x-r": level}
		}
		return map[string]any{"schemas": nil, "x-tree": level}
	}
	listFirst := func() map[string]any {
		holder := map[string]any{"Pet": nil}
		update := map[string]any{"schemas": holder}
		for i := range 2 * updateScanBudget {
			update[fmt.Sprintf("x-%d", i)] = []any{holder}
		}
		return update
	}
	// Two lists that begin at one address are two lists: the longer holds
	// the shorter and neither holds itself.
	listPrefix := func() map[string]any {
		list := []any{"a", nil}
		list[1] = list[:1]
		update := map[string]any{"schemas": nil, "x-list": list}
		for i := range 2 * updateScanBudget {
			update[fmt.Sprintf("x-%d", i)] = map[string]any{}
		}
		return update
	}
	cases := []struct {
		name  string
		build func() map[string]any
		want  []string
	}{
		{"a list that holds its own beginning", listPrefix, want},
		{"one object under many keys", manyKeys, want},
		{"one object under two keys among many", sharedAfterBudget, want},
		{"a doubling tree", doubling, want},
		{"an object in many lists and under one key", listFirst, []string{
			`action[0] target "$..components": update['schemas']['Pet'] is null where the target holds an object, so the target's value is kept`,
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := &Overlay{
				Version: "1.0.0",
				Info:    Info{Title: "t", Version: "1"},
				Actions: []Action{{Target: "$..components", Update: tc.build()}},
			}
			applied, err := NewApplier().ApplyParsed(parseNullUpdateSpec(t), o)
			require.NoError(t, err)
			for range 30 {
				dry, err := NewApplier().DryRun(parseNullUpdateSpec(t), o)
				require.NoError(t, err)
				require.Equal(t, applied.Warnings, dry.Warnings)
			}
			assert.Equal(t, tc.want, applied.Warnings)
		})
	}
}

// An update that reaches one object by two keys without holding itself is
// previewed like any other.
func TestDryRunPreviewsAnUpdateThatSharesAnObject(t *testing.T) {
	shared := map[string]any{"schemas": nil}
	o := &Overlay{
		Version: "1.0.0",
		Info:    Info{Title: "t", Version: "1"},
		Actions: []Action{{Target: "$", Update: map[string]any{"components": shared, "x-copy": shared}}},
	}
	want := []string{
		`action[0] target "$": update['components']['schemas'] is null where the target holds an object, so the target's value is kept`,
	}
	dry, err := NewApplier().DryRun(parseNullUpdateSpec(t), o)
	require.NoError(t, err)
	assert.Equal(t, want, dry.Warnings)
	applied, err := NewApplier().ApplyParsed(parseNullUpdateSpec(t), o)
	require.NoError(t, err)
	assert.Equal(t, want, applied.Warnings)
}

// An update of the size a file holds is scanned without remembering anything.
func TestScanOfAnUpdateAllocatesNothing(t *testing.T) {
	update := map[string]any{
		"components": nil,
		"info":       map[string]any{"contact": map[string]any{"name": "m"}},
		"tags":       []any{map[string]any{"name": "pets"}, []any{"a"}},
	}
	for i := range 100 {
		update[fmt.Sprintf("x-%d", i)] = map[string]any{"a": []any{i}}
	}
	allocations := testing.AllocsPerRun(100, func() {
		var scan updateScan
		scan.object(update, true)
		if !scan.null || scan.holdsItself || !scan.copies(update) {
			panic("the scan misread the update")
		}
	})
	assert.Zero(t, allocations)
}

// An update can hold itself through a typed document as well, and a copy of
// one writes the document as JSON. A dry run under a recursive descent does
// neither, so it returns.
func TestDryRunReturnsForAnUpdateThatHoldsItselfThroughADocument(t *testing.T) {
	defer debug.SetMaxStack(debug.SetMaxStack(16 << 20))
	update := map[string]any{"schemas": nil}
	update["x-document"] = &parser.OAS3Document{OpenAPI: "3.0.3", Extra: map[string]any{"x-update": update}}
	older := map[string]any{"schemas": nil}
	older["x-document"] = []any{&parser.OAS2Document{Swagger: "2.0", Extra: map[string]any{"x-update": older}}}
	for name, u := range map[string]map[string]any{"OAS 3": update, "OAS 2.0 in a list": older} {
		for _, target := range []string{"$..components", "$..*"} {
			t.Run(name+" at "+target, func(t *testing.T) {
				o := &Overlay{
					Version: "1.0.0",
					Info:    Info{Title: "t", Version: "1"},
					Actions: []Action{{Target: target, Update: u}},
				}
				result, err := NewApplier().DryRun(parseNullUpdateSpec(t), o)
				require.NoError(t, err)
				assert.Equal(t, 1, result.WouldApply)
			})
		}
		t.Run(name+" at $.components", func(t *testing.T) {
			o := &Overlay{
				Version: "1.0.0",
				Info:    Info{Title: "t", Version: "1"},
				Actions: []Action{{Target: "$.components", Update: u}},
			}
			result, err := NewApplier().DryRun(parseNullUpdateSpec(t), o)
			require.NoError(t, err)
			assert.Equal(t, []string{
				`action[0] target "$.components": update['schemas'] is null where the target holds an object, so the target's value is kept`,
			}, result.Warnings)
		})
	}
}

// A scan reads an update that shares objects once, however many ways lead to
// each: this one has 2^40 of them.
func TestDryRunOfAnUpdateThatSharesObjectsReadsEachOnce(t *testing.T) {
	level := map[string]any{"x-n": 1}
	for range 40 {
		level = map[string]any{"x-l": level, "x-r": level}
	}
	wide := map[string]any{}
	for i := range 2 * updateScanBudget {
		wide[fmt.Sprintf("x-%d", i)] = i
	}
	many := make([]any, 2*updateScanBudget)
	for i := range many {
		many[i] = wide
	}
	o := &Overlay{
		Version: "1.0.0",
		Info:    Info{Title: "t", Version: "1"},
		Actions: []Action{{Target: "$.components", Update: map[string]any{"schemas": nil, "x-tree": level, "x-wide": many}}},
	}
	var scan updateScan
	scan.object(o.Actions[0].Update.(map[string]any), true)
	// The count takes in the members read: the wide object's and the list's
	// once each, and no more.
	assert.Greater(t, scan.visits, 4*updateScanBudget)
	assert.Less(t, scan.visits, 6*updateScanBudget)
	result, err := NewApplier().DryRun(parseNullUpdateSpec(t), o)
	require.NoError(t, err)
	assert.Equal(t, []string{
		`action[0] target "$.components": update['schemas'] is null where the target holds an object, so the target's value is kept`,
	}, result.Warnings)

	// Under a recursive descent a preview would copy the update, and a copy
	// holds each object once for each way to it, so the dry run makes none.
	o.Actions[0].Target = "$..components"
	result, err = NewApplier().DryRun(parseNullUpdateSpec(t), o)
	require.NoError(t, err)
	assert.Equal(t, 1, result.WouldApply)

	// Lists share like objects do.
	var lists any = "leaf"
	for range 40 {
		lists = []any{lists, lists}
	}
	o.Actions[0].Update = map[string]any{"schemas": nil, "x-lists": lists}
	result, err = NewApplier().DryRun(parseNullUpdateSpec(t), o)
	require.NoError(t, err)
	assert.Equal(t, 1, result.WouldApply)
}

// An update that shares nothing is copied for the preview whatever its size:
// its copy is no larger than it is.
func TestDryRunPreviewsALargeUpdateThatSharesNothing(t *testing.T) {
	update := map[string]any{"schemas": nil}
	for i := range 1 << 10 {
		member := make(map[string]any, 1<<10)
		for j := range 1 << 10 {
			member[fmt.Sprintf("x-%d", j)] = j
		}
		update[fmt.Sprintf("x-%d", i)] = member
	}
	o := &Overlay{
		Version: "1.0.0",
		Info:    Info{Title: "t", Version: "1"},
		Actions: []Action{{Target: "$..components", Update: update}},
	}
	result, err := NewApplier().DryRun(parseNullUpdateSpec(t), o)
	require.NoError(t, err)
	assert.Equal(t, []string{
		`action[0] target "$..components": update['schemas'] is null where the target holds an object, so the target's value is kept`,
	}, result.Warnings)
}

// Whether an update is copied for the preview does not depend on which of its
// members the scan reads last: here the count passes the budget only at the
// wide object, which may or may not be the last.
func TestDryRunOfAWideUpdateThatSharesIsTheSameEveryRun(t *testing.T) {
	wide := make(map[string]any, maxPreviewCopy)
	for i := range maxPreviewCopy {
		wide[strconv.Itoa(i)] = i
	}
	shared := map[string]any{"x-n": 1}
	o := &Overlay{
		Version: "1.0.0",
		Info:    Info{Title: "t", Version: "1"},
		Actions: []Action{{Target: "$..components", Update: map[string]any{
			"schemas": nil, "x-a": shared, "x-b": shared, "x-wide": wide,
		}}},
	}
	first, err := NewApplier().DryRun(parseNullUpdateSpec(t), o)
	require.NoError(t, err)
	for range 20 {
		again, err := NewApplier().DryRun(parseNullUpdateSpec(t), o)
		require.NoError(t, err)
		require.Equal(t, first.Warnings, again.Warnings)
	}
}
