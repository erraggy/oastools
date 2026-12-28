package converter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// TestDraftOf checks which draft each dialect id is read as, with and without
// the empty fragment, and that nothing looser is accepted.
func TestDraftOf(t *testing.T) {
	for dialect, want := range map[string]schemaDraft{
		"": draft2020,
		"http://json-schema.org/draft-04/schema#":              draft04,
		"http://json-schema.org/draft-04/schema":               draft04,
		"http://json-schema.org/draft-06/schema#":              draft06,
		"http://json-schema.org/draft-07/schema#":              draft07,
		"http://json-schema.org/draft-07/schema":               draft07,
		"https://json-schema.org/draft/2019-09/schema":         draft2019,
		"https://json-schema.org/draft/2020-12/schema":         draft2020,
		"https://json-schema.org/draft/2020-12/schema#":        draft2020,
		"https://spec.openapis.org/oas/3.1/dialect/base":       draft2020,
		"https://spec.openapis.org/oas/3.2/dialect/2025-09-17": draft2020,
		"https://spec.openapis.org/oas/3.2/dialect/base":       draft2020,
		"https://spec.openapis.org/oas/3.1/dialect/2024-11-10": draft2020,
		"https://spec.openapis.org/oas/3.1/dialect/2024-13-10": draftUnknown,
		"https://spec.openapis.org/oas/3.1/dialect/2024-1-10":  draftUnknown,
		"https://spec.openapis.org/oas/3.2/dialect/":           draftUnknown,
		"https://spec.openapis.org/oas/3.2/dialect/base/x":     draftUnknown,
		"https://spec.openapis.org/oas/3.3/dialect/base":       draftUnknown,
		"#": draftUnknown,
		"https://json-schema.org/draft-07/schema#": draftUnknown,
		"http://json-schema.org/draft-07/schema/":  draftUnknown,
		"HTTP://json-schema.org/draft-07/schema#":  draftUnknown,
		"https://example.com/dialect":              draftUnknown,
	} {
		assert.Equal(t, want, draftOf(dialect), dialect)
	}
}

// TestOAS32BaseDialectIsKnown checks that a document naming the OAS 3.2 base
// dialect is read as applying what stands beside a $ref.
func TestOAS32BaseDialectIsKnown(t *testing.T) {
	result, err := ConvertWithOptions(WithFilePath("../testdata/petstore-3.2.yaml"), WithTargetVersion("3.0.3"))
	require.NoError(t, err)
	for _, issue := range result.Issues {
		assert.NotContains(t, issue.Message, "does not know the dialect", issue.Path)
	}

	result = convertSpec(t, `openapi: 3.2.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://spec.openapis.org/oas/3.2/dialect/base
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', minLength: 3}
`, "3.0.3")
	assert.Equal(t, &parser.Schema{AllOf: []*parser.Schema{{Ref: "#/components/schemas/Str"}}, MinLength: new(3)}, schemasOf(t, result)["S"])
}

// schemasOf returns the component schemas or definitions of a conversion.
func schemasOf(t *testing.T, result *ConversionResult) map[string]*parser.Schema {
	t.Helper()
	if doc, ok := result.Document.(*parser.OAS3Document); ok {
		return doc.Components.Schemas
	}
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	return doc.Definitions
}

