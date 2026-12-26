package generator

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// selfTypeCases hold schemas that come to one Go type name, one of which may be
// typed as holding itself because a $ref to a skipped one is typed as the one
// kept. The generated package fails to build exactly where there are warnings.
var selfTypeCases = []struct {
	name    string
	schemas string
	opts    []Option
	// warnings give the name of the kept schema and the message.
	warnings []string
	// buildsAt20 is set where OAS 2.0 generates a pointer that 3.x does not.
	buildsAt20 bool
	// runs is set where 50 runs are compared though there is no warning.
	runs bool
}{
	{name: "alias", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Pet: {$ref: '#/components/schemas/pet'}
`, warnings: []string{`Pet: type Pet refers to itself through the skipped schema "pet": the generated package will not build; rename one of the two schemas`}},
	{name: "alias, punctuation", schemas: `
    OrderItem: {type: object, properties: {id: {type: integer}}}
    Order-Item: {$ref: '#/components/schemas/OrderItem'}
`, warnings: []string{`Order-Item: type OrderItem refers to itself through the skipped schema "OrderItem": the generated package will not build; rename one of the two schemas`}},
	{name: "allOf", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Pet: {allOf: [{$ref: '#/components/schemas/pet'}, {type: object, properties: {name: {type: string}}}]}
`, warnings: []string{`Pet: type Pet refers to itself through the skipped schema "pet": the generated package will not build; rename one of the two schemas`}},
	{name: "chain of aliases", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Mid: {$ref: '#/components/schemas/pet'}
    Pet: {$ref: '#/components/schemas/Mid'}
`, warnings: []string{`Pet: type Pet refers to itself through the skipped schema "pet": the generated package will not build; rename one of the two schemas`}},
	{name: "chain of allOf", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Low: {allOf: [{$ref: '#/components/schemas/pet'}]}
    Mid: {allOf: [{$ref: '#/components/schemas/Low'}]}
    Pet: {allOf: [{$ref: '#/components/schemas/Mid'}]}
`, warnings: []string{`Pet: type Pet refers to itself through the skipped schema "pet": the generated package will not build; rename one of the two schemas`}},
	{name: "alias of an allOf", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Mid: {allOf: [{$ref: '#/components/schemas/pet'}]}
    Pet: {$ref: '#/components/schemas/Mid'}
`, warnings: []string{`Pet: type Pet refers to itself through the skipped schema "pet": the generated package will not build; rename one of the two schemas`}},
	{name: "chain with a cycle of its own", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    A: {allOf: [{$ref: '#/components/schemas/B'}]}
    B: {allOf: [{$ref: '#/components/schemas/A'}, {$ref: '#/components/schemas/pet'}]}
    Pet: {allOf: [{$ref: '#/components/schemas/A'}]}
`, warnings: []string{`Pet: type Pet refers to itself through the skipped schema "pet": the generated package will not build; rename one of the two schemas`}},
	{name: "two skipped schemas", schemas: `
    order_item: {type: object, properties: {id: {type: integer}}}
    OrderItem: {type: object, properties: {id: {type: integer}}}
    Order-Item: {allOf: [{$ref: '#/components/schemas/order_item'}, {$ref: '#/components/schemas/Mid'}]}
    Mid: {allOf: [{$ref: '#/components/schemas/OrderItem'}]}
`, warnings: []string{`Order-Item: type OrderItem refers to itself through the skipped schemas "OrderItem", "order_item": the generated package will not build; rename the schemas so that each has a type name of its own`}},
	{name: "two kept schemas", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    tag: {type: object, properties: {id: {type: integer}}}
    Pet: {allOf: [{$ref: '#/components/schemas/tag'}]}
    Tag: {allOf: [{$ref: '#/components/schemas/pet'}]}
`, warnings: []string{
		`Pet: type Pet refers to itself through the skipped schema "pet": the generated package will not build; rename one of the two schemas`,
		`Tag: type Tag refers to itself through the skipped schema "tag": the generated package will not build; rename one of the two schemas`,
	}},
	{name: "chain through a skipped schema of another name", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    tag: {type: object, properties: {id: {type: integer}}}
    Pet: {allOf: [{$ref: '#/components/schemas/tag'}]}
    Tag: {allOf: [{$ref: '#/components/schemas/Pet'}]}
`, warnings: []string{`Tag: type Tag refers to itself through the skipped schema "tag": the generated package will not build; rename one of the two schemas`}},
	{name: "chain through required properties", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Mid: {type: object, required: [pet], properties: {pet: {$ref: '#/components/schemas/pet'}}}
    Pet: {type: object, required: [mid], properties: {mid: {$ref: '#/components/schemas/Mid'}}}
`, warnings: []string{`Pet: type Pet refers to itself through the skipped schema "pet": the generated package will not build; rename one of the two schemas`}},
	{name: "chain through optional properties without pointers", opts: []Option{WithPointers(false)}, schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Mid: {type: object, properties: {pet: {$ref: '#/components/schemas/pet'}}}
    Pet: {type: object, properties: {mid: {$ref: '#/components/schemas/Mid'}}}
`, warnings: []string{`Pet: type Pet refers to itself through the skipped schema "pet": the generated package will not build; rename one of the two schemas`}},
	{name: "required property of an allOf member, type named by the end of its reference", buildsAt20: true, schemas: `
    a1b: {type: object, properties: {id: {type: integer}}}
    a/b: {$ref: '#/components/schemas/a1b'}
    A1b: {allOf: [{type: object, required: [x], properties: {x: {$ref: '#/components/schemas/a~1b'}}}]}
`, warnings: []string{`A1b: type A1b refers to itself through the skipped schema "a1b": the generated package will not build; rename one of the two schemas`}},
	{name: "name escaped in a reference", schemas: `
    a/b: {type: object, properties: {id: {type: integer}}}
    A/b: {$ref: '#/components/schemas/a~1b'}
`, warnings: []string{`A/b: type AB refers to itself through the skipped schema "a/b": the generated package will not build; rename one of the two schemas`}},
	{name: "chain through a type named by the end of a reference", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Low: {type: object, properties: {Mid: {type: object}}}
    Mid: {allOf: [{$ref: '#/components/schemas/pet'}]}
    Pet: {allOf: [{$ref: '#/components/schemas/Low/properties/Mid'}]}
`, warnings: []string{`Pet: type Pet refers to itself through the skipped schema "pet": the generated package will not build; rename one of the two schemas`}},
	{name: "allOf member with no value", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Pet: {allOf: [null, {$ref: '#/components/schemas/pet'}]}
`, warnings: []string{`Pet: type Pet refers to itself through the skipped schema "pet": the generated package will not build; rename one of the two schemas`}},

	{name: "no reference", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Pet: {type: object, properties: {name: {type: string}}}
`},
	{name: "alias from another name", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Pet: {type: object, properties: {name: {type: string}}}
    Animal: {$ref: '#/components/schemas/pet'}
    Cat: {allOf: [{$ref: '#/components/schemas/pet'}]}
`},
	{name: "skipped schema refers to the kept one", schemas: `
    pet: {allOf: [{$ref: '#/components/schemas/Pet'}]}
    Pet: {type: object, properties: {name: {type: string}}}
`},
	{name: "required property", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Pet: {type: object, required: [pet], properties: {pet: {$ref: '#/components/schemas/pet'}}}
`},
	{name: "required property, name escaped in its reference", schemas: `
    a/b: {type: object, properties: {id: {type: integer}}}
    A/b: {type: object, required: [x], properties: {x: {$ref: '#/components/schemas/a~1b'}}}
`},
	{name: "required property, type named by the end of its reference", schemas: `
    a1b: {type: object, properties: {id: {type: integer}}}
    a/b: {$ref: '#/components/schemas/a1b'}
    A1b: {type: object, required: [x], properties: {x: {$ref: '#/components/schemas/a~1b'}}}
`},
	{name: "required property, name escaped in its reference, no skipped schema", schemas: `
    a/b: {type: object, required: [x], properties: {x: {$ref: '#/components/schemas/a~1b'}}}
    c~d: {type: object, required: [x], properties: {x: {$ref: '#/components/schemas/c~0d'}}}
`},
	{name: "optional property without pointers, name escaped in its reference", opts: []Option{WithPointers(false)}, schemas: `
    a/b: {type: object, properties: {x: {$ref: '#/components/schemas/a~1b'}}}
`},
	{name: "required property of an allOf member", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Pet: {allOf: [{type: object, required: [pet], properties: {pet: {$ref: '#/components/schemas/pet'}}}]}
`},
	{name: "required property of an allOf member, no skipped schema", schemas: `
    pet: {allOf: [{type: object, required: [x], properties: {x: {$ref: '#/components/schemas/pet'}}}]}
    a/b: {allOf: [{type: object, required: [x], properties: {x: {$ref: '#/components/schemas/a~1b'}}}]}
`},
	{name: "optional property of an allOf member without pointers", opts: []Option{WithPointers(false)}, schemas: `
    a/b: {type: object, properties: {id: {type: integer}}}
    A/b: {allOf: [{type: object, properties: {x: {$ref: '#/components/schemas/a~1b'}}}]}
    pet: {allOf: [{type: object, properties: {x: {$ref: '#/components/schemas/pet'}}}]}
`},
	{name: "optional property", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Pet: {allOf: [{type: object, properties: {pet: {$ref: '#/components/schemas/pet'}}}]}
`},
	{name: "chain with an optional property", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Mid: {$ref: '#/components/schemas/pet'}
    Pet: {type: object, properties: {mid: {$ref: '#/components/schemas/Mid'}}}
`},
	{name: "array", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Pet: {type: array, items: {$ref: '#/components/schemas/pet'}}
`},
	{name: "chain with an array", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Mid: {type: array, items: {$ref: '#/components/schemas/pet'}}
    Pet: {allOf: [{$ref: '#/components/schemas/Mid'}]}
`},
	{name: "required property holding an array", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Pet: {allOf: [{type: object, required: [pets], properties: {pets: {type: array, items: {$ref: '#/components/schemas/pet'}}}}]}
`},
	{name: "additionalProperties", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Pet: {type: object, additionalProperties: {$ref: '#/components/schemas/pet'}}
`},
	{name: "required property holding a map", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Pet: {allOf: [{type: object, required: [pets], properties: {pets: {type: object, additionalProperties: {$ref: '#/components/schemas/pet'}}}}]}
`},
	{name: "allOf beside a type", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Pet: {type: object, allOf: [{$ref: '#/components/schemas/pet'}]}
`},
	{name: "allOf beside an array type", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Pet: {type: array, items: {type: string}, allOf: [{$ref: '#/components/schemas/pet'}]}
`},
	{name: "allOf beside a string type", schemas: `
    pet: {type: string}
    Pet: {type: string, allOf: [{$ref: '#/components/schemas/pet'}]}
`},
	{name: "allOf beside an integer type", schemas: `
    pet: {type: integer}
    Pet: {type: integer, allOf: [{$ref: '#/components/schemas/pet'}]}
`},
	{name: "allOf beside a number type", schemas: `
    pet: {type: number}
    Pet: {type: number, allOf: [{$ref: '#/components/schemas/pet'}]}
`},
	{name: "allOf beside a boolean type", schemas: `
    pet: {type: boolean}
    Pet: {type: boolean, allOf: [{$ref: '#/components/schemas/pet'}]}
`},
	{name: "array of one schema for each position", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Pet: {type: array, items: [{$ref: '#/components/schemas/pet'}, {type: string}]}
`},
	{name: "oneOf", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Pet: {oneOf: [{$ref: '#/components/schemas/pet'}, {type: string}]}
`},
	{name: "anyOf", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Pet: {anyOf: [{$ref: '#/components/schemas/pet'}, {type: string}]}
`},
	{name: "allOf in an allOf", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Pet: {allOf: [{allOf: [{$ref: '#/components/schemas/pet'}]}]}
`},
	{name: "property with no value", schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    Pet: {type: object, properties: {a: null}}
`},
	{name: "schema held by two types", runs: true, schemas: `
    pet: {type: object, properties: {id: {type: integer}}}
    A1: {type: object, properties: {id: {type: integer}}}
    Pet: {allOf: [{$ref: '#/components/schemas/A1'}]}
    X: {allOf: [{$ref: '#/components/schemas/A1'}, {$ref: '#/components/schemas/pet'}]}
`},
}

