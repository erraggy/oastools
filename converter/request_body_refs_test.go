package converter

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func convertSpec(t *testing.T, spec, target string) *ConversionResult {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	res, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(target))
	require.NoError(t, err)
	return res
}

func issuesAt(res *ConversionResult, path string) []ConversionIssue {
	var out []ConversionIssue
	for _, issue := range res.Issues {
		if issue.Path == path {
			out = append(out, issue)
		}
	}
	return out
}

func requireIssue(t *testing.T, res *ConversionResult, path string, severity Severity, substring string) {
	t.Helper()
	for _, issue := range issuesAt(res, path) {
		if issue.Severity == severity && strings.Contains(issue.Message, substring) {
			return
		}
	}
	require.Fail(t, "issue not reported", "want %s at %s containing %q, got %v", severity, path, substring, res.Issues)
}

func assertNoProblems(t *testing.T, res *ConversionResult) {
	t.Helper()
	assert.Zero(t, res.WarningCount+res.CriticalCount, "unexpected issues: %v", res.Issues)
}

func TestOAS2ReferencedBodyParameter(t *testing.T) {
	res := convertSpec(t, `
swagger: "2.0"
info: {title: Pets, version: "1"}
consumes: [application/json]
parameters:
  NewPet: {name: body, in: body, required: true, description: a pet, x-a: 1, schema: {type: object}}
  Limit: {name: limit, in: query, type: integer}
paths:
  /pets:
    post:
      parameters: [{$ref: "#/parameters/NewPet"}, {$ref: "#/parameters/Limit"}]
      responses: {"201": {description: created}}
`, "3.0.3")
	assertNoProblems(t, res)
	assert.Empty(t, reportsAt(res, "consumes"), "the referenced body takes the root consumes list")
	requireValidOutput(t, res)
	doc := res.Document.(*parser.OAS3Document)

	op := doc.Paths["/pets"].Post
	require.NotNil(t, op.RequestBody)
	assert.Equal(t, "#/components/requestBodies/NewPet", op.RequestBody.Ref)
	assert.Empty(t, op.RequestBody.Content)
	require.Len(t, op.Parameters, 1)
	assert.Equal(t, "#/components/parameters/Limit", op.Parameters[0].Ref)

	assert.NotContains(t, doc.Components.Parameters, "NewPet")
	body := doc.Components.RequestBodies["NewPet"]
	require.NotNil(t, body)
	assert.True(t, body.Required)
	assert.Equal(t, "a pet", body.Description)
	assert.Equal(t, 1, body.Extra["x-a"])
	require.Contains(t, body.Content, "application/json")
	assert.Equal(t, "object", body.Content["application/json"].Schema.Type)
}

func TestOAS2ReferencedBodyParameterMediaTypes(t *testing.T) {
	res := convertSpec(t, `
swagger: "2.0"
info: {title: Pets, version: "1"}
consumes: [application/xml, application/json]
parameters:
  Pet: {name: body, in: body, schema: {type: object}}
paths:
  /same:
    post:
      consumes: [Application/JSON, application/xml, application/xml]
      parameters: [{$ref: "#/parameters/Pet"}]
      responses: {"200": {description: ok}}
  /other:
    post:
      consumes: [text/plain]
      parameters: [{$ref: "#/parameters/Pet"}]
      responses: {"200": {description: ok}}
`, "3.0.3")
	assertNoProblems(t, res)
	assert.Empty(t, reportsAt(res, "consumes"), "the referenced body takes the root consumes list")
	requireValidOutput(t, res)
	doc := res.Document.(*parser.OAS3Document)

	assert.Equal(t, "#/components/requestBodies/Pet", doc.Paths["/same"].Post.RequestBody.Ref)

	other := doc.Paths["/other"].Post.RequestBody
	assert.Empty(t, other.Ref)
	require.Len(t, other.Content, 1)
	require.Contains(t, other.Content, "text/plain")
	assert.Equal(t, "object", other.Content["text/plain"].Schema.Type)
	requireIssue(t, res, "paths./other.post.requestBody", SeverityInfo, "inline")
}

func TestOAS2ReferencedBodyParameterWithoutConsumes(t *testing.T) {
	res := convertSpec(t, `
swagger: "2.0"
info: {title: Pets, version: "1"}
parameters:
  Pet: {name: body, in: body, schema: {type: object}}
paths:
  /pets:
    post:
      consumes: [application/json]
      parameters: [{$ref: "#/parameters/Pet"}]
      responses: {"200": {description: ok}}
`, "3.0.3")
	assertNoProblems(t, res)
	doc := res.Document.(*parser.OAS3Document)
	assert.Equal(t, "#/components/requestBodies/Pet", doc.Paths["/pets"].Post.RequestBody.Ref)
	assert.Contains(t, doc.Components.RequestBodies["Pet"].Content, "application/json")
}

// Each operation under a path item shows one way its own parameters meet the
// path item's.
func TestOAS2ReferencedBodyParameterOnPathItem(t *testing.T) {
	res := convertSpec(t, `
swagger: "2.0"
info: {title: Pets, version: "1"}
parameters:
  Base: {name: body, in: body, schema: {type: object}}
  Mine: {name: body, in: body, schema: {type: string}}
paths:
  /ref:
    parameters: [{$ref: "#/parameters/Base"}]
    post:
      responses: {"200": {description: ok}}
    put:
      parameters: [{$ref: "#/parameters/Mine"}]
      responses: {"200": {description: ok}}
    patch:
      parameters: [{name: body, in: body, schema: {type: integer}}]
      responses: {"200": {description: ok}}
  /inline:
    parameters: [{name: body, in: body, schema: {type: boolean}}]
    post:
      parameters: [{$ref: "#/parameters/Mine"}]
      responses: {"200": {description: ok}}
`, "3.0.3")
	assertNoProblems(t, res)
	requireValidOutput(t, res)
	doc := res.Document.(*parser.OAS3Document)

	ref := doc.Paths["/ref"]
	assert.Empty(t, ref.Parameters)
	assert.Equal(t, "#/components/requestBodies/Base", ref.Post.RequestBody.Ref)
	assert.Equal(t, "#/components/requestBodies/Mine", ref.Put.RequestBody.Ref)
	assert.Empty(t, ref.Put.Parameters)
	assert.Equal(t, "integer", ref.Patch.RequestBody.Content["application/json"].Schema.Type)

	inline := doc.Paths["/inline"]
	assert.Empty(t, inline.Parameters)
	assert.Equal(t, "#/components/requestBodies/Mine", inline.Post.RequestBody.Ref)
}

func TestOAS2ReferencedFormDataParameter(t *testing.T) {
	res := convertSpec(t, `
swagger: "2.0"
info: {title: Pets, version: "1"}
consumes: [application/x-www-form-urlencoded]
parameters:
  Value: {name: value, in: formData, type: integer, required: true}
  Tags: {name: tags, in: formData, type: array, items: {type: string, enum: [a, b], default: a}}
  Unused: {name: unused, in: formData, type: string}
paths:
  /a:
    parameters: [{$ref: "#/parameters/Value"}]
    post:
      parameters: [{$ref: "#/parameters/Tags"}, {name: note, in: formData, type: string}]
      responses: {"200": {description: ok}}
    put:
      parameters: [{name: value, in: formData, type: string}]
      responses: {"200": {description: ok}}
  /b:
    parameters: [{name: value, in: formData, type: boolean}]
    post:
      parameters: [{$ref: "#/parameters/Value"}, {$ref: "#/parameters/Tags"}]
      responses: {"200": {description: ok}}
`, "3.0.3")
	requireValidOutput(t, res)
	doc := res.Document.(*parser.OAS3Document)
	const form = "application/x-www-form-urlencoded"

	assert.Empty(t, doc.Components.Parameters)
	assert.Empty(t, doc.Components.RequestBodies)
	assert.Empty(t, doc.Paths["/a"].Parameters)

	post := doc.Paths["/a"].Post
	assert.Empty(t, post.Parameters)
	schema := post.RequestBody.Content[form].Schema
	assert.Equal(t, []string{"value"}, schema.Required)
	assert.Equal(t, "integer", schema.Properties["value"].Type)
	assert.Equal(t, "string", schema.Properties["note"].Type)
	assert.Equal(t, "array", schema.Properties["tags"].Type)

	// The operation's own parameter overrides the referenced one it inherits.
	assert.Equal(t, "string", doc.Paths["/a"].Put.RequestBody.Content[form].Schema.Properties["value"].Type)
	// And a referenced one overrides an inherited inline one.
	b := doc.Paths["/b"].Post.RequestBody.Content[form].Schema
	assert.Equal(t, "integer", b.Properties["value"].Type)

	requireIssue(t, res, "parameters.Value", SeverityInfo, "formData")
	requireIssue(t, res, "parameters.Tags", SeverityInfo, "formData")
	requireIssue(t, res, "parameters.Unused", SeverityWarning, "formData")
	assert.Equal(t, 1, res.WarningCount, "%v", res.Issues)
}

