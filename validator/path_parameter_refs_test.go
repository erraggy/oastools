package validator

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// validationErrors returns every error from validating spec, formatted as
// "path: message".
//
// It deliberately does not filter. An earlier version returned only messages
// containing "not declared in parameters" and asserted that set was empty,
// which cannot distinguish "correctly silent" from "wrongly silent" — any other
// error in the same document was invisible to it. That blind spot let a real
// regression pass: a parameter $ref pointing at a wrong-kind component
// suppressed the undeclared error, and the filtered assertion still went green.
// Assert on the whole error set so silence has to be earned.
func validationErrors(t *testing.T, spec string) []string {
	t.Helper()

	p := parser.New()
	p.ValidateStructure = false // focus on validator behavior, not parser structure checks
	parseResult, err := p.ParseBytes([]byte(spec))
	require.NoError(t, err, "test spec should parse")

	v := New()
	v.IncludeWarnings = true
	result, err := v.ValidateParsed(*parseResult)
	require.NoError(t, err)

	messages := make([]string, 0, len(result.Errors))
	for _, e := range result.Errors {
		messages = append(messages, e.Path+": "+e.Message)
	}
	return messages
}

// assertErrorsMatch checks that errs contains exactly one error per entry in
// wantSubstrings, matched by substring, and nothing else. Passing an empty
// wantSubstrings asserts the document is completely clean.
func assertErrorsMatch(t *testing.T, errs []string, wantSubstrings []string) {
	t.Helper()

	assert.Len(t, errs, len(wantSubstrings), "unexpected error count; got: %v", errs)
	for _, want := range wantSubstrings {
		matched := false
		for _, got := range errs {
			if strings.Contains(got, want) {
				matched = true
				break
			}
		}
		assert.True(t, matched, "expected an error containing %q; got: %v", want, errs)
	}
}

