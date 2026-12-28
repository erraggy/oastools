package parser

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/pathcosttest"
)

// The structure check visits every operation and parameter, and none of them
// may cost a copy of the names above it. A parse holds a name a fixed number of
// times however many nodes are below it: in the text, in the decoded map, in the
// source map.
func TestStructureCheckCostsNoPathTextPerNode(t *testing.T) {
	tests := []struct {
		name     string
		template string
	}{
		{
			name: "OAS 3 parameters under a long path",
			template: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      parameters:
        - {name: pEACH, in: query, schema: {type: string}}
      responses:
        "200": {description: ok}
`,
		},
		{
			name: "OAS 2 parameters under a long path",
			template: `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      parameters:
        - {name: pEACH, in: query, type: string}
      responses:
        "200": {description: ok}
`,
		},
		{
			name: "OAS 3.2 operations under a long path",
			template: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /LONG:
    additionalOperations:
      MEACH: {operationId: opEACH, responses: {"200": {description: ok}}}
`,
		},
		{
			name: "one long custom method in many path items",
			template: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /first: &item
    additionalOperations:
      LONG: {responses: {"200": {description: ok}}}
  /pEACH: *item
`,
		},
		{
			name: "OAS 3.2 operations under a long webhook name",
			template: `openapi: 3.2.0
info: {title: t, version: "1"}
webhooks:
  LONG:
    additionalOperations:
      MEACH: {operationId: opEACH, responses: {"200": {description: ok}}}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pathcosttest.Check(t, tt.template, 0, func(doc []byte) func() {
				result, err := ParseWithOptions(WithBytes(doc))
				require.NoError(t, err)
				require.Empty(t, result.Errors)
				return func() {
					require.Empty(t, New().validateStructure(result, nil))
				}
			})
		})
	}
}

// A document's author chooses how many structure errors it has and how long the
// path to each is. The errors past what the list keeps are counted, and cost
// none of the path's text, whether or not the document also has a value of the
// wrong type, which every error is checked against.
func TestStructureErrorsPastTheLimitCostNoPathText(t *testing.T) {
	if testing.Short() {
		t.Skip("allocates about 200 MB")
	}
	pathcosttest.SkipInRaceBuild(t)
	const nameLen, params = 1 << 20, 600
	templates := map[string]string{
		"no value of the wrong type": `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      parameters:
        - {name: pEACH, in: nowhere, schema: {type: string}}
      responses:
        "200": {description: ok}
`,
		"with a value of the wrong type": `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /LONG:
    get:
      summary: [not, a, string]
      parameters:
        - {name: pEACH, in: nowhere, schema: {type: string}}
      responses:
        "200": {description: ok}
`,
	}
	for name, template := range templates {
		t.Run(name, func(t *testing.T) {
			doc := pathcosttest.Document(template, strings.Repeat("a", nameLen), params)
			var result *ParseResult
			allocated := pathcosttest.Allocated(func() {
				var err error
				result, err = ParseWithOptions(WithBytes(doc))
				require.NoError(t, err)
			})
			var listed int
			var omitted *OmittedStructureErrors
			for _, err := range result.Errors {
				if structure, ok := errors.AsType[*StructureError](err); ok {
					listed++
					assert.Equal(t, StructureParameterIn, structure.Kind)
				}
				if left, ok := errors.AsType[*OmittedStructureErrors](err); ok {
					omitted = left
				}
			}
			require.NotNil(t, omitted)
			assert.Equal(t, params, listed+omitted.Total)
			assert.Equal(t, omitted.Total, omitted.Kinds[StructureParameterIn])
			// The errors listed hold about maxStructureErrorBytes, each a path and
			// the path of its field. One more megabyte for each error left out
			// would be over 500 MB.
			assert.Less(t, allocated, uint64(3*maxStructureErrorBytes))
		})
	}
}