// A definition written into several operations must not share its values
// between them, or with the source document.
func TestOAS2FormDataValuesAreCopied(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
swagger: "2.0"
info: {title: Pets, version: "1"}
parameters:
  Tags: {name: tags, in: formData, type: array, enum: [[a]], default: [a], items: {type: string, enum: [a, b], default: [a]}}
  Kind: {name: kind, in: formData, type: string, enum: [x, y], default: [x]}
paths:
  /a:
    post:
      parameters: [{$ref: "#/parameters/Tags"}, {$ref: "#/parameters/Kind"}]
      responses: {"200": {description: ok}}
    put:
      parameters: [{$ref: "#/parameters/Tags"}, {$ref: "#/parameters/Kind"}]
      responses: {"200": {description: ok}}
`)))
	require.NoError(t, err)
	res, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("3.0.3"))
	require.NoError(t, err)
	doc := res.Document.(*parser.OAS3Document)
	properties := func(op *parser.Operation) map[string]*parser.Schema {
		return op.RequestBody.Content["application/x-www-form-urlencoded"].Schema.Properties
	}

	post := properties(doc.Paths["/a"].Post)
	post["kind"].Enum[0] = "changed"
	post["kind"].Default.([]any)[0] = "changed"
	post["tags"].Default.([]any)[0] = "changed"
	post["tags"].Enum[0].([]any)[0] = "changed"
	items := post["tags"].Items.(*parser.Schema)
	items.Enum[0] = "changed"
	items.Default.([]any)[0] = "changed"

	put := properties(doc.Paths["/a"].Put)
	src := parsed.Document.(*parser.OAS2Document)
	assert.Equal(t, "#/parameters/Tags", src.Paths["/a"].Post.Parameters[0].Ref, "the source operation keeps its reference")
	source := src.Parameters
	assert.Equal(t, "x", put["kind"].Enum[0])
	assert.Equal(t, "x", source["Kind"].Enum[0])
	assert.Equal(t, []any{"x"}, put["kind"].Default)
	assert.Equal(t, []any{"x"}, source["Kind"].Default)
	assert.Equal(t, []any{"a"}, put["tags"].Default)
	assert.Equal(t, []any{"a"}, source["Tags"].Default)
	assert.Equal(t, []any{"a"}, put["tags"].Enum[0])
	assert.Equal(t, []any{"a"}, source["Tags"].Enum[0])
	assert.Equal(t, "a", put["tags"].Items.(*parser.Schema).Enum[0])
	assert.Equal(t, []any{"a"}, put["tags"].Items.(*parser.Schema).Default)
	assert.Equal(t, "a", source["Tags"].Items.Enum[0])
	assert.Equal(t, []any{"a"}, source["Tags"].Items.Default)
}

func TestOAS2ReferencedBodyAndFormData(t *testing.T) {
	res := convertSpec(t, `
swagger: "2.0"
info: {title: Pets, version: "1"}
parameters:
  Pet: {name: body, in: body, schema: {type: object}}
  Value: {name: value, in: formData, type: string}
paths:
  /a:
    post:
      parameters: [{$ref: "#/parameters/Pet"}, {$ref: "#/parameters/Value"}]
      responses: {"200": {description: ok}}
`, "3.0.3")
	requireIssue(t, res, "paths./a.post", SeverityWarning, "both body and formData")
	requireIssue(t, res, "parameters.Value", SeverityWarning, "formData")
	assert.Equal(t, "#/components/requestBodies/Pet", res.Document.(*parser.OAS3Document).Paths["/a"].Post.RequestBody.Ref)
}

func TestOAS2ReferencedBodyParameterNames(t *testing.T) {
	res := convertSpec(t, `
swagger: "2.0"
info: {title: Pets, version: "1"}
definitions:
  Holder:
    type: object
    properties:
      whole: {$ref: "#/parameters/New%20Pet/schema"}
      part: {$ref: "#/parameters/New%20Pet/schema/properties/id"}
parameters:
  Form Value: {name: value, in: formData, type: string}
  New Pet: {name: body, in: body, schema: {type: object, properties: {id: {type: integer}}}}
  Alias: {$ref: "#/parameters/New%20Pet"}
  AliasOfAlias: {$ref: "#/parameters/Alias"}
paths:
  /pets:
    post:
      parameters: [{$ref: "#/parameters/New%20Pet"}]
      responses: {"200": {description: ok}}
    put:
      parameters: [{$ref: "#/parameters/AliasOfAlias"}]
      responses: {"200": {description: ok}}
`, "3.0.3")
	requireValidOutput(t, res)
	doc := res.Document.(*parser.OAS3Document)

	assert.Equal(t, "#/components/requestBodies/New_Pet", doc.Paths["/pets"].Post.RequestBody.Ref)
	assert.Equal(t, "#/components/requestBodies/New_Pet", doc.Paths["/pets"].Put.RequestBody.Ref)
	assert.Empty(t, doc.Components.Parameters)
	for _, name := range []string{"New_Pet", "Alias", "AliasOfAlias"} {
		require.Contains(t, doc.Components.RequestBodies, name)
		assert.Equal(t, "object", doc.Components.RequestBodies[name].Content["application/json"].Schema.Type)
	}
	requireIssue(t, res, "parameters.New Pet", SeverityWarning, "New_Pet")
	// A formData definition becomes no component, so it is not renamed.
	assert.NotContains(t, issueMessages(res), "Form_Value")

	holder := doc.Components.Schemas["Holder"]
	assert.Equal(t, "#/components/requestBodies/New_Pet/content/application~1json/schema", holder.Properties["whole"].Ref)
	assert.Equal(t, "#/components/requestBodies/New_Pet/content/application~1json/schema/properties/id", holder.Properties["part"].Ref)
}

func TestOAS2UnreadableParameterRef(t *testing.T) {
	res := convertSpec(t, `
swagger: "2.0"
info: {title: Pets, version: "1"}
parameters:
  Elsewhere: {$ref: "common.yaml#/parameters/Elsewhere"}
paths:
  /a:
    parameters: [{$ref: "common.yaml#/parameters/Shared"}]
    post:
      parameters: [{name: q, in: query, type: string}, {$ref: "#/parameters/Missing"}]
      responses: {"200": {description: ok}}
`, "3.0.3")
	doc := res.Document.(*parser.OAS3Document)
	assert.Equal(t, "common.yaml#/parameters/Shared", doc.Paths["/a"].Parameters[0].Ref)
	assert.Equal(t, "#/components/parameters/Missing", doc.Paths["/a"].Post.Parameters[1].Ref)
	requireIssue(t, res, "paths./a.parameters[0]", SeverityWarning, "common.yaml#/parameters/Shared")
	requireIssue(t, res, "paths./a.post.parameters[1]", SeverityWarning, "#/parameters/Missing")
	requireIssue(t, res, "parameters.Elsewhere", SeverityWarning, "common.yaml#/parameters/Elsewhere")
	assert.Equal(t, "common.yaml#/parameters/Elsewhere", doc.Components.Parameters["Elsewhere"].Ref)
}

func TestOAS2PathItemBodyWithoutOperations(t *testing.T) {
	res := convertSpec(t, `
swagger: "2.0"
info: {title: Pets, version: "1"}
paths:
  /a:
    parameters: [{name: body, in: body, schema: {type: object}}]
`, "3.0.3")
	requireIssue(t, res, "paths./a.parameters[0]", SeverityWarning, "no operation")
}

func TestOAS3ReferencedRequestBody(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: Pets, version: "1"}
paths:
  /pets:
    post:
      parameters: [{$ref: "#/components/parameters/Trace"}]
      requestBody: {$ref: "#/components/requestBodies/NewPet"}
      responses: {"201": {description: created}}
    put:
      requestBody: {$ref: "#/components/requestBodies/NewPet"}
      responses: {"201": {description: created}}
components:
  parameters:
    Trace: {name: trace, in: header, schema: {type: string}}
  schemas:
    Pet: {type: object}
  requestBodies:
    NewPet:
      required: true
      description: a pet
      content:
        application/json: {schema: {$ref: "#/components/schemas/Pet"}}
    Unused:
      content:
        text/plain: {schema: {type: string}}
`, "2.0")
	// Nothing takes Unused, so its media type has no consumes list to be in.
	assert.Equal(t, 1, res.WarningCount+res.CriticalCount, "%v", res.Issues)
	requireIssue(t, res, "components.requestBodies.Unused", SeverityWarning, "text/plain")
	requireValidOutput(t, res)
	doc := res.Document.(*parser.OAS2Document)

	body := doc.Parameters["NewPet"]
	require.NotNil(t, body)
	assert.Equal(t, "body", body.In)
	assert.True(t, body.Required)
	assert.Equal(t, "a pet", body.Description)
	assert.Equal(t, "#/definitions/Pet", body.Schema.Ref)
	require.Contains(t, doc.Parameters, "Unused")

	post := doc.Paths["/pets"].Post
	require.Len(t, post.Parameters, 2)
	assert.Equal(t, &parser.Parameter{Ref: "#/parameters/Trace"}, post.Parameters[0])
	assert.Equal(t, &parser.Parameter{Ref: "#/parameters/NewPet"}, post.Parameters[1])
	assert.Equal(t, []string{"application/json"}, post.Consumes)
	assert.Equal(t, []string{"application/json"}, doc.Paths["/pets"].Put.Consumes)
	assert.Equal(t, []string{"application/json"}, doc.Consumes)
}

func TestOAS3ReferencedRequestBodyNameCollision(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: Pets, version: "1"}
paths:
  /pets:
    post:
      parameters: [{$ref: "#/components/parameters/Pet"}]
      requestBody: {$ref: "#/components/requestBodies/Pet"}
      responses: {"201": {description: created}}
components:
  parameters:
    Pet: {name: pet, in: query, schema: {type: string}}
    Pet_body: {name: other, in: query, schema: {type: string}}
  requestBodies:
    Pet:
      content:
        application/json: {schema: {type: object}}
    Pet_body_2:
      content:
        application/json: {schema: {type: string}}
`, "2.0")
	assertNoProblems(t, res)
	requireValidOutput(t, res)
	doc := res.Document.(*parser.OAS2Document)
	assert.Equal(t, "query", doc.Parameters["Pet"].In)
	assert.Equal(t, "query", doc.Parameters["Pet_body"].In)
	assert.Equal(t, "string", doc.Parameters["Pet_body_2"].Schema.Type)
	require.Contains(t, doc.Parameters, "Pet_body_3")
	assert.Equal(t, "object", doc.Parameters["Pet_body_3"].Schema.Type)
	assert.Equal(t, "#/parameters/Pet_body_3", doc.Paths["/pets"].Post.Parameters[1].Ref)
	requireIssue(t, res, "components.requestBodies.Pet", SeverityInfo, "Pet_body_3")
}

func TestOAS3RequestBodyAliasesAndEncodedRefs(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: Pets, version: "1"}
paths:
  /pets:
    post:
      parameters: [{$ref: "#%2Fcomponents%2Fparameters%2FAlias"}]
      requestBody: {$ref: "#/components/requestBodies/Al%69as"}
      responses: {"201": {description: created}}
components:
  parameters:
    Alias: {$ref: "#/components/parameters/Trace"}
    Trace: {name: trace, in: header, schema: {type: string}}
  requestBodies:
    Alias: {$ref: "#/components/requestBodies/Real"}
    Real:
      content:
        application/json: {schema: {type: object}}
`, "2.0")
	assertNoProblems(t, res)
	requireValidOutput(t, res)
	doc := res.Document.(*parser.OAS2Document)

	// An OAS 2.0 parameter definition cannot be a reference, so each is written out.
	for _, name := range []string{"Alias", "Trace"} {
		require.Contains(t, doc.Parameters, name)
		assert.Empty(t, doc.Parameters[name].Ref)
		assert.Equal(t, "header", doc.Parameters[name].In)
	}
	post := doc.Paths["/pets"].Post
	assert.Equal(t, "#/parameters/Alias", post.Parameters[0].Ref)
	assert.Equal(t, "#/parameters/Alias_body", post.Parameters[1].Ref)
	assert.Equal(t, "body", doc.Parameters["Alias_body"].In)
	assert.Equal(t, "body", doc.Parameters["Real"].In)
}

