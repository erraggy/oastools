package validator

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A NaN in a number enum is valid JSON Schema the validator warns about, and
// encoding/json cannot write it. The pointer check has to keep working on such a
// document, so a dangling reference is still an error.
func TestLocalRefInDocumentJSONCannotWrite(t *testing.T) {
	const spec = `
openapi: 3.1.0
info: {title: t, version: "1", description: "\t\na"}
paths: {}
components:
  schemas:
    N: {type: number, enum: [.nan, 1]}
    H:
      type: object
      properties:
        ok: {$ref: '#/components/schemas/N/enum/1'}
        encoded: {$ref: '#%2Fcomponents%2Fschemas%2FN'}
        dangling: {$ref: '#%2Fcomponents%2Fschemas%2FMissing'}
`
	errs := resolutionErrors(t, spec)
	require.Len(t, errs, 1, "%v", errs)
	assert.Contains(t, errs[0], "Missing")
}

// A value neither encoder can write leaves a pointer into the document
// unconfirmed, and an unconfirmed pointer is not accepted: a dangling reference
// is an error in every spelling. A component named as written needs no walk.
func TestRefIndexUnwritableDocumentRefusesWhatItCannotConfirm(t *testing.T) {
	x := newRefIndex(make(chan int), 0)
	x.components["#/components/schemas/A"] = true

	assert.True(t, x.resolves("#/components/schemas/A"))
	assert.False(t, x.resolves("#/anything/at/all"))
	assert.False(t, x.resolves("#%2Fcomponents%2Fschemas%2FA"))
	assert.False(t, x.resolves("#anchor"), "a fragment that is not a pointer never resolves here")
	assert.False(t, x.resolves("other.yaml#/a"))
}

// The document is written out once, and only when a reference needs it.
func TestRefIndexWritesDocumentOnDemand(t *testing.T) {
	x := newRefIndex(map[string]any{"a": map[string]any{"b": 1}}, 0)
	x.components["#/c"] = true

	assert.True(t, x.resolves("#/c"))
	assert.False(t, x.tried, "a component named as written needs no walk")

	assert.True(t, x.resolves("#/a/b"))
	assert.True(t, x.tried)
	assert.False(t, x.resolves("#/a/c"))
}

func TestIsParameter(t *testing.T) {
	assert.True(t, isParameter(map[string]any{"name": "a", "in": "query"}))
	assert.False(t, isParameter(map[string]any{"name": "a"}))
	assert.False(t, isParameter(map[string]any{"name": 1, "in": "query"}))
	assert.False(t, isParameter(map[string]any{"type": "string"}))
	assert.False(t, isParameter(nil))
	assert.False(t, isParameter("x"))
}

// A nil index teaches nothing, as withInlineParameters promises.
func TestANilRefIndexTeachesNothing(t *testing.T) {
	var x *refIndex
	assert.Nil(t, x.addInlineParameter(nil, "#/paths/~1p/get/parameters/0"))
}