// TestRefSiblingsFollowTheDialect checks that a keyword beside a $ref in an OAS
// 3.1 or later source is read as the schema's dialect reads it going to OAS 3.0
// and 2.0: moved with the $ref into an allOf where the dialect applies it, left
// where it ignores it, and left with a warning where it is not known.
func TestRefSiblingsFollowTheDialect(t *testing.T) {
	const (
		applied = iota
		ignored
		unknown
	)
	tests := []struct {
		name    string
		spec    string
		reading int
		// schema and dialect are the $schema the converted S holds, and the
		// dialect a warning names.
		schema, dialect string
		// property is set where S is under the property p of O, whose $schema is
		// outer.
		property bool
		outer    string
	}{
		{
			name: "document draft-07",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', minLength: 3}
`,
			reading: ignored,
		},
		{
			name: "document 2019-09",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://json-schema.org/draft/2019-09/schema
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', minLength: 3}
`,
			reading: applied,
		},
		{
			name: "document 2020-12",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://json-schema.org/draft/2020-12/schema
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', minLength: 3}
`,
			reading: applied,
		},
		{
			name: "document OAS 3.1 base",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://spec.openapis.org/oas/3.1/dialect/base
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', minLength: 3}
`,
			reading: applied,
		},
		{
			name: "document OAS 3.2",
			spec: `openapi: 3.2.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://spec.openapis.org/oas/3.2/dialect/2025-09-17
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', minLength: 3}
`,
			reading: applied,
		},
		{
			name: "document unknown",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://example.com/dialect
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', minLength: 3}
`,
			reading: unknown,
			dialect: "https://example.com/dialect",
		},
		{
			name: "the schema itself",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', $schema: 'http://json-schema.org/draft-07/schema#', minLength: 3}
`,
			reading: ignored,
			schema:  "http://json-schema.org/draft-07/schema#",
		},
		{
			name: "an ancestor",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    O:
      $schema: http://json-schema.org/draft-06/schema#
      properties:
        p: {$ref: '#/components/schemas/Str', minLength: 3}
`,
			reading:  ignored,
			property: true,
			outer:    "http://json-schema.org/draft-06/schema#",
		},
		{
			name: "a schema overriding the document",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', $schema: 'https://json-schema.org/draft/2020-12/schema', minLength: 3}
`,
			reading: applied,
			schema:  "https://json-schema.org/draft/2020-12/schema",
		},
		{
			name: "a schema overriding an ancestor",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    O:
      $schema: http://json-schema.org/draft-04/schema#
      properties:
        p: {$ref: '#/components/schemas/Str', $schema: 'https://example.com/dialect', minLength: 3}
`,
			reading:  unknown,
			schema:   "https://example.com/dialect",
			dialect:  "https://example.com/dialect",
			property: true,
			outer:    "http://json-schema.org/draft-04/schema#",
		},
	}
	for _, tt := range tests {
		for target, ref := range map[string]string{"3.0.3": "#/components/schemas/Str", "2.0": "#/definitions/Str"} {
			t.Run(tt.name+" to "+target, func(t *testing.T) {
				result := convertSpec(t, tt.spec, target)
				want := &parser.Schema{Ref: ref, Schema: tt.schema, MinLength: new(3)}
				if tt.reading == applied {
					want.Ref, want.AllOf = "", []*parser.Schema{{Ref: ref}}
				}
				name, path := "S", "components.schemas.S"
				if tt.property {
					want = &parser.Schema{Schema: tt.outer, Properties: map[string]*parser.Schema{"p": want}}
					name, path = "O", "components.schemas.O.properties.p"
				}
				assert.Equal(t, want, schemasOf(t, result)[name])

				issues := issuesAt(result, path)
				if tt.reading == ignored {
					assert.Empty(t, issues)
					return
				}
				require.Len(t, issues, 1)
				if tt.reading == applied {
					assert.Equal(t, SeverityInfo, issues[0].Severity)
					assert.Contains(t, issues[0].Message, "moved into 'allOf'")
					return
				}
				assert.Equal(t, SeverityWarning, issues[0].Severity)
				assert.Equal(t, []string{"Keywords kept beside a $ref, not moved with it into an 'allOf': the converter does not know the dialect '" + tt.dialect +
					"', so it cannot tell whether they apply | OAS " + target + " ignores a keyword beside a $ref. Move the $ref into an 'allOf' with them if they are meant to apply, or remove them if not"},
					reportsAt(result, path))
			})
		}
	}
}

// TestDialectScopeEndsWithItsSchema checks that a $schema reaches what is nested
// in its schema and nothing beside it, on every run, whatever order the
// properties are visited in.
func TestDialectScopeEndsWithItsSchema(t *testing.T) {
	const spec = `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    O:
      properties:
        a: {$ref: '#/components/schemas/Str', minLength: 1}
        b:
          $schema: http://json-schema.org/draft-07/schema#
          properties:
            p: {items: {$ref: '#/components/schemas/Str', minLength: 1}}
        c: {items: {$ref: '#/components/schemas/Str', minLength: 1}}
      not: {$ref: '#/components/schemas/Str', minLength: 1}
`
	ref := "#/components/schemas/Str"
	moved := &parser.Schema{AllOf: []*parser.Schema{{Ref: ref}}, MinLength: new(1)}
	left := &parser.Schema{Ref: ref, MinLength: new(1)}
	want := &parser.Schema{
		Properties: map[string]*parser.Schema{
			"a": moved,
			"b": {
				Schema:     "http://json-schema.org/draft-07/schema#",
				Properties: map[string]*parser.Schema{"p": {Items: left}},
			},
			"c": {Items: moved},
		},
		Not: moved,
	}
	for range 50 {
		require.Equal(t, want, schemasOf(t, convertSpec(t, spec, "3.0.3"))["O"])
	}
}

// TestFlagsBesideRefFollowTheDialect checks what becomes of writeOnly,
// deprecated and nullable beside a $ref going from OAS 3.1 to 2.0 where the
// dialect ignores them and where it is not known.
func TestFlagsBesideRefFollowTheDialect(t *testing.T) {
	tests := []struct {
		name    string
		spec    string
		want    *parser.Schema
		reports []string
	}{
		{
			name: "ignored",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', writeOnly: true, deprecated: true, type: [string, "null"]}
`,
			want: &parser.Schema{Ref: "#/definitions/Str", Type: []any{"string", "null"}},
			reports: []string{
				"'deprecated: true' beside a $ref dropped, where it had no effect | The dialect 'http://json-schema.org/draft-07/schema#' ignores a keyword beside a $ref, and OAS 2.0 has no 'deprecated'",
				"'writeOnly: true' beside a $ref dropped, where it had no effect | The dialect 'http://json-schema.org/draft-07/schema#' ignores a keyword beside a $ref, and OAS 2.0 has no 'writeOnly'",
			},
		},
		{
			name: "not known",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://example.com/dialect
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', writeOnly: true, nullable: true}
`,
			want: &parser.Schema{Ref: "#/definitions/Str", WriteOnly: true, Nullable: true},
			reports: []string{
				"Keywords kept beside a $ref, not moved with it into an 'allOf': the converter does not know the dialect 'https://example.com/dialect', so it cannot tell whether they apply | OAS 2.0 ignores a keyword beside a $ref. Move the $ref into an 'allOf' with them if they are meant to apply, or remove them if not",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "2.0")
			assert.Equal(t, tt.want, schemasOf(t, result)["S"])
			assert.Equal(t, tt.reports, reportsAt(result, "components.schemas.S"))
		})
	}
}

// TestNullReadByTheDialect checks that a keyword the schema's dialect does not
// have is not counted as refusing null going to OAS 2.0, and that one it has is.
func TestNullReadByTheDialect(t *testing.T) {
	const written = "'null' in 'type' written as 'x-nullable: true'"
	extension := map[string]any{"x-nullable": true}
	tests := []struct {
		name    string
		spec    string
		want    *parser.Schema
		message string
	}{
		{
			name: "draft-07 has no $dynamicRef",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths: {}
components:
  schemas:
    S: {type: [string, "null"], $dynamicRef: '#x'}
`,
			want:    &parser.Schema{Type: "string", DynamicRef: "#x", Extra: extension},
			message: written,
		},
		{
			name: "2020-12 has $dynamicRef",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {type: [string, "null"], $dynamicRef: '#x'}
`,
			want:    &parser.Schema{Type: []any{"string", "null"}, DynamicRef: "#x"},
			message: "Schema admits null only where its other keywords do; left as written",
		},
		{
			name: "draft-04 has no const",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {$schema: 'http://json-schema.org/draft-04/schema#', type: [string, "null"], const: a}
`,
			want:    &parser.Schema{Schema: "http://json-schema.org/draft-04/schema#", Type: "string", Const: "a", Extra: extension},
			message: written,
		},
		{
			name: "draft-07 has const",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths: {}
components:
  schemas:
    S: {type: [string, "null"], const: a}
`,
			want:    &parser.Schema{Type: "string", Const: "a"},
			message: "'null' in 'type' removed, with no 'x-nullable: true' written, since 'const' is not null and refuses null",
		},
		{
			name: "draft-06 has no if",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-06/schema#
paths: {}
components:
  schemas:
    S: {type: [string, "null"], if: {type: string}}
`,
			want:    &parser.Schema{Type: "string", If: &parser.Schema{Type: "string"}, Extra: extension},
			message: written,
		},
		{
			name: "draft-07 has if",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths: {}
components:
  schemas:
    S: {type: [string, "null"], if: {type: string}}
`,
			want:    &parser.Schema{Type: []any{"string", "null"}, If: &parser.Schema{Type: "string"}},
			message: "Schema admits null only where its other keywords do; left as written",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "2.0")
			assert.Equal(t, tt.want, schemasOf(t, result)["S"])
			assert.Contains(t, messagesAt(result, "components.schemas.S"), tt.message)
		})
	}
}

// TestIgnoredRefSiblingsFollowTheOutputDialect checks a source that ignores the
// keywords beside a $ref and carries a dialect into an OAS 3.1 output: they are
// left where that dialect ignores them too, and dropped where it is not known.
func TestIgnoredRefSiblingsFollowTheOutputDialect(t *testing.T) {
	const ref = "#/components/schemas/Str"
	tests := []struct {
		name    string
		spec    string
		apply   bool
		want    *parser.Schema
		path    string
		reports []string
	}{
		{
			name: "3.0 to draft-07",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', minLength: 3}
`,
			want:    &parser.Schema{Ref: ref, MinLength: new(3)},
			path:    "components.schemas.S.minLength",
			reports: []string{},
		},
		{
			name: "3.0 to one not known",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
jsonSchemaDialect: https://example.com/dialect
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', minLength: 3}
`,
			want: &parser.Schema{Ref: ref},
			path: "components.schemas.S.minLength",
			reports: []string{
				"'minLength' beside a $ref dropped: OAS 3.0 ignores it there, and the dialect 'https://example.com/dialect', which the converter does not know, may apply it | Move it into an 'allOf' with the $ref if it is meant to apply",
			},
		},
		{
			name: "2.0 to draft-07 with the option",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Str: {type: string}
  S: {$ref: '#/definitions/Str', $schema: 'http://json-schema.org/draft-07/schema#', x-deprecated: true}
`,
			apply: true,
			want: &parser.Schema{
				Schema: "http://json-schema.org/draft-07/schema#", AllOf: []*parser.Schema{{Ref: ref}}, Deprecated: true,
			},
			path: "components.schemas.S",
			reports: []string{
				"$ref " + ref + " moved into 'allOf', so the keywords beside it apply | The dialect 'http://json-schema.org/draft-07/schema#' ignores a keyword beside a $ref",
				"'x-deprecated: true' replaced by 'deprecated: true' | OAS 3.1.0 has the keyword",
			},
		},
		{
			name: "2.0 to one not known with the option",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Str: {type: string}
  S: {$ref: '#/definitions/Str', $schema: 'https://example.com/dialect', x-deprecated: true, minLength: 3}
`,
			apply: true,
			want: &parser.Schema{
				Schema: "https://example.com/dialect", AllOf: []*parser.Schema{{Ref: ref}}, Deprecated: true,
			},
			path: "components.schemas.S",
			reports: []string{
				"$ref " + ref + " moved into 'allOf', so the keywords beside it apply | The converter does not know the dialect 'https://example.com/dialect', which may ignore a keyword beside a $ref",
				"'x-deprecated: true' replaced by 'deprecated: true' | OAS 3.1.0 has the keyword",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)
			result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("3.1.0"), WithApplyExtensionsBesideRef(tt.apply))
			require.NoError(t, err)
			assert.Equal(t, tt.want, schemasOf(t, result)["S"])
			assert.Equal(t, tt.reports, reportsAt(result, tt.path))
		})
	}
}

// TestInlineDeclarationFollowsTheDialect checks that an OAS 2.0 parameter or
// header takes the keywords beside a $ref of its schema only where the schema's
// dialect applies them, as a schema does, and that a dialect that is not known is
// reported once.
func TestInlineDeclarationFollowsTheDialect(t *testing.T) {
	unread := func(dialect string) []string {
		return []string{"Keywords beside a $ref left out: the converter does not know the dialect '" + dialect +
			"', so it cannot tell whether they apply | An OAS 2.0 inline declaration has no $ref to leave them beside. Move the $ref into an 'allOf' with them if they are meant to apply, or remove them if not"}
	}
	tests := []struct {
		name      string
		spec      string
		minLength *int
		// below is where the $ref stands, under the declaration's schema.
		below   string
		reports []string
	}{
		{
			name: "draft-07",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths:
  /a:
    get:
      parameters:
        - {name: a, in: query, schema: {$ref: '#/components/schemas/Str', minLength: 3, not: {type: integer}, if: {type: string}, writeOnly: true}}
      responses:
        "200": {description: ok, headers: {X-A: {schema: {$ref: '#/components/schemas/Str', minLength: 3, not: {type: integer}, if: {type: string}, writeOnly: true}}}}
components:
  schemas:
    Str: {type: string}
`,
			reports: []string{},
		},
		{
			name: "not known",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://example.com/d
paths:
  /a:
    get:
      parameters:
        - {name: a, in: query, schema: {$ref: '#/components/schemas/Str', minLength: 3, not: {type: integer}, if: {type: string}, writeOnly: true}}
      responses:
        "200": {description: ok, headers: {X-A: {schema: {$ref: '#/components/schemas/Str', minLength: 3, not: {type: integer}, if: {type: string}, writeOnly: true}}}}
components:
  schemas:
    Str: {type: string}
`,
			reports: unread("https://example.com/d"),
		},
		{
			name: "draft-07 on the schema",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: a, in: query, schema: {$schema: 'http://json-schema.org/draft-07/schema#', $ref: '#/components/schemas/Str', minLength: 3}}
      responses:
        "200": {description: ok, headers: {X-A: {schema: {$schema: 'http://json-schema.org/draft-07/schema#', $ref: '#/components/schemas/Str', minLength: 3}}}}
components:
  schemas:
    Str: {type: string}
`,
			reports: []string{},
		},
		{
			name: "2020-12 on the schema of a draft-07 document",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths:
  /a:
    get:
      parameters:
        - {name: a, in: query, schema: {$schema: 'https://json-schema.org/draft/2020-12/schema', $ref: '#/components/schemas/Str', minLength: 3}}
      responses:
        "200": {description: ok, headers: {X-A: {schema: {$schema: 'https://json-schema.org/draft/2020-12/schema', $ref: '#/components/schemas/Str', minLength: 3}}}}
components:
  schemas:
    Str: {type: string}
`,
			minLength: new(3),
			reports:   []string{},
		},
		{
			name: "a component is not read by the dialect of the schema naming it",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: a, in: query, schema: {$schema: 'https://example.com/d', $ref: '#/components/schemas/Three'}}
      responses:
        "200": {description: ok, headers: {X-A: {schema: {$schema: 'https://example.com/d', $ref: '#/components/schemas/Three'}}}}
components:
  schemas:
    Str: {type: string}
    Three: {$ref: '#/components/schemas/Str', minLength: 3}
`,
			minLength: new(3),
			reports:   []string{},
		},
		{
			name: "under an allOf member that names it",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: a, in: query, schema: {allOf: [{$schema: 'https://example.com/d', allOf: [{$ref: '#/components/schemas/Str', minLength: 3}]}]}}
      responses:
        "200": {description: ok, headers: {X-A: {schema: {allOf: [{$schema: 'https://example.com/d', allOf: [{$ref: '#/components/schemas/Str', minLength: 3}]}]}}}}
components:
  schemas:
    Str: {type: string}
`,
			below:   ".allOf[0].allOf[0]",
			reports: unread("https://example.com/d"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "2.0")
			doc, ok := result.Document.(*parser.OAS2Document)
			require.True(t, ok)
			get := doc.Paths["/a"].Get
			require.Len(t, get.Parameters, 1)
			assert.Equal(t, "string", get.Parameters[0].Type)
			assert.Equal(t, tt.minLength, get.Parameters[0].MinLength)
			header := get.Responses.Codes["200"].Headers["X-A"]
			assert.Equal(t, "string", header.Type)
			assert.Equal(t, tt.minLength, header.MinLength)
			for _, at := range []string{"paths./a.get.parameters[0]", "paths./a.get.responses.200.headers.X-A"} {
				assert.Equal(t, tt.reports, reportsAt(result, at+".schema"+tt.below))
			}
			assert.Equal(t, 2*len(tt.reports), result.WarningCount)
		})
	}
}

// TestInlineElementsKeepTheirDialect checks that the elements of an array are
// read by the dialect of the schema they are written in, where the type that
// makes it an array is written in another.
func TestInlineElementsKeepTheirDialect(t *testing.T) {
	result := convertSpec(t, `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - name: a
          in: query
          schema:
            type: array
            allOf:
              - $schema: http://json-schema.org/draft-07/schema#
                items: {$ref: '#/components/schemas/Str', minLength: 3}
      responses: {"200": {description: ok}}
components:
  schemas:
    Str: {type: string}
`, "2.0")
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	assert.Equal(t, &parser.Items{Type: "string"}, doc.Paths["/a"].Get.Parameters[0].Items)
}

// TestFeaturesBesideRefFollowTheDialect checks that a keyword OAS 2.0 lacks is
// reported beside a $ref only where the schema's dialect applies it.
func TestFeaturesBesideRefFollowTheDialect(t *testing.T) {
	const feature = "Schema uses 'if' which is OAS 3.1+ (JSON Schema 2020-12)"
	tests := []struct {
		name     string
		spec     string
		warnings int
	}{
		{
			name: "draft-07",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', if: {type: string}}
`,
		},
		{
			name: "draft-07 on the schema above",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$schema: 'http://json-schema.org/draft-07/schema#', items: {$ref: '#/components/schemas/Str', if: {type: string}}}
`,
		},
		{
			name: "2020-12",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', if: {type: string}}
`,
			warnings: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "2.0")
			assert.Equal(t, tt.warnings, result.WarningCount, "%v", result.Issues)
			if tt.warnings > 0 {
				requireIssue(t, result, "components.schemas.S", SeverityWarning, feature)
			}
		})
	}
}