// selfTypeVersions gives the head of a document of each version, and the start
// of a reference to one of its schemas.
var selfTypeVersions = map[string]struct{ head, path string }{
	"2.0": {`
swagger: "2.0"
info: {title: T, version: "1"}
paths: {}
definitions:`, "definitions"},
	"3.0": {`
openapi: 3.0.3
info: {title: T, version: "1"}
paths: {}
components:
  schemas:`, "components.schemas"},
	"3.1": {`
openapi: 3.1.0
info: {title: T, version: "1"}
paths: {}
components:
  schemas:`, "components.schemas"},
}

// selfTypeSpec is the document of the given version that holds schemas.
func selfTypeSpec(version, schemas string) string {
	v := selfTypeVersions[version]
	return v.head + strings.ReplaceAll(schemas, "#/components/schemas/", "#/"+strings.ReplaceAll(v.path, ".", "/")+"/")
}

// selfTypeWarnings are the issues of result that say a type refers to itself.
func selfTypeWarnings(result *GenerateResult) []string {
	var lines []string
	for _, line := range issueLines(result) {
		if strings.Contains(line, "refers to itself") {
			lines = append(lines, line)
		}
	}
	return lines
}

func TestTypeReferringToItselfIsReported(t *testing.T) {
	for _, tt := range selfTypeCases {
		for version, v := range selfTypeVersions {
			t.Run(tt.name+", "+version, func(t *testing.T) {
				var want []string
				if !tt.buildsAt20 || version != "2.0" {
					for _, warning := range tt.warnings {
						want = append(want, "warning "+v.path+"."+warning)
					}
				}
				spec := selfTypeSpec(version, tt.schemas)
				result := generateFromSpec(t, spec, append([]Option{WithTypes(true)}, tt.opts...)...)
				assert.Equal(t, want, selfTypeWarnings(result))
				if len(tt.warnings) == 0 && !tt.runs || version == "3.1" {
					return // 3.0 and 3.1 have one generator
				}
				assert.Len(t, outcomesOf(t, spec, append([]Option{WithTypes(true)}, tt.opts...)...), 1, "outcomes of 50 runs")
			})
		}
	}
}

