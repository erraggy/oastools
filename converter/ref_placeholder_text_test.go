package converter

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// placeholderTexts are texts a document can hold to have an effect on the
// placeholder a deep $ref is given during a conversion.
func placeholderTexts() map[string]string {
	var numbers strings.Builder
	for i := range 300 {
		fmt.Fprintf(&numbers, "#/x-oastools-ref/%d/ x-oastools-ref-target-%d- ", i, i)
	}
	return map[string]string{
		"a repeated run": "#/x-oastools-ref/" + strings.Repeat("x/", 260) + " x-oastools-ref-target-" + strings.Repeat("x-", 260),
		"a long number":  "#/x-oastools-ref/" + strings.Repeat("9", 600) + "/ x-oastools-ref-target-" + strings.Repeat("9", 600) + "-",
		"many numbers":   numbers.String(),
	}
}

// deepRefsOAS3 is an OAS 3.x document whose conversions quote $refs past a
// component in their issues.
func deepRefsOAS3(version, text string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `openapi: %s
info: {title: t, version: '1', description: '%s'}
paths:
`, version, text)
	for i := range 12 {
		fmt.Fprintf(&b, `  /p%[1]d:
    post:
      parameters:
        - {name: c, in: cookie, schema: {type: string}}
        - {name: r, in: query, schema: {$ref: '#/components/schemas/N/properties/p%[1]d', deprecated: true, nullable: true}}
        - {$ref: '#/paths/~1p%[2]d/post/parameters/0'}
      requestBody: {$ref: '#/paths/~1p%[1]d/put/requestBody'}
      responses:
        '200':
          description: d
          headers:
            A: {schema: {type: string}}
            B: {$ref: '#/paths/~1p%[1]d/post/responses/200/headers/A'}
    put:
      requestBody: {content: {text/plain: {schema: {type: string}}, application/json: {schema: {type: string}}}}
      responses: {'200': {description: d}}
`, i, (i+1)%12)
	}
	b.WriteString(`components:
  schemas:
    N:
      type: object
      properties:
`)
	for i := range 12 {
		fmt.Fprintf(&b, "        p%d: {type: string}\n", i)
	}
	return b.String()
}

// deepRefsOAS2 is deepRefsOAS3 for an OAS 2.0 document.
func deepRefsOAS2(text string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `swagger: '2.0'
info: {title: t, version: '1', description: '%s'}
paths: {}
definitions:
  Pair:
    type: object
    properties:
`, text)
	for i := range 12 {
		fmt.Fprintf(&b, "      p%d: {type: string}\n", i)
	}
	b.WriteString("  Use:\n    type: object\n    properties:\n")
	for i := range 12 {
		fmt.Fprintf(&b, "      u%d: {$ref: '#/definitions/Pair/properties/p%d', x-nullable: true, x-deprecated: true}\n", i, i)
	}
	return b.String()
}

// A placeholder is written out as the $ref it stands for wherever an issue
// quotes one, whatever the document holds, so its text and its number, which
// follows map order, are never seen.
func TestNoTextOfADocumentBringsAPlaceholderIntoAnIssue(t *testing.T) {
	if testing.Short() {
		t.Skip("large documents: skipped in short mode, which the race detector run uses")
	}
	versions := []string{"2.0", "3.0.3", "3.1.0", "3.2.0"}
	for name, text := range placeholderTexts() {
		for _, source := range versions {
			for _, target := range versions {
				if source == target {
					continue
				}
				t.Run(name+" "+source+" to "+target, func(t *testing.T) {
					doc := func(text string) string {
						if source == "2.0" {
							return deepRefsOAS2(text)
						}
						return deepRefsOAS3(source, text)
					}
					convert := func(text string) *ConversionResult {
						parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc(text))))
						require.NoError(t, err)
						require.Empty(t, parsed.Errors)
						result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(target), WithApplyExtensionsBesideRef(true))
						require.NoError(t, err)
						return result
					}
					want := convert("d")
					// The other directions quote no deep $ref of these documents.
					if source != "2.0" && (target == "2.0" || target == "3.0.3" && source != "3.0.3") {
						require.True(t, slices.ContainsFunc(want.Issues, func(issue ConversionIssue) bool {
							return strings.Contains(issue.Message, "#/components/schemas/N/properties/p1")
						}))
					}
					for run := range 50 {
						got := convert(text)
						for _, issue := range got.Issues {
							require.NotContains(t, issue.Path+"\n"+issue.Message+"\n"+issue.Context, "x-oastools-ref", "run %d", run)
						}
						require.Equal(t, want.Issues, got.Issues, "run %d", run)
					}
				})
			}
		}
	}
}

// The text a document holds chooses neither prefix's length.
func TestThePrefixesStayShort(t *testing.T) {
	for name, text := range placeholderTexts() {
		doc := &parser.OAS3Document{Info: &parser.Info{Description: text}}
		for _, prefix := range unusedPrefixes(doc, [2]string{refMarkPrefix, refPlaceholderPrefix}, [2]string{"-", "/"}) {
			assert.NotContains(t, text, prefix, name)
			assert.Less(t, len(prefix), 32, name)
		}
	}
}
