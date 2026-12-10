package generator

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// generateFromSpec parses a YAML document and generates from it with opts.
func generateFromSpec(t *testing.T, spec string, opts ...Option) *GenerateResult {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	require.Empty(t, parsed.Errors)
	result, err := GenerateWithOptions(append([]Option{WithParsed(*parsed), WithPackageName("api")}, opts...)...)
	require.NoError(t, err)
	return result
}

// goFiles is the generated Go source by file name. The README is left out
// because it carries a timestamp.
func goFiles(result *GenerateResult) map[string]string {
	files := make(map[string]string)
	for _, file := range result.Files {
		if strings.HasSuffix(file.Name, ".go") {
			files[file.Name] = string(file.Content)
		}
	}
	return files
}

const oas3ParamsHead = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /orgs/{org}/repos/{repo}:
`

const oas3ParamsTail = `
components:
  parameters:
    org: {name: org, in: path, required: true, schema: {type: string}}
    repo: {name: repo, in: path, required: true, schema: {type: integer}}
    perPage: {name: per_page, in: query, description: Page size, schema: {$ref: '#/components/schemas/PageSize'}}
    since: {name: since, in: query, schema: {type: string, format: date-time}}
    trace: {name: X-Trace, in: header, schema: {type: string}}
    session: {name: session, in: cookie, schema: {type: string}}
    orgAlias: {$ref: '#/components/parameters/org'}
  schemas:
    PageSize: {type: integer}
    Repo:
      type: object
      properties:
        name: {type: string}
`

const oas3Responses = `
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Repo'}
`

// The spellings of one operation pair: every one declares the same effective
// parameters, so every one must generate the same code.
var oas3Spellings = map[string]string{
	"inline": `
    get:
      operationId: getRepo
      tags: [repos]
      parameters:
        - {name: org, in: path, required: true, schema: {type: string}}
        - {name: repo, in: path, required: true, schema: {type: integer}}
        - {name: per_page, in: query, description: Page size, schema: {$ref: '#/components/schemas/PageSize'}}
        - {name: since, in: query, schema: {type: string, format: date-time}}
        - {name: X-Trace, in: header, schema: {type: string}}
        - {name: session, in: cookie, schema: {type: string}}` + oas3Responses + `
    delete:
      operationId: deleteRepo
      tags: [admin]
      parameters:
        - {name: org, in: path, required: true, schema: {type: string}}
        - {name: repo, in: path, required: true, schema: {type: integer}}
      responses: {"204": {description: gone}}
`,
	"ref": `
    get:
      operationId: getRepo
      tags: [repos]
      parameters:
        - $ref: '#/components/parameters/orgAlias'
        - $ref: '#/components/parameters/repo'
        - $ref: '#/components/parameters/perPage'
        - $ref: '#/components/parameters/since'
        - $ref: '#/components/parameters/trace'
        - $ref: '#/components/parameters/session'` + oas3Responses + `
    delete:
      operationId: deleteRepo
      tags: [admin]
      parameters:
        - $ref: '#/components/parameters/org'
        - $ref: '#/components/parameters/repo'
      responses: {"204": {description: gone}}
`,
	"path item": `
    parameters:
      - {name: org, in: path, required: true, schema: {type: string}}
      - {name: repo, in: path, required: true, schema: {type: integer}}
    get:
      operationId: getRepo
      tags: [repos]
      parameters:
        - {name: per_page, in: query, description: Page size, schema: {$ref: '#/components/schemas/PageSize'}}
        - {name: since, in: query, schema: {type: string, format: date-time}}
        - {name: X-Trace, in: header, schema: {type: string}}
        - {name: session, in: cookie, schema: {type: string}}` + oas3Responses + `
    delete:
      operationId: deleteRepo
      tags: [admin]
      responses: {"204": {description: gone}}
`,
	"path item ref": `
    parameters:
      - $ref: '#/components/parameters/org'
      - $ref: '#/components/parameters/repo'
    get:
      operationId: getRepo
      tags: [repos]
      parameters:
        - $ref: '#/components/parameters/perPage'
        - $ref: '#/components/parameters/since'
        - $ref: '#/components/parameters/trace'
        - $ref: '#/components/parameters/session'` + oas3Responses + `
    delete:
      operationId: deleteRepo
      tags: [admin]
      responses: {"204": {description: gone}}
`,
	// The path item declares org with another type, and each operation overrides it.
	"override": `
    parameters:
      - {name: org, in: path, required: true, schema: {type: boolean}}
    get:
      operationId: getRepo
      tags: [repos]
      parameters:
        - $ref: '#/components/parameters/org'
        - $ref: '#/components/parameters/repo'
        - $ref: '#/components/parameters/perPage'
        - $ref: '#/components/parameters/since'
        - $ref: '#/components/parameters/trace'
        - $ref: '#/components/parameters/session'` + oas3Responses + `
    delete:
      operationId: deleteRepo
      tags: [admin]
      parameters:
        - $ref: '#/components/parameters/org'
        - $ref: '#/components/parameters/repo'
      responses: {"204": {description: gone}}