func TestPathParameterConsistency_ReferencedParameters(t *testing.T) {
	tests := []struct {
		name string
		spec string
		// wantErrors lists a substring per expected error. Empty means the
		// document must validate completely clean — not merely free of
		// undeclared-parameter errors.
		wantErrors []string
	}{
		{
			// Issue #374, reported against OAS 2.0: the parameter lives in the
			// document root's `parameters` and is referenced from the path item.
			name: "OAS 2.0 path-item level $ref to root parameters",
			spec: `
swagger: "2.0"
info: {title: Test, version: "1.0.0"}
parameters:
  petIdParam: {name: petId, in: path, required: true, type: string}
paths:
  /pets/{petId}:
    parameters:
      - $ref: '#/parameters/petIdParam'
    get:
      responses: {"200": {description: OK}}
`,
		},
		{
			name: "OAS 2.0 operation level $ref to root parameters",
			spec: `
swagger: "2.0"
info: {title: Test, version: "1.0.0"}
parameters:
  petIdParam: {name: petId, in: path, required: true, type: string}
paths:
  /pets/{petId}:
    get:
      parameters:
        - $ref: '#/parameters/petIdParam'
      responses: {"200": {description: OK}}
`,
		},
		{
			name: "OAS 3.0 path-item level $ref to components",
			spec: `
openapi: 3.0.3
info: {title: Test, version: "1.0.0"}
components:
  parameters:
    petIdParam: {name: petId, in: path, required: true, schema: {type: string}}
paths:
  /pets/{petId}:
    parameters:
      - $ref: '#/components/parameters/petIdParam'
    get:
      responses: {"200": {description: OK}}
`,
		},
		{
			name: "OAS 3.1 operation level $ref to components",
			spec: `
openapi: 3.1.0
info: {title: Test, version: "1.0.0"}
components:
  parameters:
    petIdParam: {name: petId, in: path, required: true, schema: {type: string}}
paths:
  /pets/{petId}:
    get:
      parameters:
        - $ref: '#/components/parameters/petIdParam'
      responses: {"200": {description: OK}}
`,
		},
		{
			// A path item's parameters apply to every operation it contains,
			// which is the "Operations contained within" half of the report.
			name: "path-item $ref covers every operation in the item",
			spec: `
openapi: 3.0.3
info: {title: Test, version: "1.0.0"}
components:
  parameters:
    petIdParam: {name: petId, in: path, required: true, schema: {type: string}}
paths:
  /pets/{petId}:
    parameters:
      - $ref: '#/components/parameters/petIdParam'
    get:
      responses: {"200": {description: OK}}
    put:
      responses: {"200": {description: OK}}
    delete:
      responses: {"204": {description: No Content}}
`,
		},
		{
			name: "multiple template parameters split across levels",
			spec: `
openapi: 3.0.3
info: {title: Test, version: "1.0.0"}
components:
  parameters:
    ownerIdParam: {name: ownerId, in: path, required: true, schema: {type: string}}
    petIdParam: {name: petId, in: path, required: true, schema: {type: string}}
paths:
  /owners/{ownerId}/pets/{petId}:
    parameters:
      - $ref: '#/components/parameters/ownerIdParam'
    get:
      parameters:
        - $ref: '#/components/parameters/petIdParam'
      responses: {"200": {description: OK}}
`,
		},
		{
			// A reusable definition may itself be a $ref; the chain is followed,
			// and the alias itself is clean. validateOAS3Components skips $ref
			// entries rather than telling a pure alias it needs a schema or
			// content — a reference carries neither by design.
			name: "chained $ref between component parameters",
			spec: `
openapi: 3.0.3
info: {title: Test, version: "1.0.0"}
components:
  parameters:
    aliasParam: {$ref: '#/components/parameters/petIdParam'}
    petIdParam: {name: petId, in: path, required: true, schema: {type: string}}
paths:
  /pets/{petId}:
    get:
      parameters:
        - $ref: '#/components/parameters/aliasParam'
      responses: {"200": {description: OK}}
`,
			wantErrors: nil,
		},
		{
			// An unresolvable $ref is unknown, not empty: it may well declare
			// the missing name, so no undeclared-parameter error is reported.
			// External refs are the ONE cause of unresolvability that stays
			// silent by design — every other cause is reported by some check.
			name: "external $ref suppresses the undeclared error",
			spec: `
openapi: 3.0.3
info: {title: Test, version: "1.0.0"}
paths:
  /pets/{petId}:
    get:
      parameters:
        - $ref: 'shared.yaml#/components/parameters/petIdParam'
      responses: {"200": {description: OK}}
`,
		},
		{
			// Still a real defect, still reported.
			name: "genuinely undeclared path parameter still errors",
			spec: `
openapi: 3.0.3
info: {title: Test, version: "1.0.0"}
paths:
  /pets/{petId}:
    get:
      responses: {"200": {description: OK}}
`,
			wantErrors: []string{"Path template references parameter '{petId}' but it is not declared in parameters"},
		},
		{
			name: "OAS 2.0 genuinely undeclared path parameter still errors",
			spec: `
swagger: "2.0"
info: {title: Test, version: "1.0.0"}
paths:
  /pets/{petId}:
    get:
      responses: {"200": {description: OK}}
`,
			wantErrors: []string{"Path template references parameter '{petId}' but it is not declared in parameters"},
		},
		{
			// The $ref resolves, but to a query parameter, so the path
			// template parameter really is undeclared.
			name: "$ref to a non-path parameter still errors",
			spec: `
openapi: 3.0.3
info: {title: Test, version: "1.0.0"}
components:
  parameters:
    limitParam: {name: limit, in: query, schema: {type: integer}}
paths:
  /pets/{petId}:
    get:
      parameters:
        - $ref: '#/components/parameters/limitParam'
      responses: {"200": {description: OK}}
`,
			wantErrors: []string{"Path template references parameter '{petId}' but it is not declared in parameters"},
		},
		{
			// REGRESSION GUARD. A $ref naming a component that exists but is not
			// a parameter is accepted by validateRef — validRefs is one flat set
			// across all component kinds — and is unresolvable to the parameter
			// resolver, which suppresses the undeclared-parameter check. Before
			// validateParameterRefKinds existed, this document validated clean
			// while erroring on main: a false positive traded for a false negative.
			name: "OAS 3.x $ref to a schema in a parameter slot is reported",
			spec: `
openapi: 3.0.3
info: {title: Test, version: "1.0.0"}
components:
  schemas: {PetId: {type: string}}
paths:
  /pets/{petId}:
    get:
      parameters:
        - $ref: '#/components/schemas/PetId'
      responses: {"200": {description: OK}}
`,
			wantErrors: []string{"$ref '#/components/schemas/PetId' resolves to a component that is not a parameter definition"},
		},
		{
			name: "OAS 2.0 $ref to a definition in a parameter slot is reported",
			spec: `
swagger: "2.0"
info: {title: Test, version: "1.0.0"}
definitions: {PetId: {type: string}}
paths:
  /pets/{petId}:
    get:
      parameters:
        - $ref: '#/definitions/PetId'
      responses: {"200": {description: OK}}
`,
			wantErrors: []string{"$ref '#/definitions/PetId' resolves to a component that is not a parameter definition"},
		},
		{
			// Same defect at path-item level, which applies to every operation.
			name: "wrong-kind $ref at path-item level is reported once",
			spec: `
openapi: 3.0.3
info: {title: Test, version: "1.0.0"}
components:
  schemas: {PetId: {type: string}}
paths:
  /pets/{petId}:
    parameters:
      - $ref: '#/components/schemas/PetId'
    get:
      responses: {"200": {description: OK}}
    put:
      responses: {"200": {description: OK}}
`,
			wantErrors: []string{"paths./pets/{petId}.parameters[0]: $ref '#/components/schemas/PetId' resolves to a component that is not a parameter definition"},
		},
		{
			// REGRESSION GUARD. The wrong-kind ref sits one hop DOWN, on the
			// definition rather than at the use site. The use site defers to the
			// definition because the ref does name a parameter; reference
			// validation accepts the schema because it exists; and the failed
			// resolution suppresses the undeclared check. Without a check over
			// the definitions themselves, the document validates clean.
			//
			// The alias carries a schema so the pre-existing "schema or content"
			// false positive cannot mask the result.
			name: "definition aliasing a non-parameter is reported at the definition",
			spec: `
openapi: 3.0.3
info: {title: Test, version: "1.0.0"}
components:
  schemas: {PetId: {type: string}}
  parameters:
    aliasParam: {$ref: '#/components/schemas/PetId', schema: {type: string}}
paths:
  /pets/{petId}:
    get:
      parameters:
        - $ref: '#/components/parameters/aliasParam'
      responses: {"200": {description: OK}}
`,
			wantErrors: []string{"components.parameters.aliasParam: $ref '#/components/schemas/PetId' resolves to a component that is not a parameter definition"},
		},
		{
			name: "OAS 2.0 definition aliasing a non-parameter is reported at the definition",
			spec: `
swagger: "2.0"
info: {title: Test, version: "1.0.0"}
definitions: {PetId: {type: string}}
parameters:
  aliasParam: {$ref: '#/definitions/PetId', type: string}
paths:
  /pets/{petId}:
    get:
      parameters:
        - $ref: '#/parameters/aliasParam'
      responses: {"200": {description: OK}}
`,
			wantErrors: []string{"parameters.aliasParam: $ref '#/definitions/PetId' resolves to a component that is not a parameter definition"},
		},
		{
			// The defect belongs to the definition, so referencing it from
			// several operations must not multiply the error.
			name: "definition-site wrong-kind is reported once regardless of use count",
			spec: `
openapi: 3.0.3
info: {title: Test, version: "1.0.0"}
components:
  schemas: {PetId: {type: string}}
  parameters:
    aliasParam: {$ref: '#/components/schemas/PetId', schema: {type: string}}
paths:
  /pets/{petId}:
    parameters:
      - $ref: '#/components/parameters/aliasParam'
    get:
      responses: {"200": {description: OK}}
    put:
      responses: {"200": {description: OK}}
    delete:
      responses: {"204": {description: No Content}}
`,
			wantErrors: []string{"components.parameters.aliasParam: $ref '#/components/schemas/PetId' resolves to a component that is not a parameter definition"},
		},
		{
			// REGRESSION GUARD. A cycle is built entirely from references that
			// individually exist, so reference validation has nothing to object
			// to, and every member IS a parameter, so the wrong-kind check skips
			// it. Giving the members a schema also silences the incidental
			// "schema or content" error that used to mask this. Without a cycle
			// check the whole document validates clean.
			name: "reference cycle between parameter definitions is reported",
			spec: `
openapi: 3.0.3
info: {title: Test, version: "1.0.0"}
components:
  parameters:
    loopA: {$ref: '#/components/parameters/loopB', schema: {type: string}}
    loopB: {$ref: '#/components/parameters/loopA', schema: {type: string}}
paths:
  /pets/{petId}:
    get:
      parameters:
        - $ref: '#/components/parameters/loopA'
      responses: {"200": {description: OK}}
`,
			wantErrors: []string{"$ref '#/components/parameters/loopA' leads to a reference cycle between parameter definitions"},
		},
		{
			// Distinct from a cycle: nothing repeats, the chain is just longer
			// than the resolver follows. Reported rather than silently suppressed,
			// since suppression would hide whatever the chain actually declares.
			name: "too-long reference chain is reported, and not called a cycle",
			spec: `
openapi: 3.0.3
info: {title: Test, version: "1.0.0"}
components:
  parameters:
    a1: {$ref: '#/components/parameters/a2', schema: {type: string}}
    a2: {$ref: '#/components/parameters/a3', schema: {type: string}}
    a3: {$ref: '#/components/parameters/a4', schema: {type: string}}
    a4: {$ref: '#/components/parameters/a5', schema: {type: string}}
    a5: {$ref: '#/components/parameters/a6', schema: {type: string}}
    a6: {$ref: '#/components/parameters/a7', schema: {type: string}}
    a7: {$ref: '#/components/parameters/a8', schema: {type: string}}
    a8: {$ref: '#/components/parameters/a9', schema: {type: string}}
    a9: {$ref: '#/components/parameters/a10', schema: {type: string}}
    a10: {$ref: '#/components/parameters/a11', schema: {type: string}}
    a11: {$ref: '#/components/parameters/a12', schema: {type: string}}
    a12: {name: petId, in: path, required: true, schema: {type: string}}
paths:
  /pets/{petId}:
    get:
      parameters:
        - $ref: '#/components/parameters/a1'
      responses: {"200": {description: OK}}
`,
			wantErrors: []string{"$ref '#/components/parameters/a1' leads to a parameter reference chain too long to follow"},
		},
		{
			// A ref that DOES name a parameter but whose chain breaks further
			// down is a different defect, and must not be mislabeled wrong-kind.
			// Defines, not Resolve, is what draws that line.
			name: "$ref to a parameter whose own chain is broken is not called wrong-kind",
			spec: `
openapi: 3.0.3
info: {title: Test, version: "1.0.0"}
components:
  parameters:
    aliasParam: {$ref: '#/components/parameters/goneParam'}
paths:
  /pets/{petId}:
    get:
      parameters:
        - $ref: '#/components/parameters/aliasParam'
      responses: {"200": {description: OK}}
`,
			// Only the dangling ref is reported. The alias is not additionally
			// told it needs a schema or content: that check now skips $ref
			// entries, so a broken chain is named once rather than twice.
			wantErrors: []string{
				"components.parameters.aliasParam: $ref '#/components/parameters/goneParam' does not resolve to a location",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertErrorsMatch(t, validationErrors(t, tt.spec), tt.wantErrors)
		})
	}
}