// explainsAt answers for a structure error before it is written what explain
// answers for the error once it is.
func TestExplainsAtAnswersAsExplainDoes(t *testing.T) {
	operation := docpath.RouteOf("paths").Key("/pets").Key("get")
	parameter := operation.At("parameters", 2)
	faults := []structureFault{
		objectFault(StructureDuplicateOperationID, operation),
		objectFault(StructureEmptyResponses, operation.Field("responses")),
		objectFault(StructureStatusCode, operation.Field("responses")),
		fieldFault(StructureMissingResponses, operation.Field("responses")),
		fieldFault(StructurePathPattern, docpath.RouteOf("paths").Key("pets")),
		fieldOf(StructureParameterName, parameter, "name"),
		fieldOf(StructureParameterIn, parameter, "in"),
		fieldOf(StructureParameterRequired, parameter, "required"),
		emptyFieldOf(StructureRequestBodyContent, operation.Field("requestBody"), "content"),
	}
	// Each of these alone is in a set of positions, as a wrong value there or as
	// an entry of the object there.
	paths := []string{
		"paths./pets.get", "paths./pets.get.$ref", "paths./pets.get.responses", "paths./pets.get.responses.$ref",
		"paths./pets.get.responses.200", "paths.pets", "paths./pets.get.parameters[2]", "paths./pets.get.parameters[2].$ref",
		"paths./pets.get.parameters[2].name", "paths./pets.get.parameters[2].in", "paths./pets.get.parameters[2].required",
		"paths./pets.get.requestBody", "paths./pets.get.requestBody.$ref", "paths./pets.get.requestBody.content",
		"paths./pets.get.requestBody.content.text/plain", "paths./pets.get.parameters[3].name",
	}
	explained := 0
	for _, path := range paths {
		for _, asEntry := range []bool{false, true} {
			positions := &InvalidTypePositions{at: map[positionHash]struct{}{}, entries: map[positionHash]int{}}
			if asEntry {
				positions.entries[hashPosition(path, nil)]++
			} else {
				positions.at[hashPosition(path, nil)] = struct{}{}
			}
			for _, fault := range faults {
				want := positions.explain(fault.error("message"))
				assert.Equal(t, want, positions.explainsAt(fault), "kind %v at %s, with %s (entry %v)", fault.kind, fault.path, path, asEntry)
				if want {
					explained++
				}
			}
		}
	}
	// The table reaches every way an error is explained, and most pairs are not.
	assert.Equal(t, 17, explained)
}

func TestInvalidTypePositionsAnswerForAPathHeldAsItsParts(t *testing.T) {
	result, err := ParseWithOptions(WithBytes([]byte(`openapi: 3.0.3
info: {title: [not, text], version: "1"}
paths:
  /pets:
    get:
      parameters:
        - {name: 5, in: query, schema: {type: string}}
      responses:
        "200": {description: ok, content: {text/plain: 1, text/html: 2}}
`)))
	require.NoError(t, err)
	positions := result.InvalidTypePositions()
	require.NotNil(t, positions)
	root := docpath.Route{}
	parameter := docpath.RouteOf("paths").Key("/pets").Key("get").At("parameters", 0)
	response := docpath.RouteOf("paths").Key("/pets").Key("get").Child("responses", "200")
	for _, tt := range []struct {
		path   docpath.Route
		fields []string
	}{
		{root, []string{"info", "title"}},
		{root, []string{"info"}},
		{root, nil},
		{docpath.RouteOf("info"), []string{"title"}},
		{docpath.RouteOf("info.title"), nil},
		{parameter, []string{"name"}},
		{parameter, []string{"in"}},
		{parameter, nil},
		{response, []string{"content"}},
		{response, []string{"content", "text/plain"}},
	} {
		text := tt.path.String()
		assert.Equal(t, positions.Has(text, tt.fields...), positions.HasAt(tt.path, tt.fields...), "%q %v", text, tt.fields)
		assert.Equal(t, positions.Entries(text, tt.fields...), positions.EntriesAt(tt.path, tt.fields...), "%q %v", text, tt.fields)
	}
	assert.True(t, positions.HasAt(root, "info", "title"))
	assert.True(t, positions.HasAt(parameter, "name"))
	assert.Equal(t, 2, positions.EntriesAt(response, "content"))
	var none *InvalidTypePositions
	assert.False(t, none.HasAt(parameter, "name"))
	assert.Zero(t, none.EntriesAt(response, "content"))
	assert.Zero(t, testing.AllocsPerRun(100, func() {
		_ = positions.HasAt(parameter, "name")
		_ = positions.EntriesAt(response, "content")
	}))
}
