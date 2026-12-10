package parser

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fanOutSpec has n schemas, each referring to the next twice, and a last one
// referring to a component that does not exist: 2^n visits to one broken ref.
func fanOutSpec(n int) []byte {
	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths: {}\ncomponents:\n  schemas:\n")
	for i := range n {
		fmt.Fprintf(&b, "    S%02d: {allOf: [{$ref: '#/components/schemas/S%02d'}, {$ref: '#/components/schemas/S%02d'}]}\n", i, i+1, i+1)
	}
	fmt.Fprintf(&b, "    S%02d: {$ref: '#/components/schemas/Missing'}\n", n)
	return []byte(b.String())
}

func refWarnings(r *ParseResult) []string {
	var out []string
	for _, w := range r.Warnings {
		if strings.HasPrefix(w, "ref resolution warning:") {
			out = append(out, w)
		}
	}
	return out
}

func TestRepeatedBrokenRefIsReportedOnce(t *testing.T) {
	result, err := ParseWithOptions(WithBytes(fanOutSpec(10)), WithResolveRefs(true))
	require.NoError(t, err)

	got := refWarnings(result)
	require.Len(t, got, 1)
	assert.Contains(t, got[0], "#/components/schemas/Missing")
}

func TestDistinctBrokenRefsAreCappedInOrder(t *testing.T) {
	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths: {}\ncomponents:\n  schemas:\n")
	const extra = 5
	for i := range maxRefErrors + extra {
		fmt.Fprintf(&b, "    S%05d: {$ref: '#/components/schemas/Missing%05d'}\n", i, i)
	}
	result, err := ParseWithOptions(WithBytes([]byte(b.String())), WithResolveRefs(true))
	require.NoError(t, err)

	got := refWarnings(result)
	require.Len(t, got, maxRefErrors+1)
	assert.Contains(t, got[0], "Missing00000")
	assert.Contains(t, got[maxRefErrors-1], fmt.Sprintf("Missing%05d", maxRefErrors-1))
	assert.Contains(t, got[maxRefErrors], fmt.Sprintf("%d more unresolved references", extra))
}

// A broken ref does not stop the others being expanded.
func TestBrokenRefStillExpandsTheOthers(t *testing.T) {
	result, err := ParseWithOptions(WithBytes([]byte(`openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: string}
    B: {$ref: '#/components/schemas/A'}
    C: {$ref: '#/components/schemas/Missing'}
`)), WithResolveRefs(true))
	require.NoError(t, err)
	doc, ok := result.OAS3Document()
	require.True(t, ok)
	assert.Equal(t, "string", doc.Components.Schemas["B"].Type)
	assert.Equal(t, "#/components/schemas/Missing", doc.Components.Schemas["C"].Ref)
	assert.Len(t, refWarnings(result), 1)
}

// Sharing resolved maps can build a pointer cycle through a ref that fails, so a
// failed ref still needs the deep copy pass. Without it, decoding this document
// overflows the stack.
func TestBrokenRefBesideASharedSubtreeParses(t *testing.T) {
	data := []byte(`{"openapi":"3.0.3","info":{"title":"t","version":"1"},"paths":{},"components":{"schemas":{
  "A":{"$ref":"#/components/schemas/Broken","properties":{"x":{"$ref":"#/components/schemas/A"}}},
  "G":{"$ref":"#/components/schemas/A/properties"}}}}`)
	// The order the schemas are visited in follows the map's.
	for range 50 {
		result, err := ParseWithOptions(WithBytes(data), WithResolveRefs(true))
		require.NoError(t, err)
		_, err = json.Marshal(result.Data)
		require.NoError(t, err)
	}
}
