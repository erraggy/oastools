package generator

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// readme returns the generated README.md.
func readme(t *testing.T, result *GenerateResult) string {
	t.Helper()
	for _, file := range result.Files {
		if file.Name == "README.md" {
			return string(file.Content)
		}
	}
	require.Fail(t, "no README.md")
	return ""
}

// The README names the way the files were split, which is not always the first
// one the options allow.
func TestReadmeNamesHowTheFilesWereSplit(t *testing.T) {
	const (
		byTag    = "Files were split by tag."
		byPath   = "Files were split by path prefix."
		byChunks = "Files were split into chunks of operations ordered by operationId."
	)
	tests := []struct {
		name, spec string
		options    []Option
		want       string
	}{
		{"tags", `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get: {operationId: getA, tags: [one], responses: {"204": {description: ok}}}
  /b:
    get: {operationId: getB, tags: [two], responses: {"204": {description: ok}}}
`, nil, byTag},
		{"one tag and two path prefixes", `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get: {operationId: getA, tags: [one], responses: {"204": {description: ok}}}
  /b:
    get: {operationId: getB, tags: [one], responses: {"204": {description: ok}}}
`, nil, byPath},
		{"two tags that are not split by", `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get: {operationId: getA, tags: [one], responses: {"204": {description: ok}}}
  /b:
    get: {operationId: getB, tags: [two], responses: {"204": {description: ok}}}
`, []Option{WithSplitByTag(false)}, byPath},
		{"no tags and one path prefix", `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /v1/a:
    get: {operationId: getA, responses: {"204": {description: ok}}}
  /v1/b:
    get: {operationId: getB, responses: {"204": {description: ok}}}
`, nil, byChunks},
		{"no tags and one path prefix in 2.0", `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /v1/a:
    get: {operationId: getA, responses: {"204": {description: ok}}}
  /v1/b:
    get: {operationId: getB, responses: {"204": {description: ok}}}
`, nil, byChunks},
		{"neither tags nor path prefixes split by", `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get: {operationId: getA, tags: [one], responses: {"204": {description: ok}}}
  /b:
    get: {operationId: getB, tags: [two], responses: {"204": {description: ok}}}
`, []Option{WithSplitByTag(false), WithSplitByPathPrefix(false)}, byChunks},
		{"over a limit with no operations", `
openapi: 3.0.3
info: {title: T, version: "1"}
paths: {}
components:
  schemas:
    A: {type: object, properties: {v: {type: string}}}
    B: {type: object, properties: {v: {type: string}}}
`, []Option{WithMaxTypesPerFile(1)}, ""},
		{"under the limits", `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get: {operationId: getA, tags: [one], responses: {"204": {description: ok}}}
`, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			options := append([]Option{WithClient(true), WithReadme(true), WithMaxOperationsPerFile(1)}, tt.options...)
			var got string
			for line := range strings.Lines(readme(t, generateFromSpec(t, tt.spec, options...))) {
				if strings.HasPrefix(line, "Files were split") {
					got += strings.TrimSpace(line)
				}
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// What the README and the generated comments say ValidateOperation takes is a
// key of OperationSecurity: the name of the operation's Go method.
func TestValidateOperationIsDocumentedByMethodName(t *testing.T) {
	const spec = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /users:
    get: {operationId: listUsers, security: [{key: []}], responses: {"204": {description: ok}}}
  /pets:
    get: {operationId: listPets, security: [{key: []}], responses: {"204": {description: ok}}}
components:
  securitySchemes:
    key: {type: apiKey, in: header, name: X-Key}
`
	for name, limit := range map[string]int{"single file": 0, "split": 1} {
		t.Run(name, func(t *testing.T) {
			result := generateFromSpec(t, spec, WithClient(true), WithReadme(true), WithSecurityEnforce(true),
				WithMaxOperationsPerFile(limit))
			var security string
			for _, file := range goFileNames(result, "security_enforce") {
				security += goFiles(result)[file]
			}
			assert.Contains(t, security, "// OperationSecurity maps the name of each operation's Go method to its security\n// requirements.\n")
			assert.Contains(t, security, "ValidateOperation(methodName string) error")
			assert.NotContains(t, strings.ToLower(security), "operation id")
			assert.Contains(t, security, `"ListUsers"`)

			text := readme(t, result)
			assert.Contains(t, text, `validator.ValidateOperation("ListUsers")`)
			assert.Contains(t, text, "`ValidateOperation` takes the name of an operation's Go method, a key of `OperationSecurity`. It returns nil for a name that is not one.")
		})
	}
}
