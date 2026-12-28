package fixer

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// The documents below say at each place what the path to it is. R(path) becomes
// a Reference Object, and S(path) a schema that holds a reference and an enum to
// expand: the reference and the enum both name the path.
var placeMark = regexp.MustCompile(`([RS])\(([^)]*)\)`)

func writePlaces(doc string) string {
	return placeMark.ReplaceAllStringFunc(doc, func(mark string) string {
		path := mark[2 : len(mark)-1]
		if mark[0] == 'R' {
			return `{"$ref": "#/` + path + `"}`
		}
		return `{"$ref": "#/` + path + `", "type": "integer", "enum": ["1,2", "` + path + `"]}`
	})
}

// markedPaths returns the paths of the marks of the given kinds.
func markedPaths(doc, kinds string) []string {
	var paths []string
	for _, mark := range placeMark.FindAllStringSubmatch(doc, -1) {
		if strings.Contains(kinds, mark[1]) {
			paths = append(paths, mark[2])
		}
	}
	return paths
}

const placesOAS3 = `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /ref: R(paths./ref)
  /a:
    parameters:
      - R(paths./a.parameters[0])
      - {name: p, in: query, schema: S(paths./a.parameters[1].schema)}
    get:
      parameters:
        - {name: p, in: query, content: {a/b: {schema: S(paths./a.get.parameters[0].content.a/b.schema)}}}
        - {name: q, in: query, schema: {type: string}, examples: {e: R(paths./a.get.parameters[1].examples.e)}}
        - R(paths./a.get.parameters[2])
      requestBody:
        content:
          a/b:
            schema: S(paths./a.get.requestBody.content.a/b.schema)
            examples: {e: R(paths./a.get.requestBody.content.a/b.examples.e)}
      callbacks:
        ref: R(paths./a.get.callbacks.ref)
        c:
          http://h/x:
            post:
              requestBody: R(paths./a.get.callbacks.c.http://h/x.post.requestBody)
              parameters:
                - {name: p, in: query, schema: S(paths./a.get.callbacks.c.http://h/x.post.parameters[0].schema)}
              responses: {"200": {description: d}}
      responses:
        default:
          description: d
          headers: {h: {schema: S(paths./a.get.responses.default.headers.h.schema)}}
        "200":
          description: d
          headers:
            h: {content: {a/b: {schema: S(paths./a.get.responses.200.headers.h.content.a/b.schema)}}}
            ref: R(paths./a.get.responses.200.headers.ref)
          content: {a/b: {itemSchema: S(paths./a.get.responses.200.content.a/b.itemSchema)}}
          links: {l: R(paths./a.get.responses.200.links.l)}
        "404": R(paths./a.get.responses.404)
webhooks:
  hook:
    post:
      requestBody: {content: {a/b: {schema: S(webhooks.hook.post.requestBody.content.a/b.schema)}}}
      responses: {"200": {description: d}}
components:
  schemas:
    Ref: S(components.schemas.Ref)
    Keywords:
      properties: {p: S(components.schemas.Keywords.properties.p)}
      items: S(components.schemas.Keywords.items)
      additionalProperties: S(components.schemas.Keywords.additionalProperties)
      unevaluatedProperties: S(components.schemas.Keywords.unevaluatedProperties)
      unevaluatedItems: S(components.schemas.Keywords.unevaluatedItems)
      contentSchema: S(components.schemas.Keywords.contentSchema)
      allOf: [{type: string}, S(components.schemas.Keywords.allOf[1])]
      anyOf: [{type: string}, S(components.schemas.Keywords.anyOf[1])]
      oneOf: [{type: string}, S(components.schemas.Keywords.oneOf[1])]
      prefixItems: [{type: string}, S(components.schemas.Keywords.prefixItems[1])]
      not: S(components.schemas.Keywords.not)
      contains: S(components.schemas.Keywords.contains)
      propertyNames: S(components.schemas.Keywords.propertyNames)
      if: S(components.schemas.Keywords.if)
      then: S(components.schemas.Keywords.then)
      else: S(components.schemas.Keywords.else)
      dependentSchemas: {d: S(components.schemas.Keywords.dependentSchemas.d)}
      patternProperties: {d: S(components.schemas.Keywords.patternProperties.d)}
      $defs: {d: S(components.schemas.Keywords.$defs.d)}
  parameters:
    P: {name: p, in: query, schema: S(components.parameters.P.schema)}
  headers:
    H: {schema: S(components.headers.H.schema)}
    Ref: R(components.headers.Ref)
  requestBodies:
    B: {content: {a/b: {schema: S(components.requestBodies.B.content.a/b.schema)}}}
  responses:
    R: {description: d, content: {a/b: {schema: S(components.responses.R.content.a/b.schema)}}}
  securitySchemes: {Ref: R(components.securitySchemes.Ref)}
  links: {Ref: R(components.links.Ref)}
  examples: {Ref: R(components.examples.Ref)}
  callbacks:
    Ref: R(components.callbacks.Ref)
    C:
      http://h/x:
        parameters:
          - {name: p, in: query, schema: S(components.callbacks.C.http://h/x.parameters[0].schema)}
  pathItems:
    I:
      parameters:
        - {name: p, in: query, schema: S(components.pathItems.I.parameters[0].schema)}
  mediaTypes:
    M:
      schema: S(components.mediaTypes.M.schema)
      encoding:
        e:
          headers: {h: {schema: S(components.mediaTypes.M.encoding.e.headers.h.schema)}}
          encoding: {f: {headers: {h: {schema: S(components.mediaTypes.M.encoding.e.encoding.f.headers.h.schema)}}}}
    N:
      itemEncoding: {headers: {h: {schema: S(components.mediaTypes.N.itemEncoding.headers.h.schema)}}}
      prefixEncoding:
        - {contentType: a/b}
        - {headers: {h: {schema: S(components.mediaTypes.N.prefixEncoding[1].headers.h.schema)}}}
`