// TestPathParameterConsistency_DanglingRef checks that a broken local $ref is
// reported once, as a broken reference, rather than a second time as a
// misleading "parameter not declared" error. Both version paths suppress the
// second report, so both are covered.
func TestPathParameterConsistency_DanglingRef(t *testing.T) {
	tests := []struct {
		name string
		spec string
	}{
		{
			name: "OAS 2.0 dangling ref into root parameters",
			spec: `
swagger: "2.0"
info: {title: Test, version: "1.0.0"}
parameters: {}
paths:
  /pets/{petId}:
    get:
      parameters:
        - $ref: '#/parameters/missingParam'
      responses: {"200": {description: OK}}
`,
		},
		{
			name: "OAS 3.0 dangling ref into components",
			spec: `
openapi: 3.0.3
info: {title: Test, version: "1.0.0"}
components:
  parameters: {}
paths:
  /pets/{petId}:
    get:
      parameters:
        - $ref: '#/components/parameters/missingParam'
      responses: {"200": {description: OK}}
`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := parser.New()
			p.ValidateStructure = false
			parseResult, err := p.ParseBytes([]byte(tt.spec))
			require.NoError(t, err)

			result, err := New().ValidateParsed(*parseResult)
			require.NoError(t, err)

			var refErrors, undeclaredErrors int
			for _, e := range result.Errors {
				switch {
				case strings.Contains(e.Message, "does not resolve to a location"):
					refErrors++
				case strings.Contains(e.Message, "not declared in parameters"):
					undeclaredErrors++
				}
			}

			assert.Positive(t, refErrors, "the broken $ref itself should be reported")
			assert.Zero(t, undeclaredErrors, "the same defect should not be reported a second time")
		})
	}
}