// TestNullUnderAnUnknownDialect checks that a schema with a keyword for null,
// in a dialect the converter does not know, is left as written going to OAS 2.0
// with one report, and that one with none is not reported.
func TestNullUnderAnUnknownDialect(t *testing.T) {
	const (
		null      = "Keywords for null left as written: the converter does not know the dialect 'https://example.com/d', so it cannot tell whether null is admitted | OAS 2.0 documents admit null with 'x-nullable: true'. Write it in the output if null is meant to be accepted, or name a dialect the converter knows"
		siblings  = "Keywords kept beside a $ref, not moved with it into an 'allOf': the converter does not know the dialect 'https://example.com/d', so it cannot tell whether they apply | OAS 2.0 ignores a keyword beside a $ref. Move the $ref into an 'allOf' with them if they are meant to apply, or remove them if not"
		extension = "'x-nullable: true' left as written, which OAS 2.0 reads as admitting null whatever the schema's other keywords refuse | OAS 3.x gives the extension no meaning. Remove it if that is not meant"
	)
	tests := []struct {
		name, spec string
		want       *parser.Schema
		reports    []string
	}{
		{
			name: "a type list beside a const",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://example.com/d
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {type: [string, "null"], const: a}
`,
			want:    &parser.Schema{Type: []any{"string", "null"}, Const: "a"},
			reports: []string{null},
		},
		{
			name: "a type list alone",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://example.com/d
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {type: [string, "null"]}
`,
			want:    &parser.Schema{Type: []any{"string", "null"}},
			reports: []string{null},
		},
		{
			name: "a null type beside a const",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://example.com/d
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {type: "null", const: a}
`,
			want:    &parser.Schema{Type: "null", Const: "a"},
			reports: []string{null},
		},
		{
			name: "an anyOf with a null member",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://example.com/d
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {anyOf: [{type: string}, {type: "null"}]}
`,
			want:    &parser.Schema{AnyOf: []*parser.Schema{{Type: "string"}, {Type: "null"}}},
			reports: []string{null},
		},
		{
			name: "a nullable",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://example.com/d
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {type: string, nullable: true}
`,
			want:    &parser.Schema{Type: "string", Nullable: true},
			reports: []string{null},
		},
		{
			name: "a nullable beside a $ref",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://example.com/d
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', nullable: true}
`,
			want:    &parser.Schema{Ref: "#/definitions/Str", Nullable: true},
			reports: []string{null},
		},
		{
			name: "a type list beside a $ref",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://example.com/d
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', type: [string, "null"]}
`,
			want:    &parser.Schema{Ref: "#/definitions/Str", Type: []any{"string", "null"}},
			reports: []string{siblings},
		},
		{
			name: "an x-nullable beside a type list",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://example.com/d
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {type: [string, "null"], x-nullable: true}
`,
			want:    &parser.Schema{Type: []any{"string", "null"}, Extra: map[string]any{"x-nullable": true}},
			reports: []string{null},
		},
		{
			name: "an x-nullable beside a const",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://example.com/d
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {const: a, x-nullable: true}
`,
			want:    &parser.Schema{Const: "a", Extra: map[string]any{"x-nullable": true}},
			reports: []string{extension},
		},
		{
			name: "null alone",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://example.com/d
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {type: "null"}
`,
			want:    &parser.Schema{Type: "null"},
			reports: []string{},
		},
		{
			name: "no keyword for null",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://example.com/d
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {type: string, const: a}
`,
			want:    &parser.Schema{Type: "string", Const: "a"},
			reports: []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "2.0")
			assert.Equal(t, tt.want, schemasOf(t, result)["S"])
			assert.Equal(t, tt.reports, reportsAt(result, "components.schemas.S"))
			assert.Equal(t, len(tt.reports), result.WarningCount, "%v", result.Issues)
		})
	}
}

// TestFeaturesARefPointsToBesideARefAreReported checks that a schema in a
// keyword an ignoring dialect or version leaves beside a $ref is checked for what
// OAS 2.0 lacks where another $ref names it or a schema applying it, or may, and
// not otherwise, on every run.
func TestFeaturesARefPointsToBesideARefAreReported(t *testing.T) {
	const feature = "Schema uses 'contains' which is OAS 3.1+ (JSON Schema 2020-12)"
	tests := []struct {
		name, spec string
		want       []string
	}{
		{
			name: "draft-07",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      contains: {type: string}
      properties:
        p: {type: array, contains: {type: string}}
        q: {type: object, properties: {r: {type: array, contains: {type: string}}}}
        s: {type: array, contains: {type: string}}
        t: {$ref: '#/components/schemas/Str', contains: {type: string}}
    B: {$ref: '#/components/schemas/A/properties/p'}
    C: {$ref: '#/components/schemas/A/properties/q/properties/r'}
    D: {$ref: '#/components/schemas/A/properties/t'}
`,
			want: []string{
				"components.schemas.A.properties.p",
				"components.schemas.A.properties.q.properties.r",
			},
		},
		{
			name: "OAS 3.0",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      contains: {type: string}
      properties:
        p: {type: array, contains: {type: string}}
        q: {type: object, properties: {r: {type: array, contains: {type: string}}}}
        s: {type: array, contains: {type: string}}
        t: {$ref: '#/components/schemas/Str', contains: {type: string}}
    B: {$ref: '#/components/schemas/A/properties/p'}
    C: {$ref: '#/components/schemas/A/properties/q/properties/r'}
    D: {$ref: '#/components/schemas/A/properties/t'}
`,
			want: []string{
				"components.schemas.A.properties.p",
				"components.schemas.A.properties.q.properties.r",
			},
		},
		{
			name: "draft-07 with nothing pointing in",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      contains: {type: string}
      properties:
        p: {type: array, contains: {type: string}}
        q: {type: object, properties: {r: {type: array, contains: {type: string}}}}
        s: {type: array, contains: {type: string}}
        t: {$ref: '#/components/schemas/Str', contains: {type: string}}
`,
		},
		{
			name: "OAS 3.0 with nothing pointing in",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      contains: {type: string}
      properties:
        p: {type: array, contains: {type: string}}
        q: {type: object, properties: {r: {type: array, contains: {type: string}}}}
        s: {type: array, contains: {type: string}}
        t: {$ref: '#/components/schemas/Str', contains: {type: string}}
`,
		},
		{
			name: "a dialect not known",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://example.com/d
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      contains: {type: string}
      properties:
        p: {type: array, contains: {type: string}}
        q: {type: object, properties: {r: {type: array, contains: {type: string}}}}
        s: {type: array, contains: {type: string}}
        t: {$ref: '#/components/schemas/Str', contains: {type: string}}
    B: {$ref: '#/components/schemas/A/properties/p'}
    C: {$ref: '#/components/schemas/A/properties/q/properties/r'}
    D: {$ref: '#/components/schemas/A/properties/t'}
`,
			want: []string{
				"components.schemas.A.properties.p",
				"components.schemas.A.properties.q.properties.r",
			},
		},
		{
			name: "draft-07, the parent of a named schema",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      properties:
        q:
          type: object
          properties:
            r: {type: string}
            s: {type: array, contains: {type: string}}
    B: {$ref: '#/components/schemas/A/properties/q/properties/r'}
`,
		},
		{
			name: "draft-07, the parent named",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      properties:
        q:
          type: object
          properties:
            r: {type: string}
            s: {type: array, contains: {type: string}}
    B: {$ref: '#/components/schemas/A/properties/q'}
`,
			want: []string{"components.schemas.A.properties.q.properties.s"},
		},
		{
			name: "draft-07, a named schema with a $ref and a named schema beside it",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      properties:
        q:
          type: object
          contains: {type: string}
          properties:
            r:
              $ref: '#/components/schemas/Str'
              contains: {type: string}
              properties:
                u: {type: array, contains: {type: string}}
                v: {type: array, contains: {type: string}}
            s: {type: array, contains: {type: string}}
    B: {$ref: '#/components/schemas/A/properties/q/properties/r'}
    C: {$ref: '#/components/schemas/A/properties/q/properties/r/properties/u'}
`,
			want: []string{"components.schemas.A.properties.q.properties.r.properties.u"},
		},
		{
			name: "OAS 3.0, the parent of a named schema",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      properties:
        q:
          type: object
          properties:
            r: {type: string}
            s: {type: array, contains: {type: string}}
    B: {$ref: '#/components/schemas/A/properties/q/properties/r'}
`,
		},
		{
			name: "OAS 3.0, the parent named",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      properties:
        q:
          type: object
          properties:
            r: {type: string}
            s: {type: array, contains: {type: string}}
    B: {$ref: '#/components/schemas/A/properties/q'}
`,
			want: []string{"components.schemas.A.properties.q.properties.s"},
		},
		{
			name: "OAS 3.0, a named schema with a $ref and a named schema beside it",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      properties:
        q:
          type: object
          contains: {type: string}
          properties:
            r:
              $ref: '#/components/schemas/Str'
              contains: {type: string}
              properties:
                u: {type: array, contains: {type: string}}
                v: {type: array, contains: {type: string}}
            s: {type: array, contains: {type: string}}
    B: {$ref: '#/components/schemas/A/properties/q/properties/r'}
    C: {$ref: '#/components/schemas/A/properties/q/properties/r/properties/u'}
`,
			want: []string{"components.schemas.A.properties.q.properties.r.properties.u"},
		},
		{
			name: "a schema named by $anchor",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://example.com/d
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      $defs:
        q: {$anchor: foo, type: array, contains: {type: string}}
    B: {$ref: '#foo'}
`,
			want: []string{"components.schemas.A.$defs.q"},
		},
		{
			name: "a schema named by a draft-07 $id",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      properties:
        q: {$id: '#foo', type: array, contains: {type: string}}
    B: {$ref: '#foo'}
`,
			want: []string{"components.schemas.A.properties.q"},
		},
		{
			name: "a schema with an $id and no other reference",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      properties:
        q: {$id: 'https://example.com/q', type: array, contains: {type: string}}
`,
			want: []string{"components.schemas.A.properties.q"},
		},
		{
			name: "a schema with a $dynamicAnchor and no other reference",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://example.com/d
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      properties:
        q: {$dynamicAnchor: q, type: array, contains: {type: string}}
`,
			want: []string{"components.schemas.A.properties.q"},
		},
		{
			name: "a $ref in a keyword that is not decoded",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      properties:
        q: {type: array, contains: {type: string}}
    B: {type: object, definitions: {x: {$ref: '#/components/schemas/A/properties/q'}}}
`,
			want: []string{"components.schemas.A.properties.q"},
		},
		{
			name: "a $ref in an extension of the document",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
x-webhooks: {hook: {schema: {$ref: '#/components/schemas/A/properties/q'}}}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      properties:
        q: {type: array, contains: {type: string}}
`,
			want: []string{"components.schemas.A.properties.q"},
		},
		{
			name: "a $dynamicRef",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: https://example.com/d
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      properties:
        q: {type: array, contains: {type: string}}
    B: {$dynamicRef: '#foo'}
`,
			want: []string{"components.schemas.A.properties.q"},
		},
		{
			name: "a $ref to the document by its own name",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      properties:
        q: {type: array, contains: {type: string}}
    B: {$ref: 'openapi.yaml#/components/schemas/A/properties/q'}
`,
			want: []string{"components.schemas.A.properties.q"},
		},
		{
			name: "a $ref by a pointer that names nothing here",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      properties:
        q: {type: array, contains: {type: string}}
    B: {$id: 'https://example.com/b', $ref: '#/properties/q'}
`,
			want: []string{"components.schemas.A.properties.q"},
		},
		{
			name: "a discriminator naming components",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      properties:
        q: {type: array, contains: {type: string}}
    B: {type: object, discriminator: {propertyName: p, mapping: {a: Str, b: '#/components/schemas/Str'}}}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var first string
			for i := range 50 {
				result := convertSpec(t, tt.spec, "2.0")
				require.Equal(t, tt.want, issuePathsWith(result.Issues, feature))
				if i == 0 {
					first = issueList(result)
				}
				require.Equal(t, first, issueList(result))
			}
		})
	}
}

// TestKeywordsARefPointsToBesideARefAreConverted checks that a schema in a
// keyword OAS 3.0 ignores beside a $ref is written in the OAS 2.0 spelling where
// another $ref points to it.
func TestKeywordsARefPointsToBesideARefAreConverted(t *testing.T) {
	result := convertSpec(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    A:
      $ref: '#/components/schemas/Str'
      properties:
        p: {type: string, nullable: true, writeOnly: true}
    B: {$ref: '#/components/schemas/A/properties/p'}
`, "2.0")
	schemas := schemasOf(t, result)
	assert.Equal(t, &parser.Schema{
		Ref: "#/definitions/Str",
		Properties: map[string]*parser.Schema{
			"p": {Type: "string", Extra: map[string]any{"x-nullable": true, "x-write-only": true}},
		},
	}, schemas["A"])
	assert.Equal(t, &parser.Schema{Ref: "#/definitions/A/properties/p"}, schemas["B"])
	assert.Zero(t, result.WarningCount)
}

// TestRefsAreReadOnlyForASchemaBesideAnIgnoringRef checks that a conversion reads
// what the $refs of a document name only where a schema stands in a keyword the
// source ignores, and that a Converter used again reads each document anew.
func TestRefsAreReadOnlyForASchemaBesideAnIgnoringRef(t *testing.T) {
	c := New()
	for _, tt := range []struct {
		name, spec string
		want       refNaming
	}{
		{
			name: "no schema in one",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    A: {$ref: '#/components/schemas/Str', minLength: 1}
`,
			want: refNamingUnread,
		},
		{
			name: "a schema in one",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    A: {$ref: '#/components/schemas/Str', minLength: 1, contains: {type: string}}
`,
			want: refNamingKnown,
		},
		{
			name: "a $dynamicRef too",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
jsonSchemaDialect: http://json-schema.org/draft-07/schema#
paths: {}
components:
  schemas:
    Str: {type: string}
    A: {$ref: '#/components/schemas/Str', minLength: 1, contains: {type: string}}
    B: {$dynamicRef: '#foo'}
`,
			want: refNamingUnknown,
		},
		{
			name: "no schema in one again",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    A: {$ref: '#/components/schemas/Str', minLength: 1}
`,
			want: refNamingUnread,
		},
	} {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
		require.NoError(t, err)
		doc, ok := parsed.OAS3Document()
		require.True(t, ok)
		// As convertParsed begins a conversion, which it leaves nothing of.
		c.conversion = conversion{issues: c.newKeeper(), source: doc, documentDialect: doc.JSONSchemaDialect}
		require.NoError(t, c.convertOAS3ToOAS2(parsed, &ConversionResult{
			SourceVersion: parsed.Version, SourceOASVersion: parsed.OASVersion, TargetVersion: "2.0", TargetOASVersion: parser.OASVersion20,
		}))
		assert.Equal(t, tt.want, c.refNaming, tt.name)
	}
}
