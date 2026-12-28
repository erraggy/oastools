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

// templateCostDocument writes a document with one path whose template names
// the parameter id in each of placeholders segments, declared once on the path
// item, and with the given number of operations under it.
func templateCostDocument(version string, placeholders int, methods []string) []byte {
	var b strings.Builder
	oas3 := strings.HasPrefix(version, "openapi:")
	shape, indent := "type: string", "    "
	if oas3 {
		shape = "schema: {type: string}"
	}
	b.WriteString(version + `
info: {title: t, version: "1"}
paths:
  ` + strings.Repeat("/{id}", placeholders) + `:
    parameters:
      - {name: id, in: path, required: true, ` + shape + `}
`)
	if oas3 {
		b.WriteString("    additionalOperations:\n")
		indent = "      "
	}
	for _, method := range methods {
		b.WriteString(indent + method + `: {responses: {"200": {description: ok}}}` + "\n")
	}
	return []byte(b.String())
}

// TestPathTemplateIsReadOncePerPathItem holds the missing path parameter fix
// to reading a path template once, however many operations the path item has.
// The author of a document chooses the length of a template and the number of
// operations under it, so reading it for each operation costs one times the
// other. The cost is measured in bytes allocated, which a slow machine does
// not change.
func TestPathTemplateIsReadOncePerPathItem(t *testing.T) {
	pathcosttest.SkipInRaceBuild(t)

	const placeholders = 2000
	custom := make([]string, 200)
	for i := range custom {
		custom[i] = "M" + strconv.Itoa(i)
	}
	tests := []struct {
		name, version string
		methods       []string
	}{
		{"OAS 2.0", `swagger: "2.0"`, []string{"get", "put", "post", "delete", "options", "head", "patch"}},
		{"OAS 3.2 custom methods", `openapi: 3.2.0`, custom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			measure := func(methods []string) uint64 {
				parsed, err := parser.ParseWithOptions(parser.WithBytes(templateCostDocument(tt.version, placeholders, methods)))
				require.NoError(t, err)
				require.Empty(t, parsed.Errors)
				f := New()
				f.EnabledFixes = []FixType{FixTypeMissingPathParameter}
				run := func() {
					result, err := f.FixParsed(*parsed)
					require.NoError(t, err)
					require.Zero(t, result.FixCount, "the path item declares the parameter")
				}
				return min(pathcosttest.Allocated(run), pathcosttest.Allocated(run))
			}
			one, all := measure(tt.methods[:1]), measure(tt.methods)
			extra := uint64(0)
			if all > one {
				extra = all - one
			}
			// Reading the template once more allocates over 100 KB here. An
			// operation that needs no fix costs a small part of that.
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
