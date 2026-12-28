package fixer

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/pathcosttest"
	"github.com/erraggy/oastools/parser"
)

// templateCostDocument writes a document with one path whose template has the
// given number of parameters, all declared on the path item, and with the given
// operations under it. The template names one parameter in every segment, or,
// when distinct is set, a parameter of its own in each.
func templateCostDocument(version string, placeholders int, distinct bool, methods []string) []byte {
	oas3 := strings.HasPrefix(version, "openapi:")
	shape, indent := "type: string", "    "
	if oas3 {
		shape = "schema: {type: string}"
	}
	names := []string{"id"}
	template := strings.Repeat("/{id}", placeholders)
	if distinct {
		names = make([]string, placeholders)
		for i := range names {
			names[i] = "p" + strconv.Itoa(i)
		}
		template = "/{" + strings.Join(names, "}/{") + "}"
	}
	var b strings.Builder
	b.WriteString(version + `
info: {title: t, version: "1"}
paths:
  ` + template + `:
    parameters:
`)
	for _, name := range names {
		b.WriteString(`      - {name: ` + name + `, in: path, required: true, ` + shape + `}
`)
	}
	if oas3 {
		b.WriteString(`    additionalOperations:
`)
		indent = "      "
	}
	for _, method := range methods {
		b.WriteString(indent + method + `: {responses: {"200": {description: ok}}}
`)
	}
	return []byte(b.String())
}

// TestPathItemIsReadOnceForItsOperations holds the missing path parameter fix
// to reading a path template, and the parameters its path item declares, once,
// however many operations the path item has. The author of a document chooses
// the length of both and the number of operations under them, so reading either
// for each operation costs one times the other. The cost is measured in bytes
// allocated, which a slow machine does not change.
func TestPathItemIsReadOnceForItsOperations(t *testing.T) {
	pathcosttest.SkipInRaceBuild(t)

	const placeholders = 2000
	custom := make([]string, 200)
	for i := range custom {
		custom[i] = "M" + strconv.Itoa(i)
	}
	fixed := []string{"get", "put", "post", "delete", "options", "head", "patch"}
	tests := []struct {
		name, version string
		distinct      bool
		methods       []string
	}{
		{"OAS 2.0, one name", `swagger: "2.0"`, false, fixed},
		{"OAS 2.0, distinct names", `swagger: "2.0"`, true, fixed},
		{"OAS 3.2 custom methods, one name", `openapi: 3.2.0`, false, custom},
		{"OAS 3.2 custom methods, distinct names", `openapi: 3.2.0`, true, custom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			measure := func(methods []string) uint64 {
				parsed, err := parser.ParseWithOptions(parser.WithBytes(templateCostDocument(tt.version, placeholders, tt.distinct, methods)))
				require.NoError(t, err)
				require.Empty(t, parsed.Errors)
				f := New()
				f.EnabledFixes = []FixType{FixTypeMissingPathParameter}
				run := func() {
					result, err := f.FixParsed(*parsed)
					require.NoError(t, err)
					require.Zero(t, result.FixCount, "the path item declares every parameter")
				}
				return min(pathcosttest.Allocated(run), pathcosttest.Allocated(run))
			}
			one, all := measure(tt.methods[:1]), measure(tt.methods)
			extra := uint64(0)
			if all > one {
				extra = all - one
			}
			// Reading the template once more allocates over 100 KB here, and
			// so does a set of the path item's distinct names. An operation
			// that needs no fix costs a small part of that.
			perOperation := extra / uint64(len(tt.methods)-1)
			assert.Less(t, perOperation, uint64(16<<10),
				"each operation after the first costs %d bytes under a template of %d parameters", perOperation, placeholders)
		})
	}
}

func TestTemplateParameterNames(t *testing.T) {
	tests := []struct {
		name, template string
		want           []string
	}{
		{"none", "/pets", nil},
		{"sorted", "/pets/{petId}/owners/{ownerId}", []string{"ownerId", "petId"}},
		{"each name once", "/{b}/{a}/{b}/{a}", []string{"a", "b"}},
		{"two in a segment", "/{a}{b}", []string{"a", "b"}},
		{"unclosed", "/{a", nil},
		{"empty braces", "/{}", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, templateParameterNames(tt.template))
		})
	}
}

// TestMissingPathParametersAreAddedInNameOrder holds the order of the added
// parameters, which the template's names are read in, for every operation of a
// path item.
func TestMissingPathParametersAreAddedInNameOrder(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /{c}/{a}/{b}/{a}:
    parameters:
      - {name: b, in: path, required: true, schema: {type: string}}
    get:
      responses: {"200": {description: ok}}
    put:
      parameters:
        - {name: c, in: path, required: true, schema: {type: string}}
      responses: {"200": {description: ok}}
  /plain:
    get:
      responses: {"200": {description: ok}}
`)))
	require.NoError(t, err)
	require.Empty(t, parsed.Errors)

	for range 50 {
		result, err := New().FixParsed(*parsed)
		require.NoError(t, err)
		got := make([]string, 0, len(result.Fixes))
		for _, fix := range result.Fixes {
			got = append(got, fix.Path+": "+fix.Description)
		}
		assert.Equal(t, []string{
			"paths./{c}/{a}/{b}/{a}.get.parameters: Added missing path parameter 'a' (type: string)",
			"paths./{c}/{a}/{b}/{a}.get.parameters: Added missing path parameter 'c' (type: string)",
			"paths./{c}/{a}/{b}/{a}.put.parameters: Added missing path parameter 'a' (type: string)",
		}, got)
	}
}

// TestUnresolvedParameterRefAddsNothing holds the fix to adding no parameter
// where a $ref it cannot follow may already declare one: for every operation
// of the path item when the $ref is the path item's, and for the one
// operation when it is the operation's.
func TestUnresolvedParameterRefAddsNothing(t *testing.T) {
	tests := []struct {
		name, document string
		want           []string
	}{
		{"on the path item", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /pets/{petId}:
    parameters:
      - $ref: 'other.yaml#/components/parameters/Unknown'
    get:
      responses: {"200": {description: ok}}
    put:
      responses: {"200": {description: ok}}
`, []string{}},
		{"on one operation", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /pets/{petId}:
    get:
      parameters:
        - $ref: 'other.yaml#/components/parameters/Unknown'
      responses: {"200": {description: ok}}
    put:
      responses: {"200": {description: ok}}
`, []string{"paths./pets/{petId}.put.parameters"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.document)))
			require.NoError(t, err)
			f := New()
			f.EnabledFixes = []FixType{FixTypeMissingPathParameter}
			result, err := f.FixParsed(*parsed)
			require.NoError(t, err)
			got := make([]string, 0, len(result.Fixes))
			for _, fix := range result.Fixes {
				got = append(got, fix.Path)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}