func TestOAS3ParameterRefToCookie(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: Pets, version: "1"}
paths:
  /a:
    parameters: [{$ref: "#/components/parameters/Session"}]
    get:
      parameters: [{$ref: "#/components/parameters/Alias"}]
      responses: {"200": {description: ok}}
components:
  parameters:
    Session: {name: s, in: cookie, schema: {type: string}}
    Alias: {$ref: "#/components/parameters/Session"}
`, "2.0")
	requireValidOutput(t, res)
	doc := res.Document.(*parser.OAS2Document)
	assert.Empty(t, doc.Paths["/a"].Parameters)
	assert.Empty(t, doc.Paths["/a"].Get.Parameters)
	assert.Empty(t, doc.Parameters)
	requireIssue(t, res, "paths./a.parameters[0]", SeverityCritical, "cookie")
	requireIssue(t, res, "paths./a.get.parameters[0]", SeverityCritical, "cookie")
	requireIssue(t, res, "components.parameters.Alias", SeverityCritical, "Cookie")
}

func TestOAS3UnreadableRefs(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: Pets, version: "1"}
paths:
  /external:
    post:
      parameters: [{$ref: "common.yaml#/components/parameters/Shared"}]
      requestBody: {$ref: "common.yaml#/components/requestBodies/Shared"}
      responses: {"200": {description: ok}}
  /dangling:
    post:
      parameters: [{$ref: "#/components/parameters/Missing"}]
      requestBody: {$ref: "#/components/requestBodies/Missing"}
      responses: {"200": {description: ok}}
  /cycle:
    post:
      requestBody: {$ref: "#/components/requestBodies/A"}
      responses: {"200": {description: ok}}
components:
  requestBodies:
    A: {$ref: "#/components/requestBodies/B"}
    B: {$ref: "#/components/requestBodies/A"}
`, "2.0")
	doc := res.Document.(*parser.OAS2Document)
	assert.Empty(t, doc.Parameters)
	assert.Equal(t, []*parser.Parameter{{Ref: "common.yaml#/components/parameters/Shared"}}, doc.Paths["/external"].Post.Parameters)
	assert.Empty(t, doc.Paths["/dangling"].Post.Parameters)
	assert.Empty(t, doc.Paths["/cycle"].Post.Parameters)

	requireIssue(t, res, "paths./external.post.parameters[0]", SeverityWarning, "common.yaml")
	requireIssue(t, res, "paths./dangling.post.parameters[0]", SeverityCritical, "Missing")
	requireIssue(t, res, "paths./external.post.requestBody", SeverityCritical, "common.yaml")
	requireIssue(t, res, "paths./dangling.post.requestBody", SeverityCritical, "Missing")
	requireIssue(t, res, "paths./cycle.post.requestBody", SeverityCritical, "#/components/requestBodies/A")
	requireIssue(t, res, "components.requestBodies.A", SeverityCritical, "cannot be followed")
	assert.NotContains(t, issueMessages(res), "Could not infer type")
}

func issueMessages(res *ConversionResult) string {
	var b strings.Builder
	for _, issue := range res.Issues {
		b.WriteString(issue.Message + "\n")
	}
	return b.String()
}

// An OAS 2.0 parameter definition cannot be a reference, so an alias that cannot
// be followed is not written, and an operation using it takes the alias's target.
func TestOAS3UnreadableParameterDefinition(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: Pets, version: "1"}
paths:
  /a:
    get:
      parameters: [{$ref: "#/components/parameters/Outer"}]
      responses: {"200": {description: ok}}
    put:
      parameters: [{$ref: "#/components/parameters/Dangling"}]
      responses: {"200": {description: ok}}
    post:
      parameters: [{$ref: "#/components/parameters/Loop"}]
      responses: {"200": {description: ok}}
components:
  parameters:
    Outer: {$ref: "#/components/parameters/External"}
    External: {$ref: "common.yaml#/components/parameters/Shared"}
    Dangling: {$ref: "#/components/parameters/Missing"}
    Loop: {$ref: "#/components/parameters/Pool"}
    Pool: {$ref: "#/components/parameters/Loop"}
`, "2.0")
	doc := res.Document.(*parser.OAS2Document)
	assert.Empty(t, doc.Parameters)
	assert.Equal(t, []*parser.Parameter{{Ref: "common.yaml#/components/parameters/Shared"}}, doc.Paths["/a"].Get.Parameters)
	assert.Empty(t, doc.Paths["/a"].Put.Parameters)
	assert.Empty(t, doc.Paths["/a"].Post.Parameters)

	for _, name := range []string{"Outer", "External", "Dangling", "Loop", "Pool"} {
		requireIssue(t, res, "components.parameters."+name, SeverityWarning, "dropped")
	}
	requireIssue(t, res, "paths./a.get.parameters[0]", SeverityWarning, "common.yaml")
	requireIssue(t, res, "paths./a.put.parameters[0]", SeverityCritical, "Dangling")
	requireIssue(t, res, "paths./a.post.parameters[0]", SeverityCritical, "Loop")
}

// RFC 6901 percent-decodes a fragment before splitting it, so an encoded
// separator is one.
func TestEncodedPointerSeparators(t *testing.T) {
	t.Run("3.x to 2.0", func(t *testing.T) {
		res := convertSpec(t, `
openapi: 3.0.3
info: {title: Pets, version: "1"}
paths: {}
components:
  schemas:
    Holder:
      type: object
      properties:
        all: {$ref: "#/components/requestBodies/Pet%2Fcontent%2Fapplication~1json%2Fschema"}
        some: {$ref: "#/components/requestBodies/Pet/content%2Fapplication~1json%2Fschema%2Fproperties%2Fid"}
  requestBodies:
    Pet:
      content:
        application/json: {schema: {type: object, properties: {id: {type: integer}}}}
`, "2.0")
		assertNoProblems(t, res)
		requireValidOutput(t, res)
		holder := res.Document.(*parser.OAS2Document).Definitions["Holder"].Properties
		assert.Equal(t, "#/parameters/Pet/schema", holder["all"].Ref)
		assert.Equal(t, "#/parameters/Pet/schema/properties/id", holder["some"].Ref)
	})
	t.Run("2.0 to 3.x", func(t *testing.T) {
		res := convertSpec(t, `
swagger: "2.0"
info: {title: Pets, version: "1"}
definitions:
  Holder:
    type: object
    properties:
      all: {$ref: "#/parameters/Pet%2Fschema"}
parameters:
  Pet: {name: body, in: body, schema: {type: object}}
paths: {}
`, "3.0.3")
		requireValidOutput(t, res)
		holder := res.Document.(*parser.OAS3Document).Components.Schemas["Holder"].Properties
		assert.Equal(t, "#/components/requestBodies/Pet/content/application~1json/schema", holder["all"].Ref)
	})
}

// A pointer below a request body schema follows what it names through the tuple
// rewrite. "additionalItems" beside "prefixItems" and "items" has no place in
// the OAS 2.0 tuple form.
func TestOAS3SchemaRefsIntoRestructuredSchemas(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.1.0
info: {title: Pets, version: "1"}
paths: {}
components:
  schemas:
    Holder:
      type: object
      properties:
        position: {$ref: "#/components/requestBodies/Pet/content/application~1json/schema/properties/pair/prefixItems/0"}
        rest: {$ref: "#/components/requestBodies/Pet/content/application~1json/schema/properties/pair/items"}
        encoded: {$ref: "#/components/requestBodies/Pet/content/application~1json/schema/properties/pair/%69tems"}
        extra: {$ref: "#/components/requestBodies/Pet/content/application~1json/schema/properties/pair/additionalItems"}
        plain: {$ref: "#/components/requestBodies/Pet/content/application~1json/schema/properties/list/items"}
        named: {$ref: "#/components/requestBodies/Pet/content/application~1json/schema/properties/items"}
  requestBodies:
    Pet:
      content:
        application/json:
          schema:
            type: object
            properties:
              pair: {type: array, prefixItems: [{type: string}], items: {type: integer}, additionalItems: {type: boolean}}
              list: {type: array, items: {type: string}}
              items: {type: string}
              prefixItems: {type: string}
`, "2.0")
	requireValidOutput(t, res)
	holder := res.Document.(*parser.OAS2Document).Definitions["Holder"].Properties
	const pair = "#/parameters/Pet/schema/properties/pair"
	assert.Equal(t, pair+"/items/0", holder["position"].Ref)
	assert.Equal(t, pair+"/additionalItems", holder["rest"].Ref)
	assert.Equal(t, pair+"/additionalItems", holder["encoded"].Ref)
	assert.Empty(t, holder["extra"].Ref)
	assert.Equal(t, "#/parameters/Pet/schema/properties/list/items", holder["plain"].Ref)
	assert.Equal(t, "#/parameters/Pet/schema/properties/items", holder["named"].Ref)
	requireIssue(t, res, "components.schemas.Holder.properties.extra", SeverityCritical, "pair/additionalItems")
}

func TestOAS3RequestBodyRefDescriptionOverride(t *testing.T) {
	spec := `
openapi: VERSION
info: {title: Pets, version: "1"}
paths:
  /a:
    post:
      requestBody: {$ref: "#/components/requestBodies/Pet", description: mine}
      responses: {"200": {description: ok}}
components:
  requestBodies:
    Pet:
      content:
        application/json: {schema: {type: object}}
`
	res := convertSpec(t, strings.Replace(spec, "VERSION", "3.1.0", 1), "2.0")
	requireIssue(t, res, "paths./a.post.requestBody", SeverityWarning, "description")

	// OAS 3.0 ignores the siblings of a reference, so nothing is lost.
	res = convertSpec(t, strings.Replace(spec, "VERSION", "3.0.3", 1), "2.0")
	assertNoProblems(t, res)

	// Nor is it by a reference giving no description.
	bare := strings.Replace(strings.Replace(spec, "VERSION", "3.1.0", 1), ", description: mine", "", 1)
	assertNoProblems(t, convertSpec(t, bare, "2.0"))
}