const placesOAS2 = `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    parameters:
      - {name: b, in: body, schema: S(paths./a.parameters[0].schema)}
    get:
      parameters:
        - R(paths./a.get.parameters[0])
        - {name: b, in: body, schema: S(paths./a.get.parameters[1].schema)}
      responses:
        default: {description: d, schema: S(paths./a.get.responses.default.schema)}
        "200": {description: d, schema: S(paths./a.get.responses.200.schema)}
        "404": R(paths./a.get.responses.404)
definitions:
  Ref: S(definitions.Ref)
  Keywords:
    items: [{type: string}, S(definitions.Keywords.items[1])]
    additionalItems: S(definitions.Keywords.additionalItems)
parameters:
  P: {name: b, in: body, schema: S(parameters.P.schema)}
responses:
  R: {description: d, schema: S(responses.R.schema)}
securityDefinitions: {Ref: R(securityDefinitions.Ref)}
`

func TestARefAndAFixAreReportedAtTheirPlace(t *testing.T) {
	for name, doc := range map[string]string{"3.x": placesOAS3, "2.0": placesOAS2} {
		t.Run(name, func(t *testing.T) {
			parsed := parseText(t, writePlaces(doc))
			c := NewRefCollector()
			collectAll(t, c, &parsed)
			want := map[string][]string{}
			for _, path := range markedPaths(doc, "RS") {
				want["#/"+path] = []string{path}
			}
			assert.Equal(t, want, c.Refs)

			result, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(FixTypeEnumCSVExpanded))
			require.NoError(t, err)
			var paths []string
			for _, fix := range result.Fixes {
				paths = append(paths, fix.Path)
				assert.Equal(t, []any{"1,2", fix.Path}, fix.Before)
			}
			assert.ElementsMatch(t, markedPaths(doc, "S"), paths)
		})
	}
}

// OAS 2.0 declares an enum on the parameter, header or items itself.
func TestAnEnumOutsideASchemaIsReportedAtItsPlace(t *testing.T) {
	const doc = `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    parameters:
      - {name: p, in: query, type: integer, enum: ['1,2', 'paths./a.parameters[0]']}
    get:
      parameters:
        - {name: q, in: query, type: array, items: {type: integer, enum: ['1,2', 'paths./a.get.parameters[0].items']}}
      responses:
        "200":
          description: d
          headers:
            h: {type: integer, enum: ['1,2', 'paths./a.get.responses.200.headers.h']}
            i: {type: array, items: {type: array, items: {type: integer, enum: ['1,2', 'paths./a.get.responses.200.headers.i.items.items']}}}
`
	result := fixWith(t, doc, WithEnabledFixes(FixTypeEnumCSVExpanded))
	require.Len(t, result.Fixes, 4)
	for _, fix := range result.Fixes {
		assert.Equal(t, []any{"1,2", fix.Path}, fix.Before)
	}
}