`,
}

const oas2ParamsHead = `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /orgs/{org}:
`

const oas2ParamsTail = `
parameters:
  org: {name: org, in: path, required: true, type: string}
  limit: {name: limit, in: query, type: integer}
  trace: {name: X-Trace, in: header, type: string}
  repo: {name: body, in: body, required: true, schema: {$ref: '#/definitions/Repo'}}
definitions:
  Repo:
    type: object
    properties:
      name: {type: string}
`

var oas2Spellings = map[string]string{
	"inline": `
    post:
      operationId: createRepo
      tags: [repos]
      parameters:
        - {name: org, in: path, required: true, type: string}
        - {name: limit, in: query, type: integer}
        - {name: X-Trace, in: header, type: string}
        - {name: body, in: body, required: true, schema: {$ref: '#/definitions/Repo'}}
      responses: {"201": {description: made, schema: {$ref: '#/definitions/Repo'}}}
`,
	"ref": `
    post:
      operationId: createRepo
      tags: [repos]
      parameters:
        - $ref: '#/parameters/org'
        - $ref: '#/parameters/limit'
        - $ref: '#/parameters/trace'
        - $ref: '#/parameters/repo'
      responses: {"201": {description: made, schema: {$ref: '#/definitions/Repo'}}}
`,
	"path item": `
    parameters:
      - $ref: '#/parameters/org'
      - {name: limit, in: query, type: integer}
    post:
      operationId: createRepo
      tags: [repos]
      parameters:
        - $ref: '#/parameters/trace'
        - $ref: '#/parameters/repo'
      responses: {"201": {description: made, schema: {$ref: '#/definitions/Repo'}}}
`,
}

// A referenced or inherited parameter is generated exactly as the same parameter
// written inline on the operation, in the client, the server, the binder and the
// router, in one file or several.
func TestGenerateUsesEffectiveParameters(t *testing.T) {
	layouts := map[string][]Option{
		"single file": {WithClient(true), WithServer(true), WithServerAll()},
		"split files": {
			WithClient(true), WithServer(true), WithServerAll(),
			WithMaxLinesPerFile(1), WithMaxOperationsPerFile(1), WithMaxTypesPerFile(1),
		},
	}
	versions := map[string]struct {
		head, tail string
		spellings  map[string]string
		signature  string
		request    []string
	}{
		"3.0": {
			oas3ParamsHead, oas3ParamsTail, oas3Spellings,
			"GetRepo(ctx context.Context, org string, repo int64, params *GetRepoParams)",
			[]string{"Org ", "Repo ", "PerPage ", "Since ", "XTrace ", "Session "},
		},
		"2.0": {
			oas2ParamsHead, oas2ParamsTail, oas2Spellings,
			"CreateRepo(ctx context.Context, org string, params *CreateRepoParams, body Repo)",
			[]string{"Org ", "Limit ", "XTrace ", "Body "},
		},
	}

	for version, v := range versions {
		for layout, opts := range layouts {
			t.Run(version+"/"+layout, func(t *testing.T) {
				want := goFiles(generateFromSpec(t, v.head+v.spellings["inline"]+v.tail, opts...))

				var all strings.Builder
				for _, content := range want {
					all.WriteString(content)
				}
				require.Contains(t, all.String(), v.signature, "the inline spelling is the reference")
				for _, field := range v.request {
					require.Contains(t, all.String(), "\n\t"+field)
				}

				for spelling, paths := range v.spellings {
					t.Run(spelling, func(t *testing.T) {
						result := generateFromSpec(t, v.head+paths+v.tail, opts...)
						assert.Equal(t, want, goFiles(result))
						assert.Empty(t, result.Issues)
					})
				}
			})
		}
	}
}

// Every method the generator emits takes the path item's parameters.
func TestGenerateEveryMethodInheritsPathItemParameters(t *testing.T) {
	var spec strings.Builder
	spec.WriteString(`
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /pets/{id}:
    parameters:
      - {name: id, in: path, required: true, schema: {type: string}}`)
	for _, method := range httpMethods {
		spec.WriteString(`
    ` + method + `: {operationId: ` + method + `Pet, responses: {"204": {description: ok}}}`)
	}
	result := generateFromSpec(t, spec.String(), WithClient(true))

	client := goFiles(result)["client.go"]
	for _, method := range httpMethods {
		assert.Contains(t, client, toFieldName(method)+"Pet(ctx context.Context, id string)")
	}
}

// An OAS 2.0 operation has one body, so its own replaces the path item's even
// under another name.
func TestGenerateOperationBodyReplacesPathItemBody(t *testing.T) {
	spec := `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /pets:
    parameters:
      - {name: payload, in: body, schema: {$ref: '#/definitions/Pet'}}
    put:
      operationId: putIt
      parameters:
        - {name: data, in: body, schema: {$ref: '#/definitions/Cat'}}
      responses: {"204": {description: ok}}
definitions:
  Pet: {type: object, properties: {n: {type: string}}}
  Cat: {type: object, properties: {m: {type: string}}}
