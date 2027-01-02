package fixer

import (
	"fmt"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// resolvedAt reads the target of a reference at a concrete document position.
func resolvedAt(t *testing.T, doc any, position string) any {
	t.Helper()
	ref, found := resolvedRefValue(t, doc, position)
	require.True(t, found, position)
	target, found := resolvedRefValue(t, doc, ref.(string))
	require.True(t, found, ref)
	return target
}

func TestCombinedPassesPreserveDeepRefBesideStub(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/User/properties/data"}
        "201":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/User~1properties~1data"}
components:
  schemas:
    User:
      type: object
      properties:
        data: {type: string}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	position := "#/paths/~1a/get/responses/200/content/application~1json/schema/$ref"
	before := resolvedAt(t, parsed.Document, position)
	result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(
		FixTypeStubMissingRef, FixTypeRenamedGenericSchema, FixTypePrunedUnusedSchema))
	require.NoError(t, err)
	assert.Equal(t, before, resolvedAt(t, result.Document, position))
	assert.Contains(t, schemaNames(t, result.Document), "User")
	stub := resolvedAt(t, result.Document, "#/paths/~1a/get/responses/201/content/application~1json/schema/$ref")
	assert.Equal(t, map[string]any{}, stub)
	validation, err := validator.New().ValidateParsed(*result.ToParseResult())
	require.NoError(t, err)
	assert.True(t, validation.Valid, "errors: %v", validation.Errors)
}

func TestRenamePreservesValidatorReadingOfAmbiguousNames(t *testing.T) {
	spec := `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/a~1b["}
        "201":
          description: ok
          schema: {$ref: "#/definitions/a~01b["}
        "202":
          description: ok
          schema: {$ref: "#/definitions/A%41["}
        "203":
          description: ok
          schema: {$ref: "#%2Fdefinitions%2FA%41["}
        "204":
          description: ok
          schema: {$ref: "#%2Fdefinitions%2FA%2541["}
definitions:
  "a/b[": {type: string}
  "a~1b[": {type: integer}
  "A%41[": {type: boolean}
  "AA[": {type: number}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(FixTypeRenamedGenericSchema))
	require.NoError(t, err)
	for _, code := range []string{"200", "201", "202", "203", "204"} {
		t.Run(code, func(t *testing.T) {
			position := fmt.Sprintf("#/paths/~1a/get/responses/%s/schema/$ref", code)
			assert.Equal(t, resolvedAt(t, parsed.Document, position), resolvedAt(t, result.Document, position))
		})
	}
	validation, err := validator.New().ValidateParsed(*result.ToParseResult())
	require.NoError(t, err)
	assert.True(t, validation.Valid, "errors: %v", validation.Errors)
}

func TestStubEncodedPrefixOnlyUsesDecodedName(t *testing.T) {
	spec := `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#%2Fdefinitions%2FRate%2DLimit"}
        "201":
          $ref: "#%2Fresponses%2FRate%2DLimit"
definitions:
  Rate%2DLimit: {type: string}
responses:
  Rate%2DLimit: {description: literal}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(FixTypeStubMissingRef))
	require.NoError(t, err)
	doc := result.Document.(*parser.OAS2Document)
	assert.Contains(t, doc.Definitions, "Rate-Limit")
	assert.Contains(t, doc.Responses, "Rate-Limit")
	assert.Equal(t, "string", doc.Definitions["Rate%2DLimit"].Type)
	assert.Equal(t, "literal", doc.Responses["Rate%2DLimit"].Description)
	validation, err := validator.New().ValidateParsed(*result.ToParseResult())
	require.NoError(t, err)
	assert.True(t, validation.Valid, "errors: %v", validation.Errors)
}

