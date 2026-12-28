package parser

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/docpath"
)

// TestOperationPathSegment pins the segment that names one operation of a path
// item: a custom method is spelled under additionalOperations and a standard one
// is not. The operation GetOperations returned decides it, not the key alone,
// because below 3.2 GetOperations ignores additionalOperations, and at 3.2 an
// entry keyed by a fixed-field method's name never takes that field's place, so
// such an entry is reached only by ranging AdditionalOperations itself.
func TestOperationPathSegment(t *testing.T) {
	get := &Operation{}
	purge := &Operation{}
	dotted := &Operation{}
	shadow := &Operation{}
	item := &PathItem{
		Get:                  get,
		AdditionalOperations: map[string]*Operation{"PURGE": purge, "M.X": dotted, "get": shadow},
	}

	assert.Equal(t, "additionalOperations.PURGE", OperationPathSegment(item, "PURGE", purge))
	assert.Equal(t, "additionalOperations.M.X", OperationPathSegment(item, "M.X", dotted), "a method name may hold a dot")
	assert.Equal(t, "get", OperationPathSegment(item, "get", get),
		"the standard operation under a key an additionalOperations entry also uses, as GetOperations returns it below 3.2")
	assert.Equal(t, "additionalOperations.get", OperationPathSegment(item, "get", shadow),
		"the additional entry under a fixed-field key, as a caller ranging AdditionalOperations reaches it")
	assert.Equal(t, "post", OperationPathSegment(item, "post", &Operation{}), "a key the item holds no custom method for")
	assert.Equal(t, "PURGE", OperationPathSegment(item, "PURGE", nil), "no operation to compare")
	assert.Equal(t, "get", OperationPathSegment(&PathItem{}, "get", get), "no additionalOperations at all")
	assert.Equal(t, "get", OperationPathSegment(nil, "get", get), "no path item")
}

// A walk takes the step to an operation without joining the segment, and has to
// arrive where the segment says.
func TestAStepToAnOperationIsWrittenAsItsSegment(t *testing.T) {
	get, purge, shadow := &Operation{}, &Operation{}, &Operation{}
	item := &PathItem{Get: get, AdditionalOperations: map[string]*Operation{"PURGE": purge, "M.X": purge, "get": shadow, "NONE": nil}}
	at := docpath.RouteOf("paths./pets")
	for _, method := range []string{"get", "PURGE", "M.X", "NONE", "post"} {
		for _, op := range []*Operation{get, purge, shadow, nil} {
			want := "paths./pets." + OperationPathSegment(item, method, op)
			assert.Equal(t, want, docpath.OperationAt(at, item.AdditionalOperations, method, op).String())
		}
	}
}

// TestStructureCheckNamesOperationsWhereTheDocumentSpellsThem pins the paths the
// parser's own structure check reports. A webhook is under `webhooks`, not under
// `paths.webhooks`, and a custom method is under `additionalOperations`.
func TestStructureCheckNamesOperationsWhereTheDocumentSpellsThem(t *testing.T) {
	result, err := ParseWithOptions(WithBytes([]byte(`openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths:
  /pets:
    get:
      responses:
        "99": {description: ok}
    additionalOperations:
      PURGE:
        responses:
          "99": {description: ok}
webhooks:
  hook:
    post:
      responses:
        "99": {description: ok}
    additionalOperations:
      PURGE:
        responses:
          "99": {description: ok}
`)))
	require.NoError(t, err)

	var found strings.Builder
	for _, e := range result.Errors {
		found.WriteString(e.Error() + "\n")
	}
	joined := found.String()

	for _, want := range []string{
		"'paths./pets.get.responses'",
		"'paths./pets.additionalOperations.PURGE.responses'",
		"'webhooks.hook.post.responses'",
		"'webhooks.hook.additionalOperations.PURGE.responses'",
	} {
		assert.Contains(t, joined, want)
	}
	assert.NotContains(t, joined, "paths.webhooks", "a webhook is not under paths")
}

// A path written with no value is held as a nil Path Item, which has no
// operations at any version, and no operation of it is additional.
func TestNilPathItemHasNoOperations(t *testing.T) {
	for _, version := range []OASVersion{OASVersion20, OASVersion300, OASVersion310, OASVersion320} {
		assert.Empty(t, GetOperations(nil, version), version.String())
	}
	assert.Equal(t, "get", OperationPathSegment(nil, "get", nil))
	assert.Equal(t, "PURGE", OperationPathSegment(nil, "PURGE", &Operation{}))
}
