package converter

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/httpvalidator"
	"github.com/erraggy/oastools/parser"
)

// extensionsBesideRefSpec writes x-nullable, x-write-only and x-deprecated
// beside a $ref everywhere a schema can be, and in the forms that are not
// beside one.
const extensionsBesideRefSpec = `swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
consumes: [application/json]
produces: [application/json]
paths:
  /body:
    post:
      parameters: [{name: body, in: body, schema: {$ref: '#/definitions/Str', x-nullable: true}}]
      responses:
        "200": {description: ok, schema: {$ref: '#/definitions/Str', x-nullable: true}}
  /props:
    post:
      parameters: [{name: body, in: body, schema: {$ref: '#/definitions/Props'}}]
      responses: {"200": {description: ok}}
  /items:
    post:
      parameters: [{name: body, in: body, schema: {$ref: '#/definitions/Items'}}]
      responses: {"200": {description: ok}}
  /addl:
    post:
      parameters: [{name: body, in: body, schema: {$ref: '#/definitions/Addl'}}]
      responses: {"200": {description: ok}}
  /sib:
    post:
      parameters: [{name: body, in: body, schema: {$ref: '#/definitions/Sib'}}]
      responses: {"200": {description: ok}}
definitions:
  Str: {type: string}
  Bare: {$ref: '#/definitions/Str', x-nullable: true}
  Flags: {$ref: '#/definitions/Str', x-write-only: true, x-deprecated: true}
  FlagSib: {$ref: '#/definitions/Str', x-deprecated: true, maxLength: 9}
  Sib: {$ref: '#/definitions/Str', x-nullable: true, minLength: 3}
  Props: {type: object, properties: {p: {$ref: '#/definitions/Str', x-nullable: true}}}
  Items: {type: array, items: {$ref: '#/definitions/Str', x-nullable: true}}
  Addl: {type: object, additionalProperties: {$ref: '#/definitions/Str', x-nullable: true}}
  False: {$ref: '#/definitions/Str', x-nullable: false}
  Odd: {$ref: '#/definitions/Str', x-nullable: "yes"}
  Wrapped: {allOf: [{$ref: '#/definitions/Str'}], x-nullable: true}
  Plain: {type: string, x-nullable: true}
`

// besideRefPaths are where extensionsBesideRefSpec writes an extension that is
// not false beside a $ref.
var besideRefPaths = []string{
	"components.schemas.Addl.additionalProperties",
	"components.schemas.Bare",
	"components.schemas.FlagSib",
	"components.schemas.Flags",
	"components.schemas.Items.items",
	"components.schemas.Odd",
	"components.schemas.Props.properties.p",
	"components.schemas.Sib",
	"paths./body.post.requestBody",
	"paths./body.post.responses.200.schema",
}

// convertBesideRef converts extensionsBesideRefSpec with the setting given.
func convertBesideRef(t *testing.T, apply bool, target string) (*ConversionResult, map[string]*parser.Schema) {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(extensionsBesideRefSpec)))
	require.NoError(t, err)
	result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(target), WithApplyExtensionsBesideRef(apply))
	require.NoError(t, err)
	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)
	return result, doc.Components.Schemas
}

// TestExtensionsBesideRefAreLeftByDefault checks that by default x-nullable,
// x-write-only and x-deprecated beside a $ref, which OAS 2.0 ignores, are left
// as written with a warning naming the option, nothing is wrapped, and the
// forms not beside a $ref convert.
func TestExtensionsBesideRefAreLeftByDefault(t *testing.T) {
	for _, target := range []string{"3.0.3", "3.1.0", "3.2.0"} {
		t.Run(target, func(t *testing.T) {
			result, schemas := convertBesideRef(t, false, target)
			ref := "#/components/schemas/Str"
			assert.Equal(t, &parser.Schema{Ref: ref, Extra: map[string]any{"x-nullable": true}}, schemas["Bare"])
			assert.Equal(t, &parser.Schema{Ref: ref, Extra: map[string]any{"x-write-only": true, "x-deprecated": true}}, schemas["Flags"])
			assert.Equal(t, &parser.Schema{Ref: ref, Extra: map[string]any{"x-nullable": false}}, schemas["False"])
			assert.Equal(t, &parser.Schema{Ref: ref, Extra: map[string]any{"x-nullable": "yes"}}, schemas["Odd"])
			sib := &parser.Schema{Ref: ref, Extra: map[string]any{"x-nullable": true}}
			if target == "3.0.3" {
				// OAS 3.0 ignores minLength beside a $ref, as OAS 2.0 does.
				sib.MinLength = new(3)
			}
			assert.Equal(t, sib, schemas["Sib"])
			assert.NotNil(t, schemas["Wrapped"].AnyOf)
			assert.Nil(t, schemas["Plain"].Extra)

			var warned []string
			for _, issue := range result.Issues {
				if strings.Contains(issue.Message, "beside a $ref left as written") {
					assert.Equal(t, SeverityWarning, issue.Severity)
					warned = append(warned, issue.Path)
				}
			}
			assert.ElementsMatch(t, besideRefPaths, warned)
			requireIssue(t, result, "components.schemas.Bare", SeverityWarning,
				"'x-nullable: true' beside a $ref left as written: OAS 2.0 ignores every keyword beside a $ref")
			requireIssue(t, result, "components.schemas.Flags", SeverityWarning,
				"'x-write-only: true' and 'x-deprecated: true' beside a $ref left as written")
			requireIssue(t, result, "components.schemas.Odd", SeverityWarning,
				`'x-nullable: "yes"' beside a $ref left as written: OAS 2.0 ignores every keyword beside a $ref, and it is not true or false`)
			// The option reads only a boolean, so it is not offered for this one.
			for _, issue := range issuesAt(result, "components.schemas.Odd") {
				assert.NotContains(t, issue.Context, "ApplyExtensionsBesideRef")
			}
			issue := issuesAt(result, "components.schemas.Bare")[0]
			assert.Equal(t, "Convert with ApplyExtensionsBesideRef (CLI: --apply-extensions-beside-ref) to read it as applying, as go-swagger does, or move the $ref into an 'allOf' in the source", issue.Context)
			assert.Empty(t, issuesAt(result, "components.schemas.False"))
			if target == "3.0.3" {
				assert.Empty(t, issuesAt(result, "components.schemas.Sib.minLength"))
			} else {
				requireIssue(t, result, "components.schemas.Sib.minLength", SeverityWarning, "beside a $ref dropped")
			}
		})
	}
}

