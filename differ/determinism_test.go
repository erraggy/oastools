package differ

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

const determinismSource = `
openapi: 3.0.3
info: {title: T, version: "1"}
tags: [{name: a}, {name: b}, {name: c}]
paths:
  /x:
    get:
      responses: {"200": {description: OK}}
  /y:
    get:
      responses: {"200": {description: OK}}
`

const determinismTarget = `
openapi: 3.0.3
info: {title: T, version: "1"}
tags: [{name: z}, {name: y}, {name: w}]
paths:
  /x:
    get:
      parameters:
        - {name: p1, in: query, required: true, schema: {type: string}}
        - {name: p2, in: query, required: true, schema: {type: string}}
        - {name: p3, in: query, schema: {type: string}}
      responses: {"200": {description: OK}}
  /y:
    get:
      parameters:
        - {name: q1, in: query, schema: {type: string}}
        - {name: q2, in: header, schema: {type: string}}
      responses: {"200": {description: OK}}
  /z:
    get:
      responses: {"200": {description: OK}}
`

func changePaths(r *DiffResult) []string {
	paths := make([]string, len(r.Changes))
	for i, c := range r.Changes {
		paths[i] = c.Path + " " + string(c.Type)
	}
	return paths
}

// Changes are found by ranging maps, so the order they are found in changes from
// run to run. The result is sorted once, so the same pair of documents always
// reports the same changes in the same order.
func TestDiffChangesAreInTheSameOrderEveryRun(t *testing.T) {
	s, err := parser.New().ParseBytes([]byte(determinismSource))
	require.NoError(t, err)
	tg, err := parser.New().ParseBytes([]byte(determinismTarget))
	require.NoError(t, err)

	d := New()
	d.Mode = ModeBreaking
	d.IncludeInfo = true
	first, err := d.DiffParsed(*s, *tg)
	require.NoError(t, err)
	require.Greater(t, len(first.Changes), 8)
	want := changePaths(first)

	for range 60 {
		again, err := d.DiffParsed(*s, *tg)
		require.NoError(t, err)
		require.Equal(t, want, changePaths(again))
	}
}

// A required parameter or request body that did not exist before breaks every
// client that does not send it, so the breaking mode reports it as an error. An
// optional one, and a requirement that is relaxed, break nothing.
func TestDiffAddedRequiredIsBreaking(t *testing.T) {
	d := New()
	d.Mode = ModeBreaking
	d.at = position{fixed: sent}

	severityOf := func(source, target []*parser.Parameter) Severity {
		result := &DiffResult{}
		d.diffParametersUnified(source, target, docpath.RouteOf("p"), result)
		require.Len(t, result.Changes, 1)
		return result.Changes[0].Severity
	}
	assert.Equal(t, SeverityError, severityOf(nil, []*parser.Parameter{{Name: "id", In: "query", Required: true}}))
	assert.Equal(t, SeverityInfo, severityOf(nil, []*parser.Parameter{{Name: "id", In: "query"}}))

	both := func(sourceRequired, targetRequired bool) Severity {
		result := &DiffResult{}
		d.diffParameterUnified(&parser.Parameter{Name: "id", In: "query", Required: sourceRequired},
			&parser.Parameter{Name: "id", In: "query", Required: targetRequired}, docpath.RouteOf("p"), result)
		require.Len(t, result.Changes, 1)
		return result.Changes[0].Severity
	}
	assert.Equal(t, SeverityError, both(false, true))
	assert.Equal(t, SeverityInfo, both(true, false))

	body := func(required bool) Severity {
		result := &DiffResult{}
		d.diffRequestBodyUnified(nil, &parser.RequestBody{Required: required}, docpath.RouteOf("b"), result)
		require.Len(t, result.Changes, 1)
		return result.Changes[0].Severity
	}
	assert.Equal(t, SeverityError, body(true))
	assert.Equal(t, SeverityInfo, body(false))
}

