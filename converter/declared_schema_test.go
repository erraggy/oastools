package converter

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// declarationParts is every keyword that holds a schema, as a schema of a
// declaration writes it with SUB in it.
var declarationParts = []string{
	"properties: {p: SUB}", "patternProperties: {p: SUB}", "dependentSchemas: {p: SUB}", "$defs: {p: SUB}",
	"additionalProperties: SUB", "additionalProperties: [SUB]", "unevaluatedProperties: SUB", "unevaluatedProperties: [SUB]",
	"unevaluatedItems: SUB", "unevaluatedItems: [SUB, SUB]", "propertyNames: SUB", "not: SUB", "contains: SUB", "contentSchema: SUB",
	"if: SUB", "then: SUB", "else: SUB",
	"items: SUB", "items: [SUB, SUB]", "additionalItems: SUB", "additionalItems: [SUB]", "prefixItems: [SUB, SUB]",
	"items: [SUB, SUB], additionalItems: SUB", "items: [SUB], additionalItems: [SUB]",
	"prefixItems: [SUB, SUB], items: SUB", "prefixItems: [SUB], items: [SUB]", "prefixItems: [SUB], additionalItems: SUB",
	"prefixItems: [SUB], additionalItems: [SUB]", "prefixItems: [SUB], items: [SUB], additionalItems: [SUB]",
	"prefixItems: [false, SUB], items: SUB", "prefixItems: [~, SUB]", "items: [~, SUB, true]",
	"allOf: [SUB, SUB]", "anyOf: [SUB, {type: 'null'}]", "oneOf: [SUB]",
	"anyOf: [SUB, {type: object}]", "oneOf: [{type: array, items: SUB}, {type: object}]",
	"anyOf: [{type: array, prefixItems: [SUB, {const: 1}, SUB]}, {type: object}]",
}

// reportedParts is schemas that the passes over a declaration report, with some
// that they do not.
var reportedParts = []string{
	"{}", "false", "true", "{type: string, enum: [a], default: a, x-e: 1}",
	"{$ref: '#/components/schemas/T'}", "{$ref: '#/components/schemas/T', maxLength: 1}",
	"{$schema: 'http://json-schema.org/draft-07/schema#', $ref: '#/components/schemas/T', maxLength: 1}",
	"{$schema: '?', $ref: '#/components/schemas/T', maxLength: 1}",
	"{not: {$ref: '#/components/schemas/T', maxLength: 1}, if: {$schema: '?', $ref: '#/components/schemas/T', maxLength: 1}}",
	"{discriminator: {propertyName: k}}",
	"{discriminator: {propertyName: k, mapping: {a: '#/components/schemas/T'}, x-d: 1, defaultMapping: '#/components/schemas/T'}}",
	"{type: array, prefixItems: [false, {type: string}]}", "{prefixItems: [false]}",
	"{items: [{}], additionalItems: [{}]}", "{additionalProperties: [{prefixItems: [false]}]}",
	"{prefixItems: [{}], additionalItems: {prefixItems: [false]}}",
	"{type: array, items: {type: object, properties: {q: {prefixItems: [{}, false]}}}}",
}