// TestExtensionsBesideRefApplyWhenAsked checks the go-swagger reading: the
// extensions beside a $ref are converted as anywhere else, reported as info,
// with what stands beside the $ref dropped where the output would apply it.
func TestExtensionsBesideRefApplyWhenAsked(t *testing.T) {
	for _, target := range []string{"3.0.3", "3.1.0", "3.2.0"} {
		t.Run(target, func(t *testing.T) {
			result, schemas := convertBesideRef(t, true, target)
			ref := &parser.Schema{Ref: "#/components/schemas/Str"}
			null := &parser.Schema{Type: "null"}
			if target == "3.0.3" {
				null = &parser.Schema{Enum: []any{nil}}
			}
			nullable := &parser.Schema{AnyOf: []*parser.Schema{ref, null}}
			assert.Equal(t, nullable, schemas["Bare"])
			assert.Equal(t, nullable, schemas["Sib"])
			assert.Equal(t, nullable, schemas["Props"].Properties["p"])
			assert.Equal(t, nullable, schemas["Items"].Items)
			assert.Equal(t, nullable, schemas["Addl"].AdditionalProperties)
			flags := &parser.Schema{Ref: ref.Ref, WriteOnly: true, Deprecated: true}
			flagSib := &parser.Schema{Ref: ref.Ref, Deprecated: true}
			if target == "3.0.3" {
				// OAS 3.0 ignores a keyword beside a $ref, so the $ref moves.
				flags = &parser.Schema{AllOf: []*parser.Schema{ref}, WriteOnly: true, Deprecated: true}
				flagSib = &parser.Schema{AllOf: []*parser.Schema{ref}, Deprecated: true}
				requireIssue(t, result, "components.schemas.Flags", SeverityInfo, "$ref #/components/schemas/Str moved into 'allOf', so the keywords beside it apply")
			}
			assert.Equal(t, flags, schemas["Flags"])
			assert.Equal(t, flagSib, schemas["FlagSib"])
			requireIssue(t, result, "components.schemas.FlagSib.maxLength", SeverityWarning, "beside a $ref dropped")
			// Neither is true, so there is nothing to apply.
			assert.Equal(t, &parser.Schema{Ref: ref.Ref, Extra: map[string]any{"x-nullable": false}}, schemas["False"])
			assert.Empty(t, issuesAt(result, "components.schemas.False"))
			assert.Equal(t, &parser.Schema{Ref: ref.Ref, Extra: map[string]any{"x-nullable": "yes"}}, schemas["Odd"])

			requireIssue(t, result, "components.schemas.Bare", SeverityInfo, "")
			requireIssue(t, result, "components.schemas.Sib.minLength", SeverityWarning, "beside a $ref dropped")
			for _, issue := range result.Issues {
				if strings.Contains(issue.Message, "beside a $ref left as written") {
					assert.Equal(t, "components.schemas.Odd", issue.Path)
				}
			}
			assert.Equal(t, []string{`'x-nullable: "yes"' beside a $ref left as written: OAS 2.0 ignores every keyword beside a $ref, and it is not true or false | Only a boolean says what an OAS 3.x keyword can`},
				reportsAt(result, "components.schemas.Odd"))
		})
	}
}