// A property whose type is the one that holds it is a pointer, required or not,
// also in an allOf member and when the name is written with ~0 or ~1 in its $ref.
// One of another type is a pointer only when it is optional.
func TestPropertyOfItsOwnTypeIsAPointer(t *testing.T) {
	const required = `
    a/b: {type: object, required: [x], properties: {x: {$ref: '#/components/schemas/a~1b'}}}
    other: {type: object, required: [x], properties: {x: {$ref: '#/components/schemas/a~1b'}}}
    c~d: {type: object, required: [x], properties: {x: {$ref: '#/components/schemas/c~0d'}}}
    pet: {type: object, required: [x], properties: {x: {$ref: '#/components/schemas/pet'}}}
`
	const requiredInAllOf = `
    a/b: {allOf: [{type: object, required: [x], properties: {x: {$ref: '#/components/schemas/a~1b'}}}]}
    other: {allOf: [{type: object, required: [x], properties: {x: {$ref: '#/components/schemas/a~1b'}}}]}
    c~d: {allOf: [{type: object, required: [x], properties: {x: {$ref: '#/components/schemas/c~0d'}}}]}
    pet: {allOf: [{type: object, required: [x], properties: {x: {$ref: '#/components/schemas/pet'}}}]}
`
	const optionalInAllOf = `
    a/b: {allOf: [{type: object, properties: {x: {$ref: '#/components/schemas/a~1b'}}}]}
    other: {allOf: [{type: object, properties: {x: {$ref: '#/components/schemas/a~1b'}}}]}
    c~d: {allOf: [{type: object, properties: {x: {$ref: '#/components/schemas/c~0d'}}}]}
    pet: {allOf: [{type: object, properties: {x: {$ref: '#/components/schemas/pet'}}}]}
`
	tests := []struct {
		name     string
		schemas  string
		pointers bool
		other    string
	}{
		{name: "required", schemas: required, pointers: true, other: "AB"},
		{name: "required, in an allOf member", schemas: requiredInAllOf, pointers: true, other: "AB"},
		{name: "optional, in an allOf member", schemas: optionalInAllOf, pointers: true, other: "*AB"},
		{name: "optional, in an allOf member, without pointers", schemas: optionalInAllOf, pointers: false, other: "AB"},
	}
	field := regexp.MustCompile(`type (\w+) struct \{\n\tX (\S+)`)
	for _, tt := range tests {
		for version := range selfTypeVersions {
			t.Run(tt.name+", "+version, func(t *testing.T) {
				result := generateFromSpec(t, selfTypeSpec(version, tt.schemas), WithTypes(true), WithPointers(tt.pointers))
				got := make(map[string]string)
				for _, match := range field.FindAllStringSubmatch(string(result.GetFile("types.go").Content), -1) {
					got[match[1]] = match[2]
				}
				assert.Equal(t, map[string]string{"AB": "*AB", "CD": "*CD", "Other": tt.other, "Pet": "*Pet"}, got)
			})
		}
	}
}

