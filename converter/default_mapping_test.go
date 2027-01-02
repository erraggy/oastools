package converter

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
)

// defaultMappingIssues converts spec to target and returns the paths of the
// discriminators reported, and of those the validator then refuses for the same
// reason.
func defaultMappingIssues(t *testing.T, spec, target string) (reported, refused []string) {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	result, err := New().ConvertParsed(*parsed, target)
	require.NoError(t, err)
	for _, issue := range result.Issues {
		if strings.Contains(issue.Message, "defaultMapping") {
			assert.Equal(t, SeverityWarning, issue.Severity)
			reported = append(reported, issue.Path)
		}
	}
	checked, err := validator.New().ValidateParsed(*result.ToParseResult())
	require.NoError(t, err)
	for _, problem := range checked.Errors {
		if strings.Contains(problem.Message, "must include defaultMapping") {
			refused = append(refused, problem.Path)
		}
	}
	return reported, refused
}

// OAS 3.2 refuses a discriminator on an optional property that has no
// defaultMapping, a field no earlier version has (#796).
func TestUpgradeReportsOptionalDiscriminator(t *testing.T) {
	const spec = `
openapi: VERSION
info: {title: t, version: "1"}
paths:
  /checks:
    post:
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                status: {type: string}
                nested:
                  type: array
                  items:
                    type: object
                    properties: {kind: {type: string}}
                    discriminator: {propertyName: kind}
              discriminator: {propertyName: status}
      responses: {"200": {description: ok}}
components:
  schemas:
    Optional:
      type: object
      properties: {kind: {type: string}}
      required: [other]
      discriminator: {propertyName: kind, mapping: {cat: '#/components/schemas/Cat'}}
    Nullable:
      type: object
      NULLABLE
      properties: {kind: {type: string}}
      discriminator: {propertyName: kind}
    Required:
      type: object
      properties: {kind: {type: string}}
      required: [kind]
      discriminator: {propertyName: kind}
    DeclaredElsewhere:
      oneOf: [{$ref: '#/components/schemas/Cat'}]
      discriminator: {propertyName: kind}
    Cat:
      type: object
      properties: {kind: {type: string}}
`
	want := []string{
		"paths./checks.post.requestBody.content.application/json.schema.discriminator",
		"paths./checks.post.requestBody.content.application/json.schema.properties.nested.items.discriminator",
		"components.schemas.Optional.discriminator",
		"components.schemas.Nullable.discriminator",
	}
	for _, source := range []string{"3.0.3", "3.1.0"} {
		nullable := "nullable: true"
		if source == "3.1.0" {
			nullable = "description: d"
		}
		doc := strings.NewReplacer("VERSION", source, "NULLABLE", nullable).Replace(spec)
		for _, target := range []string{"3.2.0", "3.2.1"} {
			reported, refused := defaultMappingIssues(t, doc, target)
			assert.ElementsMatch(t, want, reported, "%s to %s", source, target)
			assert.ElementsMatch(t, want, refused, "%s to %s", source, target)
		}
		reported, _ := defaultMappingIssues(t, doc, "3.1.1")
		assert.Empty(t, reported, "%s to 3.1.1", source)
	}
}

// OAS 2.0 writes the discriminator as the name of its property.
func TestUpgradeFromOAS2ReportsOptionalDiscriminator(t *testing.T) {
	const spec = `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /pets:
    post:
      parameters:
        - name: pet
          in: body
          schema:
            type: object
            properties: {kind: {type: string}}
            discriminator: kind
      responses: {"200": {description: ok}}
definitions:
  Optional:
    type: object
    properties: {kind: {type: string}}
    discriminator: kind
  Required:
    type: object
    properties: {kind: {type: string}}
    required: [kind]
    discriminator: kind
`
	want := []string{
		"paths./pets.post.requestBody.content.application/json.schema.discriminator",
		"components.schemas.Optional.discriminator",
	}
	reported, refused := defaultMappingIssues(t, spec, "3.2.0")
	assert.ElementsMatch(t, want, refused)
	assert.Len(t, reported, len(want))
	assert.Contains(t, reported, want[1])

	reported, _ = defaultMappingIssues(t, spec, "3.1.0")
	assert.Empty(t, reported)
}