// TestExtensionsBesideRefDefaultKeepsMeaning sends the same request bodies to
// httpvalidator against the source and each conversion under the default,
// which leaves what OAS 2.0 ignores ignored. httpvalidator ignores a keyword
// beside a $ref at every version, so the schema with one is compared too.
func TestExtensionsBesideRefDefaultKeepsMeaning(t *testing.T) {
	bodies := []string{`null`, `"a"`, `"abc"`, `1`, `{}`, `{"p": null}`, `{"p": "a"}`, `{"p": 1}`, `[]`, `[null]`, `["a"]`, `[1]`}
	paths := []string{"/body", "/props", "/items", "/addl", "/sib"}
	admits := func(t *testing.T, text string) []bool {
		t.Helper()
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(text)), parser.WithResolveRefs(true))
		require.NoError(t, err)
		v, err := httpvalidator.New(parsed)
		require.NoError(t, err)
		got := make([]bool, 0, len(paths)*len(bodies))
		for _, path := range paths {
			for _, body := range bodies {
				req, err := http.NewRequest(http.MethodPost, "https://api.example.com"+path, strings.NewReader(body))
				require.NoError(t, err)
				req.Header.Set("Content-Type", "application/json")
				res, err := v.ValidateRequest(req)
				require.NoError(t, err)
				got = append(got, res.Valid)
			}
		}
		return got
	}
	want := admits(t, extensionsBesideRefSpec)
	for _, target := range []string{"3.0.3", "3.1.0", "3.2.0"} {
		t.Run(target, func(t *testing.T) {
			result, schemas := convertBesideRef(t, false, target)
			assert.Equal(t, want, admits(t, documentText(t, result.Document)))
			sib := &parser.Schema{Ref: "#/components/schemas/Str", Extra: map[string]any{"x-nullable": true}}
			if target == "3.0.3" {
				// OAS 3.0 ignores minLength beside a $ref, as OAS 2.0 does.
				sib.MinLength = new(3)
			}
			assert.Equal(t, sib, schemas["Sib"])
		})
	}
}

// TestExtensionsBesideRefRoundTrip checks that a go-swagger document converted
// with the option on and back to OAS 2.0 says what it said, in the spelling
// OAS 2.0 reads: the $ref in an allOf beside x-nullable.
func TestExtensionsBesideRefRoundTrip(t *testing.T) {
	for _, target := range []string{"3.0.3", "3.1.0", "3.2.0"} {
		t.Run(target, func(t *testing.T) {
			up, _ := convertBesideRef(t, true, target)
			down, err := ConvertWithOptions(WithParsed(*up.ToParseResult()), WithTargetVersion("2.0"))
			require.NoError(t, err)
			doc, ok := down.Document.(*parser.OAS2Document)
			require.True(t, ok)
			wrapped := &parser.Schema{
				AllOf: []*parser.Schema{{Ref: "#/definitions/Str"}},
				Extra: map[string]any{"x-nullable": true},
			}
			assert.Equal(t, wrapped, doc.Definitions["Bare"])
			assert.Equal(t, wrapped, doc.Definitions["Props"].Properties["p"])
			assert.Equal(t, wrapped, doc.Paths["/body"].Post.Parameters[0].Schema)
			// Going down the $ref moves into an allOf, so the extensions apply
			// in either reading of OAS 2.0.
			assert.Equal(t, &parser.Schema{
				AllOf: []*parser.Schema{{Ref: "#/definitions/Str"}},
				Extra: map[string]any{"x-write-only": true, "x-deprecated": true},
			}, doc.Definitions["Flags"])

			// Read back with the option on, it is what the source said.
			again, err := ConvertWithOptions(WithParsed(*down.ToParseResult()), WithTargetVersion(target), WithApplyExtensionsBesideRef(true))
			require.NoError(t, err)
			out, ok := again.Document.(*parser.OAS3Document)
			require.True(t, ok)
			_, first := convertBesideRef(t, true, target)
			for _, name := range []string{"Bare", "Props", "Items"} {
				assert.Equal(t, first[name], out.Components.Schemas[name], name)
			}
			// The same meaning, with the $ref in an allOf.
			assert.Equal(t, &parser.Schema{
				AllOf:     []*parser.Schema{{Ref: "#/components/schemas/Str"}},
				WriteOnly: true, Deprecated: true,
			}, out.Components.Schemas["Flags"])
		})
	}
}

// TestExtensionsBesideRefDefaultsOff checks that a Converter built without the
// option, as a zero value or by New, leaves the extensions as written.
func TestExtensionsBesideRefDefaultsOff(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(extensionsBesideRefSpec)))
	require.NoError(t, err)
	for name, c := range map[string]*Converter{"zero value": {}, "New": New()} {
		t.Run(name, func(t *testing.T) {
			result, err := c.ConvertParsed(*parsed, "3.1.0")
			require.NoError(t, err)
			doc, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)
			assert.Equal(t, "#/components/schemas/Str", doc.Components.Schemas["Bare"].Ref)
		})
	}
}

