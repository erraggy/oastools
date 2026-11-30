package validator

import (
	"strconv"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/paramutil"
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

const pointerHolder32 = `
openapi: 3.2.0
$self: https://example.com/api/openapi.yaml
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
    additionalOperations:
      PURGE:
        responses:
          "204": {description: gone}
components:
  mediaTypes:
    Stream:
      schema: {type: string}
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
	case "3.1", "3.2":
		rows = append(rows,
			pointerRow{"a $defs entry", "'#/components/schemas/Pet/$defs/Tag'", true},
			pointerRow{"a missing $defs entry", "'#/components/schemas/Pet/$defs/Nope'", false},
		)
	}
	if version == "3.2" {
		rows = append(rows,
			pointerRow{"an additionalOperations entry", "'#/paths/~1pets/additionalOperations/PURGE/responses/204'", true},
			pointerRow{"a missing additionalOperations entry", "'#/paths/~1pets/additionalOperations/NOPE'", false},
			pointerRow{"a media type component", "'#/components/mediaTypes/Stream/schema'", true},
			pointerRow{"a media type component, encoded separators", "'#%2Fcomponents%2FmediaTypes%2FStream'", true},
			pointerRow{"a missing media type component", "'#/components/mediaTypes/Nope/schema'", false},
		)
	}
	switch version {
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
		{"3.2", pointerHolder32},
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
		{"3.2", pointerHolder32},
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

// A reference to an inline parameter is followed to what it declares, so the
// checks that read a parameter's name and location see it.
func TestInlineParameterRefIsFollowed(t *testing.T) {
	const template = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /source:
    parameters:
      - {name: %NAME%, in: %IN%, schema: {type: string}}
  /pets/{id}:
    parameters:
      - $ref: '#/paths/~1source/parameters/0'
    get:
      %OP%
      responses:
        "200": {description: ok}
`
	build := func(name, in, op string) string {
		return strings.NewReplacer("%NAME%", name, "%IN%", in, "%OP%", op).Replace(template)
	}

	t.Run("declares the template parameter", func(t *testing.T) {
		spec := build("id", "path", "")
		assert.Empty(t, validationErrors(t, strings.Replace(spec, "{name: id, in: path,", "{name: id, in: path, required: true,", 1)))
	})
	t.Run("declares another parameter, so the template one is missing", func(t *testing.T) {
		errs := validationErrors(t, build("other", "query", ""))
		require.Len(t, errs, 1, "%v", errs)
		assert.Contains(t, errs[0], "'{id}'")
	})
}

func TestInlineParameterRefDuplicate(t *testing.T) {
	const spec = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /source:
    parameters:
      - {name: limit, in: query, schema: {type: string}}
  /pets:
    get:
      parameters:
        - $ref: '#/paths/~1source/parameters/0'
        - {name: limit, in: query, schema: {type: string}}
      responses:
        "200": {description: ok}
`
	errs := validationErrors(t, spec)
	require.Len(t, errs, 1, "%v", errs)
	assert.Contains(t, errs[0], "Duplicate parameter 'limit'")
}

// A pointer token may use only the escapes RFC 6901 defines.
func TestLocalRefInvalidTildeEscape(t *testing.T) {
	const spec = `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Pet:
      properties:
        "t~x": {type: string}
    Holder:
      properties:
        x: {$ref: %REF%}
`
	assert.Len(t, resolutionErrors(t, strings.Replace(spec, "%REF%", "'#/components/schemas/Pet/properties/t~2x'", 1)), 1)
	assert.Len(t, resolutionErrors(t, strings.Replace(spec, "%REF%", "'#/components/schemas/Pet/properties/t~x'", 1)), 1)
	assert.Empty(t, resolutionErrors(t, strings.Replace(spec, "%REF%", "'#/components/schemas/Pet/properties/t~0x'", 1)))
}

// An empty member name is a member, and a pointer to it ends in a slash.
func TestLocalRefTrailingSlash(t *testing.T) {
	const spec = `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Pet:
      properties:
        "": {type: string}
    Holder:
      properties:
        x: {$ref: %REF%}
`
	assert.Empty(t, validationErrors(t, strings.Replace(spec, "%REF%", "'#/components/schemas/Pet/properties/'", 1)))

	errs := validationErrors(t, strings.Replace(spec, "%REF%", "'#/components/schemas/'", 1))
	require.Len(t, errs, 1, "%v", errs)
	assert.Contains(t, errs[0], "empty schema name")
}

// A use site that reaches an inline parameter through a reusable definition
// declares what the inline parameter declares: a path parameter it names is
// declared, and one it does not is missing.
func TestInlineParameterRefThroughDefinition(t *testing.T) {
	const template = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /source:
    parameters:
      - {name: %NAME%, in: path, required: true, schema: {type: string}}
  /pets/{id}:
    get:
      parameters:
        - $ref: '#/components/parameters/Alias'
      responses:
        "200": {description: ok}
components:
  parameters:
    Alias: {$ref: '#/paths/~1source/parameters/0'}
`
	assert.Empty(t, validationErrors(t, strings.Replace(template, "%NAME%", "id", 1)))

	errs := validationErrors(t, strings.Replace(template, "%NAME%", "other", 1))
	require.NotEmpty(t, errs)
	assert.Contains(t, strings.Join(errs, "\n"), "'{id}'")
}

