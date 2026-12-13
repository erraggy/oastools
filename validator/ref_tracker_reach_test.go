package validator

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/issues"
	"github.com/erraggy/oastools/parser"
)

// trackerFor parses spec and returns a tracker for it, given the document's
// components the way ValidateParsed gives them, and the document.
func trackerFor(t *testing.T, spec string) (*refTracker, any) {
	t.Helper()
	res, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	switch doc := res.Document.(type) {
	case *parser.OAS3Document:
		tracker := newRefTrackerOAS3(doc)
		tracker.exact = buildOAS3ValidRefs(doc).components
		return tracker, doc
	case *parser.OAS2Document:
		tracker := newRefTrackerOAS2(doc)
		tracker.exact = buildOAS2ValidRefs(doc).components
		return tracker, doc
	}
	require.Fail(t, "unexpected document type", "%T", res.Document)
	return nil, nil
}

// TestRefTrackerReach checks which operation a component's issue names, and how
// many others use it, for schemas reached through chains and cycles of $refs.
func TestRefTrackerReach(t *testing.T) {
	tests := []struct {
		name string
		spec string
		want map[string]issues.OperationContext
	}{
		{
			name: "schemas in a cycle used by two operations",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /b:
    post:
      operationId: postB
      requestBody:
        content:
          application/json:
            schema: {$ref: '#/components/schemas/C'}
      responses:
        '200': {description: ok}
  /a:
    get:
      operationId: getA
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/A'}
components:
  schemas:
    A:
      properties:
        b: {$ref: '#/components/schemas/B'}
    B:
      properties:
        c: {$ref: '#/components/schemas/C'}
    C:
      properties:
        a: {$ref: '#/components/schemas/A'}
`,
			want: map[string]issues.OperationContext{
				"components.schemas.A":              {Method: "GET", Path: "/a", OperationID: "getA", IsReusableComponent: true, AdditionalRefs: 1},
				"components.schemas.B":              {Method: "GET", Path: "/a", OperationID: "getA", IsReusableComponent: true, AdditionalRefs: 1},
				"components.schemas.C.properties.a": {Method: "GET", Path: "/a", OperationID: "getA", IsReusableComponent: true, AdditionalRefs: 1},
			},
		},
		{
			name: "a chain reached from a parameter, a response, a request body and a header",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /d:
    get:
      operationId: header
      responses:
        '200':
          description: ok
          headers:
            X-H:
              schema: {$ref: '#/components/schemas/L1'}
  /c:
    post:
      operationId: body
      requestBody:
        content:
          application/json:
            schema: {$ref: '#/components/schemas/L1'}
      responses:
        '200': {description: ok}
  /b:
    get:
      operationId: response
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/L1'}
  /a:
    get:
      operationId: parameter
      parameters:
        - name: q
          in: query
          schema: {$ref: '#/components/schemas/L1'}
      responses:
        '200': {description: ok}
components:
  schemas:
    L1:
      properties:
        next: {$ref: '#/components/schemas/L2'}
    L2:
      type: array
      items: {$ref: '#/components/schemas/L3'}
    L3:
      allOf:
        - $ref: '#/components/schemas/L4'
    L4:
      type: string
`,
			want: map[string]issues.OperationContext{
				"components.schemas.L1": {Method: "GET", Path: "/a", OperationID: "parameter", IsReusableComponent: true, AdditionalRefs: 3},
				"components.schemas.L4": {Method: "GET", Path: "/a", OperationID: "parameter", IsReusableComponent: true, AdditionalRefs: 3},
			},
		},
		{
			name: "a component no operation reaches",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Used'}
components:
  schemas:
    Used: {type: string}
    Orphan:
      properties:
        o: {$ref: '#/components/schemas/OnlyFromOrphan'}
    OnlyFromOrphan: {type: string}
`,
			want: map[string]issues.OperationContext{
				"components.schemas.Used":           {Method: "GET", Path: "/a", IsReusableComponent: true, AdditionalRefs: 0},
				"components.schemas.Orphan":         {IsReusableComponent: true, AdditionalRefs: -1},
				"components.schemas.OnlyFromOrphan": {IsReusableComponent: true, AdditionalRefs: -1},
			},
		},
		{
			name: "a standard get and a custom GET on one path item",
			spec: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /pets:
    additionalOperations:
      GET:
        operationId: customGet
        responses:
          '200':
            description: ok
            content:
              application/json:
                schema: {$ref: '#/components/schemas/Twin'}
    get:
      operationId: stdGet
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Twin'}
components:
  schemas:
    Twin: {type: object}
`,
			want: map[string]issues.OperationContext{
				"components.schemas.Twin": {Method: "GET", Path: "/pets", OperationID: "stdGet", IsReusableComponent: true, AdditionalRefs: 1},
			},
		},
		{
			name: "OAS 2.0 definitions that reference each other",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /tags:
    post:
      operationId: addTag
      parameters:
        - name: body
          in: body
          schema: {$ref: '#/definitions/Tag'}
      responses:
        '200': {description: ok}
  /pets:
    get:
      operationId: listPets
      responses:
        '200':
          description: ok
          schema:
            type: array
            items: {$ref: '#/definitions/Pet'}
definitions:
  Pet:
    properties:
      category: {$ref: '#/definitions/Category'}
  Category:
    properties:
      tags:
        type: array
        items: {$ref: '#/definitions/Tag'}
  Tag:
    properties:
      pet: {$ref: '#/definitions/Pet'}
  Unused: {type: string}
`,
			want: map[string]issues.OperationContext{
				"definitions.Pet":                 {Method: "GET", Path: "/pets", OperationID: "listPets", IsReusableComponent: true, AdditionalRefs: 1},
				"definitions.Category":            {Method: "GET", Path: "/pets", OperationID: "listPets", IsReusableComponent: true, AdditionalRefs: 1},
				"definitions.Tag.properties.pet":  {Method: "GET", Path: "/pets", OperationID: "listPets", IsReusableComponent: true, AdditionalRefs: 1},
				"definitions.Unused.properties.x": {IsReusableComponent: true, AdditionalRefs: -1},
			},
		},
		{
			name: "a custom GET that names the schema and a standard get that reaches it through another",
			spec: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /pets:
    get:
      operationId: stdGet
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Outer'}
    additionalOperations:
      GET:
        operationId: customGet
        responses:
          '200':
            description: ok
            content:
              application/json:
                schema: {$ref: '#/components/schemas/Twin'}
components:
  schemas:
    Outer:
      properties:
        twin: {$ref: '#/components/schemas/Twin'}
    Twin: {type: object}
`,
			want: map[string]issues.OperationContext{
				"components.schemas.Twin": {Method: "GET", Path: "/pets", OperationID: "stdGet", IsReusableComponent: true, AdditionalRefs: 1},
			},
		},
		{
			name: "a standard get that reaches a parameter only through a percent-encoded reference",
			spec: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /p:
    get:
      operationId: std
      parameters:
        - $ref: '#/components/parameters/P%61ram'
      responses:
        '200': {description: ok}
    additionalOperations:
      GET:
        operationId: custom
        parameters:
          - $ref: '#/components/parameters/Param'
        responses:
          '200': {description: ok}
components:
  parameters:
    Param: {name: q, in: query, schema: {type: string}}
`,
			want: map[string]issues.OperationContext{
				"components.parameters.Param": {Method: "GET", Path: "/p", OperationID: "std", IsReusableComponent: true, AdditionalRefs: 1},
			},
		},
		{
			name: "a webhook that names the schema and a path that reaches it through another",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /z:
    get:
      operationId: pathGet
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Outer'}
webhooks:
  '!hook':
    post:
      operationId: hookPost
      requestBody:
        content:
          application/json:
            schema: {$ref: '#/components/schemas/Shared'}
      responses:
        '200': {description: ok}
components:
  schemas:
    Outer:
      properties:
        shared: {$ref: '#/components/schemas/Shared'}
    Shared: {type: object}
`,
			want: map[string]issues.OperationContext{
				"components.schemas.Shared": {Method: "GET", Path: "/z", OperationID: "pathGet", IsReusableComponent: true, AdditionalRefs: 1},
			},
		},
		{
			name: "every keyword of an OAS 3 schema that holds a schema",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Root'}
components:
  schemas:
    Root:
      properties:
        prop: {$ref: '#/components/schemas/ViaProperty'}
        list:
          type: array
          items: {$ref: '#/components/schemas/ViaItems'}
      additionalProperties: {$ref: '#/components/schemas/ViaAdditionalProperties'}
      allOf:
        - $ref: '#/components/schemas/ViaAllOf'
      anyOf:
        - $ref: '#/components/schemas/ViaAnyOf'
      oneOf:
        - $ref: '#/components/schemas/ViaOneOf'
      not: {$ref: '#/components/schemas/ViaNot'}
    ViaProperty: {type: string}
    ViaItems: {type: string}
    ViaAdditionalProperties: {type: string}
    ViaAllOf: {type: object}
    ViaAnyOf: {type: object}
    ViaOneOf: {type: object}
    ViaNot: {type: object}
    Unreached: {type: object}
`,
			want: map[string]issues.OperationContext{
				"components.schemas.ViaProperty":             {Method: "GET", Path: "/a", OperationID: "getA", IsReusableComponent: true, AdditionalRefs: 0},
				"components.schemas.ViaItems":                {Method: "GET", Path: "/a", OperationID: "getA", IsReusableComponent: true, AdditionalRefs: 0},
				"components.schemas.ViaAdditionalProperties": {Method: "GET", Path: "/a", OperationID: "getA", IsReusableComponent: true, AdditionalRefs: 0},
				"components.schemas.ViaAllOf":                {Method: "GET", Path: "/a", OperationID: "getA", IsReusableComponent: true, AdditionalRefs: 0},
				"components.schemas.ViaAnyOf":                {Method: "GET", Path: "/a", OperationID: "getA", IsReusableComponent: true, AdditionalRefs: 0},
				"components.schemas.ViaOneOf":                {Method: "GET", Path: "/a", OperationID: "getA", IsReusableComponent: true, AdditionalRefs: 0},
				"components.schemas.ViaNot":                  {Method: "GET", Path: "/a", OperationID: "getA", IsReusableComponent: true, AdditionalRefs: 0},
				"components.schemas.Unreached":               {IsReusableComponent: true, AdditionalRefs: -1},
			},
		},
		{
			name: "every keyword of an OAS 2.0 schema that holds a schema",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      responses:
        '200':
          description: ok
          schema: {$ref: '#/definitions/Root'}
definitions:
  Root:
    properties:
      prop: {$ref: '#/definitions/ViaProperty'}
      list:
        type: array
        items: {$ref: '#/definitions/ViaItems'}
      pair:
        type: array
        items:
          - $ref: '#/definitions/ViaTupleItem'
    additionalProperties: {$ref: '#/definitions/ViaAdditionalProperties'}
    allOf:
      - $ref: '#/definitions/ViaAllOf'
  ViaProperty: {type: string}
  ViaItems: {type: string}
  ViaTupleItem: {type: string}
  ViaAdditionalProperties: {type: string}
  ViaAllOf: {type: object}
  Unreached: {type: object}
`,
			want: map[string]issues.OperationContext{
				"definitions.ViaProperty":             {Method: "GET", Path: "/a", OperationID: "getA", IsReusableComponent: true, AdditionalRefs: 0},
				"definitions.ViaItems":                {Method: "GET", Path: "/a", OperationID: "getA", IsReusableComponent: true, AdditionalRefs: 0},
				"definitions.ViaTupleItem":            {Method: "GET", Path: "/a", OperationID: "getA", IsReusableComponent: true, AdditionalRefs: 0},
				"definitions.ViaAdditionalProperties": {Method: "GET", Path: "/a", OperationID: "getA", IsReusableComponent: true, AdditionalRefs: 0},
				"definitions.ViaAllOf":                {Method: "GET", Path: "/a", OperationID: "getA", IsReusableComponent: true, AdditionalRefs: 0},
				"definitions.Unreached":               {IsReusableComponent: true, AdditionalRefs: -1},
			},
		},
		{
			name: "an OAS 2.0 default response and a path-level parameter",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /pets:
    parameters:
      - name: body
        in: body
        schema: {$ref: '#/definitions/Filter'}
    get:
      operationId: listPets
      responses:
        default:
          description: failed
          schema: {$ref: '#/definitions/Problem'}
definitions:
  Filter: {type: object}
  Problem:
    properties:
      cause: {$ref: '#/definitions/Cause'}
  Cause: {type: object}
`,
			want: map[string]issues.OperationContext{
				"definitions.Problem": {Method: "GET", Path: "/pets", OperationID: "listPets", IsReusableComponent: true, AdditionalRefs: 0},
				"definitions.Cause":   {Method: "GET", Path: "/pets", OperationID: "listPets", IsReusableComponent: true, AdditionalRefs: 0},
				"definitions.Filter":  {Path: "/pets", IsReusableComponent: true, AdditionalRefs: 0},
			},
		},
		{
			name: "one operation that reaches a schema through two others",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      parameters:
        - name: left
          in: query
          schema: {$ref: '#/components/schemas/Left'}
        - name: right
          in: query
          schema: {$ref: '#/components/schemas/Right'}
      responses:
        '200': {description: ok}
components:
  schemas:
    Left:
      properties:
        shared: {$ref: '#/components/schemas/Shared'}
    Right:
      properties:
        shared: {$ref: '#/components/schemas/Shared'}
    Shared: {type: object}
`,
			want: map[string]issues.OperationContext{
				"components.schemas.Shared": {Method: "GET", Path: "/a", OperationID: "getA", IsReusableComponent: true, AdditionalRefs: 0},
			},
		},
		{
			name: "a schema in another file with the name of a local one",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema: {$ref: 'other.yaml#/components/schemas/Pet'}
components:
  schemas:
    Pet: {type: object}
`,
			want: map[string]issues.OperationContext{
				"components.schemas.Pet": {IsReusableComponent: true, AdditionalRefs: -1},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tracker, doc := trackerFor(t, tt.spec)
			for issuePath, want := range tt.want {
				ctx := tracker.getOperationContext(issuePath, doc)
				require.NotNil(t, ctx, issuePath)
				assert.Equal(t, want, *ctx, issuePath)
			}
		})
	}
}

// TestRefTrackerReadsTheDocumentOnlyWhenAsked checks that a run whose issues
// all fall under paths leaves the tracker unread, and that an issue under a
// component reads it.
func TestRefTrackerReadsTheDocumentOnlyWhenAsked(t *testing.T) {
	tests := []struct {
		name      string
		spec      string
		wantRead  bool
		wantUnder string
	}{
		{
			name: "every issue under paths",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        '200':
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Used'}
components:
  schemas:
    Used: {type: string}
`,
			wantRead:  false,
			wantUnder: "paths.",
		},
		{
			name: "every issue under paths in an OAS 2.0 document",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        '200':
          schema: {$ref: '#/definitions/Used'}
definitions:
  Used: {type: string}
`,
			wantRead:  false,
			wantUnder: "paths.",
		},
		{
			name: "an issue under a component",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      summary: Get A
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Used'}
components:
  schemas:
    Used: {type: string, minLength: 5, maxLength: 1}
`,
			wantRead:  true,
			wantUnder: "components.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)

			v := New()
			v.IncludeWarnings = true
			result, err := v.ValidateParsed(*res)
			require.NoError(t, err)

			reported := slices.Concat(result.Errors, result.Warnings)
			require.NotEmpty(t, reported)
			for _, issue := range reported {
				assert.True(t, strings.HasPrefix(issue.Path, tt.wantUnder), issue.Path)
			}
			assert.Equal(t, tt.wantRead, v.refTracker.built)
		})
	}
}