// The parser refuses a request body without content, so only a document built in
// Go reaches the converter holding one.
func TestOAS3RequestBodyWithoutContent(t *testing.T) {
	res, err := New().ConvertParsed(parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document: &parser.OAS3Document{
			OpenAPI:    "3.0.3",
			OASVersion: parser.OASVersion303,
			Info:       &parser.Info{Title: "Pets", Version: "1"},
			Paths: parser.Paths{"/a": {Post: &parser.Operation{
				RequestBody: &parser.RequestBody{Description: "nothing"},
			}}},
		},
	}, "2.0")
	require.NoError(t, err)
	assert.Empty(t, res.Document.(*parser.OAS2Document).Paths["/a"].Post.Parameters)
	requireIssue(t, res, "paths./a.post.requestBody", SeverityWarning, "no content")
}

func TestOAS3ReferencedRequestBodyWithoutContent(t *testing.T) {
	res, err := New().ConvertParsed(parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document: &parser.OAS3Document{
			OpenAPI:    "3.0.3",
			OASVersion: parser.OASVersion303,
			Info:       &parser.Info{Title: "Pets", Version: "1"},
			Paths: parser.Paths{"/a": {Post: &parser.Operation{
				RequestBody: &parser.RequestBody{Ref: "#/components/requestBodies/Empty"},
			}}},
			Components: &parser.Components{RequestBodies: map[string]*parser.RequestBody{"Empty": {}}},
		},
	}, "2.0")
	require.NoError(t, err)
	doc := res.Document.(*parser.OAS2Document)
	assert.Empty(t, doc.Parameters)
	assert.Empty(t, doc.Paths["/a"].Post.Parameters)
	requireIssue(t, res, "components.requestBodies.Empty", SeverityWarning, "no content")
	requireIssue(t, res, "paths./a.post.requestBody", SeverityCritical, "#/components/requestBodies/Empty")
}

func TestNewOAS2RefsTakesBodyDefinitionsOnly(t *testing.T) {
	body := &parser.Parameter{Name: "body", In: parser.ParamInBody}
	src := &parser.OAS2Document{Parameters: map[string]*parser.Parameter{
		"Pet":   body,
		"Limit": {Name: "limit", In: parser.ParamInQuery},
		"Value": {Name: "value", In: parser.ParamInFormData},
	}}
	r := newOAS2Refs(src, paramutil.NewOAS2Resolver(src), chainEnds[parser.Parameter]{}, nil, &componentRenames{})
	assert.Equal(t, map[*parser.Parameter]string{body: "Pet"}, r.bodies)
}

func TestOAS3SchemaRefsIntoRequestBodies(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: Pets, version: "1"}
paths:
  /a:
    post:
      parameters: [{name: q, in: query, schema: {type: string}}]
      requestBody:
        content:
          application/json:
            schema: {$ref: "#/components/requestBodies/Pet/content/application~1json/schema"}
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/requestBodies/Pet/content/application~1json/schema/properties/id"}
        default:
          description: otherwise
          content:
            application/json:
              schema: {$ref: "#/components/requestBodies/Pet/content/application~1json/schema"}
components:
  responses:
    Shared:
      description: ok
      content:
        application/json:
          schema: {$ref: "#/components/requestBodies/Pet/content/application~1json/schema"}
  parameters:
    Pet: {name: pet, in: query, schema: {type: string}}
  schemas:
    Holder:
      type: object
      properties:
        whole: {$ref: "#/components/requestBodies/Pet/content/application~1json/schema"}
        part: {$ref: "#/components/requestBodies/P%65t/content/application~1json/schema/properties/id"}
  requestBodies:
    Alias: {$ref: "#/components/requestBodies/Pet"}
    Wrapper:
      content:
        application/json:
          schema: {type: array, items: {$ref: "#/components/requestBodies/Pet/content/application~1json/schema"}}
    Pet:
      content:
        application/json:
          schema: {type: object, properties: {id: {type: integer}}}
`, "2.0")
	assertNoProblems(t, res)
	requireValidOutput(t, res)
	doc := res.Document.(*parser.OAS2Document)
	const moved = "#/parameters/Pet_body/schema"
	holder := doc.Definitions["Holder"].Properties
	assert.Equal(t, moved, holder["whole"].Ref)
	assert.Equal(t, moved+"/properties/id", holder["part"].Ref)

	post := doc.Paths["/a"].Post
	require.Len(t, post.Parameters, 2)
	assert.Equal(t, moved, post.Parameters[1].Schema.Ref)
	assert.Equal(t, moved+"/properties/id", post.Responses.Codes["200"].Schema.Ref)
	assert.Equal(t, moved, post.Responses.Default.Schema.Ref)
	assert.Equal(t, moved, doc.Responses["Shared"].Schema.Ref)
	assert.Equal(t, moved, doc.Parameters["Wrapper"].Schema.Items.(*parser.Schema).Ref)
}

// OAS 2.0 keeps one schema per body, so a reference to any other has nowhere to
// point.
func TestOAS3SchemaRefsIntoLostRequestBodySchemas(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: Pets, version: "1"}
paths: {}
components:
  schemas:
    Holder:
      type: object
      properties:
        other: {$ref: "#/components/requestBodies/Pet/content/application~1xml/schema"}
        absent: {$ref: "#/components/requestBodies/Absent/content/application~1json/schema"}
  requestBodies:
    Broken: {$ref: "common.yaml#/components/requestBodies/Broken"}
    Pet:
      content:
        application/json: {schema: {type: object}}
        application/xml: {schema: {type: string}}
`, "2.0")
	holder := res.Document.(*parser.OAS2Document).Definitions["Holder"].Properties
	for _, name := range []string{"other"} {
		assert.Empty(t, holder[name].Ref, name)
	}
	// A reference that named nothing in the source is left as written.
	assert.Equal(t, "#/components/requestBodies/Absent/content/application~1json/schema", holder["absent"].Ref)
	requireIssue(t, res, "components.schemas.Holder.properties.other", SeverityCritical, "application~1xml")
	requireIssue(t, res, "components.requestBodies.Broken", SeverityCritical, "cannot be followed")
}

func TestOAS3ReferenceDescriptionOverrides(t *testing.T) {
	spec := `
openapi: VERSION
info: {title: Pets, version: "1"}
paths:
  /a:
    post:
      parameters: [{$ref: "#/components/parameters/Trace", description: mine}]
      responses: {"200": {description: ok}}
components:
  parameters:
    Outer: {$ref: "#/components/parameters/Inner", description: outer}
    Inner: {$ref: "#/components/parameters/Trace", description: inner}
    Quiet: {$ref: "#/components/parameters/Inner"}
    Trace: {name: trace, in: header, description: base, schema: {type: string}}
  requestBodies:
    Outer: {$ref: "#/components/requestBodies/Inner", description: outer}
    Inner: {$ref: "#/components/requestBodies/Real", description: inner}
    Quiet: {$ref: "#/components/requestBodies/Inner"}
    Real:
      description: base
      content:
        application/json: {schema: {type: object}}
`
	// OAS 3.1 lets a reference override its target's description; 3.0 ignores it.
	for version, want := range map[string]map[string]string{
		"3.1.0": {"Outer": "outer", "Inner": "inner", "Quiet": "inner", "base": "base"},
		"3.0.3": {"Outer": "base", "Inner": "base", "Quiet": "base", "base": "base"},
	} {
		t.Run(version, func(t *testing.T) {
			res := convertSpec(t, strings.Replace(spec, "VERSION", version, 1), "2.0")
			params := res.Document.(*parser.OAS2Document).Parameters
			for _, name := range []string{"Outer", "Inner", "Quiet"} {
				assert.Equal(t, want[name], params[name].Description, "parameter "+name)
				assert.Equal(t, want[name], params[name+"_body"].Description, "request body "+name)
			}
			assert.Equal(t, want["base"], params["Trace"].Description)
			assert.Equal(t, want["base"], params["Real"].Description)
			if version == "3.0.3" {
				assertNoProblems(t, res)
				return
			}
			requireIssue(t, res, "paths./a.post.parameters[0]", SeverityWarning, "description")
		})
	}
}

// aliasChain writes definitions A00 to A14, each referring to the next, and A15.
func aliasChain(indent, prefix, last string) string {
	var b strings.Builder
	for i := range 15 {
		fmt.Fprintf(&b, "%sA%02d: {$ref: \"%sA%02d\"}\n", indent, i, prefix, i+1)
	}
	return b.String() + indent + "A15: " + last + "\n"
}

// A chain longer than other readers of a reference follow is still converted as
// what it ends at.
func TestLongParameterAliasChains(t *testing.T) {
	oas3 := func(in string) *ConversionResult {
		return convertSpec(t, `
openapi: 3.0.3
info: {title: Pets, version: "1"}
paths:
  /a:
    get:
      parameters: [{$ref: "#/components/parameters/A00"}]
      responses: {"200": {description: ok}}
components:
  parameters:
`+aliasChain("    ", "#/components/parameters/", "{name: trace, in: "+in+", schema: {type: string}}"), "2.0")
	}

	t.Run("to a header", func(t *testing.T) {
		res := oas3("header")
		assertNoProblems(t, res)
		requireValidOutput(t, res)
		doc := res.Document.(*parser.OAS2Document)
		assert.Equal(t, "#/parameters/A00", doc.Paths["/a"].Get.Parameters[0].Ref)
		assert.Equal(t, "header", doc.Parameters["A00"].In)
	})
	t.Run("to a cookie", func(t *testing.T) {
		res := oas3("cookie")
		requireValidOutput(t, res)
		doc := res.Document.(*parser.OAS2Document)
		assert.Empty(t, doc.Parameters)
		assert.Empty(t, doc.Paths["/a"].Get.Parameters)
		requireIssue(t, res, "paths./a.get.parameters[0]", SeverityCritical, "cookie")
	})
	t.Run("to a body", func(t *testing.T) {
		res := convertSpec(t, `
swagger: "2.0"
info: {title: Pets, version: "1"}
paths:
  /a:
    post:
      parameters: [{$ref: "#/parameters/A00"}]
      responses: {"200": {description: ok}}
parameters:
`+aliasChain("  ", "#/parameters/", "{name: body, in: body, schema: {type: object}}"), "3.0.3")
		assertNoProblems(t, res)
		requireValidOutput(t, res)
		doc := res.Document.(*parser.OAS3Document)
		assert.Equal(t, "#/components/requestBodies/A15", doc.Paths["/a"].Post.RequestBody.Ref)
		assert.Empty(t, doc.Components.Parameters)
		assert.Len(t, doc.Components.RequestBodies, 16)
	})
}

