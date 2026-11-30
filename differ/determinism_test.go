package differ

import (
	"testing"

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

	severityOf := func(source, target []*parser.Parameter) Severity {
		result := &DiffResult{}
		d.diffParametersUnified(source, target, inheritedParams{}, "p", result)
		require.Len(t, result.Changes, 1)
		return result.Changes[0].Severity
	}
	assert.Equal(t, SeverityError, severityOf(nil, []*parser.Parameter{{Name: "id", In: "query", Required: true}}))
	assert.Equal(t, SeverityInfo, severityOf(nil, []*parser.Parameter{{Name: "id", In: "query"}}))

	both := func(sourceRequired, targetRequired bool) Severity {
		result := &DiffResult{}
		d.diffParameterUnified(&parser.Parameter{Name: "id", In: "query", Required: sourceRequired},
			&parser.Parameter{Name: "id", In: "query", Required: targetRequired}, "p", result)
		require.Len(t, result.Changes, 1)
		return result.Changes[0].Severity
	}
	assert.Equal(t, SeverityError, both(false, true))
	assert.Equal(t, SeverityInfo, both(true, false))

	body := func(required bool) Severity {
		result := &DiffResult{}
		d.diffRequestBodyUnified(nil, &parser.RequestBody{Required: required}, "b", result)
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