// TestPathParameterConsistency_OAS2RequiredReportedOncePerPathItem is the OAS
// 2.0 counterpart of TestPathParameterConsistency_RequiredReportedOncePerPathItem.
//
// Swagger 2.0 mandates required: true on path parameters just as OAS 3.x does,
// and both versions run the same check, so both must dedup a path-item
// parameter to a single error rather than repeating it per operation. Three
// operations are declared so a regression to the per-operation placement shows
// up as three errors.
func TestPathParameterConsistency_OAS2RequiredReportedOncePerPathItem(t *testing.T) {
	spec := `
swagger: "2.0"
info: {title: Test, version: "1.0.0"}
paths:
  /pets/{petId}:
    parameters:
      - name: petId
        in: path
        type: string
    get:
      responses: {"200": {description: OK}}
    put:
      responses: {"200": {description: OK}}
    delete:
      responses: {"204": {description: No Content}}
`

	assert.Equal(t, []string{"paths./pets/{petId}.parameters[0]"}, requiredErrorPaths(t, spec),
		"a path-item parameter defect should be reported once, not once per operation")
}

// TestPathParameterConsistency_OAS2RequiredSkippedForRefs is the OAS 2.0
// counterpart of TestPathParameterConsistency_RequiredSkippedForRefs: a
// referenced parameter is reported at its definition in the root-level
// parameters, not at every use site.
func TestPathParameterConsistency_OAS2RequiredSkippedForRefs(t *testing.T) {
	spec := `
swagger: "2.0"
info: {title: Test, version: "1.0.0"}
parameters:
  petIdParam: {name: petId, in: path, type: string}
paths:
  /pets/{petId}:
    parameters:
      - $ref: '#/parameters/petIdParam'
    get:
      responses: {"200": {description: OK}}
    put:
      responses: {"200": {description: OK}}
`

	assert.Equal(t, []string{"parameters.petIdParam"}, requiredErrorPaths(t, spec),
		"the defect belongs to the definition, not to each use site")
}