// A pointer into the middle of the document that lands on something other than a
// parameter is not one, however it is spelled.
func TestParameterRefIntoInlineSchema(t *testing.T) {
	const spec = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /pets:
    get:
      parameters:
        - $ref: '#/paths/~1pets/get/responses/200/content/application~1json/schema'
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {type: string}
`
	errs := validationErrors(t, spec)
	require.Len(t, errs, 1, "%v", errs)
	assert.Contains(t, errs[0], "not a parameter definition")
}

// A reference to a reusable definition is answered by the resolver already, so
// teaching the resolver about inline parameters writes the document out only for
// a reference that needs it.
func TestAddInlineParameterSkipsDefinitions(t *testing.T) {
	doc := &parser.OAS3Document{Components: &parser.Components{
		Parameters: map[string]*parser.Parameter{"Limit": {Name: "limit", In: "query"}},
	}}
	x := buildOAS3ValidRefs(doc)
	r := paramutil.NewOAS3Resolver(doc)

	r = x.addInlineParameter(r, "#/components/parameters/Limit")
	assert.False(t, x.tried)
	assert.True(t, r.Defines("#/components/parameters/Limit"))
}

// The index built for one document is not reused for another.
func TestRefsIndexIsPerDocument(t *testing.T) {
	a, b := &parser.OAS3Document{}, &parser.OAS3Document{}
	v := New()
	v.refs = buildOAS3ValidRefs(a)

	assert.Same(t, v.refs, v.oas3Refs(a))
	assert.NotSame(t, v.refs, v.oas3Refs(b))

	a2, b2 := &parser.OAS2Document{}, &parser.OAS2Document{}
	v.refs = buildOAS2ValidRefs(a2)
	assert.Same(t, v.refs, v.oas2Refs(a2))
	assert.NotSame(t, v.refs, v.oas2Refs(b2))
}

// A reusable parameter may alias an inline entry that is itself a reference to
// a reusable parameter, and the chain is followed to the parameter.
func TestInlineParameterRefChainsThroughReference(t *testing.T) {
	const spec = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /source:
    parameters:
      - $ref: '#/components/parameters/Limit'
  /pets:
    get:
      parameters:
        - $ref: '#/components/parameters/Alias'
      responses:
        "200": {description: ok}
components:
  parameters:
    Limit: {name: limit, in: query, schema: {type: integer}}
    Alias: {$ref: '#/paths/~1source/parameters/0'}
`
	assert.Empty(t, validationErrors(t, spec))
}

// Inline entries that refer to each other end the walk and are reported as the
// cycle they are.
func TestInlineParameterRefCycle(t *testing.T) {
	const spec = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    parameters:
      - $ref: '#/paths/~1b/parameters/0'
  /b:
    parameters:
      - $ref: '#/paths/~1a/parameters/0'
`
	errs := validationErrors(t, spec)
	require.NotEmpty(t, errs)
	assert.Contains(t, strings.Join(errs, "\n"), "cycle")
}

// A chain of inline references longer than the walk follows ends there, and the
// resolver reports it as too long rather than the walk running on.
func TestInlineParameterRefChainTooLong(t *testing.T) {
	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths:\n")
	const links = 14
	for i := 0; i < links; i++ {
		next := i + 1
		b.WriteString("  /p" + strconv.Itoa(i) + ":\n    parameters:\n")
		if i == links-1 {
			b.WriteString("      - {name: a, in: query, schema: {type: string}}\n")
			continue
		}
		b.WriteString("      - $ref: '#/paths/~1p" + strconv.Itoa(next) + "/parameters/0'\n")
	}
	b.WriteString("  /use:\n    get:\n      parameters:\n        - $ref: '#/paths/~1p0/parameters/0'\n      responses:\n        \"200\": {description: ok}\n")

	errs := validationErrors(t, b.String())
	require.NotEmpty(t, errs)
	assert.Contains(t, strings.Join(errs, "\n"), "too long")
}

// A reusable parameter that aliases an inline Reference Object is reported when
// the chain ends at something that is not a parameter, once, at the definition.
func TestInlineReferenceEntryEndingAtNonParameter(t *testing.T) {
	const spec = `
openapi: 3.0.3
info: {title: t, version: "1"}
x-alias: {$ref: '#/components/schemas/Pet'}
paths:
  /pets:
    get:
      parameters:
        - $ref: %USE%
      responses:
        "200": {description: ok}
components:
  schemas:
    Pet: {type: string}
  parameters:
    Alias: {$ref: '#/x-alias'}
`
	t.Run("through a definition", func(t *testing.T) {
		errs := validationErrors(t, strings.Replace(spec, "%USE%", "'#/components/parameters/Alias'", 1))
		require.Len(t, errs, 1, "%v", errs)
		assert.Contains(t, errs[0], "components.parameters.Alias")
		assert.Contains(t, errs[0], "not a parameter definition")
	})
	t.Run("directly", func(t *testing.T) {
		errs := validationErrors(t, strings.Replace(spec, "%USE%", "'#/x-alias'", 1))
		require.NotEmpty(t, errs)
		assert.Contains(t, strings.Join(errs, "\n"), "paths./pets.get.parameters[0]")
	})
}
