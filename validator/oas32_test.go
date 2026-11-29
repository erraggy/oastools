package validator

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// TestOAS32XMLNodeType covers the XML Object rules. The coexistence rules are
// errors rather than warnings because the 3.2 fixed fields table says of both
// attribute and wrapped: "If nodeType is present, this field MUST NOT be
// present."
func TestOAS32XMLNodeType(t *testing.T) {
	tests := []struct {
		name       string
		spec       string
		wantErrors []string
	}{
		{
			name: "nodeType with attribute",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths: {}
components:
  schemas:
    Pet:
      type: string
      xml: {nodeType: attribute, attribute: true}
`,
			wantErrors: []string{
				"components.schemas.Pet.xml: XML attribute must not be present when nodeType is present",
			},
		},
		{
			name: "nodeType with wrapped",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths: {}
components:
  schemas:
    Pets:
      type: array
      items: {type: string}
      xml: {nodeType: element, wrapped: true}
`,
			wantErrors: []string{
				"components.schemas.Pets.xml: XML wrapped must not be present when nodeType is present",
			},
		},
		{
			name: "invalid nodeType value",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths: {}
components:
  schemas:
    Pet:
      type: string
      xml: {nodeType: elemental}
`,
			wantErrors: []string{
				`components.schemas.Pet.xml: Invalid XML nodeType "elemental"`,
			},
		},
		{
			name: "nodeType is rejected before 3.2",
			spec: `
openapi: 3.1.0
info: {title: T, version: "1.0.0"}
paths: {}
components:
  schemas:
    Pet:
      type: string
      xml: {nodeType: attribute}
`,
			wantErrors: []string{
				"components.schemas.Pet.xml: XML nodeType is only supported in OAS 3.2+",
			},
		},
		{
			name: "each legal nodeType value is accepted",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths: {}
components:
  schemas:
    A: {type: string, xml: {nodeType: element}}
    B: {type: string, xml: {nodeType: attribute}}
    C: {type: string, xml: {nodeType: text}}
    D: {type: string, xml: {nodeType: cdata}}
    E: {type: string, xml: {nodeType: none}}
`,
			wantErrors: nil,
		},
		{
			// The deprecated bools remain legal on their own — nothing here makes
			// a pre-3.2 document invalid.
			name: "attribute and wrapped without nodeType stay legal",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths: {}
components:
  schemas:
    Pets:
      type: array
      items: {type: string}
      xml: {wrapped: true}
`,
			wantErrors: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertErrorsMatch(t, validationErrors(t, tt.spec), tt.wantErrors)
		})
	}
}

// TestOAS32DiscriminatorDefaultMapping covers the conditional requirement:
// "when defined as an optional property the Discriminator Object MUST include a
// defaultMapping field".
//
// The controls matter more than the positive case here. The rule is only reported
// where optionality is locally provable, so the cases that must stay silent are
// what keep it from firing on correct documents.
func TestOAS32DiscriminatorDefaultMapping(t *testing.T) {
	tests := []struct {
		name       string
		spec       string
		wantErrors []string
	}{
		{
			name: "optional discriminating property without defaultMapping",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths: {}
components:
  schemas:
    Pet:
      type: object
      properties:
        petType: {type: string}
      discriminator:
        propertyName: petType
`,
			wantErrors: []string{
				"components.schemas.Pet.discriminator: Discriminator must include defaultMapping " +
					"because the discriminating property 'petType' is optional",
			},
		},
		{
			name: "required discriminating property needs no defaultMapping",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths: {}
components:
  schemas:
    Pet:
      type: object
      required: [petType]
      properties:
        petType: {type: string}
      discriminator:
        propertyName: petType
`,
			wantErrors: nil,
		},
		{
			name: "optional property with defaultMapping is satisfied",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths: {}
components:
  schemas:
    Pet:
      type: object
      properties:
        petType: {type: string}
      discriminator:
        propertyName: petType
        defaultMapping: OtherPet
    OtherPet: {type: object}
`,
			wantErrors: nil,
		},
		{
			// The common oneOf shape: the discriminating property is declared in
			// the subschemas, so its optionality is not knowable here. Staying
			// silent is deliberate — guessing would flag correct documents.
			name: "property declared only in subschemas is not reported",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths: {}
components:
  schemas:
    Pet:
      oneOf:
        - $ref: '#/components/schemas/Dog'
      discriminator:
        propertyName: petType
    Dog:
      type: object
      required: [petType]
      properties:
        petType: {type: string}
`,
			wantErrors: nil,
		},
		{
			name: "defaultMapping is rejected before 3.2",
			spec: `
openapi: 3.1.0
info: {title: T, version: "1.0.0"}
paths: {}
components:
  schemas:
    Pet:
      type: object
      required: [petType]
      properties:
        petType: {type: string}
      discriminator:
        propertyName: petType
        defaultMapping: OtherPet
    OtherPet: {type: object}
`,
			wantErrors: []string{
				"components.schemas.Pet.discriminator: discriminator defaultMapping is only supported in OAS 3.2+",
			},
		},
		{
			// A 3.0/3.1 document with an optional discriminating property must not
			// be told to add a field its version does not have.
			name: "the requirement does not apply before 3.2",
			spec: `
openapi: 3.1.0
info: {title: T, version: "1.0.0"}
paths: {}
components:
  schemas:
    Pet:
      type: object
      properties:
        petType: {type: string}
      discriminator:
        propertyName: petType
`,
			wantErrors: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertErrorsMatch(t, validationErrors(t, tt.spec), tt.wantErrors)
		})
	}
}

// TestOAS32QueryStringParam covers the three constraints on in: "querystring",
// including the path-item interaction the spec spells out as "in the same
// operation (or in the operation's path-item)".
func TestOAS32QueryStringParam(t *testing.T) {
	tests := []struct {
		name       string
		spec       string
		wantErrors []string
	}{
		{
			name: "querystring with content is legal",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths:
  /search:
    get:
      operationId: search
      parameters:
        - name: q
          in: querystring
          content:
            application/x-www-form-urlencoded:
              schema: {type: object}
      responses:
        "200": {description: OK}
`,
			wantErrors: nil,
		},
		{
			name: "querystring using schema instead of content",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths:
  /search:
    get:
      operationId: search
      parameters:
        - name: q
          in: querystring
          schema: {type: string}
      responses:
        "200": {description: OK}
`,
			wantErrors: []string{
				"paths./search.get.parameters[0]: A querystring parameter must be specified using the content field",
				"paths./search.get.parameters[0]: A querystring parameter must not use schema",
			},
		},
		{
			name: "querystring with style is rejected",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths:
  /search:
    get:
      operationId: search
      parameters:
        - name: q
          in: querystring
          style: form
          content:
            application/x-www-form-urlencoded:
              schema: {type: object}
      responses:
        "200": {description: OK}
`,
			wantErrors: []string{
				"paths./search.get.parameters[0]: A querystring parameter must not use style",
			},
		},
		{
			name: "two querystring parameters in one operation",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths:
  /search:
    get:
      operationId: search
      parameters:
        - name: a
          in: querystring
          content:
            application/x-www-form-urlencoded: {schema: {type: object}}
        - name: b
          in: querystring
          content:
            application/x-www-form-urlencoded: {schema: {type: object}}
      responses:
        "200": {description: OK}
`,
			wantErrors: []string{
				"paths./search.get: A querystring parameter must not appear more than once, but 2 were found",
			},
		},
		{
			name: "querystring alongside query in the same operation",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths:
  /search:
    get:
      operationId: search
      parameters:
        - name: a
          in: querystring
          content:
            application/x-www-form-urlencoded: {schema: {type: object}}
        - name: limit
          in: query
          schema: {type: integer}
      responses:
        "200": {description: OK}
`,
			wantErrors: []string{
				"paths./search.get: A querystring parameter must not appear alongside any 'in: query' parameter",
			},
		},
		{
			// The interaction the spec's "or in the operation's path-item" clause
			// exists for: neither list contains both, but the effective list does.
			name: "path-item query with operation querystring conflicts",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths:
  /search:
    parameters:
      - name: limit
        in: query
        schema: {type: integer}
    get:
      operationId: search
      parameters:
        - name: a
          in: querystring
          content:
            application/x-www-form-urlencoded: {schema: {type: object}}
      responses:
        "200": {description: OK}
`,
			wantErrors: []string{
				"paths./search.get: A querystring parameter must not appear alongside any 'in: query' parameter",
			},
		},
		{
			// A conflict wholly inside the path item's own list is reported once
			// against the path item, not repeated for each of its operations.
			name: "a path-item-only conflict is reported once",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths:
  /search:
    parameters:
      - name: limit
        in: query
        schema: {type: integer}
      - name: a
        in: querystring
        content:
          application/x-www-form-urlencoded: {schema: {type: object}}
    get:
      operationId: search
      responses:
        "200": {description: OK}
    post:
      operationId: searchPost
      responses:
        "200": {description: OK}
`,
			wantErrors: []string{
				"paths./search: A querystring parameter must not appear alongside any 'in: query' parameter",
			},
		},
		{
			// These tests parse with ValidateStructure disabled, so the parser's own
			// rejection of in: "querystring" below 3.2 does not fire here and the
			// validator's 3.2 rules are gated off. TestQueryStringLocationVersionGate
			// covers the version enforcement on the normal parse path.
			name: "the querystring rules do not run below 3.2",
			spec: `
openapi: 3.1.0
info: {title: T, version: "1.0.0"}
paths:
  /search:
    get:
      operationId: search
      parameters:
        - name: q
          in: querystring
          schema: {type: string}
      responses:
        "200": {description: OK}
`,
			wantErrors: nil,
		},
		{
			// Plain query parameters must be unaffected — the rule only triggers
			// when a querystring parameter is present.
			name: "several query parameters without querystring stay legal",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths:
  /search:
    get:
      operationId: search
      parameters:
        - name: limit
          in: query
          schema: {type: integer}
        - name: offset
          in: query
          schema: {type: integer}
      responses:
        "200": {description: OK}
`,
			wantErrors: nil,
		},
		{
			name: "querystring in a reusable path item is checked too",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths: {}
components:
  pathItems:
    Search:
      get:
        operationId: search
        parameters:
          - name: q
            in: querystring
            schema: {type: string}
        responses:
          "200": {description: OK}
`,
			wantErrors: []string{
				"components.pathItems.Search.get.parameters[0]: A querystring parameter must be specified using the content field",
				"components.pathItems.Search.get.parameters[0]: A querystring parameter must not use schema",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertErrorsMatch(t, validationErrors(t, tt.spec), tt.wantErrors)
		})
	}
}