// TestRefTrackerIsNotReadForAWarningTheResultDrops covers a document whose only
// issue under a component is a warning, validated with warnings left out.
func TestRefTrackerIsNotReadForAWarningTheResultDrops(t *testing.T) {
	const spec = `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      summary: Get A
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Used'}
components:
  schemas:
    Used: {type: string, minLength: 5, maxLength: 1}
`
	tests := []struct {
		name            string
		includeWarnings bool
		wantWarnings    int
		wantRead        bool
	}{
		{name: "warnings included", includeWarnings: true, wantWarnings: 1, wantRead: true},
		{name: "warnings left out", includeWarnings: false, wantWarnings: 0, wantRead: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
			require.NoError(t, err)

			v := New()
			v.IncludeWarnings = tt.includeWarnings
			result, err := v.ValidateParsed(*res)
			require.NoError(t, err)

			assert.Empty(t, result.Errors)
			assert.Len(t, result.Warnings, tt.wantWarnings)
			assert.Equal(t, tt.wantWarnings, result.WarningCount)
			assert.Equal(t, tt.wantRead, v.refTracker.built)
		})
	}
}

// TestRefTrackerMatchesAPerOperationSearch compares the tracker with a plain
// depth-first search from each operation, over generated documents whose schemas
// reference each other at random, cycles and unreferenced schemas included.
func TestRefTrackerMatchesAPerOperationSearch(t *testing.T) {
	for seed := range uint64(20) {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(seed, 811))
			numOps := 2 + rng.IntN(7)
			numSchemas := 3 + rng.IntN(13)
			schemaName := func(i int) string { return fmt.Sprintf("S%d", i) }
			ref := func(i int) *parser.Schema { return &parser.Schema{Ref: "#/components/schemas/" + schemaName(i)} }

			// edges[i] lists the schemas schema i references; opRefs[o] the ones
			// operation o references.
			edges := make([][]int, numSchemas)
			schemas := make(map[string]*parser.Schema, numSchemas)
			for i := range numSchemas {
				schema := &parser.Schema{Type: "object", Properties: map[string]*parser.Schema{}}
				for j := range numSchemas {
					if rng.IntN(numSchemas) == 0 {
						edges[i] = append(edges[i], j)
						schema.Properties[fmt.Sprintf("p%d", j)] = ref(j)
					}
				}
				if schema.Properties["p0"] == nil {
					schema.Properties["p0"] = &parser.Schema{Type: "string"}
				}
				schemas[schemaName(i)] = schema
			}

			opRefs := make([][]int, numOps)
			paths := make(parser.Paths, numOps)
			for o := range numOps {
				op := &parser.Operation{
					OperationID: fmt.Sprintf("op%d", o),
					Responses:   &parser.Responses{Codes: map[string]*parser.Response{}},
				}
				for j := range numSchemas {
					if rng.IntN(numSchemas) != 0 {
						continue
					}
					opRefs[o] = append(opRefs[o], j)
					switch rng.IntN(3) {
					case 0:
						op.Parameters = append(op.Parameters, &parser.Parameter{Name: fmt.Sprintf("q%d", j), In: parser.ParamInQuery, Schema: ref(j)})
					case 1:
						op.Responses.Codes[fmt.Sprintf("2%02d", j)] = &parser.Response{Content: map[string]*parser.MediaType{"application/json": {Schema: ref(j)}}}
					default:
						if op.RequestBody == nil {
							op.RequestBody = &parser.RequestBody{Content: map[string]*parser.MediaType{"application/json": {Schema: &parser.Schema{}}}}
						}
						body := op.RequestBody.Content["application/json"].Schema
						body.AllOf = append(body.AllOf, ref(j))
					}
				}
				paths[fmt.Sprintf("/op%02d", o)] = &parser.PathItem{Get: op}
			}
			doc := &parser.OAS3Document{
				OpenAPI:    "3.0.3",
				Paths:      paths,
				Components: &parser.Components{Schemas: schemas},
			}

			// reaches[o][s] says whether operation o reaches schema s.
			reaches := make([][]bool, numOps)
			for o := range numOps {
				reaches[o] = make([]bool, numSchemas)
				stack := slices.Clone(opRefs[o])
				for len(stack) > 0 {
					s := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					if reaches[o][s] {
						continue
					}
					reaches[o][s] = true
					stack = append(stack, edges[s]...)
				}
			}

			// The second round asks under a property, which reaches the answer the
			// first round cached through the longest-prefix match.
			tracker := newRefTrackerOAS3(doc)
			for _, under := range []string{"", ".properties.p0"} {
				for s := range numSchemas {
					count, lowest := 0, -1
					for o := range numOps {
						if reaches[o][s] {
							count++
							if lowest < 0 {
								lowest = o
							}
						}
					}
					want := issues.OperationContext{IsReusableComponent: true, AdditionalRefs: -1}
					if count > 0 {
						want = issues.OperationContext{
							Method:              "GET",
							Path:                fmt.Sprintf("/op%02d", lowest),
							OperationID:         fmt.Sprintf("op%d", lowest),
							IsReusableComponent: true,
							AdditionalRefs:      count - 1,
						}
					}
					issuePath := "components.schemas." + schemaName(s) + under
					ctx := tracker.getOperationContext(issuePath, doc)
					require.NotNil(t, ctx, issuePath)
					require.Equal(t, want, *ctx, issuePath)
				}
			}
		})
	}
}