// TestAnnotationsBesideRefKeepApplyingGoingDown checks that readOnly,
// writeOnly and deprecated an OAS 3.1 source writes beside a $ref, which it
// applies, keep applying in an OAS 3.0 or 2.0 output, which would ignore them
// there, and come back from either.
func TestAnnotationsBesideRefKeepApplyingGoingDown(t *testing.T) {
	const spec = `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    D: {$ref: '#/components/schemas/Str', deprecated: true}
    W: {$ref: '#/components/schemas/Str', writeOnly: true, description: d}
    R: {$ref: '#/components/schemas/Str', readOnly: true}
    T: {$ref: '#/components/schemas/Str', title: t}
`
	back := map[string]*parser.Schema{
		"D": {AllOf: []*parser.Schema{{Ref: "#/components/schemas/Str"}}, Deprecated: true},
		"W": {AllOf: []*parser.Schema{{Ref: "#/components/schemas/Str"}}, WriteOnly: true, Description: "d"},
		"R": {AllOf: []*parser.Schema{{Ref: "#/components/schemas/Str"}}, ReadOnly: true},
		// A title refuses nothing and stays beside the $ref.
		"T": {Ref: "#/components/schemas/Str", Title: "t"},
	}

	down30 := convertSpec(t, spec, "3.0.3")
	doc30, ok := down30.Document.(*parser.OAS3Document)
	require.True(t, ok)
	for name, want := range back {
		assert.Equal(t, want, doc30.Components.Schemas[name], name)
	}
	requireIssue(t, down30, "components.schemas.D", SeverityInfo, "moved into 'allOf'")

	down20 := convertSpec(t, spec, "2.0")
	doc20, ok := down20.Document.(*parser.OAS2Document)
	require.True(t, ok)
	str := []*parser.Schema{{Ref: "#/definitions/Str"}}
	assert.Equal(t, &parser.Schema{AllOf: str, Extra: map[string]any{"x-deprecated": true}}, doc20.Definitions["D"])
	assert.Equal(t, &parser.Schema{AllOf: str, Description: "d", Extra: map[string]any{"x-write-only": true}}, doc20.Definitions["W"])
	assert.Equal(t, &parser.Schema{AllOf: str, ReadOnly: true}, doc20.Definitions["R"])
	assert.Equal(t, &parser.Schema{Ref: "#/definitions/Str", Title: "t"}, doc20.Definitions["T"])

	for name, down := range map[string]*ConversionResult{"3.0.3": down30, "2.0": down20} {
		t.Run("back from "+name, func(t *testing.T) {
			up, err := ConvertWithOptions(WithParsed(*down.ToParseResult()), WithTargetVersion("3.1.0"))
			require.NoError(t, err)
			doc, ok := up.Document.(*parser.OAS3Document)
			require.True(t, ok)
			for schema, want := range back {
				assert.Equal(t, want, doc.Components.Schemas[schema], schema)
			}
		})
	}
}

// TestStrayExtensionsBesideRefGoingDown checks that x-nullable, x-write-only
// and x-deprecated an OAS 3.x source writes beside a $ref are left as written
// going to OAS 2.0, with one report whatever the source version, saying what
// OAS 2.0 does with them there and what go-swagger takes them to say.
func TestStrayExtensionsBesideRefGoingDown(t *testing.T) {
	const spec = `openapi: %s
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    N: {$ref: '#/components/schemas/Str', x-nullable: true}
    F: {$ref: '#/components/schemas/Str', x-write-only: true, x-deprecated: false}
`
	for _, version := range []string{"3.0.3", "3.1.0", "3.2.0"} {
		t.Run(version, func(t *testing.T) {
			result := convertSpec(t, fmt.Sprintf(spec, version), "2.0")
			doc, ok := result.Document.(*parser.OAS2Document)
			require.True(t, ok)
			assert.Equal(t, &parser.Schema{Ref: "#/definitions/Str", Extra: map[string]any{"x-nullable": true}}, doc.Definitions["N"])
			assert.Equal(t, []string{
				"'x-nullable: true' beside a $ref left as written: OAS 2.0 ignores it there, and tools that read it beside a $ref, such as go-swagger, take it as admitting null | OAS 3.x gives the extension no meaning. Remove it if that is not meant",
			}, reportsAt(result, "components.schemas.N"))
			assert.Equal(t, []string{
				"'x-write-only: true' beside a $ref left as written: OAS 2.0 ignores it there, and tools that read it beside a $ref, such as go-swagger, take it as 'writeOnly: true' | OAS 3.x gives the extension no meaning. Remove it if that is not meant",
			}, reportsAt(result, "components.schemas.F"))
		})
	}

	// From OAS 2.0 up and back down under the default, the document returns
	// as it was, and nothing says the source said otherwise.
	up := convertSpec(t, `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Str: {type: string}
  N: {$ref: '#/definitions/Str', x-nullable: true}
`, "3.1.0")
	down, err := ConvertWithOptions(WithParsed(*up.ToParseResult()), WithTargetVersion("2.0"))
	require.NoError(t, err)
	doc, ok := down.Document.(*parser.OAS2Document)
	require.True(t, ok)
	assert.Equal(t, &parser.Schema{Ref: "#/definitions/Str", Extra: map[string]any{"x-nullable": true}}, doc.Definitions["N"])
	for _, report := range reportsAt(down, "components.schemas.N") {
		assert.NotContains(t, report, "does not say so")
	}
}