`
	files := goFiles(generateFromSpec(t, spec, WithClient(true), WithServer(true)))
	assert.Contains(t, files["client.go"], "PutIt(ctx context.Context, body Cat)")
	assert.Regexp(t, `(?m)^\tBody +Cat$`, files["server.go"])
}

// The view is built for the operations the builders emit, which they choose by
// the document's own version. A result assembled in Go may carry none of its own.
func TestGenerateViewFollowsTheDocumentVersion(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets/{id}:
    parameters:
      - {name: id, in: path, required: true, schema: {type: string}}
    trace:
      operationId: tracePet
      responses: {"204": {description: ok}}
`)))
	require.NoError(t, err)
	parsed.OASVersion = parser.Unknown

	result, err := GenerateWithOptions(WithParsed(*parsed), WithPackageName("api"), WithClient(true))
	require.NoError(t, err)
	assert.Contains(t, goFiles(result)["client.go"], "TracePet(ctx context.Context, id string)")
}

// The generator reads a view of the document; the caller's own is not changed.
func TestGenerateLeavesTheParsedDocumentAlone(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(oas3ParamsHead + oas3Spellings["path item ref"] + oas3ParamsTail)))
	require.NoError(t, err)
	before, ok := parsed.OAS3Document()
	require.True(t, ok)
	want := before.DeepCopy()

	_, err = GenerateWithOptions(WithParsed(*parsed), WithPackageName("api"), WithClient(true), WithServer(true), WithServerAll())
	require.NoError(t, err)

	after, ok := parsed.OAS3Document()
	require.True(t, ok)
	assert.Same(t, before, after)
	assert.Equal(t, want, after)
}

// A reference the generator cannot follow leaves a parameter out of the code, so
// it is reported against each operation that takes it.
func TestGenerateReportsUnresolvedParameterRefs(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets:
    parameters:
      - $ref: './shared.yaml#/components/parameters/tenant'
    get:
      operationId: listPets
      parameters:
        - $ref: '#/components/parameters/missing'
        - {name: limit, in: query, schema: {type: integer}}
      responses: {"200": {description: ok}}
    delete:
      operationId: deletePets
      responses: {"204": {description: ok}}
  /owners:
    get:
      operationId: listOwners
      parameters:
        - $ref: '#/components/parameters/gone'
      responses: {"200": {description: ok}}
`
	for name, opt := range map[string]Option{"client": WithClient(true), "server": WithServer(true)} {
		t.Run(name, func(t *testing.T) {
			result := generateFromSpec(t, spec, WithClient(false), WithServer(false), opt)

			var got []string
			for _, issue := range result.Issues {
				assert.Equal(t, SeverityWarning, issue.Severity)
				got = append(got, issue.Path+": "+issue.Message)
			}
			// By path, then method name.
			assert.Equal(t, []string{
				`paths./owners.get: $ref "#/components/parameters/gone" cannot be resolved: the parameter is left out of the generated code`,
				`paths./pets.get: $ref "./shared.yaml#/components/parameters/tenant" points outside the document, which is not followed: the parameter is left out of the generated code`,
				`paths./pets.get: $ref "#/components/parameters/missing" cannot be resolved: the parameter is left out of the generated code`,
				`paths./pets.delete: $ref "./shared.yaml#/components/parameters/tenant" points outside the document, which is not followed: the parameter is left out of the generated code`,
			}, got)
			assert.Equal(t, 4, result.WarningCount)
		})
	}

	t.Run("an issue carries its line", func(t *testing.T) {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)), parser.WithSourceMap(true))
		require.NoError(t, err)
		result, err := GenerateWithOptions(WithParsed(*parsed), WithPackageName("api"), WithClient(true), WithSourceMap(parsed.SourceMap))
		require.NoError(t, err)
		require.NotEmpty(t, result.Issues)
		for _, issue := range result.Issues {
			assert.Positive(t, issue.Line, issue.Path)
		}
	})

	t.Run("types alone use no parameters", func(t *testing.T) {
		result := generateFromSpec(t, spec, WithTypes(true), WithClient(false), WithServer(false))
		assert.Empty(t, result.Issues)
	})

	t.Run("strict mode refuses", func(t *testing.T) {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
		require.NoError(t, err)
		_, err = GenerateWithOptions(WithParsed(*parsed), WithPackageName("api"), WithClient(true), WithStrictMode(true))
		require.ErrorContains(t, err, "strict mode")
	})
}

// The types, client and server generated from referenced and inherited
// parameters build.
func TestGeneratedEffectiveParametersCompile(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping compile check in short mode")
	}
	specs := map[string]string{
		"3.0": oas3ParamsHead + oas3Spellings["path item ref"] + oas3ParamsTail,
		"2.0": oas2ParamsHead + oas2Spellings["path item"] + oas2ParamsTail,
	}
	for version, spec := range specs {
		t.Run(version, func(t *testing.T) {
			result := generateFromSpec(t, spec, WithTypes(true), WithClient(true), WithServer(true))
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(testModuleGoMod), 0o600))
			for name, content := range goFiles(result) {
				require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
			}
			cmd := exec.Command("go", "build", "./...")
			cmd.Dir = dir
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, string(out))
		})
	}
}