// A reference naming nothing must not come to name a request body written under
// the same name.
func TestOAS3DanglingParameterRefBesideRequestBody(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: Pets, version: "1"}
paths:
  /a:
    post:
      parameters: [{$ref: "#/components/parameters/Pet"}]
      requestBody: {$ref: "#/components/requestBodies/Pet"}
      responses: {"200": {description: ok}}
    put:
      parameters: [{$ref: "#/paths/~1a/post/parameters/0"}]
      responses: {"200": {description: ok}}
components:
  requestBodies:
    Pet:
      content:
        application/json: {schema: {type: object}}
`, "2.0")
	doc := res.Document.(*parser.OAS2Document)
	assert.Equal(t, []*parser.Parameter{{Ref: "#/parameters/Pet"}}, doc.Paths["/a"].Post.Parameters)
	assert.Equal(t, "body", doc.Parameters["Pet"].In)
	// The one into the list names the reference that was dropped, so it goes too.
	assert.Empty(t, doc.Paths["/a"].Put.Parameters)
	requireIssue(t, res, "paths./a.post.parameters[0]", SeverityCritical, "never reaches")
	requireIssue(t, res, "paths./a.put.parameters.0", SeverityCritical, "is not in the converted document")
}

// A literal percent sequence in a name is read as written before it is decoded,
// and percent encoded where the $ref is written again.
func TestOAS3SchemaRefThroughLiteralPercentName(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: Pets, version: "1"}
paths: {}
components:
  schemas:
    Holder:
      type: object
      properties:
        literal: {$ref: "#/components/requestBodies/Pet/content/application~1json/schema/properties/a%20b"}
  requestBodies:
    Pet:
      content:
        application/json: {schema: {type: object, properties: {"a%20b": {type: integer}}}}
`, "2.0")
	assertNoProblems(t, res)
	holder := res.Document.(*parser.OAS2Document).Definitions["Holder"].Properties
	assert.Equal(t, "#/parameters/Pet/schema/properties/a%2520b", holder["literal"].Ref)
}

// Every other request body is taken by no operation, and its media types are
// reported only where the root definition would not be read with them.
func TestOAS3UnusedRequestBodyMediaTypes(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: Pets, version: "1"}
paths:
  /a:
    post:
      requestBody: {$ref: "#/components/requestBodies/Used"}
      responses: {"200": {description: ok}}
components:
  requestBodies:
    Used:
      content:
        application/json: {schema: {type: object}}
    Spare:
      content:
        application/json: {schema: {type: object}}
    Other:
      content:
        application/xml: {schema: {type: object}}
`, "2.0")
	assert.Empty(t, issuesAt(res, "components.requestBodies.Used"))
	assert.Empty(t, issuesAt(res, "components.requestBodies.Spare"))
	requireIssue(t, res, "components.requestBodies.Other", SeverityWarning, "application/xml")
}

// A document built in Go may hold one parameter under two names, and the choice
// between them must not follow map order.
func TestOAS2SharedBodyDefinitionIsDeterministic(t *testing.T) {
	body := &parser.Parameter{Name: "body", In: parser.ParamInBody, Schema: &parser.Schema{Type: "object"}}
	src := &parser.OAS2Document{Parameters: map[string]*parser.Parameter{"B": body, "A": body, "C": body}}
	for range 50 {
		r := newOAS2Refs(src, paramutil.NewOAS2Resolver(src), chainEnds[parser.Parameter]{}, nil, &componentRenames{})
		require.Equal(t, "A", r.bodies[body])
	}
}

// The document's consumes gathers every operation's, so a body that is used is
// not judged against it.
func TestOAS3UsedRequestBodiesAreNotReported(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: Pets, version: "1"}
paths:
  /a:
    post:
      requestBody: {$ref: "#/components/requestBodies/Json"}
      responses: {"200": {description: ok}}
    put:
      requestBody: {$ref: "#/components/requestBodies/Xml"}
      responses: {"200": {description: ok}}
components:
  requestBodies:
    Json:
      content:
        application/json: {schema: {type: object}}
    Xml:
      content:
        application/xml: {schema: {type: object}}
`, "2.0")
	assertNoProblems(t, res)
}

// A $ref into a list of parameters is followed after the conversion, so nothing
// is reported for one whose target is kept.
func TestDeepParameterRefIsNotReported(t *testing.T) {
	for source, target := range map[string]string{
		`openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{name: q, in: query, schema: {type: string}}]
      responses: {"200": {description: ok}}
    put:
      parameters: [{$ref: "#/paths/~1a/get/parameters/0"}]
      responses: {"200": {description: ok}}
`: "2.0",
		`swagger: "2.0"
info: {title: t, version: "1"}
parameters:
  Pet: {name: body, in: body, schema: {type: object}}
paths:
  /a:
    get:
      parameters: [{name: q, in: query, type: string}]
      responses: {"200": {description: ok}}
    put:
      parameters: [{$ref: "#/paths/~1a/get/parameters/0"}]
      responses: {"200": {description: ok}}
`: "3.0.3",
	} {
		t.Run(target, func(t *testing.T) {
			res := convertSpec(t, source, target)
			assert.Empty(t, issuesAt(res, "paths./a.put.parameters[0]"), "%v", res.Issues)
			assertNoProblems(t, res)
			requireValidOutput(t, res)
			var put *parser.Operation
			switch doc := res.Document.(type) {
			case *parser.OAS2Document:
				put = doc.Paths["/a"].Put
			case *parser.OAS3Document:
				put = doc.Paths["/a"].Put
			}
			require.NotNil(t, put)
			require.Len(t, put.Parameters, 1)
			assert.Equal(t, "#/paths/~1a/get/parameters/0", put.Parameters[0].Ref)
		})
	}
}

// A parameter that is a reference can itself be the target of a $ref into the
// list holding it.
func TestDeepRefToReferenceParameter(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{$ref: "#/components/parameters/Q"}]
      responses: {"200": {description: ok}}
    put:
      parameters: [{$ref: "#/paths/~1a/get/parameters/0"}]
      responses: {"200": {description: ok}}
components:
  parameters:
    Q: {name: q, in: query, schema: {type: string}}
`, "2.0")
	assertNoProblems(t, res)
	requireValidOutput(t, res)
	doc := res.Document.(*parser.OAS2Document)
	assert.Equal(t, []*parser.Parameter{{Ref: "#/paths/~1a/get/parameters/0"}}, doc.Paths["/a"].Put.Parameters)
}

// A request body reached by a $ref to another operation's is written for each
// operation, and a $ref into its schema stays on the one it named.
func TestDeepRequestBodyRef(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /z:
    post:
      requestBody: {content: {application/json: {schema: {type: object, properties: {id: {type: integer}}}}}}
      responses: {"200": {description: ok}}
    put:
      requestBody: {$ref: "#/components/requestBodies/Pet"}
      responses: {"200": {description: ok}}
  /a:
    post:
      requestBody: {$ref: "#/paths/~1z/post/requestBody"}
      responses: {"200": {description: ok}}
    put:
      requestBody: {$ref: "#/paths/~1z/put/requestBody"}
      responses: {"200": {description: ok}}
components:
  schemas:
    Holder:
      type: object
      properties:
        id: {$ref: "#/paths/~1z/post/requestBody/content/application~1json/schema/properties/id"}
  requestBodies:
    Pet: {content: {application/json: {schema: {type: string}}}}
`, "2.0")
	assertNoProblems(t, res)
	requireValidOutput(t, res)
	doc := res.Document.(*parser.OAS2Document)
	copied := doc.Paths["/a"].Post
	require.Len(t, copied.Parameters, 1)
	assert.Equal(t, "body", copied.Parameters[0].In)
	assert.Equal(t, "object", copied.Parameters[0].Schema.Type)
	assert.Equal(t, []string{"application/json"}, copied.Consumes)
	assert.Equal(t, []*parser.Parameter{{Ref: "#/parameters/Pet"}}, doc.Paths["/a"].Put.Parameters)
	assert.Equal(t, "#/paths/~1z/post/parameters/0/schema/properties/id", doc.Definitions["Holder"].Properties["id"].Ref)
}

// A body or formData parameter reached by a $ref into another operation's list
// is converted as what it names.
func TestDeepBodyParameterRef(t *testing.T) {
	res := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
consumes: [application/json]
paths:
  /z:
    post:
      parameters: [{name: b, in: body, schema: {type: object, properties: {id: {type: integer}}}}]
      responses: {"200": {description: ok}}
    put:
      consumes: [application/x-www-form-urlencoded]
      parameters: [{name: value, in: formData, type: integer}]
      responses: {"200": {description: ok}}
    patch:
      parameters: [{$ref: "#/parameters/Pet"}]
      responses: {"200": {description: ok}}
  /a:
    post:
      parameters: [{$ref: "#/paths/~1z/post/parameters/0"}]
      responses: {"200": {description: ok}}
    put:
      consumes: [application/x-www-form-urlencoded]
      parameters: [{$ref: "#/paths/~1z/put/parameters/0"}]
      responses: {"200": {description: ok}}
    patch:
      parameters: [{$ref: "#/paths/~1z/patch/parameters/0"}]
      responses: {"200": {description: ok}}
    delete:
      parameters: [{$ref: "#/paths/~1y/parameters/0"}]
      responses: {"200": {description: ok}}
  /y:
    parameters: [{name: shared, in: body, schema: {type: boolean}}]
    get:
      responses: {"200": {description: ok}}
definitions:
  Holder:
    type: object
    properties:
      id: {$ref: "#/paths/~1z/post/parameters/0/schema/properties/id"}
parameters:
  Pet: {name: pet, in: body, schema: {type: string}}
`, "3.0.3")
	assertNoProblems(t, res)
	requireValidOutput(t, res)
	doc := res.Document.(*parser.OAS3Document)
	item := doc.Paths["/a"]
	require.NotNil(t, item.Post.RequestBody)
	assert.Equal(t, "object", item.Post.RequestBody.Content["application/json"].Schema.Type)
	require.NotNil(t, item.Put.RequestBody)
	assert.Contains(t, item.Put.RequestBody.Content["application/x-www-form-urlencoded"].Schema.Properties, "value")
	require.NotNil(t, item.Patch.RequestBody)
	assert.Equal(t, "#/components/requestBodies/Pet", item.Patch.RequestBody.Ref)
	require.NotNil(t, item.Delete.RequestBody)
	assert.Equal(t, "boolean", item.Delete.RequestBody.Content["application/json"].Schema.Type)
	assert.Equal(t, "#/paths/~1z/post/requestBody/content/application~1json/schema/properties/id",
		doc.Components.Schemas["Holder"].Properties["id"].Ref)
}

// OAS 2.0 has no webhooks or component path items, so a body written there
// reaches the output only through the operations referencing it.
func TestDeepRequestBodyRefOutsidePaths(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody: {$ref: "#/webhooks/hook/post/requestBody"}
      responses: {"200": {description: ok}}
    put:
      requestBody: {$ref: "#/components/pathItems/Item/post/requestBody"}
      responses: {"200": {description: ok}}
webhooks:
  hook:
    post:
      requestBody: {content: {application/json: {schema: {type: object}}}}
      responses: {"200": {description: ok}}
components:
  pathItems:
    Item:
      post:
        requestBody: {content: {application/json: {schema: {type: string}}}}
        responses: {"200": {description: ok}}
`, "2.0")
	item := res.Document.(*parser.OAS2Document).Paths["/a"]
	require.Len(t, item.Post.Parameters, 1)
	assert.Equal(t, "object", item.Post.Parameters[0].Schema.Type)
	require.Len(t, item.Put.Parameters, 1)
	assert.Equal(t, "string", item.Put.Parameters[0].Schema.Type)
	assertNoMarks(t, res.Document)
}