// TestIgnoredRefSiblingsStayIgnoredWhenExtensionsAreFalse checks that a
// keyword an OAS 2.0 source writes beside a $ref, which it ignores there, does
// not start applying where no extension beside it is true, and that
// ApplyExtensionsBesideRef changes neither the schema nor the report there.
func TestIgnoredRefSiblingsStayIgnoredWhenExtensionsAreFalse(t *testing.T) {
	const spec = `swagger: "2.0"
info: {title: t, version: "1"}
host: example.com
schemes: [https]
paths: {}
definitions:
  Str: {type: string}
  L: {$ref: '#/definitions/Str', minLength: 3, x-deprecated: false}
  R: {$ref: '#/definitions/Str', readOnly: true, x-write-only: false}
  W: {$ref: '#/definitions/Str', writeOnly: true, x-write-only: false}
  D: {$ref: '#/definitions/Str', deprecated: true, x-deprecated: false}
  X: {$ref: '#/definitions/Str', writeOnly: true, minLength: 3, x-deprecated: false}
  T: {$ref: '#/definitions/Str', writeOnly: true, x-deprecated: "true"}
`
	const (
		ref      = "#/components/schemas/Str"
		notABool = `components.schemas.T|'x-deprecated: "true"' beside a $ref left as written: OAS 2.0 ignores every keyword beside a $ref, and it is not true or false|Only a boolean says what an OAS 3.x keyword can`
	)
	minLength := 3
	dropped := func(at, keyword string) string {
		return "components.schemas." + at + "." + keyword + "|'" + keyword + "' beside a $ref dropped: OAS 2.0 ignores it there, and OAS 3.1.0 would apply it|Move it into an 'allOf' with the $ref if it is meant to apply"
	}
	no := func(key string) map[string]any { return map[string]any{key: false} }
	tests := []struct {
		target  string
		want    map[string]*parser.Schema
		reports []string
	}{
		{
			target: "3.0.3",
			want: map[string]*parser.Schema{
				"Str": {Type: "string"},
				"L":   {Ref: ref, MinLength: &minLength, Extra: no("x-deprecated")},
				"R":   {Ref: ref, ReadOnly: true, Extra: no("x-write-only")},
				"W":   {Ref: ref, WriteOnly: true, Extra: no("x-write-only")},
				"D":   {Ref: ref, Deprecated: true, Extra: no("x-deprecated")},
				"X":   {Ref: ref, WriteOnly: true, MinLength: &minLength, Extra: no("x-deprecated")},
				"T":   {Ref: ref, WriteOnly: true, Extra: map[string]any{"x-deprecated": "true"}},
			},
			reports: []string{notABool},
		},
		{
			target: "3.1.0",
			want: map[string]*parser.Schema{
				"Str": {Type: "string"},
				"L":   {Ref: ref, Extra: no("x-deprecated")},
				"R":   {Ref: ref, Extra: no("x-write-only")},
				"W":   {Ref: ref, Extra: no("x-write-only")},
				"D":   {Ref: ref, Extra: no("x-deprecated")},
				"X":   {Ref: ref, Extra: no("x-deprecated")},
				"T":   {Ref: ref, Extra: map[string]any{"x-deprecated": "true"}},
			},
			reports: []string{
				dropped("D", "deprecated"),
				dropped("L", "minLength"),
				dropped("R", "readOnly"),
				notABool,
				dropped("T", "writeOnly"),
				dropped("W", "writeOnly"),
				dropped("X", "minLength"),
				dropped("X", "writeOnly"),
			},
		},
	}
	for _, tt := range tests {
		for _, apply := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, option %t", tt.target, apply), func(t *testing.T) {
				parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
				require.NoError(t, err)
				result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(tt.target), WithApplyExtensionsBesideRef(apply))
				require.NoError(t, err)
				doc, ok := result.Document.(*parser.OAS3Document)
				require.True(t, ok)
				assert.Equal(t, tt.want, doc.Components.Schemas)
				var reports []string
				for _, issue := range result.Issues {
					reports = append(reports, issue.Path+"|"+issue.Message+"|"+issue.Context)
				}
				assert.Equal(t, tt.reports, reports)
			})
		}
	}
}