// TestPathParameterConsistency_OAS2AliasNotRequiredChecked pins the interaction
// between the two halves of issue #378: the definition-site required check must
// not fire on a pure $ref alias. An alias carries no In, so it cannot match
// in: path — this asserts that rather than assuming it.
func TestPathParameterConsistency_OAS2AliasNotRequiredChecked(t *testing.T) {
	spec := `
swagger: "2.0"
info: {title: Test, version: "1.0.0"}
parameters:
  aliasParam: {$ref: '#/parameters/petIdParam'}
  petIdParam: {name: petId, in: path, required: true, type: string}
paths:
  /pets/{petId}:
    get:
      parameters:
        - $ref: '#/parameters/aliasParam'
      responses: {"200": {description: OK}}
`

	assert.Empty(t, requiredErrorPaths(t, spec),
		"a pure $ref alias has no In and must not be treated as a path parameter")
}

// requiredErrorPaths collects the paths of every "required: true" error the
// validator reports for spec, so a test can assert both how many were reported
// and where.
func requiredErrorPaths(t *testing.T, spec string) []string {
	t.Helper()

	p := parser.New()
	p.ValidateStructure = false
	parseResult, err := p.ParseBytes([]byte(spec))
	require.NoError(t, err)

	result, err := New().ValidateParsed(*parseResult)
	require.NoError(t, err)

	var paths []string
	for _, e := range result.Errors {
		if strings.Contains(e.Message, "Path parameters must have required: true") {
			paths = append(paths, e.Path)
		}
	}
	return paths
}

// TestPathParameterConsistency_RequiredReportedOncePerPathItem guards against
// path-item level parameters being re-validated for every operation in the
// item, which produced one identical error per operation.
func TestPathParameterConsistency_RequiredReportedOncePerPathItem(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: Test, version: "1.0.0"}
paths:
  /pets/{petId}:
    parameters:
      - name: petId
        in: path
        schema: {type: string}
    get:
      responses: {"200": {description: OK}}
    put:
      responses: {"200": {description: OK}}
    delete:
      responses: {"204": {description: No Content}}
`

	assert.Equal(t, []string{"paths./pets/{petId}.parameters[0]"}, requiredErrorPaths(t, spec),
		"a path-item parameter defect should be reported once, not once per operation")
}

// TestPathParameterConsistency_RequiredCheckedWithoutOperations pins a
// behavior WIDENING introduced alongside the dedup fix.
//
// The path-item required check previously lived inside the per-operation loop,
// so a path item with parameters but no operations never ran it — such an item
// is legal (it may carry only summary, servers, or a $ref) and its parameters
// are still bound by the rule. Hoisting the check out of that loop means it now
// runs regardless, which can turn a previously-passing document invalid.
//
// The new behavior is correct; this test exists so the widening is deliberate
// and visible rather than an unnoticed side effect of the restructure.
func TestPathParameterConsistency_RequiredCheckedWithoutOperations(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: Test, version: "1.0.0"}
paths:
  /pets/{petId}:
    description: legal path item carrying parameters but no operations
    parameters:
      - name: petId
        in: path
        schema: {type: string}
`

	assertErrorsMatch(t, validationErrors(t, spec), []string{
		"paths./pets/{petId}.parameters[0]: Path parameters must have required: true",
	})
}