func TestAllStubKindsReadEncodedPrefixOnlyOnce(t *testing.T) {
	entries := map[string]*parser.Schema{"Rate%2DLimit": {}}
	for _, kind := range []stubKind{stubSchema2, stubResponse2, stubSchema3, stubResponse3,
		stubRequestBody3, stubHeader3, stubExample3, stubCallback3, stubPathItem3} {
		t.Run(kind.field, func(t *testing.T) {
			prefix := kind.prefix
			encoded := "#" + strings.ReplaceAll(prefix[1:], "/", "%2F")
			ref := encoded + "Rate%2DLimit"
			assert.Equal(t, "Rate-Limit", missingRefName(entries, ref, prefix))
			assert.Empty(t, missingRefName(entries, encoded+"Rate%252DLimit", prefix))
			assert.Empty(t, missingRefName(entries, prefix+"Rate%2DLimit", prefix))
			assert.Empty(t, missingRefName(entries, encoded+"Rate%2DLimit%2Fproperties%2Fx", prefix))
			assert.Empty(t, missingRefName(entries, encoded+"Rate%2G", prefix))
			// An RFC 6901 escape other than ~0 or ~1 is not a pointer token.
			assert.Empty(t, missingRefName(entries, encoded+"Rate%7E2", prefix))
		})
	}
}

// The fallback still repairs a generator's unescaped name when neither
// JSON Pointer reading reaches anything. Literal spelling wins among those
// fallback names.
func TestRenameKeepsExactUnresolvedWholeNameFallback(t *testing.T) {
	spec := `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/pkg%20/a["}
definitions:
  "pkg%20/a[": {type: string}
  "pkg /a[": {type: integer}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	_, found := resolvedRefValue(t, parsed.Document, "#/definitions/pkg%20/a[")
	require.False(t, found)
	result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(FixTypeRenamedGenericSchema))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"type": "string"}, resolvedAt(t, result.Document,
		"#/paths/~1a/get/responses/200/schema/$ref"))
}

func TestPruneEncodedPrefixDoesNotKeepUnreachableLiteralName(t *testing.T) {
	for _, tt := range []struct {
		name   string
		ref    string
		want   []string
		target string
	}{
		{"encoded prefix", "#%2Fdefinitions%2FRate%2DLimit", []string{"Rate-Limit"}, "string"},
		{"literal prefix", "#/definitions/Rate%2DLimit", []string{"Rate%2DLimit", "Rate-Limit"}, "integer"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			spec := `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "` + tt.ref + `"}
definitions:
  Rate-Limit: {type: string}
  Rate%2DLimit: {type: integer}
  Orphan: {type: boolean}
`
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
			require.NoError(t, err)
			result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(FixTypePrunedUnusedSchema))
			require.NoError(t, err)
			assert.ElementsMatch(t, tt.want, maputil.SortedKeys(schemaNames(t, result.Document)))
			assert.Equal(t, map[string]any{"type": tt.target}, resolvedAt(t, result.Document,
				"#/paths/~1a/get/responses/200/schema/$ref"))
		})
	}
}

// The raw spelling can be present even for OAS 3 components, where it is an
// invalid component name. Stubbing must not confuse the presence of that
// entry with a reference to a missing decoded one.
func TestStubEncodedPrefixAcrossOAS3Components(t *testing.T) {
	spec := `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody: {$ref: "#%2Fcomponents%2FrequestBodies%2FRate%2DLimit"}
      callbacks:
        c: {$ref: "#%2Fcomponents%2Fcallbacks%2FRate%2DLimit"}
      responses:
        "200":
          $ref: "#%2Fcomponents%2Fresponses%2FRate%2DLimit"
        "201":
          description: ok
          headers:
            h: {$ref: "#%2Fcomponents%2Fheaders%2FRate%2DLimit"}
          content:
            application/json:
              schema: {$ref: "#%2Fcomponents%2Fschemas%2FRate%2DLimit"}
              examples:
                e: {$ref: "#%2Fcomponents%2Fexamples%2FRate%2DLimit"}
  /b: {$ref: "#%2Fcomponents%2FpathItems%2FRate%2DLimit"}
components:
  schemas:
    Rate%2DLimit: {type: string}
  responses:
    Rate%2DLimit: {description: literal}
  requestBodies:
    Rate%2DLimit: {content: {application/json: {schema: {type: string}}}}
  headers:
    Rate%2DLimit: {schema: {type: string}}
  examples:
    Rate%2DLimit: {value: literal}
  callbacks:
    Rate%2DLimit: {}
  pathItems:
    Rate%2DLimit: {}