// twoComponents has Both, used by two operations, and OnlyC, used by one.
const twoComponents = `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Both'}
  /b:
    get:
      operationId: getB
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Both'}
  /c:
    get:
      operationId: getC
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/OnlyC'}
components:
  schemas:
    Both:
      properties:
        id: {type: string}
    OnlyC:
      properties:
        id: {type: string}
`

// TestRefTrackerRepeatedLookups asks one tracker about two components in turn,
// on the component and under it, so each search starts from what the one before
// left behind.
func TestRefTrackerRepeatedLookups(t *testing.T) {
	tracker, doc := trackerFor(t, twoComponents)
	both := issues.OperationContext{Method: "GET", Path: "/a", OperationID: "getA", IsReusableComponent: true, AdditionalRefs: 1}
	onlyC := issues.OperationContext{Method: "GET", Path: "/c", OperationID: "getC", IsReusableComponent: true, AdditionalRefs: 0}
	for _, lookup := range []struct {
		issuePath string
		want      issues.OperationContext
	}{
		{"components.schemas.Both", both},
		{"components.schemas.OnlyC.properties.id", onlyC},
		{"components.schemas.Both.properties.id", both},
		{"components.schemas.OnlyC", onlyC},
		{"components.schemas.Both", both},
	} {
		ctx := tracker.getOperationContext(lookup.issuePath, doc)
		require.NotNil(t, ctx, lookup.issuePath)
		assert.Equal(t, lookup.want, *ctx, lookup.issuePath)
	}
}