// TestPathParameterConsistency_RequiredSkippedForRefs checks that a referenced
// parameter missing required: true is reported at its definition rather than
// at every place it is used.
func TestPathParameterConsistency_RequiredSkippedForRefs(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: Test, version: "1.0.0"}
components:
  parameters:
    petIdParam: {name: petId, in: path, schema: {type: string}}
paths:
  /pets/{petId}:
    parameters:
      - $ref: '#/components/parameters/petIdParam'
    get:
      responses: {"200": {description: OK}}
    put:
      responses: {"200": {description: OK}}
`

	assert.Equal(t, []string{"components.parameters.petIdParam"}, requiredErrorPaths(t, spec),
		"the defect belongs to the definition, not to each use site")
}

// TestParameterListsHoldNoDuplicates covers the rule that a parameter list "MUST
// NOT include duplicated parameters", where a parameter is identified by its
// `name` and `in`. Each list is judged alone: an operation parameter that matches
// a path item one is an override the specification allows, and parameters of the
// same name in different locations are different parameters.
//
// A header parameter's name is compared as HTTP compares it, in every version:
// `X-Trace` and `x-trace` are one header on the wire. The 3.x text says so for
// header parameters, and OAS 2.0 is silent on header case, not opposed to it.
// Every other location compares names exactly. Redocly and Spectral compare
// exactly everywhere; the specification outranks them here.
func TestParameterListsHoldNoDuplicates(t *testing.T) {
	const head30 = `
openapi: 3.0.3
info: {title: t, version: "1"}
`
	tests := []struct {
		name       string
		spec       string
		wantErrors []string // a substring per expected error; empty means completely clean
	}{
		{
			name: "3.0 a path item list and an operation list, one duplicate each",
			spec: head30 + `
paths:
  /pets:
    parameters:
      - {name: limit, in: query, schema: {type: integer}}
      - {name: limit, in: query, schema: {type: string}}
    get:
      description: d
      parameters:
        - $ref: '#/components/parameters/Trace'
        - {name: X-Trace, in: header, schema: {type: string}}
      responses:
        "200": {description: ok}
components:
  parameters:
    Trace: {name: X-Trace, in: header, schema: {type: string}}
`,
			wantErrors: []string{
				"paths./pets.parameters[1]: Duplicate parameter 'limit' in 'query'",
				"paths./pets.get.parameters[1]: Duplicate parameter 'X-Trace' in 'header'",
			},
		},
		{
			name: "3.0 two references to the same parameter",
			spec: head30 + `
paths:
  /pets:
    get:
      description: d
      parameters:
        - $ref: '#/components/parameters/Limit'
        - $ref: '#/components/parameters/Limit'
      responses:
        "200": {description: ok}
components:
  parameters:
    Limit: {name: limit, in: query, schema: {type: integer}}
`,
			wantErrors: []string{"paths./pets.get.parameters[1]: Duplicate parameter 'limit' in 'query'"},
		},
		{
			name: "3.0 a reference whose pointer is percent-encoded names the same parameter",
			spec: head30 + `
paths:
  /pets:
    get:
      description: d
      parameters:
        - {name: limit, in: query, schema: {type: integer}}
        - $ref: '#%2Fcomponents%2Fparameters%2FLimit'
      responses:
        "200": {description: ok}
components:
  parameters:
    Limit: {name: limit, in: query, schema: {type: integer}}
`,
			wantErrors: []string{"paths./pets.get.parameters[1]: Duplicate parameter 'limit' in 'query'"},
		},
		{
			name: "3.0 a reference that begins with an escaped hash is a relative file, not a local pointer",
			spec: head30 + `
paths:
  /pets:
    get:
      description: d
      parameters:
        - {name: limit, in: query, schema: {type: integer}}
        - $ref: '%23/components/parameters/Limit'
      responses:
        "200": {description: ok}
components:
  parameters:
    Limit: {name: limit, in: query, schema: {type: integer}}