// Deep and component references can follow one another any number of times.
func TestChainedDeepBodyRefsOAS2(t *testing.T) {
	res := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
consumes: [application/json]
paths:
  /a:
    post:
      parameters: [{name: b, in: body, schema: {type: object}}]
      responses: {"200": {description: ok}}
    put:
      parameters: [{$ref: "#/paths/~1a/post/parameters/0"}]
      responses: {"200": {description: ok}}
    patch:
      parameters: [{$ref: "#/paths/~1a/put/parameters/0"}]
      responses: {"200": {description: ok}}
    delete:
      parameters: [{$ref: "#/parameters/Alias"}]
      responses: {"200": {description: ok}}
    options:
      consumes: [application/x-www-form-urlencoded]
      parameters: [{$ref: "#/parameters/Field"}]
      responses: {"200": {description: ok}}
    head:
      consumes: [application/x-www-form-urlencoded]
      parameters: [{name: value, in: formData, type: integer}]
      responses: {"200": {description: ok}}
parameters:
  Alias: {$ref: "#/paths/~1a/post/parameters/0"}
  Field: {$ref: "#/paths/~1a/head/parameters/0"}
`, "3.0.3")
	assertNoProblems(t, res)
	requireValidOutput(t, res)
	doc := res.Document.(*parser.OAS3Document)
	item := doc.Paths["/a"]
	for name, op := range map[string]*parser.Operation{"put": item.Put, "patch": item.Patch, "delete": item.Delete} {
		require.NotNil(t, op.RequestBody, name)
		assert.Equal(t, "object", op.RequestBody.Content["application/json"].Schema.Type, name)
	}
	require.NotNil(t, item.Options.RequestBody)
	assert.Contains(t, item.Options.RequestBody.Content["application/x-www-form-urlencoded"].Schema.Properties, "value")
	assert.Empty(t, doc.Components.Parameters)
	require.Contains(t, doc.Components.RequestBodies, "Alias")
	assert.Equal(t, "object", doc.Components.RequestBodies["Alias"].Content["application/json"].Schema.Type)
	assertNoMarks(t, doc)
}

func TestChainedDeepRequestBodyRefs(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody: {content: {application/json: {schema: {type: object}}}}
      responses: {"200": {description: ok}}
    put:
      requestBody: {$ref: "#/paths/~1a/post/requestBody"}
      responses: {"200": {description: ok}}
    patch:
      requestBody: {$ref: "#/paths/~1a/put/requestBody"}
      responses: {"200": {description: ok}}
    delete:
      requestBody: {$ref: "#/components/requestBodies/Alias"}
      responses: {"200": {description: ok}}
    options:
      requestBody: {$ref: "#/components/requestBodies/Pet"}
      responses: {"200": {description: ok}}
    head:
      requestBody: {$ref: "#/paths/~1a/options/requestBody"}
      responses: {"200": {description: ok}}
components:
  requestBodies:
    Alias: {$ref: "#/paths/~1a/patch/requestBody"}
    Pet: {content: {application/json: {schema: {type: string}}}}
`, "2.0")
	assertNoProblems(t, res)
	requireValidOutput(t, res)
	doc := res.Document.(*parser.OAS2Document)
	item := doc.Paths["/a"]
	for name, op := range map[string]*parser.Operation{"put": item.Put, "patch": item.Patch} {
		require.Len(t, op.Parameters, 1, name)
		require.NotNil(t, op.Parameters[0].Schema, name)
		assert.Equal(t, "object", op.Parameters[0].Schema.Type, name)
	}
	require.Contains(t, doc.Parameters, "Alias")
	assert.Equal(t, "object", doc.Parameters["Alias"].Schema.Type)
	assert.Equal(t, []*parser.Parameter{{Ref: "#/parameters/Alias"}}, item.Delete.Parameters)
	// A chain ending at a component refers to it rather than copying it.
	assert.Equal(t, []*parser.Parameter{{Ref: "#/parameters/Pet"}}, item.Head.Parameters)
	assertNoMarks(t, doc)
}

// Request bodies that only refer to one another reach no body.
func TestDeepRequestBodyRefCycle(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody: {$ref: "#/paths/~1a/put/requestBody"}
      responses: {"200": {description: ok}}
    put:
      requestBody: {$ref: "#/paths/~1a/post/requestBody"}
      responses: {"200": {description: ok}}
`, "2.0")
	item := res.Document.(*parser.OAS2Document).Paths["/a"]
	assert.Empty(t, item.Post.Parameters)
	assert.Empty(t, item.Put.Parameters)
	requireIssue(t, res, "paths./a.post.requestBody", SeverityCritical, "#/paths/~1a/put/requestBody")
	requireIssue(t, res, "paths./a.put.requestBody", SeverityCritical, "#/paths/~1a/post/requestBody")
}

// A component alias of a parameter written under an operation is written out,
// and a deep $ref still names the parameter it copies.
func TestParameterAliasOfDeepTarget(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /z:
    get:
      parameters: [{name: q, in: query, schema: {type: string}}]
      responses: {"200": {description: ok}}
    put:
      parameters: [{$ref: "#/components/parameters/Alias"}]
      responses: {"200": {description: ok}}
    post:
      parameters: [{$ref: "#/paths/~1z/get/parameters/0"}]
      responses: {"200": {description: ok}}
components:
  parameters:
    Alias: {$ref: "#/paths/~1z/get/parameters/0"}
`, "2.0")
	assertNoProblems(t, res)
	requireValidOutput(t, res)
	doc := res.Document.(*parser.OAS2Document)
	assert.Equal(t, &parser.Parameter{Name: "q", In: "query", Type: "string"}, doc.Parameters["Alias"])
	assert.Equal(t, []*parser.Parameter{{Ref: "#/parameters/Alias"}}, doc.Paths["/z"].Put.Parameters)
	assert.Equal(t, []*parser.Parameter{{Ref: "#/paths/~1z/get/parameters/0"}}, doc.Paths["/z"].Post.Parameters)
	assertNoMarks(t, doc)
}

// An operation declaring both form encodings accepts both.
func TestFormDataKeepsEveryDeclaredEncoding(t *testing.T) {
	spec := `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      consumes: [CONSUMES]
      parameters: [{name: value, in: formData, type: TYPE}]
      responses: {"200": {description: ok}}
`
	for name, tc := range map[string]struct {
		consumes, kind string
		want           []string
	}{
		"both":       {"application/x-www-form-urlencoded, multipart/form-data", "string", []string{"application/x-www-form-urlencoded", "multipart/form-data"}},
		"urlencoded": {"application/x-www-form-urlencoded", "string", []string{"application/x-www-form-urlencoded"}},
		"multipart":  {"multipart/mixed", "string", []string{"multipart/mixed"}},
		"neither":    {"application/json", "string", []string{"application/x-www-form-urlencoded"}},
		// Parameters do not change which encoding a media type is.
		"parameters": {`"application/x-www-form-urlencoded; charset=utf-8", multipart/form-data`, "string",
			[]string{"application/x-www-form-urlencoded; charset=utf-8", "multipart/form-data"}},
		// Only multipart carries a file.
		"with a file": {"application/x-www-form-urlencoded, multipart/form-data", "file", []string{"multipart/form-data"}},
	} {
		t.Run(name, func(t *testing.T) {
			res := convertSpec(t, strings.NewReplacer("CONSUMES", tc.consumes, "TYPE", tc.kind).Replace(spec), "3.0.3")
			content := res.Document.(*parser.OAS3Document).Paths["/a"].Post.RequestBody.Content
			require.ElementsMatch(t, tc.want, slices.Collect(maps.Keys(content)))
			if len(tc.want) > 1 {
				assert.NotSame(t, content[tc.want[0]].Schema, content[tc.want[1]].Schema)
			}
		})
	}
}

// OAS 2.0 drops callbacks, webhooks and component path items. What is written
// there reaches the output only through the references to it, which then name
// the copy.
func TestDeepTargetsInDroppedPlaces(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody: {$ref: "#/webhooks/hook/post/requestBody"}
      parameters: [{$ref: "#/webhooks/hook/post/parameters/0"}]
      responses: {"200": {description: ok}}
      callbacks:
        done:
          "{$request.query.url}":
            post:
              requestBody: {content: {application/json: {schema: {type: integer}}}}
              responses: {"200": {description: ok}}
    put:
      requestBody: {$ref: "#/paths/~1a/post/callbacks/done/%7B$request.query.url%7D/post/requestBody"}
      responses: {"200": {description: ok}}
    patch:
      requestBody: {$ref: "#/components/requestBodies/Alias"}
      parameters: [{$ref: "#/components/parameters/Q"}]
      responses: {"200": {description: ok}}
webhooks:
  hook:
    post:
      parameters: [{name: q, in: query, schema: {type: string}}]
      requestBody: {content: {application/json: {schema: {type: object, properties: {id: {type: integer}}}}}}
      responses: {"200": {description: ok}}
components:
  schemas:
    Holder:
      type: object
      properties:
        id: {$ref: "#/webhooks/hook/post/requestBody/content/application~1json/schema/properties/id"}
  parameters:
    Q: {$ref: "#/webhooks/hook/post/parameters/0"}
  requestBodies:
    Alias: {$ref: "#/webhooks/hook/post/requestBody"}
`, "2.0")
	doc := res.Document.(*parser.OAS2Document)
	item := doc.Paths["/a"]
	require.Len(t, item.Post.Parameters, 2, "%v", res.Issues)
	assert.Equal(t, &parser.Parameter{Name: "q", In: "query", Type: "string"}, item.Post.Parameters[0])
	assert.Equal(t, "object", item.Post.Parameters[1].Schema.Type)
	require.Len(t, item.Put.Parameters, 1, "%v", res.Issues)
	assert.Equal(t, "integer", item.Put.Parameters[0].Schema.Type)
	// The ref into the dropped body names one of its copies.
	assert.Equal(t, "#/parameters/Alias/schema/properties/id", doc.Definitions["Holder"].Properties["id"].Ref, "%v", res.Issues)
	requireValidOutput(t, res)
	assertNoMarks(t, doc)
}

// A description on a reference in the middle of a chain is not lost unsaid.
func TestDeepChainDescriptionToComponent(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody: {$ref: "#/components/requestBodies/Pet", description: middle}
      responses: {"200": {description: ok}}
    put:
      requestBody: {$ref: "#/paths/~1a/post/requestBody"}
      responses: {"200": {description: ok}}
components:
  requestBodies:
    Pet: {content: {application/json: {schema: {type: string}}}}
`, "2.0")
	requireIssue(t, res, "paths./a.put.requestBody", SeverityWarning, "description")
}

