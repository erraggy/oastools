package converter

import (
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
			requireIssue(t, result, "components.schemas.Odd", SeverityWarning, `'x-nullable: "yes"' beside a $ref left as written`)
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
			assert.Equal(t, ref, schemas["False"])
			assert.Equal(t, &parser.Schema{Ref: ref.Ref, Extra: map[string]any{"x-nullable": "yes"}}, schemas["Odd"])

			requireIssue(t, result, "components.schemas.Bare", SeverityInfo, "")
			requireIssue(t, result, "components.schemas.Sib.minLength", SeverityWarning, "beside a $ref dropped")
			requireIssue(t, result, "components.schemas.Odd", SeverityWarning, `'x-nullable' is "yes", not true or false`)
			for _, issue := range result.Issues {
				assert.NotContains(t, issue.Message, "beside a $ref left as written")
			}
		})
	}
}

// TestExtensionsBesideRefDefaultKeepsMeaning sends the same request bodies to
// httpvalidator against the source and each conversion under the default,
// which leaves what OAS 2.0 ignores ignored.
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
			result, _ := convertBesideRef(t, false, target)
			assert.Equal(t, want, admits(t, documentText(t, result.Document)))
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
			flags := &parser.Schema{
				Ref:   "#/definitions/Str",
				Extra: map[string]any{"x-write-only": true, "x-deprecated": true},
			}
			if target == "3.0.3" {
				flags.AllOf, flags.Ref = []*parser.Schema{{Ref: flags.Ref}}, ""
			}
			assert.Equal(t, flags, doc.Definitions["Flags"])

			// Read back with the option on, it is what the source said.
			again, err := ConvertWithOptions(WithParsed(*down.ToParseResult()), WithTargetVersion(target), WithApplyExtensionsBesideRef(true))
			require.NoError(t, err)
			out, ok := again.Document.(*parser.OAS3Document)
			require.True(t, ok)
			_, first := convertBesideRef(t, true, target)
			for _, name := range []string{"Bare", "Flags", "Props", "Items"} {
				assert.Equal(t, first[name], out.Components.Schemas[name], name)
			}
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