// Of selfTypeCases, the warning is given for those go build refuses because a
// type refers to itself, and for no other.
func TestTypeReferringToItselfDoesNotBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping compile check in short mode")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(testModuleGoMod), 0o600))
	names := make(map[string]string)
	want := make(map[string]bool)
	for i, tt := range selfTypeCases {
		for version := range selfTypeVersions {
			pkg := "v" + strings.ReplaceAll(version, ".", "") + "case" + strconv.Itoa(i)
			names[pkg] = tt.name + ", " + version
			result := generateFromSpec(t, selfTypeSpec(version, tt.schemas), append([]Option{WithTypes(true)}, tt.opts...)...)
			require.NoError(t, result.WriteFiles(filepath.Join(dir, pkg)))
			if len(selfTypeWarnings(result)) > 0 {
				want[names[pkg]] = true
			}
		}
	}

	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.Error(t, err)

	got := make(map[string]bool)
	for _, failed := range strings.Split("\n"+string(out), "\n# testapi/")[1:] {
		pkg, errors, _ := strings.Cut(failed, "\n")
		require.Regexp(t, regexp.MustCompile(`invalid recursive type`), errors, names[pkg])
		got[names[pkg]] = true
	}
	assert.Equal(t, want, got)
}

// The warning is given in split output too, and fails strict mode.
func TestTypeReferringToItselfFailsStrictMode(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      tags: [A]
      operationId: getA
      responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/Pet'}}}}}
  /b: {get: {tags: [B], operationId: getB, responses: {"204": {description: ok}}}}
components:
  schemas:
    pet: {type: object, properties: {id: {type: integer}}}
    Pet: {$ref: '#/components/schemas/pet'}
`
	want := []string{
		"warning components.schemas.pet: duplicate type name Pet - skipping",
		`warning components.schemas.Pet: type Pet refers to itself through the skipped schema "pet": the generated package will not build; rename one of the two schemas`,
	}
	for split, opts := range typeNameSplits {
		result := generateFromSpec(t, spec, opts...)
		assert.Equal(t, want, issueLines(result), split)
		assert.Equal(t, 2, result.WarningCount, split)
	}

	g := New()
	g.PackageName = "api"
	g.StrictMode = true
	path := filepath.Join(t.TempDir(), "spec.yaml")
	require.NoError(t, os.WriteFile(path, []byte(spec), 0o600))
	_, err := g.Generate(path)
	require.EqualError(t, err, "generator: generation failed in strict mode: 0 critical issue(s), 2 warning(s)")
}