`
	result := fixWith(t, spec, WithEnabledFixes(FixTypeStubMissingRef))
	assert.ElementsMatch(t, []string{
		"components.schemas.Rate-Limit",
		"components.responses.Rate-Limit",
		"components.requestBodies.Rate-Limit",
		"components.headers.Rate-Limit",
		"components.examples.Rate-Limit",
		"components.callbacks.Rate-Limit",
		"components.pathItems.Rate-Limit",
	}, fixPaths(result))
	for _, kind := range []string{"schemas", "responses", "requestBodies", "headers", "examples", "callbacks", "pathItems"} {
		t.Run(kind, func(t *testing.T) {
			_, found := resolvedRefValue(t, result.Document, "#%2Fcomponents%2F"+kind+"%2FRate%2DLimit")
			assert.True(t, found, "encoded ref now resolves")
			_, found = resolvedRefValue(t, result.Document, "#/components/"+kind+"/Rate%2DLimit")
			assert.True(t, found, "original literal component still present")
		})
	}
}

// Creating this stub would make the first (already valid) reference stop
// following its decoded spelling. Repairing the second must not change the
// first's meaning.
func TestStubDoesNotShadowExistingDecodedReference(t *testing.T) {
	for _, version := range []string{"2.0", "3.0.3"} {
		t.Run(version, func(t *testing.T) {
			prefix := "#/definitions/"
			responsePrefix := "#/responses/"
			spec := `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/A%41"}
        "201":
          description: ok
          schema: {$ref: "#%2Fdefinitions%2FA%2541"}
        "202":
          $ref: "#/responses/R%41"
        "203":
          $ref: "#%2Fresponses%2FR%2541"
definitions:
  AA: {type: string}
  A%2541: {type: integer}
responses:
  RA: {description: wanted}
  R%2541: {description: other}
`
			schemaPosition := "#/paths/~1a/get/responses/200/schema/$ref"
			if version != "2.0" {
				prefix = "#/components/schemas/"
				responsePrefix = "#/components/responses/"
				schemaPosition = "#/paths/~1a/get/responses/200/content/application~1json/schema/$ref"
				spec = `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/A%41"}
        "201":
          description: ok
          content:
            application/json:
              schema: {$ref: "#%2Fcomponents%2Fschemas%2FA%2541"}
        "202":
          $ref: "#/components/responses/R%41"
        "203":
          $ref: "#%2Fcomponents%2Fresponses%2FR%2541"
components:
  schemas:
    AA: {type: string}
    A%2541: {type: integer}
  responses:
    RA: {description: wanted}
    R%2541: {description: other}