// TestOAS32AllFieldsFixtureIsValid pins that the shared 3.2 fixture is a valid
// document.
//
// parser and converter both build on it, and both reach it through the parser's
// structure validation, which does not check the Components key charset. So a
// `components.mediaTypes` key of `application/jsonl` passed every test in both
// packages while making the fixture an invalid document.
//
// That key is the easy mistake to make twice: the same string is legal as a
// `content` key, which the fixture still uses, because there it names a media
// type. Under `components` it names a component, and the allowlist has no slash.
// The check lives here because parser cannot import validator.
//
// https://spec.openapis.org/oas/v3.2.0.html#components-object
func TestOAS32AllFieldsFixtureIsValid(t *testing.T) {
	for _, path := range []string{
		"../testdata/oas32-all-fields.yaml",
		"../testdata/oas32-all-fields.json",
	} {
		t.Run(filepath.Base(path), func(t *testing.T) {
			result, err := New().Validate(path)
			require.NoError(t, err)
			assert.Empty(t, result.Errors,
				"the full-field fixture must itself be a valid OAS 3.2 document")
		})
	}
}

// TestCustomMethodPathsUseTheDocumentSpelling pins how a custom OAS 3.2 method is
// named in a reported path. The document spells it under `additionalOperations`,
// so a path built from the flat map [parser.GetOperations] returns would lead
// nowhere in the document, and would disagree with the walks that already name it
// that way. Every rule that builds an operation path has to agree, in each place a
// path item appears.
func TestCustomMethodPathsUseTheDocumentSpelling(t *testing.T) {
	const spec = `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /pets/{id}:
    get:
      operationId: dup
      description: d
      parameters:
        - {name: id, in: path, required: true, schema: {type: string}}
      responses:
        "200": {description: ok}
    additionalOperations:
      PURGE:
        operationId: dup
        description: d
        security:
          - undefinedScheme: []
        parameters:
          - {name: id, in: path, schema: {type: string}}
          - $ref: '#/components/parameters/Missing'
          - {name: q, in: query, schema: {type: string}, example: 1, examples: {a: {value: 2}}}
        responses:
          "99": {description: ok}
webhooks:
  hook:
    additionalOperations:
      PURGE:
        description: d
        parameters:
          - {name: q, in: query, schema: {type: string}, example: 1, examples: {a: {value: 2}}}
        responses:
          "99": {description: ok}
components:
  pathItems:
    Shared:
      additionalOperations:
        PURGE:
          description: d
          responses:
            "99": {description: ok}
`
	result := validateSpec(t, spec)

	// Each rule is named by what it says, and the path it reports is checked whole.
	want := []struct{ message, path string }{
		{"Invalid HTTP status code", "paths./pets/{id}.additionalOperations.PURGE.responses.99"},
		{"Invalid HTTP status code", "webhooks.hook.additionalOperations.PURGE.responses.99"},
		{"Invalid HTTP status code", "components.pathItems.Shared.additionalOperations.PURGE.responses.99"},
		{"Path parameters must have required: true", "paths./pets/{id}.additionalOperations.PURGE.parameters[0]"},
		{"does not resolve to a valid component", "paths./pets/{id}.additionalOperations.PURGE.parameters[1]"},
		{"must not have both example and examples", "paths./pets/{id}.additionalOperations.PURGE.parameters[2]"},
		{"must not have both example and examples", "webhooks.hook.additionalOperations.PURGE.parameters[0]"},
		{"references undefined security scheme", "paths./pets/{id}.additionalOperations.PURGE.security[0].undefinedScheme"},
	}
	for _, w := range want {
		found := false
		for _, e := range result.Errors {
			if strings.Contains(e.Message, w.message) && e.Path == w.path {
				found = true
				break
			}
		}
		assert.True(t, found, "no %q error at %s; paths with that message: %v", w.message, w.path, pathsWith(result, w.message))
	}

	// Which of the two operations carries the error depends on map order, so the
	// duplicate operationId is checked for the spelling wherever it appears.
	var duplicate *ValidationError
	for i, e := range result.Errors {
		if strings.Contains(e.Message, "Duplicate operationId 'dup'") {
			duplicate = &result.Errors[i]
			break
		}
	}
	require.NotNil(t, duplicate, "the duplicate operationId should be reported")
	assert.Contains(t, duplicate.Path+" "+duplicate.Message, "additionalOperations.PURGE",
		"the duplicate operationId names the custom method as the document spells it")

	// And nothing the validator reports names the method the flat way.
	for _, e := range result.Errors {
		if e.Path == "document" {
			continue // the parser's own structure check, which is not this rule's
		}
		for _, field := range []string{e.Path, e.Message} {
			flat := strings.ReplaceAll(field, "additionalOperations.PURGE", "")
			assert.NotContains(t, flat, ".PURGE", "flat custom method spelling in %q", field)
		}
	}
}