`,
		},
		{
			name: "3.0 an operation parameter overrides a path item one",
			spec: head30 + `
paths:
  /pets:
    parameters:
      - {name: limit, in: query, schema: {type: integer}}
    get:
      description: d
      parameters:
        - {name: limit, in: query, schema: {type: integer, maximum: 10}}
      responses:
        "200": {description: ok}
`,
		},
		{
			name: "3.0 the same name in two locations",
			spec: head30 + `
paths:
  /pets/{id}:
    get:
      description: d
      parameters:
        - {name: id, in: path, required: true, schema: {type: string}}
        - {name: id, in: query, schema: {type: string}}
      responses:
        "200": {description: ok}
`,
		},
		{
			name: "3.0 header names that differ only in case are one header",
			spec: head30 + `
paths:
  /pets:
    get:
      description: d
      parameters:
        - {name: X-Trace, in: header, schema: {type: string}}
        - {name: x-trace, in: header, schema: {type: string}}
      responses:
        "200": {description: ok}
`,
			wantErrors: []string{"paths./pets.get.parameters[1]: Duplicate parameter 'x-trace' in 'header' (first at parameters[0]"},
		},
		{
			name: "2.0 header names that differ only in case are one header",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /pets:
    get:
      description: d
      parameters:
        - {name: X-Trace, in: header, type: string}
        - {name: X-TRACE, in: header, type: string}
      responses:
        "200": {description: ok}
`,
			wantErrors: []string{"paths./pets.get.parameters[1]: Duplicate parameter 'X-TRACE' in 'header'"},
		},
		{
			name: "3.0 query names that differ only in case are two parameters",
			spec: head30 + `
paths:
  /pets:
    get:
      description: d
      parameters:
        - {name: Limit, in: query, schema: {type: integer}}
        - {name: limit, in: query, schema: {type: integer}}
      responses:
        "200": {description: ok}
`,
		},
		{
			name: "3.0 references that cannot be followed are not counted as duplicates",
			spec: head30 + `
paths:
  /pets:
    get:
      description: d
      parameters:
        - $ref: 'other.yaml#/Limit'
        - $ref: 'other.yaml#/Limit'
      responses:
        "200": {description: ok}
`,
		},
		{
			name: "3.1 a webhook, a component path item and a callback are lists too",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /pets:
    post:
      description: d
      responses:
        "200": {description: ok}
      callbacks:
        done:
          '{$request.body#/url}':
            post:
              description: d
              parameters:
                - {name: q, in: query, schema: {type: string}}
                - {name: q, in: query, schema: {type: string}}
              responses:
                "200": {description: ok}
webhooks:
  hook:
    post:
      description: d
      parameters:
        - {name: q, in: query, schema: {type: string}}
        - {name: q, in: query, schema: {type: string}}
      responses:
        "200": {description: ok}
components:
  pathItems:
    Shared:
      parameters:
        - {name: q, in: query, schema: {type: string}}
        - {name: q, in: query, schema: {type: string}}
      get:
        description: d
        responses:
          "200": {description: ok}
`,
			wantErrors: []string{
				"paths./pets.post.callbacks.done.{$request.body#/url}.post.parameters[1]: Duplicate parameter 'q' in 'query'",
				"webhooks.hook.post.parameters[1]: Duplicate parameter 'q' in 'query'",
				"components.pathItems.Shared.parameters[1]: Duplicate parameter 'q' in 'query'",
			},
		},
		{
			name: "3.2 a custom method is a list too",
			spec: `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /pets:
    additionalOperations:
      PURGE:
        description: d
        parameters:
          - {name: q, in: query, schema: {type: string}}
          - {name: q, in: query, schema: {type: string}}
        responses:
          "200": {description: ok}
`,
			wantErrors: []string{"paths./pets.additionalOperations.PURGE.parameters[1]: Duplicate parameter 'q' in 'query'"},
		},
		{
			name: "2.0 an operation list and a path item list, and an override",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /pets:
    parameters:
      - {name: limit, in: query, type: integer}
      - {name: limit, in: query, type: integer}
    get:
      description: d
      parameters:
        - {name: offset, in: query, type: integer}
        - {name: offset, in: query, type: integer}
      responses:
        "200": {description: ok}
    post:
      description: d
      parameters:
        - {name: limit, in: query, type: integer}
      responses:
        "200": {description: ok}
`,
			wantErrors: []string{
				"paths./pets.parameters[1]: Duplicate parameter 'limit' in 'query'",
				"paths./pets.get.parameters[1]: Duplicate parameter 'offset' in 'query'",
			},
		},
		{
			name: "2.0 a reference to a root-level parameter and an inline duplicate of it",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /pets:
    get:
      description: d
      parameters:
        - $ref: '#/parameters/Limit'
        - {name: limit, in: query, type: integer}
      responses:
        "200": {description: ok}
parameters:
  Limit: {name: limit, in: query, type: integer}
`,
			wantErrors: []string{"paths./pets.get.parameters[1]: Duplicate parameter 'limit' in 'query'"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertErrorsMatch(t, validationErrors(t, tt.spec), tt.wantErrors)
		})
	}
}

// TestPathsDifferingOnlyInTemplateNamesAreEquivalent covers the Paths Object
// rule: "Templated paths with the same hierarchy but different templated names
// MUST NOT exist as they are identical."
//
// The paths are compared in sorted order and each later one is reported against
// the first, so the message is the same on every run.
func TestPathsDifferingOnlyInTemplateNamesAreEquivalent(t *testing.T) {
	op := `
    get:
      description: d
      parameters:
        - {name: %s, in: path, required: true, schema: {type: string}}
      responses:
        "200": {description: ok}
`
	path := func(template, param string) string {
		return "  " + template + ":" + strings.Replace(op, "%s", param, 1)
	}
	concrete := func(template string) string {
		return "  " + template + ":\n    get:\n      description: d\n      responses:\n        \"200\": {description: ok}\n"
	}
	doc := func(header string, entries ...string) string {
		return header + "\npaths:\n" + strings.Join(entries, "")
	}

	const oas3 = "openapi: 3.0.3\ninfo: {title: t, version: \"1\"}"
	const oas2 = "swagger: \"2.0\"\ninfo: {title: t, version: \"1\"}"

	tests := []struct {
		name       string
		spec       string
		wantErrors []string
	}{
		{
			name:       "3.0 two paths that differ in the template name",
			spec:       doc(oas3, path("/pets/{petId}", "petId"), path("/pets/{name}", "name")),
			wantErrors: []string{"paths./pets/{petId}: Equivalent templated path '/pets/{petId}' conflicts with '/pets/{name}'"},
		},
		{
			name: "3.0 three equivalent paths are each reported against the first",
			spec: doc(oas3, path("/a/{z}", "z"), path("/a/{x}", "x"), path("/a/{y}", "y")),
			wantErrors: []string{
				"paths./a/{y}: Equivalent templated path '/a/{y}' conflicts with '/a/{x}'",
				"paths./a/{z}: Equivalent templated path '/a/{z}' conflicts with '/a/{x}'",
			},
		},
		{
			name:       "3.0 a template in the middle of the hierarchy",
			spec:       doc(oas3, path("/a/{x}/b", "x"), path("/a/{y}/b", "y")),
			wantErrors: []string{"Equivalent templated path '/a/{y}/b' conflicts with '/a/{x}/b'"},
		},
		{
			name:       "2.0 two paths that differ in the template name",
			spec:       strings.ReplaceAll(doc(oas2, path("/pets/{petId}", "petId"), path("/pets/{name}", "name")), "schema: {type: string}", "type: string"),
			wantErrors: []string{"Equivalent templated path '/pets/{petId}' conflicts with '/pets/{name}'"},
		},
		{
			name: "3.0 a concrete path beside a templated one",
			spec: doc(oas3, concrete("/pets/mine"), path("/pets/{id}", "id")),
		},
		{
			name: "3.0 templates in different positions or counts are different hierarchies",
			spec: doc(oas3, path("/a/{x}", "x"), path("/a/{x}/", "x"), path("/{x}/a", "x")),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertErrorsMatch(t, validationErrors(t, tt.spec), tt.wantErrors)
		})
	}
}

// TestParameterWithoutNameOrLocationIsNotADuplicate keeps the duplicate rule to
// what it says. A parameter with no name, or no `in`, is a defect other rules
// report, and two of them are not "duplicates of ”".
func TestParameterWithoutNameOrLocationIsNotADuplicate(t *testing.T) {
	result := validateSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /pets:
    get:
      description: d
      parameters:
        - {in: query, schema: {type: string}}
        - {in: query, schema: {type: string}}
        - {name: q, schema: {type: string}}
        - {name: q, schema: {type: string}}
      responses:
        "200": {description: ok}
`)
	assert.False(t, resultHasMessage(result, "Duplicate parameter"))
}