// A body on a path item with no operation reaches OAS 3.x only through the
// operations referencing it, and a $ref into its schema names their copy.
func TestDeepRefToBodyOfPathItemWithoutOperations(t *testing.T) {
	res := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
consumes: [application/json]
paths:
  /y:
    parameters: [{name: b, in: body, schema: {type: object, properties: {id: {type: integer}}}}]
  /a:
    post:
      parameters: [{$ref: "#/paths/~1y/parameters/0"}]
      responses: {"200": {description: ok}}
definitions:
  Holder:
    type: object
    properties:
      id: {$ref: "#/paths/~1y/parameters/0/schema/properties/id"}
`, "3.0.3")
	doc := res.Document.(*parser.OAS3Document)
	require.NotNil(t, doc.Paths["/a"].Post.RequestBody)
	assert.Equal(t, "#/paths/~1a/post/requestBody/content/application~1json/schema/properties/id",
		doc.Components.Schemas["Holder"].Properties["id"].Ref, "%v", res.Issues)
	requireValidOutput(t, res)
	assertNoMarks(t, doc)
}

func TestDeepRequestBodyRefDescriptionAndComponentCallback(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody: {description: base, content: {application/json: {schema: {type: object}}}}
      responses: {"200": {description: ok}}
    put:
      requestBody: {$ref: "#/paths/~1a/post/requestBody", description: mine}
      responses: {"200": {description: ok}}
    patch:
      requestBody: {$ref: "#/components/callbacks/Done/x/post/requestBody"}
      responses: {"200": {description: ok}}
components:
  callbacks:
    Done:
      x:
        post:
          requestBody: {content: {application/json: {schema: {type: integer}}}}
          responses: {"200": {description: ok}}
`, "2.0")
	item := res.Document.(*parser.OAS2Document).Paths["/a"]
	assert.Equal(t, "base", item.Post.Parameters[0].Description)
	require.Len(t, item.Put.Parameters, 1, "%v", res.Issues)
	assert.Equal(t, "mine", item.Put.Parameters[0].Description)
	require.Len(t, item.Patch.Parameters, 1, "%v", res.Issues)
	assert.Equal(t, "integer", item.Patch.Parameters[0].Schema.Type)
}

// A formData definition naming a field only a copy carries is still used.
func TestFormDataAliasOfDroppedFieldIsUsed(t *testing.T) {
	res := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
consumes: [application/x-www-form-urlencoded]
paths:
  /y:
    parameters: [{name: value, in: formData, type: integer}]
  /a:
    post:
      parameters: [{$ref: "#/parameters/Field"}]
      responses: {"200": {description: ok}}
parameters:
  Field: {$ref: "#/paths/~1y/parameters/0"}
`, "3.0.3")
	requireIssue(t, res, "parameters.Field", SeverityInfo, "written into each request body")
}

// A parameter converted where it is referenced takes the reference's
// description, and stays findable by a deep $ref to that reference.
func TestInlinedDroppedParameter(t *testing.T) {
	spec := `
openapi: VERSION
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{$ref: "#/components/callbacks/Done/x/post/parameters/0", description: mine}]
      responses: {"200": {description: ok}}
    put:
      parameters: [{$ref: "#/paths/~1a/get/parameters/0"}]
      responses: {"200": {description: ok}}
components:
  callbacks:
    Done:
      x:
        post:
          parameters: [{name: q, in: query, description: base, schema: {type: string}}]
          responses: {"200": {description: ok}}
`
	for version, want := range map[string]string{"3.1.0": "mine", "3.0.3": "base"} {
		t.Run(version, func(t *testing.T) {
			res := convertSpec(t, strings.Replace(spec, "VERSION", version, 1), "2.0")
			assert.Empty(t, issuesAt(res, "paths./a.get.parameters[0]"), "%v", res.Issues)
			assert.NotContains(t, issueMessages(res), "is not in the converted document")
			requireValidOutput(t, res)
			item := res.Document.(*parser.OAS2Document).Paths["/a"]
			require.Len(t, item.Get.Parameters, 1)
			assert.Equal(t, "q", item.Get.Parameters[0].Name)
			assert.Equal(t, want, item.Get.Parameters[0].Description)
			require.Len(t, item.Put.Parameters, 1)
			assert.Equal(t, "#/paths/~1a/get/parameters/0", item.Put.Parameters[0].Ref)
			assertNoMarks(t, res.Document)
		})
	}
}

// OAS 2.0 has no TRACE, QUERY or additional operations, so what is written under
// one is dropped with it.
func TestDeepTargetsUnderOperationsOAS2Lacks(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    trace:
      parameters: [{name: t, in: query, schema: {type: string}}]
      responses: {"200": {description: ok}}
    query:
      requestBody: {content: {application/json: {schema: {type: object, properties: {id: {type: integer}}}}}}
      responses: {"200": {description: ok}}
    additionalOperations:
      PURGE:
        parameters: [{name: p, in: query, schema: {type: string}}]
        responses: {"200": {description: ok}}
    get:
      parameters:
        - {$ref: "#/paths/~1a/trace/parameters/0"}
        - {$ref: "#/paths/~1a/additionalOperations/PURGE/parameters/0"}
      responses: {"200": {description: ok}}
    post:
      requestBody: {$ref: "#/paths/~1a/query/requestBody"}
      responses: {"200": {description: ok}}
components:
  schemas:
    Holder:
      type: object
      properties:
        id: {$ref: "#/paths/~1a/query/requestBody/content/application~1json/schema/properties/id"}
`, "2.0")
	doc := res.Document.(*parser.OAS2Document)
	get := doc.Paths["/a"].Get
	require.Len(t, get.Parameters, 2, "%v", res.Issues)
	assert.Equal(t, "t", get.Parameters[0].Name)
	assert.Equal(t, "p", get.Parameters[1].Name)
	require.Len(t, doc.Paths["/a"].Post.Parameters, 1, "%v", res.Issues)
	assert.Equal(t, "#/paths/~1a/post/parameters/0/schema/properties/id", doc.Definitions["Holder"].Properties["id"].Ref)
	assertNoMarks(t, doc)
}

// A $ref follows the object it names where that is kept, and otherwise a copy
// made of it, however it came to be left out.
func TestDeepRefToOverriddenPathItemBody(t *testing.T) {
	res := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
consumes: [application/json]
paths:
  /y:
    parameters: [{name: b, in: body, schema: {type: object, properties: {id: {type: integer}}}}]
    post:
      parameters: [{name: own, in: body, schema: {type: string}}]
      responses: {"200": {description: ok}}
  /a:
    post:
      parameters: [{$ref: "#/paths/~1y/parameters/0"}]
      responses: {"200": {description: ok}}
definitions:
  Holder:
    type: object
    properties:
      id: {$ref: "#/paths/~1y/parameters/0/schema/properties/id"}
`, "3.0.3")
	doc := res.Document.(*parser.OAS3Document)
	assert.Equal(t, "#/paths/~1a/post/requestBody/content/application~1json/schema/properties/id",
		doc.Components.Schemas["Holder"].Properties["id"].Ref, "%v", res.Issues)
	requireValidOutput(t, res)
	assertNoMarks(t, doc)
}

// A parameter inlined from a callback does not stand for the kept parameter its
// chain ends at.
func TestInlinedParameterIsNotTakenForItsTarget(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /z:
    get:
      parameters: [{name: q, in: query, description: base, schema: {type: string}}]
      responses: {"200": {description: ok}}
  /a:
    get:
      parameters: [{$ref: "#/components/callbacks/Done/x/post/parameters/0", description: mine}]
      responses: {"200": {description: ok}}
    put:
      parameters: [{$ref: "#/paths/~1z/get/parameters/0"}]
      responses: {"200": {description: ok}}
components:
  callbacks:
    Done:
      x:
        post:
          parameters: [{$ref: "#/paths/~1z/get/parameters/0"}]
          responses: {"200": {description: ok}}
`, "2.0")
	item := res.Document.(*parser.OAS2Document).Paths["/a"]
	assert.Equal(t, "mine", item.Get.Parameters[0].Description, "%v", res.Issues)
	require.Len(t, item.Put.Parameters, 1, "%v", res.Issues)
	assert.Equal(t, "#/paths/~1z/get/parameters/0", item.Put.Parameters[0].Ref)
	assertNoMarks(t, res.Document)
}

