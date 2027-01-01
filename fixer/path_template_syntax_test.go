package fixer

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
)

// TestAParameterWrittenWithTemplateSyntaxIsNotAddedTwice holds the missing path
// parameter fix to adding nothing for a template expression that writes the name
// of a declared parameter with the syntax of another template language, as
// {+name} does. The parameter added used to be called "+name", beside the "name"
// that was there, and the document then passed validate with both.
func TestAParameterWrittenWithTemplateSyntaxIsNotAddedTwice(t *testing.T) {
	tests := []struct {
		name, document string
		want           []string // the names added, in order
		left           []string // the expressions validate still reports
	}{
		{"on the operation", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a/{+name}:
    get:
      parameters:
        - {name: name, in: path, required: true, schema: {type: string}}
      responses: {"200": {description: ok}}
`, nil, []string{"+name"}},
		{"on the path item", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a/{+name}:
    parameters:
      - {name: name, in: path, required: true, schema: {type: string}}
    get:
      responses: {"200": {description: ok}}
`, nil, []string{"+name"}},
		{"by reference", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a/{+name}:
    get:
      parameters:
        - $ref: '#/components/parameters/Name'
      responses: {"200": {description: ok}}
components:
  parameters:
    Name: {name: name, in: path, required: true, schema: {type: string}}
`, nil, []string{"+name"}},
		{"in OAS 2.0", `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a/{+name}:
    get:
      parameters:
        - {name: name, in: path, required: true, type: string}
      responses: {"200": {description: ok}}
`, nil, []string{"+name"}},
		{"beside a parameter that is missing", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a/{+name}/{id}:
    get:
      parameters:
        - {name: name, in: path, required: true, schema: {type: string}}
      responses: {"200": {description: ok}}
`, []string{"id"}, []string{"+name"}},
		{"by one operation of two", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a/{+name}:
    get:
      parameters:
        - {name: name, in: path, required: true, schema: {type: string}}
      responses: {"200": {description: ok}}
    put:
      responses: {"200": {description: ok}}
`, []string{"+name"}, []string{"+name"}},
		// Nothing is declared that the expression could mean, so the name is
		// taken as OpenAPI reads it: everything between the braces.
		{"nothing declared", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a/{+name}:
    get:
      responses: {"200": {description: ok}}
`, []string{"+name"}, nil},
		{"declared in another location", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a/{+name}:
    get:
      parameters:
        - {name: name, in: query, schema: {type: string}}
      responses: {"200": {description: ok}}
`, []string{"+name"}, nil},
		// The declared parameter has its own place in the template.
		{"declared for an expression of its own", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a/{name}/{+name}:
    get:
      parameters:
        - {name: name, in: path, required: true, schema: {type: string}}
      responses: {"200": {description: ok}}
`, []string{"+name"}, nil},
		// One declared parameter cannot be both, and nothing says which it is.
		{"two expressions around one name", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a/{user:id}/{user:key}/{user:name}:
    get:
      parameters:
        - {name: user, in: path, required: true, schema: {type: string}}
      responses: {"200": {description: ok}}
`, []string{"user:id", "user:key", "user:name"}, nil},
		{"one expression twice", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a/{+name}/b/{+name}:
    get:
      parameters:
        - {name: name, in: path, required: true, schema: {type: string}}
      responses: {"200": {description: ok}}
`, nil, []string{"+name"}},
		// The syntax alone holds no name for the empty one to match.
		{"no name within the syntax", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a/{+}:
    get:
      parameters:
        - {name: "", in: path, required: true, schema: {type: string}}
      responses: {"200": {description: ok}}
`, []string{"+"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.document)))
			require.NoError(t, err)
			f := New()
			f.EnabledFixes = []FixType{FixTypeMissingPathParameter}
			result, err := f.FixParsed(*parsed)
			require.NoError(t, err)

			var added []string
			for _, fix := range result.Fixes {
				param, ok := fix.After.(*parser.Parameter)
				require.True(t, ok, "%T", fix.After)
				added = append(added, param.Name)
			}
			assert.Equal(t, tt.want, added)

			checked, err := validator.New().ValidateParsed(*result.ToParseResult())
			require.NoError(t, err)
			var left []string
			for _, issue := range checked.Errors {
				if name, ok := issue.Value.(string); ok && issue.Message == "Path template references parameter '{"+name+"}' but it is not declared in parameters" {
					left = append(left, name)
				}
			}
			assert.Equal(t, tt.left, left)
		})
	}
}

// TestOnlyTheOperationThatDeclaresTheNameIsLeft holds the fix to each operation's
// own parameters: the one that declares the name gets nothing and is reported,
// and the other gets the whole expression as a name.
func TestOnlyTheOperationThatDeclaresTheNameIsLeft(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a/{+name}:
    get:
      parameters:
        - {name: name, in: path, required: true, schema: {type: string}}
      responses: {"200": {description: ok}}
    put:
      responses: {"200": {description: ok}}
`)))
	require.NoError(t, err)
	f := New()
	f.EnabledFixes = []FixType{FixTypeMissingPathParameter}
	result, err := f.FixParsed(*parsed)
	require.NoError(t, err)

	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok, "%T", result.Document)
	item := doc.Paths["/a/{+name}"]
	require.Len(t, item.Get.Parameters, 1)
	assert.Equal(t, "name", item.Get.Parameters[0].Name)
	require.Len(t, item.Put.Parameters, 1)
	assert.Equal(t, "+name", item.Put.Parameters[0].Name)

	checked, err := validator.New().ValidateParsed(*result.ToParseResult())
	require.NoError(t, err)
	require.Len(t, checked.Errors, 1)
	assert.Equal(t, "paths./a/{+name}.get", checked.Errors[0].Path)
}

func TestBareTemplateName(t *testing.T) {
	tests := []struct{ name, expression, want string }{
		{"a plain name", "petId", "petId"},
		{"punctuation inside a name", "pet.id-x_y", "pet.id-x_y"},
		{"reserved expansion", "+name", "name"},
		{"fragment expansion", "#name", "name"},
		{"label expansion", ".name", "name"},
		{"path segment expansion", "/name", "name"},
		{"path parameter expansion", ";name", "name"},
		{"query expansion", "?name", "name"},
		{"query continuation", "&name", "name"},
		{"explode", "name*", "name"},
		{"prefix", "name:3", "name"},
		{"operator and modifier", "+name*", "name"},
		{"greedy", "proxy+", "proxy"},
		{"catch-all", "*path", "path"},
		{"double catch-all", "**path", "path"},
		{"rest of the path", "path...", "path"},
		{"a dot at the end of a name", "filename.", "filename."},
		{"two dots at the end of a name", "filename..", "filename.."},
		{"optional", "id?", "id"},
		{"constraint", "id:[0-9]+", "id"},
		{"pattern", "name=projects/*", "name"},
		{"constraint with a comma", "id:[a,b]", "id"},
		{"constraint that begins with a digit", "id:0[a,b]", "id"},
		{"list", "x,y", "x,y"},
		{"list with an operator", "+x,y", "+x,y"},
		{"list with a prefix first", "x:30,y", "x:30,y"},
		{"list with a prefix last", "x,y:3", "x,y:3"},
		{"spaces", " id ", "id"},
		{"space after an operator", "+ name", "name"},
		{"space before a modifier", "id ?", "id"},
		{"space before the dots", "path ...", "path"},
		{"space after the dots", "path... ", "path"},
		{"syntax alone", "+", ""},
		{"no name before a constraint", ":id", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, bareTemplateName(tt.expression))
		})
	}
}