// A document already at 3.2 broke the rule before it was converted, and one with
// a defaultMapping does not break it.
func TestOptionalDiscriminatorNotReported(t *testing.T) {
	const spec = `
openapi: VERSION
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Pet:
      type: object
      properties: {kind: {type: string}}
      discriminator: {propertyName: kindDEFAULT}
`
	for _, tt := range []struct{ source, mapping string }{{"3.2.0", ""}, {"3.1.0", ", defaultMapping: Cat"}} {
		reported, _ := defaultMappingIssues(t, strings.NewReplacer("VERSION", tt.source, "DEFAULT", tt.mapping).Replace(spec), "3.2.1")
		assert.Empty(t, reported, tt.source)
	}
}

// What stands beside a $ref in OAS 3.0 is ignored there and dropped, so it
// breaks no rule of the output.
func TestOptionalDiscriminatorBesideRef(t *testing.T) {
	reported, refused := defaultMappingIssues(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Cat: {type: object}
    Pet:
      $ref: '#/components/schemas/Cat'
      properties: {kind: {type: string}}
      discriminator: {propertyName: kind}
`, "3.2.0")
	assert.Empty(t, reported)
	assert.Empty(t, refused)
}

// A required beside a $ref is dropped, and what another $ref points into is kept,
// so the property is optional in the output where it was not in the source.
func TestOptionalDiscriminatorAfterRequiredIsDropped(t *testing.T) {
	const at = "components.schemas.List.discriminator"
	for source, spec := range map[string]string{
		"2.0": `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Cat: {type: object}
  List:
    $ref: '#/definitions/Cat'
    properties: {kind: {type: string}}
    required: [kind]
    discriminator: kind
  Kind: {type: object, properties: {of: {$ref: '#/definitions/List/properties/kind'}}}
`,
		"3.0.3": `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Cat: {type: object}
    List:
      $ref: '#/components/schemas/Cat'
      properties: {kind: {type: string}}
      required: [kind]
      discriminator: {propertyName: kind}
    Kind: {type: object, properties: {of: {$ref: '#/components/schemas/List/properties/kind'}}}
`,
	} {
		reported, refused := defaultMappingIssues(t, spec, "3.2.0")
		assert.Equal(t, []string{at}, refused, source)
		assert.Equal(t, []string{at}, reported, source)
	}
}

// A discriminator under a keyword that the conversion leaves out is not in the
// output. Beside a tuple, additionalItems becomes items, and is.
func TestOptionalDiscriminatorUnderADroppedKeyword(t *testing.T) {
	const pet = "{type: object, properties: {kind: {type: string}}, discriminator: DISCRIMINATOR}"
	for _, tt := range []struct {
		name, schema string
		kept         bool
	}{
		{"no items", "{type: array, additionalItems: PET}", false},
		{"one schema in items", "{type: array, items: {type: string}, additionalItems: PET}", false},
		{"nested deeper", "{type: array, additionalItems: {type: array, items: {allOf: [PET]}}}", false},
		{"beside a tuple", "{type: array, items: [{type: string}], additionalItems: PET}", true},
		{"a list beside a tuple", "{type: array, items: [{type: string}], additionalItems: [PET]}", false},
		{"prefixItems beside a tuple", "{type: array, items: [{type: string}], prefixItems: [PET]}", false},
		{"a list in additionalProperties", "{type: object, additionalProperties: [PET]}", false},
		{"a schema in additionalProperties", "{type: object, additionalProperties: PET}", true},
	} {
		for source, doc := range map[string][2]string{
			"2.0":   {"swagger: '2.0'\ninfo: {title: t, version: '1'}\npaths: {}\ndefinitions: {S: SCHEMA}\n", "kind"},
			"3.1.0": {"openapi: 3.1.0\ninfo: {title: t, version: '1'}\npaths: {}\ncomponents: {schemas: {S: SCHEMA}}\n", "{propertyName: kind}"},
		} {
			t.Run(tt.name+" from "+source, func(t *testing.T) {
				schema := strings.ReplaceAll(tt.schema, "PET", strings.Replace(pet, "DISCRIMINATOR", doc[1], 1))
				reported, refused := defaultMappingIssues(t, strings.Replace(doc[0], "SCHEMA", schema, 1), "3.2.0")
				if !tt.kept {
					assert.Empty(t, reported)
					assert.Empty(t, refused)
					return
				}
				assert.Len(t, reported, 1)
				assert.Len(t, refused, 1)
			})
		}
	}
}