func TestAReferenceInARawMapIsReportedAtItsPlace(t *testing.T) {
	const raw = `{
  "properties": {"p": R(components.schemas.S.items.properties.p)},
  "items": R(components.schemas.S.items.items),
  "additionalProperties": R(components.schemas.S.items.additionalProperties),
  "additionalItems": R(components.schemas.S.items.additionalItems),
  "unevaluatedProperties": R(components.schemas.S.items.unevaluatedProperties),
  "unevaluatedItems": R(components.schemas.S.items.unevaluatedItems),
  "contentSchema": R(components.schemas.S.items.contentSchema),
  "allOf": [{}, R(components.schemas.S.items.allOf[1])],
  "anyOf": [{}, R(components.schemas.S.items.anyOf[1])],
  "oneOf": [{}, R(components.schemas.S.items.oneOf[1])],
  "prefixItems": [{}, R(components.schemas.S.items.prefixItems[1])],
  "not": R(components.schemas.S.items.not),
  "if": R(components.schemas.S.items.if),
  "then": R(components.schemas.S.items.then),
  "else": R(components.schemas.S.items.else),
  "contains": R(components.schemas.S.items.contains),
  "propertyNames": R(components.schemas.S.items.propertyNames),
  "dependentSchemas": {"d": R(components.schemas.S.items.dependentSchemas.d)},
  "patternProperties": {"d": R(components.schemas.S.items.patternProperties.d)},
  "$defs": {"d": R(components.schemas.S.items.$defs.d)},
  "discriminator": {"mapping": {"m": "#/components.schemas.S.items.discriminator.mapping.m"}}
}`
	var items map[string]any
	require.NoError(t, json.Unmarshal([]byte(writePlaces(raw)), &items))
	c := NewRefCollector()
	c.CollectOAS3(&parser.OAS3Document{Components: &parser.Components{Schemas: map[string]*parser.Schema{"S": {Items: items}}}})
	want := map[string][]string{
		"#/components.schemas.S.items.discriminator.mapping.m": {"components.schemas.S.items.discriminator.mapping.m"},
	}
	for _, path := range markedPaths(raw, "R") {
		want["#/"+path] = []string{path}
	}
	assert.Equal(t, want, c.Refs)
}

func TestADiscriminatorReferenceIsReportedAtItsPlace(t *testing.T) {
	parsed := parseText(t, `openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S:
      discriminator:
        propertyName: p
        mapping: {m: '#/m'}
        defaultMapping: '#/d'
`)
	c := NewRefCollector()
	collectAll(t, c, &parsed)
	assert.Equal(t, map[string][]string{
		"#/m": {"components.schemas.S.discriminator.mapping.m"},
		"#/d": {"components.schemas.S.discriminator.defaultMapping"},
	}, c.Refs)
}

func TestADuplicateOperationIDIsReportedAtItsPlace(t *testing.T) {
	for name, tt := range map[string]struct {
		doc  string
		want []string
	}{
		"2.0": {`swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get: {operationId: same, responses: {"200": {description: d}}}
    put: {operationId: same, responses: {"200": {description: d}}}
`, []string{"paths./a.put.operationId"}},
		"3.2": {`openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    get: {operationId: same, responses: {"200": {description: d}}}
    additionalOperations:
      PURGE: {operationId: same, responses: {"200": {description: d}}}
webhooks:
  hook:
    post: {operationId: same, responses: {"200": {description: d}}}
`, []string{"paths./a.additionalOperations.PURGE.operationId", "webhooks.hook.post.operationId"}},
	} {
		t.Run(name, func(t *testing.T) {
			var paths []string
			for _, fix := range fixWith(t, tt.doc, WithEnabledFixes(FixTypeDuplicateOperationId)).Fixes {
				paths = append(paths, fix.Path)
			}
			assert.Equal(t, tt.want, paths)
		})
	}
}

// A collector of a pass knows the reusable schemas from where its own version
// keeps them, so a schema held anywhere else counts as outside them.
func TestAPassCollectorKnowsTheReusableSchemasOfItsVersion(t *testing.T) {
	const ref = "#/components/schemas/A"
	doc := &parser.OAS3Document{Components: &parser.Components{Schemas: map[string]*parser.Schema{"S": {Ref: ref}}}}
	for version, outside := range map[parser.OASVersion]bool{parser.OASVersion300: false, parser.OASVersion20: true} {
		c := newPassCollector(version)
		c.CollectOAS3(doc)
		assert.True(t, c.RefsByType[RefTypeSchema][ref])
		assert.Equal(t, outside, c.outsidePool[ref], "%s", version)
	}
}

func TestARenamedSchemaIsReportedAtItsOldPlace(t *testing.T) {
	for want, doc := range map[string]string{
		"definitions.R[a]": `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  'R[a]': {type: string}
`,
		"components.schemas.R[a]": `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    'R[a]': {type: string}
`,
	} {
		result := fixWith(t, doc, WithEnabledFixes(FixTypeRenamedGenericSchema))
		require.Len(t, result.Fixes, 1)
		assert.Equal(t, want, result.Fixes[0].Path)
	}
}
