package validator

import (
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A local $ref is a JSON Pointer carried in a URI fragment (RFC 6901 section 6),
// so it may land anywhere in the document, and its spelling may percent-encode
// names and separators. #642.

type pointerRow struct {
	name string
	ref  string
	ok   bool
}

const pointerHolder31 = `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /pets:
    parameters:
      - {name: a, in: query, schema: {type: string}}
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {type: string}
components:
  schemas:
    Pet:
      type: object
      properties:
        tag: {type: string}
      $defs:
        Tag: {type: string}
    Holder:
      type: object
      properties:
        x: {$ref: %REF%}
`

const pointerHolder30 = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /pets:
    parameters:
      - {name: a, in: query, schema: {type: string}}
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {type: string}
components:
  schemas:
    Pet:
      type: object
      properties:
        tag: {type: string}
    Holder:
      type: object
      properties:
        x: {$ref: %REF%}
`

const pointerHolder20 = `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Origin:
    type: object
    properties:
      postcode: {type: string, maxLength: 9}
  Holder:
    type: object
    properties:
      x: {$ref: %REF%}
`

const pointerPathItem30 = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /pets:
    get:
      responses:
        "200": {description: ok}
  /animals: {$ref: %REF%}
`

func pointerRows(version string) []pointerRow {
	rows := []pointerRow{
		{"component", "'#/components/schemas/Pet'", true},
		{"encoded name", "'#/components/schemas/P%65t'", true},
		{"encoded separators", "'#%2Fcomponents%2Fschemas%2FPet'", true},
		{"encoded separators, lowercase hex", "'#%2fcomponents%2fschemas%2fPet'", true},
		{"dangling", "'#/components/schemas/Missing'", false},
		{"dangling, encoded name", "'#/components/schemas/Mi%73sing'", false},
		{"dangling, encoded separators", "'#%2Fcomponents%2Fschemas%2FMissing'", false},
		{"a schema's own property", "'#/components/schemas/Pet/properties/tag'", true},
		{"a missing property", "'#/components/schemas/Pet/properties/nope'", false},
		{"a response schema", "'#/paths/~1pets/get/responses/200/content/application~1json/schema'", true},
		{"a response schema, encoded slash", "'#/paths/~1pets/get/responses/200/content/application%7E1json/schema'", true},
		{"a path's inline parameter", "'#/paths/~1pets/parameters/0'", true},
		{"a parameter index past the end", "'#/paths/~1pets/parameters/1'", false},
		{"a parameter index with a sign", "'#/paths/~1pets/parameters/+0'", false},
		{"a path that is not there", "'#/paths/~1nope/get'", false},
		{"a pointer into a scalar", "'#/components/schemas/Pet/type/x'", false},
	}
	switch version {
	case "3.1":
		rows = append(rows,
			pointerRow{"a $defs entry", "'#/components/schemas/Pet/$defs/Tag'", true},
			pointerRow{"a missing $defs entry", "'#/components/schemas/Pet/$defs/Nope'", false},
		)
	case "2.0":
		rows = []pointerRow{
			{"definition", "'#/definitions/Origin'", true},
			{"encoded name", "'#/definitions/Orig%69n'", true},
			{"encoded separators", "'#%2Fdefinitions%2FOrigin'", true},
			{"dangling", "'#/definitions/Missing'", false},
			{"dangling, encoded separators", "'#%2Fdefinitions%2FMissing'", false},
			{"a property of another definition", "'#/definitions/Origin/properties/postcode'", true},
			{"a missing property", "'#/definitions/Origin/properties/nope'", false},
		}
	}
	return rows
}

func pointerSpec(template, ref string) string {
	return strings.Replace(template, "%REF%", ref, 1)
}

func resolutionErrors(t *testing.T, spec string) []string {
	t.Helper()
	var out []string
	for _, e := range validationErrors(t, spec) {
		if strings.Contains(e, "does not resolve") {
			out = append(out, e)
		}
	}
	return out
}

func TestLocalRefIsAJSONPointer(t *testing.T) {
	versions := []struct {
		name     string
		template string
	}{
		{"3.1", pointerHolder31},
		{"3.0", pointerHolder30},
		{"2.0", pointerHolder20},
	}
	for _, ver := range versions {
		for _, row := range pointerRows(ver.name) {
			t.Run(ver.name+"/"+row.name, func(t *testing.T) {
				errs := resolutionErrors(t, pointerSpec(ver.template, row.ref))
				if row.ok {
					assert.Empty(t, errs, row.ref)
				} else {
					assert.Len(t, errs, 1, "%s must be reported once: %v", row.ref, errs)
				}
			})
		}
	}
}

func TestPathItemRefMayLandOnAnotherPath(t *testing.T) {
	for _, row := range []pointerRow{
		{"another path", "'#/paths/~1pets'", true},
		{"another path, encoded separators", "'#%2Fpaths%2F~1pets'", true},
		{"another path, encoded slash", "'#/paths/%7E1pets'", true},
		{"a path that is not there", "'#/paths/~1nope'", false},
		{"a path that is not there, encoded", "'#%2Fpaths%2F~1nope'", false},
	} {
		t.Run(row.name, func(t *testing.T) {
			errs := resolutionErrors(t, pointerSpec(pointerPathItem30, row.ref))
			if row.ok {
				assert.Empty(t, errs)
			} else {
				assert.Len(t, errs, 1, "%v", errs)
			}
		})
	}
}

// The parser resolves the same references with ResolveRefs, and the two must
// give one answer for every row, so neither can accept what the other refuses.
func TestLocalRefValidatorAgreesWithParser(t *testing.T) {
	versions := []struct {
		name     string
		template string
	}{
		{"3.1", pointerHolder31},
		{"3.0", pointerHolder30},
		{"2.0", pointerHolder20},
	}
	for _, ver := range versions {
		for _, row := range pointerRows(ver.name) {
			t.Run(ver.name+"/"+row.name, func(t *testing.T) {
				p := parser.New()
				p.ValidateStructure = false
				res, err := p.ParseBytes([]byte(pointerSpec(ver.template, row.ref)))
				require.NoError(t, err)

				ref := strings.Trim(row.ref, "'")
				_, resolveErr := parser.NewRefResolver("", parser.MaxRefDepth, parser.MaxCachedDocuments, parser.MaxFileSize).ResolveLocal(res.Data, ref)
				assert.Equal(t, row.ok, resolveErr == nil, "parser on %s: %v", ref, resolveErr)

				errs := resolutionErrors(t, pointerSpec(ver.template, row.ref))
				assert.Equal(t, row.ok, len(errs) == 0, "validator on %s: %v", ref, errs)
			})
		}
	}
}

// A reference whose fragment is not a JSON Pointer (a JSON Schema plain-name
// anchor) and one naming another document are not this check's business.
func TestLocalRefOtherSyntaxesAreLeftAlone(t *testing.T) {
	for _, ref := range []string{"'#anchor'", "'other.yaml#/components/schemas/Pet'", "'https://example.com/a.yaml#/x'"} {
		assert.Empty(t, resolutionErrors(t, pointerSpec(pointerHolder31, ref)), ref)
	}
}

// A parameter $ref into an inline parameter is a parameter, so it is not
// reported as "not a parameter definition" while a reference into a schema is.
func TestParameterRefIntoInlineParameter(t *testing.T) {
	const spec = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /pets:
    parameters:
      - {name: a, in: query, schema: {type: string}}
  /dogs:
    get:
      parameters:
        - $ref: %REF%
      responses:
        "200": {description: ok}
components:
  schemas:
    Pet: {type: string}
`
	assert.Empty(t, validationErrors(t, strings.Replace(spec, "%REF%", "'#/paths/~1pets/parameters/0'", 1)))

	errs := validationErrors(t, strings.Replace(spec, "%REF%", "'#/components/schemas/Pet'", 1))
	require.Len(t, errs, 1, "%v", errs)
	assert.Contains(t, errs[0], "not a parameter definition")
}

// A reference to itself or in a loop is not followed, so it cannot hang.
func TestLocalRefCycleTerminates(t *testing.T) {
	const spec = `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {$ref: '#/components/schemas/A'}
    B:
      $defs:
        C: {$ref: '#/components/schemas/B/$defs/C'}
      properties:
        d: {$ref: '#/components/schemas/B/properties/d'}
`
	assert.Empty(t, resolutionErrors(t, spec))
}

// A reusable parameter that aliases an inline parameter is an alias of a
// parameter, and one that aliases a schema is not.
func TestParameterDefinitionAliasOfInlineParameter(t *testing.T) {
	const spec = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /pets:
    parameters:
      - {name: a, in: query, schema: {type: string}}
    get:
      responses:
        "200": {description: ok}
components:
  schemas:
    Pet: {type: string}
  parameters:
    Alias: {$ref: %REF%}
`
	assert.Empty(t, validationErrors(t, strings.Replace(spec, "%REF%", "'#/paths/~1pets/parameters/0'", 1)))

	errs := validationErrors(t, strings.Replace(spec, "%REF%", "'#/components/schemas/Pet'", 1))
	require.Len(t, errs, 1, "%v", errs)
	assert.Contains(t, errs[0], "not a parameter definition")
}