// TestNoEffectKeywordsBesideRefAreDroppedGoingToOAS2 checks that a nullable,
// writeOnly or deprecated beside a $ref, which has no effect in the source,
// is dropped going to OAS 2.0, which has none of the three, and not written
// as an extension a tool could read as applying.
func TestNoEffectKeywordsBesideRefAreDroppedGoingToOAS2(t *testing.T) {
	tests := []struct {
		name string
		spec string
		want []string
	}{
		{
			name: "3.0 source",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', nullable: true, writeOnly: true, deprecated: true}
`,
			want: []string{
				"'nullable: true' beside a $ref dropped, where it had no effect | OAS 3.0.3 ignores a keyword beside a $ref, and OAS 2.0 has no 'nullable'",
				"'writeOnly: true' beside a $ref dropped, where it had no effect | OAS 3.0.3 ignores a keyword beside a $ref, and OAS 2.0 has no 'writeOnly'",
				"'deprecated: true' beside a $ref dropped, where it had no effect | OAS 3.0.3 ignores a keyword beside a $ref, and OAS 2.0 has no 'deprecated'",
			},
		},
		{
			name: "3.1 source",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', nullable: true}
`,
			want: []string{
				`'nullable: true' dropped, where it had no effect | OAS 3.1.0 has no 'nullable' keyword, and admits null with "null" in 'type'`,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "2.0")
			doc, ok := result.Document.(*parser.OAS2Document)
			require.True(t, ok)
			assert.Equal(t, &parser.Schema{Ref: "#/definitions/Str"}, doc.Definitions["S"])
			assert.ElementsMatch(t, tt.want, reportsAt(result, "components.schemas.S"))
		})
	}
}

// TestRefSiblingFlagsRoundTrip checks that readOnly, writeOnly and deprecated
// beside a $ref keep the meaning the source gave them through a trip up to
// OAS 3.1 or later and back, or to OAS 3.0 and back to 2.0: ignored where the
// source ignored them, and applying where an extension the option honours
// said so. A second trip changes nothing.
func TestRefSiblingFlagsRoundTrip(t *testing.T) {
	const str30, str20 = "#/components/schemas/Str", "#/definitions/Str"
	minLength := 3
	tests := []struct {
		name  string
		spec  string
		apply bool
		trip  []string
		want  map[string]*parser.Schema
	}{
		{
			name: "3.0 to 3.1 to 3.0",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    RO: {$ref: '#/components/schemas/Str', readOnly: true}
    WO: {$ref: '#/components/schemas/Str', writeOnly: true}
    DP: {$ref: '#/components/schemas/Str', deprecated: true}
`,
			trip: []string{"3.1.0", "3.0.3"},
			want: map[string]*parser.Schema{"RO": {Ref: str30}, "WO": {Ref: str30}, "DP": {Ref: str30}},
		},
		{
			name: "3.0 to 3.2 to 3.0, option on",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    RO: {$ref: '#/components/schemas/Str', readOnly: true}
    WO: {$ref: '#/components/schemas/Str', writeOnly: true}
    DP: {$ref: '#/components/schemas/Str', deprecated: true}
`,
			apply: true,
			trip:  []string{"3.2.0", "3.0.3"},
			want:  map[string]*parser.Schema{"RO": {Ref: str30}, "WO": {Ref: str30}, "DP": {Ref: str30}},
		},
		{
			name: "2.0 to 3.1 to 2.0",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Str: {type: string}
  RO: {$ref: '#/definitions/Str', readOnly: true}
  ROW: {$ref: '#/definitions/Str', readOnly: true, x-write-only: true}
`,
			trip: []string{"3.1.0", "2.0"},
			want: map[string]*parser.Schema{
				"RO":  {Ref: str20},
				"ROW": {Ref: str20, Extra: map[string]any{"x-write-only": true}},
			},
		},
		{
			name: "2.0 to 3.1 to 2.0, option on",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Str: {type: string}
  RO: {$ref: '#/definitions/Str', readOnly: true}
  ROW: {$ref: '#/definitions/Str', readOnly: true, x-write-only: true}
`,
			apply: true,
			trip:  []string{"3.1.0", "2.0"},
			want: map[string]*parser.Schema{
				"RO":  {Ref: str20},
				"ROW": {AllOf: []*parser.Schema{{Ref: str20}}, Extra: map[string]any{"x-write-only": true}},
			},
		},
		{
			name: "2.0 to 3.0 to 2.0",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Str: {type: string}
  RO: {$ref: '#/definitions/Str', readOnly: true}
  ROM: {$ref: '#/definitions/Str', readOnly: true, minLength: 3, x-deprecated: true}
`,
			trip: []string{"3.0.3", "2.0"},
			want: map[string]*parser.Schema{
				"RO":  {Ref: str20, ReadOnly: true},
				"ROM": {Ref: str20, ReadOnly: true, MinLength: &minLength, Extra: map[string]any{"x-deprecated": true}},
			},
		},
		{
			name: "2.0 to 3.0 to 2.0, option on",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Str: {type: string}
  RO: {$ref: '#/definitions/Str', readOnly: true}
  ROM: {$ref: '#/definitions/Str', readOnly: true, minLength: 3, x-deprecated: true}
`,
			apply: true,
			trip:  []string{"3.0.3", "2.0"},
			want: map[string]*parser.Schema{
				"RO":  {Ref: str20, ReadOnly: true},
				"ROM": {AllOf: []*parser.Schema{{Ref: str20}}, Extra: map[string]any{"x-deprecated": true}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)
			travel := func(from parser.ParseResult) (parser.ParseResult, map[string]*parser.Schema) {
				for _, target := range tt.trip {
					result, err := ConvertWithOptions(WithParsed(from), WithTargetVersion(target), WithApplyExtensionsBesideRef(tt.apply))
					require.NoError(t, err)
					from = *result.ToParseResult()
				}
				var schemas map[string]*parser.Schema
				switch doc := from.Document.(type) {
				case *parser.OAS2Document:
					schemas = doc.Definitions
				case *parser.OAS3Document:
					schemas = doc.Components.Schemas
				}
				got := make(map[string]*parser.Schema, len(tt.want))
				for name := range tt.want {
					got[name] = schemas[name]
				}
				return from, got
			}
			back, first := travel(*parsed)
			assert.Equal(t, tt.want, first)
			_, second := travel(back)
			assert.Equal(t, first, second)
		})
	}
}