`
			}
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
			require.NoError(t, err)
			result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(FixTypeStubMissingRef))
			require.NoError(t, err)
			assert.Empty(t, result.Fixes, "a stub that changes another reference's meaning is unsafe")
			assert.Equal(t, resolvedAt(t, parsed.Document, schemaPosition), resolvedAt(t, result.Document, schemaPosition))
			responsePosition := "#/paths/~1a/get/responses/202/$ref"
			assert.Equal(t, resolvedAt(t, parsed.Document, responsePosition), resolvedAt(t, result.Document, responsePosition))
			// Keep the references reported rather than pretending to fix them.
			_, found := resolvedRefValue(t, result.Document, "#"+strings.ReplaceAll(prefix[1:], "/", "%2F")+"A%2541")
			assert.False(t, found)
			_, found = resolvedRefValue(t, result.Document, "#"+strings.ReplaceAll(responsePrefix[1:], "/", "%2F")+"R%2541")
			assert.False(t, found)
			validation, err := validator.New().ValidateParsed(*result.ToParseResult())
			require.NoError(t, err)
			assert.False(t, validation.Valid)
		})
	}
}

func TestStubShadowGuardIsOrderIndependentAndOnlyProtectsResolvedRefs(t *testing.T) {
	entries := map[string]*parser.Schema{
		"AA":        {Properties: map[string]*parser.Schema{"present": {}}},
		"Direct%41": {},
		"DirectA":   {},
	}
	prefix := "#/definitions/"
	dangling := "#%2Fdefinitions%2FA%2541"
	resolved := prefix + "A%41/properties/present"
	unresolved := prefix + "A%41/properties/missing"
	for _, refs := range [][]string{{dangling, resolved}, {resolved, dangling}} {
		assert.Empty(t, missingRefNames(entries, refs, prefix, nil))
	}
	assert.Equal(t, []string{"A%41"}, missingRefNames(entries, []string{unresolved, dangling}, prefix, nil))
	// A malformed written token is not an already-resolved reference.
	assert.Equal(t, []string{"A%41"}, missingRefNames(entries, []string{dangling}, prefix,
		map[RefType]map[string]bool{RefTypeResponse: {prefix + "A%41~2": true}}))
	// Multiple uses of the same decoded target must protect the potential
	// stub, even when the first protected reference already blocked it.
	assert.Empty(t, missingRefNames(entries, []string{resolved, prefix + "A%41", dangling}, prefix, nil))
	assert.Empty(t, missingRefNames(entries, []string{dangling}, prefix, map[RefType]map[string]bool{
		RefTypeResponse: {dangling: true},
		RefTypeSchema:   {resolved: true},
	}))
	assert.Equal(t, []string{"Other%41"}, missingRefNames(entries,
		[]string{prefix + "Direct%41", "#%2Fdefinitions%2FOther%2541"}, prefix, nil))
}

// TestStubDoesNotShadowResponseDescription distinguishes a written empty
// string from a missing field. A ref through the decoded name to a present
// description is already resolved, even when its target is the empty string.
func TestStubDoesNotShadowResponseDescription(t *testing.T) {
	for _, version := range []string{"2.0", "3.0.3"} {
		for _, tt := range []struct {
			name, fields string
			want         string
			present      bool
		}{
			{"empty", `description: ""`, "", true},
			{"empty with extension", `description: "", x-note: "present"`, "", true},
			{"nonempty", "description: wanted", "wanted", true},
			{"missing", `x-note: "no description"`, "", false},
		} {
			t.Run(version+"/"+tt.name, func(t *testing.T) {
				prefix := "#/responses/"
				schema := "schema: {$ref: \"#/responses/R%41/description\"}"
				start := "swagger: \"2.0\"\n"
				responses := "responses:\n  RA: {" + tt.fields + "}\n  R%2541: {description: other}\n"
				encoded := "#%2Fresponses%2FR%2541"
				position := "#/paths/~1a/get/responses/200/schema/$ref"
				if version != "2.0" {
					prefix = "#/components/responses/"
					schema = "content: {application/json: {schema: {$ref: \"#/components/responses/R%41/description\"}}}"
					start = "openapi: 3.0.3\n"
					responses = "components:\n  responses:\n    RA: {" + tt.fields + "}\n    R%2541: {description: other}\n"
					encoded = "#%2Fcomponents%2Fresponses%2FR%2541"
					position = "#/paths/~1a/get/responses/200/content/application~1json/schema/$ref"
				}
				spec := fmt.Sprintf(`%sinfo: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          %s
        "201":
          $ref: "%s"
%s`, start, schema, encoded, responses)
				parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
				require.NoError(t, err)
				before, found := resolvedRefValue(t, parsed.Document, prefix+"R%41/description")
				require.Equal(t, tt.present, found)
				if found {
					require.Equal(t, tt.want, before)
				}
				_, found = resolvedRefValue(t, parsed.Document, encoded)
				require.False(t, found)
				result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(FixTypeStubMissingRef))
				require.NoError(t, err)
				if tt.present {
					assert.Empty(t, result.Fixes)
					assert.Equal(t, tt.want, resolvedAt(t, result.Document, position))
					_, found = resolvedRefValue(t, result.Document, encoded)
					assert.False(t, found)
					validation, err := validator.New().ValidateParsed(*result.ToParseResult())
					require.NoError(t, err)
					assert.False(t, validation.Valid)
				} else {
					// A field that was absent must not inhibit otherwise valid stubs.
					assert.Len(t, result.Fixes, 1)
					assert.Equal(t, DefaultStubConfig().ResponseDescription, resolvedAt(t, result.Document, position))
					_, found = resolvedRefValue(t, result.Document, encoded)
					assert.True(t, found)
				}
			})
		}
	}
}