// TestRefTrackerSeenMarksSurviveAGenerationWrap checks that a search made after
// the generation counter wraps does not read an earlier search's marks.
func TestRefTrackerSeenMarksSurviveAGenerationWrap(t *testing.T) {
	tracker, doc := trackerFor(t, twoComponents)
	ctx := tracker.getOperationContext("components.schemas.Both", doc)
	require.NotNil(t, ctx)
	require.Equal(t, 1, ctx.AdditionalRefs)

	tracker.gen = math.MaxUint32
	assert.Len(t, tracker.getOperationsForComponent("components.schemas.Both"), 2)
	assert.Len(t, tracker.getOperationsForComponent("components.schemas.OnlyC"), 1)
}

// TestRefTrackerSurvivesNilEntriesOAS2 reads an OAS 2.0 document built in Go
// with nil entries where a parsed one has none.
func TestRefTrackerSurvivesNilEntriesOAS2(t *testing.T) {
	doc := &parser.OAS2Document{
		Swagger: "2.0",
		Paths: parser.Paths{
			"/nil": nil,
			"/a": &parser.PathItem{
				Parameters: []*parser.Parameter{nil},
				Get: &parser.Operation{
					Parameters: []*parser.Parameter{nil},
					Responses:  &parser.Responses{Codes: map[string]*parser.Response{"200": nil}},
				},
			},
		},
	}
	assert.NotPanics(t, func() {
		newRefTrackerOAS2(doc).build()
	})
}