// TestIgnoredRefFlagsAreReportedWhereDropped checks that a readOnly, writeOnly
// or deprecated an OAS 2.0 or 3.0 source writes beside a $ref, where it is
// ignored, is dropped with a warning at its own path wherever the output would
// apply it.
func TestIgnoredRefFlagsAreReportedWhereDropped(t *testing.T) {
	up := convertSpec(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    RO: {$ref: '#/components/schemas/Str', readOnly: true}
    WO: {$ref: '#/components/schemas/Str', writeOnly: true}
    DP: {$ref: '#/components/schemas/Str', deprecated: true}
`, "3.1.0")
	for name, keyword := range map[string]string{"RO": "readOnly", "WO": "writeOnly", "DP": "deprecated"} {
		requireIssue(t, up, "components.schemas."+name+"."+keyword, SeverityWarning,
			fmt.Sprintf("'%s' beside a $ref dropped: OAS 3.0 ignores it there, and OAS 3.1.0 would apply it", keyword))
	}

	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Str: {type: string}
  ROW: {$ref: '#/definitions/Str', readOnly: true, x-write-only: true}
`)))
	require.NoError(t, err)
	wrapped, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("3.0.3"), WithApplyExtensionsBesideRef(true))
	require.NoError(t, err)
	requireIssue(t, wrapped, "components.schemas.ROW.readOnly", SeverityWarning,
		"'readOnly' beside a $ref dropped: OAS 2.0 ignores it there, and the 'allOf' the $ref moves into so the extensions beside it apply would apply it")
	doc, ok := wrapped.Document.(*parser.OAS3Document)
	require.True(t, ok)
	assert.Equal(t, &parser.Schema{AllOf: []*parser.Schema{{Ref: "#/components/schemas/Str"}}, WriteOnly: true}, doc.Components.Schemas["ROW"])
}

// TestOAS31NullableIsNotWrittenAsExtension checks that a nullable in an OAS
// 3.1 source, which has no such keyword, is dropped going to OAS 2.0 rather
// than written as x-nullable, which would admit the null the source refuses.
func TestOAS31NullableIsNotWrittenAsExtension(t *testing.T) {
	result := convertSpec(t, `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    T: {type: string, nullable: true}
`, "2.0")
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	assert.Equal(t, &parser.Schema{Type: "string"}, doc.Definitions["T"])
	assert.Equal(t, []string{
		`'nullable: true' dropped, where it had no effect | OAS 3.1.0 has no 'nullable' keyword, and admits null with "null" in 'type'`,
	}, reportsAt(result, "components.schemas.T"))
}