// OAS 2.0 describes no part of a multipart body beyond its schema.
func TestOAS3RequestBodyEncodingIsReported(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema: {type: object, properties: {meta: {type: object}}}
            encoding: {meta: {contentType: application/xml}}
      responses: {"200": {description: ok}}
`, "2.0")
	requireIssue(t, res, "paths./a.post.requestBody.content.multipart/form-data.encoding", SeverityWarning, "encoding")
}

// The extensions written beside a request body reference stay on what it becomes,
// whether that is a copy or another reference.
func TestRequestBodyRefExtensionsOAS3(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody: {x-own: target, content: {application/json: {schema: {type: object}}}}
      responses: {"200": {description: ok}}
    put:
      requestBody: {$ref: "#/paths/~1a/post/requestBody", x-name: Deep}
      responses: {"200": {description: ok}}
    patch:
      requestBody: {$ref: "#/components/requestBodies/Pet", x-name: Component}
      responses: {"200": {description: ok}}
    delete:
      requestBody: {$ref: "#/paths/~1a/patch/requestBody", x-name: Chain}
      responses: {"200": {description: ok}}
components:
  requestBodies:
    Pet: {content: {application/json: {schema: {type: string}}}}
`, "2.0")
	item := res.Document.(*parser.OAS2Document).Paths["/a"]
	require.Len(t, item.Put.Parameters, 1, "%v", res.Issues)
	assert.Equal(t, map[string]any{"x-name": "Deep", "x-own": "target"}, item.Put.Parameters[0].Extra)
	assert.Equal(t, map[string]any{"x-name": "Component"}, item.Patch.Parameters[0].Extra)
	assert.Equal(t, map[string]any{"x-name": "Chain"}, item.Delete.Parameters[0].Extra)
	assertNoMarks(t, res.Document)
}

func TestParameterRefExtensionsOAS2(t *testing.T) {
	res := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
consumes: [application/json]
paths:
  /a:
    post:
      parameters: [{$ref: "#/parameters/Pet", x-name: Component}]
      responses: {"200": {description: ok}}
    put:
      parameters: [{name: b, in: body, x-own: target, schema: {type: object}}]
      responses: {"200": {description: ok}}
    patch:
      parameters: [{$ref: "#/paths/~1a/put/parameters/0", x-name: Deep}]
      responses: {"200": {description: ok}}
    delete:
      consumes: [application/x-www-form-urlencoded]
      parameters: [{$ref: "#/parameters/Field", x-name: Form}]
      responses: {"200": {description: ok}}
    options:
      parameters: [{$ref: "#/parameters/Pet"}]
      responses: {"200": {description: ok}}
parameters:
  Pet: {name: pet, in: body, schema: {type: string}}
  Field: {name: value, in: formData, type: integer}
`, "3.0.3")
	assertNoProblems(t, res)
	doc := res.Document.(*parser.OAS3Document)
	item := doc.Paths["/a"]
	assert.Equal(t, "#/components/requestBodies/Pet", item.Post.RequestBody.Ref)
	assert.Equal(t, map[string]any{"x-name": "Component"}, item.Post.RequestBody.Extra)
	assert.Equal(t, map[string]any{"x-name": "Deep", "x-own": "target"}, item.Patch.RequestBody.Extra)
	field := item.Delete.RequestBody.Content["application/x-www-form-urlencoded"].Schema.Properties["value"]
	assert.Equal(t, map[string]any{"x-name": "Form"}, field.Extra)
	// The extensions stay with the reference they were written beside, and the
	// definitions are not written to.
	assert.Equal(t, "#/components/requestBodies/Pet", item.Options.RequestBody.Ref)
	assert.Empty(t, item.Options.RequestBody.Extra)
	assert.Empty(t, doc.Components.RequestBodies["Pet"].Extra)
	requireIssue(t, res, "parameters.Field", SeverityInfo, "written into each request body")
	assertNoMarks(t, doc)
}

// OAS 2.0 describes a request body by its schema alone, so whatever else any of
// its media types says is reported.
func TestOAS3RequestBodyMediaTypeLossesAreReported(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody:
        content:
          application/json: {schema: {type: object}}
          multipart/form-data:
            schema: {type: object}
            encoding: {meta: {contentType: application/xml}}
          multipart/mixed:
            itemSchema: {type: string}
            itemEncoding: {contentType: application/xml}
            prefixEncoding: [{contentType: application/json}]
      responses: {"200": {description: ok}}
`, "2.0")
	const content = "paths./a.post.requestBody.content."
	requireIssue(t, res, content+"multipart/form-data.encoding", SeverityWarning, "encoding")
	requireIssue(t, res, content+"multipart/mixed.itemEncoding", SeverityWarning, "itemEncoding")
	requireIssue(t, res, content+"multipart/mixed.prefixEncoding", SeverityWarning, "prefixEncoding")
	requireIssue(t, res, content+"multipart/mixed.itemSchema", SeverityWarning, "itemSchema")
	assert.Len(t, issuesAt(res, content+"multipart/mixed.itemSchema"), 1)
	assert.Empty(t, issuesAt(res, content+"application/json.encoding"))
}

// A document built in Go may leave its version to the parse result.
func TestDeepRefIndexUsesTheParseResultVersion(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    query:
      requestBody: {content: {application/json: {schema: {type: object}}}}
      responses: {"200": {description: ok}}
    post:
      requestBody: {$ref: "#/paths/~1a/query/requestBody"}
      responses: {"200": {description: ok}}
`)))
	require.NoError(t, err)
	parsed.Document.(*parser.OAS3Document).OASVersion = parser.Unknown
	res, err := New().ConvertParsed(*parsed, "2.0")
	require.NoError(t, err)
	assert.Len(t, res.Document.(*parser.OAS2Document).Paths["/a"].Post.Parameters, 1, "%v", res.Issues)
}

// A chain through a dropped parameter that leaves the document is written as
// the reference it ends at, like any other such chain.
func TestDroppedParameterEndingOutsideTheDocument(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{$ref: "#/components/callbacks/Done/x/post/parameters/0", x-name: Q}]
      responses: {"200": {description: ok}}
components:
  callbacks:
    Done:
      x:
        post:
          parameters: [{$ref: "common.yaml#/components/parameters/Q"}]
          responses: {"200": {description: ok}}
`, "2.0")
	get := res.Document.(*parser.OAS2Document).Paths["/a"].Get
	require.Len(t, get.Parameters, 1, "%v", res.Issues)
	assert.Equal(t, "common.yaml#/components/parameters/Q", get.Parameters[0].Ref)
	assert.Equal(t, map[string]any{"x-name": "Q"}, get.Parameters[0].Extra)
	requireIssue(t, res, "paths./a.get.parameters[0]", SeverityWarning, "cannot be followed")
	assertNoMarks(t, res.Document)
}

func TestOAS3RequestBodyExamplesAreReported(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody:
        content:
          application/json: {schema: {type: object}, example: {id: 1}}
          application/xml: {schema: {type: object}, examples: {one: {value: 2}}}
      responses: {"200": {description: ok}}
`, "2.0")
	const content = "paths./a.post.requestBody.content."
	requireIssue(t, res, content+"application/json.example", SeverityInfo, "example")
	requireIssue(t, res, content+"application/xml.examples", SeverityInfo, "examples")
}

// A definition that is only a reference keeps what was written beside it when
// it is written out in full, and so does what replaces a reference naming it.
func TestAliasDefinitionExtensionsOAS2(t *testing.T) {
	res := convertSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
consumes: [application/json]
paths:
  /a:
    post:
      parameters: [{$ref: "#/parameters/Alias", x-op: 1}]
      responses: {"200": {description: ok}}
    put:
      consumes: [application/x-www-form-urlencoded]
      parameters: [{$ref: "#/parameters/FieldAlias"}]
      responses: {"200": {description: ok}}
parameters:
  Body: {name: b, in: body, x-target: 1, schema: {type: object}}
  Alias: {$ref: "#/parameters/Body", x-alias: 1}
  Field: {name: value, in: formData, type: integer}
  FieldAlias: {$ref: "#/parameters/Field", x-alias: 1}
`, "3.0.3")
	doc := res.Document.(*parser.OAS3Document)
	assert.Equal(t, map[string]any{"x-alias": 1, "x-target": 1}, doc.Components.RequestBodies["Alias"].Extra)
	assert.Equal(t, map[string]any{"x-target": 1}, doc.Components.RequestBodies["Body"].Extra)
	item := doc.Paths["/a"]
	assert.Equal(t, map[string]any{"x-op": 1, "x-alias": 1}, item.Post.RequestBody.Extra)
	field := item.Put.RequestBody.Content["application/x-www-form-urlencoded"].Schema.Properties["value"]
	assert.Equal(t, map[string]any{"x-alias": 1}, field.Extra)
	assertNoMarks(t, doc)
}

func TestAliasDefinitionExtensionsOAS3(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody: {$ref: "#/components/requestBodies/Alias"}
      responses: {"200": {description: ok}}
components:
  parameters:
    Q: {name: q, in: query, x-target: 1, schema: {type: string}}
    Alias: {$ref: "#/components/parameters/Q", x-alias: 1}
  requestBodies:
    Body: {x-target: 1, content: {application/json: {schema: {type: object}}}}
    Alias: {$ref: "#/components/requestBodies/Body", x-alias: 1}
`, "2.0")
	doc := res.Document.(*parser.OAS2Document)
	both := map[string]any{"x-alias": 1, "x-target": 1}
	assert.Equal(t, both, doc.Parameters["Alias"].Extra)
	assert.Equal(t, map[string]any{"x-target": 1}, doc.Parameters["Q"].Extra)
	assert.Equal(t, both, doc.Parameters["Alias_body"].Extra)
	assert.Equal(t, map[string]any{"x-target": 1}, doc.Parameters["Body"].Extra)
	assertNoMarks(t, doc)
}

// Each field a request body loses is reported once, as dropped. A body no
// conversion writes keeps the report of the OAS 3.2 pass.
func TestRequestBodySequentialFieldsAreReportedOnce(t *testing.T) {
	res := convertSpec(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody:
        content:
          multipart/mixed: {itemSchema: {type: string}, itemEncoding: {contentType: application/xml}}
      responses: {"200": {description: ok}}
    query:
      requestBody:
        content:
          multipart/mixed: {itemSchema: {type: string}}
      responses: {"200": {description: ok}}
components:
  requestBodies:
    Seq:
      content:
        multipart/mixed: {prefixEncoding: [{contentType: application/json}]}
`, "2.0")
	naming := func(prefix, field string) (n int) {
		for _, issue := range res.Issues {
			if strings.HasPrefix(issue.Path, prefix) && strings.Contains(issue.Message, field) {
				n++
			}
		}
		return n
	}
	assert.Equal(t, 1, naming("paths./a.post", "itemSchema"), "%v", res.Issues)
	assert.Equal(t, 1, naming("paths./a.post", "itemEncoding"), "%v", res.Issues)
	assert.Equal(t, 1, naming("components.requestBodies.Seq", "prefixEncoding"), "%v", res.Issues)
	assert.Equal(t, 1, naming("paths./a.query", "itemSchema"), "%v", res.Issues)
}