// An operation may repeat a parameter its path item already declares, and may
// move one up to the path item. Neither asks a client for anything it was not
// already asked for, so breaking mode does not call either an error.
func TestDiffEffectiveParametersDecideWhetherARequiredOneIsNew(t *testing.T) {
	const head = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a/{id}:
`
	const pathLevel = `
    parameters:
      - {name: id, in: path, required: true, schema: {type: string}}
`
	const opLevel = `
      parameters:
        - {name: id, in: path, required: true, schema: {type: string}}
`
	op := func(params string) string {
		return `
    get:` + params + `
      responses: {"200": {description: OK}}
`
	}
	other := `
        - {name: q, in: query, required: true, schema: {type: string}}
`
	tests := []struct {
		name, source, target string
		breaking             bool
	}{
		{"repeated at the operation", head + pathLevel + op(""), head + pathLevel + op(opLevel), false},
		{"moved up to the path item", head + op(opLevel), head + pathLevel + op(""), false},
		{"moved down to the operation", head + pathLevel + op(""), head + op(opLevel), false},
		{"new required parameter", head + pathLevel + op(""), head + pathLevel + op("\n      parameters:"+other), true},
		{"new required beside the path item's", head + pathLevel + op(opLevel), head + pathLevel + op("\n      parameters:"+other), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := diffCaseSpecs(t, tt.source, tt.target)
			assert.Equal(t, tt.breaking, result.HasBreakingChanges, "changes: %+v", result.Changes)
		})
	}
}

// A parameter reaches an operation from its own list or from the path item's, and
// either may be a $ref, so the differ compares what each operation effectively
// takes. Comparing only the operation's own list missed a path item parameter
// entirely, and a $ref parameter has no name or location until it is read.
func TestDiffComparesEffectiveParameters(t *testing.T) {
	const head = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
`
	const comps = `
components:
  parameters:
    Q: {name: q, in: query, required: true, schema: {type: string}}
    R: {name: r, in: query, required: true, schema: {type: string}}
`
	op := func(params string) string {
		return `
    get:` + params + `
      responses: {"200": {description: OK}}
`
	}
	tests := []struct {
		name, source, target string
		breaking             bool
	}{
		{"required added at the path item",
			head + op(""),
			head + "    parameters: [{name: q, in: query, required: true, schema: {type: string}}]" + op(""), true},
		{"moved to the path item with a new type",
			head + op("\n      parameters: [{name: q, in: query, required: true, schema: {type: string}}]"),
			head + "    parameters: [{name: q, in: query, required: true, schema: {type: integer}}]" + op(""), true},
		{"moved to the path item unchanged",
			head + op("\n      parameters: [{name: q, in: query, required: true, schema: {type: string}}]"),
			head + "    parameters: [{name: q, in: query, required: true, schema: {type: string}}]" + op(""), false},
		{"path item $ref repeated inline",
			head + `    parameters: [{$ref: "#/components/parameters/Q"}]` + op("") + comps,
			head + `    parameters: [{$ref: "#/components/parameters/Q"}]` + op("\n      parameters: [{name: q, in: query, required: true, schema: {type: string}}]") + comps, false},
		{"operation $ref swapped for another required one",
			head + op(`
      parameters: [{$ref: "#/components/parameters/Q"}]`) + comps,
			head + op(`
      parameters: [{$ref: "#/components/parameters/R"}]`) + comps, true},
		{"operation overrides the path item's definition",
			head + "    parameters: [{name: q, in: query, required: true, schema: {type: string}}]" + op(""),
			head + "    parameters: [{name: q, in: query, required: true, schema: {type: string}}]" +
				op("\n      parameters: [{name: q, in: query, required: true, schema: {type: integer}}]"), true},
		{"operation $ref unchanged",
			head + op(`
      parameters: [{$ref: "#/components/parameters/Q"}]`) + comps,
			head + op(`
      parameters: [{$ref: "#/components/parameters/Q"}]`) + comps, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := diffCaseSpecs(t, tt.source, tt.target)
			assert.Equal(t, tt.breaking, result.HasBreakingChanges, "changes: %+v", result.Changes)
		})
	}
}

// A parameter $ref the document cannot answer for has no name or location, so the
// reference itself tells two of them apart.
func TestDiffTellsUnresolvableParameterRefsApart(t *testing.T) {
	spec := func(ref string) string {
		return `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      parameters: [{$ref: "` + ref + `"}]
      responses: {"200": {description: OK}}
`
	}
	same := diffCaseSpecs(t, spec("other.yaml#/Q"), spec("other.yaml#/Q"))
	assert.Empty(t, same.Changes)

	result := diffCaseSpecs(t, spec("other.yaml#/Q"), spec("other.yaml#/R"))
	require.Len(t, result.Changes, 2, "changes: %+v", result.Changes)
	assert.Contains(t, result.Changes[0].Path, "$ref:other.yaml#/Q")
	assert.Contains(t, result.Changes[1].Path, "$ref:other.yaml#/R")
}