// randomDeclaration writes a schema made of declarationParts and reportedParts,
// at most depth deep.
func randomDeclaration(r *rand.Rand, depth int) string {
	pick := func(from []string) string { return from[r.IntN(len(from))] }
	if depth == 0 || r.IntN(4) == 0 {
		return pick(append([]string{"{$ref: '#/components/schemas/C'}"}, reportedParts...))
	}
	keys := map[string]bool{}
	var parts []string
	if r.IntN(4) != 0 {
		parts = append(parts, "type: "+pick([]string{"array", "array", "object", "string"}))
	}
	if r.IntN(6) == 0 {
		parts = append(parts, "$schema: "+pick([]string{"'http://json-schema.org/draft-07/schema#'", "'https://a.example/unknown'"}))
	}
	for range 1 + r.IntN(3) {
		part := pick(declarationParts)
		written := []string{part[:strings.Index(part, ":")]}
		if strings.HasSuffix(written[0], "tems") {
			for _, key := range []string{"items", "additionalItems"} {
				if strings.Contains(part, ", "+key+": ") {
					written = append(written, key)
				}
			}
		}
		if slices.ContainsFunc(written, func(key string) bool { return keys[key] }) {
			continue
		}
		for _, key := range written {
			keys[key] = true
		}
		for strings.Contains(part, "SUB") {
			part = strings.Replace(part, "SUB", randomDeclaration(r, depth-1), 1)
		}
		parts = append(parts, part)
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// What a declaration leaves out of the copy it is made from reports what it does
// when all of the schema is copied, at every use, and the declaration is the same.
func TestADeclarationReportsWhatTheWholeSchemaDoes(t *testing.T) {
	if testing.Short() {
		t.Skip("large documents: skipped in short mode, which the race detector run uses")
	}
	declarations := make([]string, 0, 3*len(reportedParts)*len(declarationParts)+3000)
	for _, part := range declarationParts {
		for _, sub := range reportedParts {
			for _, typed := range []string{"type: array, ", "type: object, ", ""} {
				declarations = append(declarations, "{"+typed+strings.ReplaceAll(part, "SUB", sub)+"}")
			}
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	for range 3000 {
		declarations = append(declarations, randomDeclaration(r, 3))
	}
	const batch = 50
	reported, chunk := 0, 0
	dialects := []string{"", "http://json-schema.org/draft-07/schema#", "https://a.example/document"}
	for some := range slices.Chunk(declarations, batch) {
		// The chunks take the dialects of the document in turn.
		dialects = append(dialects[1:], dialects[0])
		for _, version := range []string{"3.0.3", "3.1.0"} {
			doc := "openapi: " + version + "\ninfo: {title: t, version: '1'}\npaths: {}\ncomponents:\n  schemas:\n    T: {type: string}\n    C: " + some[0] + "\n"
			for i, declaration := range some {
				doc += "    " + string(rune('a'+i%26)) + string(rune('a'+i/26)) + ": " + declaration + "\n"
			}
			parsed := parseRepeated(t, doc)
			src, ok := parsed.OAS3Document()
			require.True(t, ok)

			convert := func(c *Converter, rewrite func(*parser.Schema, *ConversionResult, docpath.Route) *parser.Schema, source *parser.Schema, path docpath.Route) (oas2TypedValue, []ConversionIssue) {
				result := &ConversionResult{SourceVersion: version, SourceOASVersion: src.OASVersion, TargetVersion: "2.0", TargetOASVersion: parser.OASVersion20}
				c.issues = c.newKeeper()
				declared := c.inlineSchema(source, "Parameter", result, path)
				if declared == nil {
					c.finishIssues(result)
					return oas2TypedValue{}, result.Issues
				}
				value := c.oas2TypedValueFromSchema(rewrite(declared, result, path), "Parameter", result, path)
				c.finishIssues(result)
				return value, result.Issues
			}
			// Everything the one remembers is new for each use to the other.
			var all *Converter
			whole := func(s *parser.Schema, result *ConversionResult, path docpath.Route) *parser.Schema {
				copied := s.DeepCopy()
				all.spellDeclaration(copied, result, path, path, func(declaredPass) {})
				return copied
			}
			kept := newConverter()
			kept.sourceSchemas, kept.documentDialect = src.Components.Schemas, dialects[0]
			if chunk++; chunk%4 < 2 {
				// Nothing more is remembered, so every part is read at each use.
				kept.declared.remembered = maxRememberedReports
			}
			for name, component := range src.Components.Schemas {
				before := component.DeepCopy()
				ref := &parser.Schema{Ref: "#/components/schemas/" + name}
				for use, source := range []*parser.Schema{
					component, ref, ref,
					{Type: "array", Items: ref},
					{Type: "array", Items: component, Schema: "https://a.example/unknown"},
					{Type: "array", Items: component, Schema: "https://a.example/another"},
					{Type: "array", Items: component, Schema: "https://json-schema.org/draft/2020-12/schema"},
					{Type: "array", PrefixItems: []*parser.Schema{{Type: "string"}, component, ref}},
					{Type: "array", Items: []*parser.Schema{component, ref}, Schema: "http://json-schema.org/draft-07/schema#"},
				} {
					path := "p[" + string(rune('0'+use)) + "]"
					all = newConverter()
					all.sourceSchemas, all.documentDialect = src.Components.Schemas, dialects[0]
					want, wantIssues := convert(all, whole, source, docpath.RouteOf(path))
					got, gotIssues := convert(kept, kept.rewriteDeclaredSchema, source, docpath.RouteOf(path))
					require.Equal(t, want, got, "%s use %d", name, use)
					require.Equal(t, wantIssues, gotIssues, "%s use %d", name, use)
					reported += len(gotIssues)
				}
				require.Equal(t, before, component, "the source is written to")
			}
		}
	}
	assert.Greater(t, reported, 100_000)
}

// The extensions of the copy are its own, since a pass may write to them.
func TestADeclarationHasExtensionsOfItsOwn(t *testing.T) {
	element := &parser.Schema{Type: "string", Extra: map[string]any{"x-e": 1}}
	source := &parser.Schema{Type: "array", Items: element, Extra: map[string]any{"x-e": 1}}
	got := newConverter().rewriteDeclaredSchema(source, &ConversionResult{}, docpath.RouteOf("p"))
	assert.Equal(t, source, got)
	got.Extra["x-f"] = true
	items, ok := got.Items.(*parser.Schema)
	require.True(t, ok)
	items.Extra["x-f"] = true
	assert.Equal(t, map[string]any{"x-e": 1}, source.Extra)
	assert.Equal(t, map[string]any{"x-e": 1}, element.Extra)
}

// A const says nothing before OAS 3.1, and so names no type for an alternative.
func TestAConstNamesATypeOnlyWhereItIsRead(t *testing.T) {
	for version, want := range map[string]string{"3.0.3": "string", "3.1.0": "integer"} {
		parsed := parseRepeated(t, "openapi: "+version+`
info: {title: t, version: '1'}
paths:
  /a:
    get:
      parameters: [{name: q, in: query, schema: {anyOf: [{const: 1}, {type: object}]}}]
      responses: {'200': {description: d}}
`)
		result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"))
		require.NoError(t, err)
		doc, ok := result.Document.(*parser.OAS2Document)
		require.True(t, ok)
		assert.Equal(t, want, doc.Paths["/a"].Get.Parameters[0].Type, version)
	}
}