func pathsWith(result *ValidationResult, message string) []string {
	var paths []string
	for _, e := range result.Errors {
		if strings.Contains(e.Message, message) {
			paths = append(paths, e.Path)
		}
	}
	return paths
}

// TestOperationPathSegment pins the segment that names one operation of a path
// item: a custom method is spelled under additionalOperations and a standard one
// is not. The operation GetOperations returned decides it, not the key alone.
func TestOperationPathSegment(t *testing.T) {
	get := &parser.Operation{}
	purge := &parser.Operation{}
	dotted := &parser.Operation{}
	shadow := &parser.Operation{}
	item := &parser.PathItem{
		Get:                  get,
		AdditionalOperations: map[string]*parser.Operation{"PURGE": purge, "M.X": dotted, "get": shadow},
	}

	assert.Equal(t, "additionalOperations.PURGE", operationPathSegment(item, "PURGE", purge))
	assert.Equal(t, "additionalOperations.M.X", operationPathSegment(item, "M.X", dotted), "a method name may hold a dot")
	assert.Equal(t, "get", operationPathSegment(item, "get", get),
		"the standard operation under a key an additionalOperations entry also uses, as GetOperations returns it below 3.2")
	assert.Equal(t, "additionalOperations.get", operationPathSegment(item, "get", shadow),
		"the additional entry that replaced the standard one, as GetOperations returns it at 3.2")
	assert.Equal(t, "post", operationPathSegment(item, "post", &parser.Operation{}), "a key the item holds no custom method for")
	assert.Equal(t, "PURGE", operationPathSegment(item, "PURGE", nil), "no operation to compare")
	assert.Equal(t, "get", operationPathSegment(&parser.PathItem{}, "get", get), "no additionalOperations at all")
	assert.Equal(t, "get", operationPathSegment(nil, "get", get), "no path item")
}

// TestStandardMethodKeepsItsSpellingBeforeCustomMethodsExist covers a path item
// that holds both a standard operation and an additionalOperations entry under
// the same key. Below 3.2 parser.GetOperations ignores additionalOperations, so
// the operation a rule sees under that key is the standard one, and the path it
// reports must say so, not name an additionalOperations entry the walk never saw.
func TestStandardMethodKeepsItsSpellingBeforeCustomMethodsExist(t *testing.T) {
	const spec = `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: dup
      description: d
      responses:
        "200": {description: ok}
    post:
      operationId: dup
      description: d
      responses:
        "200": {description: ok}
    additionalOperations:
      get:
        operationId: other
        description: d
        responses:
          "200": {description: ok}
`
	result := validateSpec(t, spec)

	var duplicate *ValidationError
	for i, e := range result.Errors {
		if strings.Contains(e.Message, "Duplicate operationId 'dup'") {
			duplicate = &result.Errors[i]
			break
		}
	}
	require.NotNil(t, duplicate, "the duplicate operationId should be reported")
	assert.NotContains(t, duplicate.Path+" "+duplicate.Message, "additionalOperations",
		"both operations are standard ones, and 3.1 does not read additionalOperations")
}