// One Differ may be asked to compare several pairs of documents at once. What a
// run needs to read its own documents' parameter $refs belongs to that run.
func TestDifferIsSafeForConcurrentRuns(t *testing.T) {
	const doc = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      parameters: [{$ref: "#/components/parameters/Q"}]
      responses: {"200": {description: OK}}
components:
  parameters:
    Q: {name: q, in: query, required: BODY, schema: {type: string}}
`
	parse := func(required string) parser.ParseResult {
		result, err := parser.New().ParseBytes([]byte(strings.ReplaceAll(doc, "BODY", required)))
		require.NoError(t, err)
		return *result
	}
	optional, required := parse("false"), parse("true")

	d := New()
	d.Mode = ModeBreaking
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for range 50 {
				result, err := d.DiffParsed(optional, required)
				assert.NoError(t, err)
				assert.True(t, result.HasBreakingChanges)
			}
		}()
		go func() {
			defer wg.Done()
			for range 50 {
				result, err := d.DiffParsed(required, required)
				assert.NoError(t, err)
				assert.Empty(t, result.Changes)
			}
		}()
	}
	wg.Wait()
}

// A request body that is a $ref has no required flag of its own until it is read,
// so a body added by reference is judged by what it points at. One removed is an
// error whether it was required or not.
func TestDiffReadsReferencedRequestBodies(t *testing.T) {
	const head = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    post:
`
	const tail = `
      responses: {"200": {description: OK}}
components:
  requestBodies:
    Req: {required: true, content: {application/json: {schema: {type: object}}}}
    Opt: {content: {application/json: {schema: {type: object}}}}
    Alias: {$ref: "#/components/requestBodies/Req"}
`
	with := func(ref string) string {
		return head + `      requestBody: {$ref: "#/components/requestBodies/` + ref + `"}` + tail
	}
	without := head + tail
	bare := head + `
      responses: {"200": {description: OK}}
`
	tests := []struct {
		name, source, target string
		breaking             bool
	}{
		{"required added by reference", without, with("Req"), true},
		{"required added through an alias", without, with("Alias"), true},
		{"optional added by reference", without, with("Opt"), false},
		{"required removed by reference", with("Req"), without, true},
		{"optional removed by reference", with("Opt"), without, true},
		{"required removed, only the source defines it", with("Req"), bare, true},
		{"required added, only the target defines it", bare, with("Req"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := diffCaseSpecs(t, tt.source, tt.target)
			// The reusable bodies may come or go too, so judge the operation's own change.
			var found bool
			for _, c := range result.Changes {
				if c.Path == "document.paths./a.post.requestBody" {
					found = true
					assert.Equal(t, tt.breaking, c.Severity == SeverityError, "change: %+v", c)
				}
			}
			assert.True(t, found, "changes: %+v", result.Changes)
		})
	}
}

// Changes at one path are ordered by type, then category, then message.
func TestSortChangesBreaksTiesInOrder(t *testing.T) {
	changes := []Change{
		{Path: "p", Type: ChangeTypeModified, Category: CategorySchema, Message: "b"},
		{Path: "p", Type: ChangeTypeAdded, Category: CategorySchema, Message: "z"},
		{Path: "p", Type: ChangeTypeModified, Category: CategoryParameter, Message: "z"},
		{Path: "p", Type: ChangeTypeModified, Category: CategorySchema, Message: "a"},
		{Path: "a", Type: ChangeTypeRemoved, Category: CategorySchema, Message: "z"},
	}
	sortChanges(changes)

	got := make([]string, len(changes))
	for i, c := range changes {
		got[i] = c.Path + "/" + string(c.Type) + "/" + string(c.Category) + "/" + c.Message
	}
	assert.Equal(t, []string{
		"a/removed/schema/z",
		"p/added/schema/z",
		"p/modified/parameter/z",
		"p/modified/schema/a",
		"p/modified/schema/b",
	}, got)
}

// A chain of reusable request bodies is followed to its end however long it is, a
// reference may spell the component's name percent-encoded, and a cycle ends.
func TestDiffFollowsRequestBodyReferencesToTheEnd(t *testing.T) {
	const head = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    post:
`
	const op = `
      responses: {"200": {description: OK}}
`
	chain := func(length int) string {
		var b strings.Builder
		b.WriteString("components:\n  requestBodies:\n")
		for i := 1; i < length; i++ {
			fmt.Fprintf(&b, "    A%d: {$ref: \"#/components/requestBodies/A%d\"}\n", i, i+1)
		}
		fmt.Fprintf(&b, "    A%d: {required: true, content: {application/json: {schema: {type: object}}}}\n", length)
		return b.String()
	}
	refTo := func(ref string) string { return head + `      requestBody: {$ref: "` + ref + `"}` + op }
	bare := head + op

	added := func(source, target string) bool {
		for _, c := range diffCaseSpecs(t, source, target).Changes {
			if c.Path == "document.paths./a.post.requestBody" {
				return c.Severity == SeverityError
			}
		}
		t.Fatal("no change at the request body")
		return false
	}

	assert.True(t, added(bare, refTo("#/components/requestBodies/A1")+chain(30)), "a long chain")
	assert.True(t, added(bare, refTo("#/components/requestBodies/%41%31")+chain(2)), "a percent-encoded name")
	// A component may genuinely be named "A%41", which decodes to a different name.
	assert.True(t, added(bare, refTo("#/components/requestBodies/A%41")+`components:
  requestBodies:
    "A%41": {required: true, content: {application/json: {schema: {type: object}}}}
    AA: {content: {application/json: {schema: {type: object}}}}
`), "a name that is itself percent-encoded")
	assert.False(t, added(bare, refTo("#/components/requestBodies/Loop")+`components:
  requestBodies:
    Loop: {$ref: "#/components/requestBodies/Loop"}
`), "a cycle is not known to be required")
}