// TestFlagTheExtensionSetsIsNotReportedAsDropped checks that a writeOnly or
// deprecated beside a $ref, ignored by OAS 2.0, is not reported as dropped
// where ApplyExtensionsBesideRef sets it from the extension beside it, and is
// where nothing does.
func TestFlagTheExtensionSetsIsNotReportedAsDropped(t *testing.T) {
	const spec = `swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
schemes: [https]
paths: {}
definitions:
  Str: {type: string}
  A: {$ref: '#/definitions/Str', deprecated: true, x-deprecated: true, writeOnly: true, x-write-only: true, x-nullable: true}
  B: {$ref: '#/definitions/Str', deprecated: true, x-write-only: true}
`
	const (
		left       = "components.schemas.A|'x-nullable: true' and 'x-write-only: true' and 'x-deprecated: true' beside a $ref left as written: OAS 2.0 ignores every keyword beside a $ref | Convert with ApplyExtensionsBesideRef (CLI: --apply-extensions-beside-ref) to read it as applying, as go-swagger does, or move the $ref into an 'allOf' in the source"
		leftB      = "components.schemas.B|'x-write-only: true' beside a $ref left as written: OAS 2.0 ignores every keyword beside a $ref | Convert with ApplyExtensionsBesideRef (CLI: --apply-extensions-beside-ref) to read it as applying, as go-swagger does, or move the $ref into an 'allOf' in the source"
		moveAdvice = " | Move it into an 'allOf' with the $ref if it is meant to apply"
	)
	ref := &parser.Schema{Ref: "#/components/schemas/Str"}
	replaced := func(target string) []string {
		return []string{
			"components.schemas.A|'x-deprecated: true' replaced by 'deprecated: true' | OAS " + target + " has the keyword",
			"components.schemas.A|'x-nullable: true' replaced by an 'anyOf' of the schema and null | OAS " + target + " has no 'x-nullable'. A $ref or composition has no type to widen, and may refuse null",
			"components.schemas.A|'x-write-only: true' replaced by 'writeOnly: true' | OAS " + target + " has the keyword",
		}
	}
	tests := []struct {
		name   string
		apply  bool
		target string
		a, b   *parser.Schema
		want   []string
	}{
		{
			name: "on to 3.0", apply: true, target: "3.0.3",
			a: &parser.Schema{AnyOf: []*parser.Schema{ref, {Enum: []any{nil}}}, WriteOnly: true, Deprecated: true},
			b: &parser.Schema{AllOf: []*parser.Schema{ref}, WriteOnly: true},
			want: append(replaced("3.0.3"),
				"components.schemas.B|$ref #/components/schemas/Str moved into 'allOf', so the keywords beside it apply | OAS 3.0 ignores a keyword beside a $ref",
				"components.schemas.B|'x-write-only: true' replaced by 'writeOnly: true' | OAS 3.0.3 has the keyword",
				"components.schemas.B.deprecated|'deprecated' beside a $ref dropped: OAS 2.0 ignores it there, and the 'allOf' the $ref moves into so the extensions beside it apply would apply it"+moveAdvice,
			),
		},
		{
			name: "on to 3.1", apply: true, target: "3.1.0",
			a: &parser.Schema{AnyOf: []*parser.Schema{ref, {Type: "null"}}, WriteOnly: true, Deprecated: true},
			b: &parser.Schema{Ref: ref.Ref, WriteOnly: true},
			want: append(replaced("3.1.0"),
				"components.schemas.B|'x-write-only: true' replaced by 'writeOnly: true' | OAS 3.1.0 has the keyword",
				"components.schemas.B.deprecated|'deprecated' beside a $ref dropped: OAS 2.0 ignores it there, and OAS 3.1.0 would apply it"+moveAdvice,
			),
		},
		{
			name: "off to 3.0", target: "3.0.3",
			a:    &parser.Schema{Ref: ref.Ref, WriteOnly: true, Deprecated: true, Extra: map[string]any{"x-nullable": true, "x-write-only": true, "x-deprecated": true}},
			b:    &parser.Schema{Ref: ref.Ref, Deprecated: true, Extra: map[string]any{"x-write-only": true}},
			want: []string{left, leftB},
		},
		{
			name: "off to 3.1", target: "3.1.0",
			a: &parser.Schema{Ref: ref.Ref, Extra: map[string]any{"x-nullable": true, "x-write-only": true, "x-deprecated": true}},
			b: &parser.Schema{Ref: ref.Ref, Extra: map[string]any{"x-write-only": true}},
			want: []string{
				left,
				"components.schemas.A.deprecated|'deprecated' beside a $ref dropped: OAS 2.0 ignores it there, and OAS 3.1.0 would apply it" + moveAdvice,
				"components.schemas.A.writeOnly|'writeOnly' beside a $ref dropped: OAS 2.0 ignores it there, and OAS 3.1.0 would apply it" + moveAdvice,
				leftB,
				"components.schemas.B.deprecated|'deprecated' beside a $ref dropped: OAS 2.0 ignores it there, and OAS 3.1.0 would apply it" + moveAdvice,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
			require.NoError(t, err)
			result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(tt.target), WithApplyExtensionsBesideRef(tt.apply))
			require.NoError(t, err)
			doc, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)
			assert.Equal(t, tt.a, doc.Components.Schemas["A"])
			assert.Equal(t, tt.b, doc.Components.Schemas["B"])
			var got []string
			for _, issue := range result.Issues {
				got = append(got, issue.Path+"|"+issue.Message+" | "+issue.Context)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestExtensionsBesideRefDecideNothingFromOAS30 checks that an OAS 3.0 source,
// whose extensions no option reads, has a writeOnly beside a $ref reported as
// dropped whatever its x-write-only says.
func TestExtensionsBesideRefDecideNothingFromOAS30(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    A: {$ref: '#/components/schemas/Str', writeOnly: true, x-write-only: true}
`)))
	require.NoError(t, err)
	result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("3.1.0"), WithApplyExtensionsBesideRef(true))
	require.NoError(t, err)
	assert.Equal(t, []string{
		"'writeOnly' beside a $ref dropped: OAS 3.0 ignores it there, and OAS 3.1.0 would apply it | Move it into an 'allOf' with the $ref if it is meant to apply",
	}, reportsAt(result, "components.schemas.A.writeOnly"))
}
