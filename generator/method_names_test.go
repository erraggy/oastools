package generator

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var clientMethodPath = regexp.MustCompile(`func \(c \*Client\) (\w+)\([^\n]*\n\tpath := "([^"]*)"`)

// clientPaths maps each client method to the path it requests.
func clientPaths(result *GenerateResult) map[string]string {
	paths := make(map[string]string)
	for _, content := range goFiles(result) {
		for _, match := range clientMethodPath.FindAllStringSubmatch(content, -1) {
			paths[match[1]] = match[2]
		}
	}
	return paths
}

// methodNameSpecs hold operations that would have one method name, and what
// each comes to.
var methodNameSpecs = []struct {
	name, spec string
	paths      map[string]string
	issues     []string
}{
	{"behind a $ref, a name another operation has", `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a: {$ref: '#/components/pathItems/Item'}
  /b: {$ref: '#/components/pathItems/Item'}
  /other:
    get: {operationId: getB, responses: {"204": {description: ok}}}
components:
  pathItems:
    Item:
      get: {operationId: getItem, responses: {"204": {description: ok}}}
`,
		map[string]string{"GetItem": "/a", "GetB2": "/b", "GetB": "/other"},
		[]string{"info paths./b.get: paths./a.get has the method name GetItem: this one is named GetB2"}},
	{"behind a $ref, the operationId of a later path", `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a: {$ref: '#/components/pathItems/Item'}
  /z:
    get: {operationId: getItem, responses: {"204": {description: ok}}}
components:
  pathItems:
    Item:
      get: {operationId: get_item, responses: {"204": {description: ok}}}
`,
		map[string]string{"GetItem": "/z", "GetA": "/a"},
		[]string{"info paths./a.get: paths./z.get has the method name GetItem: this one is named GetA"}},
	{"behind a $ref, the name made from a later path", `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a: {$ref: '#/components/pathItems/Item'}
  /z:
    get: {responses: {"204": {description: ok}}}
components:
  pathItems:
    Item:
      get: {operationId: getZ, responses: {"204": {description: ok}}}
`,
		map[string]string{"GetZ": "/z", "GetA": "/a"},
		[]string{"info paths./a.get: paths./z.get has the method name GetZ: this one is named GetA"}},
	{"behind a $ref with no operationId", `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a-b: {$ref: '#/components/pathItems/Item'}
  /a_b:
    get: {responses: {"204": {description: ok}}}
components:
  pathItems:
    Item:
      get: {responses: {"204": {description: ok}}}
`,
		map[string]string{"GetAB": "/a_b", "GetAB2": "/a-b"},
		[]string{"info paths./a-b.get: paths./a_b.get has the method name GetAB: this one is named GetAB2"}},
	{"behind a $ref, a number a later path has", `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a: {$ref: '#/components/pathItems/Item'}
  /b-c:
    get: {responses: {"204": {description: ok}}}
  /b_c:
    get: {responses: {"204": {description: ok}}}
components:
  pathItems:
    Item:
      parameters: [{name: q, in: query, schema: {type: string}}]
      get: {operationId: getBC2, responses: {"204": {description: ok}}}
`,
		map[string]string{"GetBC": "/b-c", "GetBC2": "/b_c", "GetA": "/a"},
		[]string{
			"info paths./b_c.get: paths./b-c.get has the method name GetBC: this one is named GetBC2",
			"info paths./a.get: paths./b_c.get has the method name GetBC2: this one is named GetA",
		}},
	{"behind two $refs", `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a: {$ref: '#/components/pathItems/One'}
  /b: {$ref: '#/components/pathItems/Two'}
components:
  pathItems:
    One:
      get: {operationId: get_item, responses: {"204": {description: ok}}}
    Two:
      get: {operationId: getItem, responses: {"204": {description: ok}}}
`,
		map[string]string{"GetItem": "/a", "GetB": "/b"},
		[]string{"info paths./b.get: paths./a.get has the method name GetItem: this one is named GetB"}},
	{"beside a $ref", `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    $ref: '#/components/pathItems/Item'
    put: {operationId: do_it, responses: {"204": {description: ok}}}
components:
  pathItems:
    Item:
      get: {operationId: doIt, responses: {"204": {description: ok}}}
`,
		map[string]string{"DoIt": "/a", "GetA": "/a"},
		[]string{"info paths./a.get: paths./a.put has the method name DoIt: this one is named GetA"}},
	{"behind a $ref in 2.0", `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a:
    get: {operationId: getItem, responses: {"204": {description: ok}}}
  /b: {$ref: '#/paths/~1a'}
  /other:
    get: {operationId: get_b, responses: {"204": {description: ok}}}
`,
		map[string]string{"GetItem": "/a", "GetB2": "/b", "GetB": "/other"},
		[]string{"info paths./b.get: paths./a.get has the method name GetItem: this one is named GetB2"}},
	{"no operationId", `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a-b:
    get: {responses: {"204": {description: ok}}}
  /a_b:
    get: {responses: {"204": {description: ok}}}
  /a_b_2:
    get: {operationId: getAB2, responses: {"204": {description: ok}}}
  /z:
    get: {operationId: getAB, responses: {"204": {description: ok}}}
`,
		map[string]string{"GetAB": "/z", "GetAB2": "/a_b_2", "GetAB3": "/a-b", "GetAB4": "/a_b"},
		[]string{
			"info paths./a-b.get: paths./z.get has the method name GetAB: this one is named GetAB3",
			"info paths./a_b.get: paths./z.get has the method name GetAB: this one is named GetAB4",
		}},
	{"no operationId in 2.0", `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a-b:
    get: {responses: {"204": {description: ok}}}
  /a_b:
    get: {responses: {"204": {description: ok}}}
`,
		map[string]string{"GetAB": "/a-b", "GetAB2": "/a_b"},
		[]string{"info paths./a_b.get: paths./a-b.get has the method name GetAB: this one is named GetAB2"}},
	{"two operationIds", `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get: {operationId: get_pet, responses: {"204": {description: ok}}}
  /b:
    get: {operationId: getPet, responses: {"204": {description: ok}}}
  /c:
    get: {operationId: getC, responses: {"204": {description: ok}}}
`,
		map[string]string{"GetPet": "/a", "GetC": "/c"},
		[]string{"warning paths./b.get: duplicate method name GetPet - skipping"}},
	{"two operationIds in 2.0", `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a:
    get: {operationId: get_pet, responses: {"204": {description: ok}}}
  /b:
    get: {operationId: getPet, responses: {"204": {description: ok}}}
  /c:
    get: {operationId: getC, responses: {"204": {description: ok}}}
`,
		map[string]string{"GetPet": "/a", "GetC": "/c"},
		[]string{"warning paths./b.get: duplicate method name GetPet - skipping"}},
	{"a custom method first", `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /a:
    additionalOperations:
      PURGE: {operationId: getPet, responses: {"204": {description: ok}}}
  /b:
    get: {operationId: get_pet, responses: {"204": {description: ok}}}
  /c:
    get: {operationId: getC, responses: {"204": {description: ok}}}
`,
		map[string]string{"GetPet": "/b", "GetC": "/c"},
		[]string{"warning paths./a.additionalOperations.PURGE: custom method PURGE is not supported: no code is generated for the operation"}},
}

// Operations that would have one method name come to the same methods, requests
// and issues whatever is generated, in one file or in several.
func TestOneMethodForEachName(t *testing.T) {
	for _, tt := range methodNameSpecs {
		for split, limit := range map[string]int{"single file": 0, "split": 1} {
			for _, sides := range [][2]bool{{true, false}, {false, true}, {true, true}} {
				name := tt.name + ", " + split
				if sides[0] {
					name += ", client"
				}
				if sides[1] {
					name += ", server"
				}
				t.Run(name, func(t *testing.T) {
					result := generateFromSpec(t, tt.spec, WithClient(sides[0]), WithServer(sides[1]),
						WithSecurityEnforce(true), WithMaxOperationsPerFile(limit))
					assert.ElementsMatch(t, tt.issues, issueLines(result))
					assert.Equal(t, len(tt.paths), result.GeneratedOperations)
					got := readGenerated(t, result)
					if sides[0] {
						assert.Equal(t, tt.paths, clientPaths(result))
						assert.Len(t, got.clientMethods, len(tt.paths))
					}
					if sides[1] {
						assert.Len(t, got.serverMethods, len(tt.paths))
						requests := 0
						for _, name := range got.types {
							if strings.HasSuffix(name, "Request") {
								requests++
							}
						}
						assert.Equal(t, len(tt.paths), requests)
						for method := range tt.paths {
							assert.Contains(t, got.serverMethods, method)
							assert.Contains(t, got.types, method+"Request")
						}
					}
				})
			}
		}
	}
}

func TestOneMethodForEachNameCompiles(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping compile check in short mode")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(testModuleGoMod), 0o600))
	for _, tt := range methodNameSpecs {
		for split, limit := range map[string]int{"single": 0, "split": 1} {
			result := generateFromSpec(t, tt.spec, WithClient(true), WithServer(true), WithMaxOperationsPerFile(limit))
			name := strings.NewReplacer(" ", "", ",", "", "$", "", ".", "").Replace(tt.name)
			require.NoError(t, result.WriteFiles(filepath.Join(dir, name+split)))
		}
	}
	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}

// The security requirements are keyed by the name each method has.
func TestExtractOperationSecurityUsesTheMethodNames(t *testing.T) {
	first := []parser.SecurityRequirement{{"first": {}}}
	second := []parser.SecurityRequirement{{"second": {}}}
	written := []parser.SecurityRequirement{{"written": {}}}
	doc := &parser.OAS3Document{OASVersion: parser.OASVersion303, Paths: parser.Paths{
		"/a-b": &parser.PathItem{Get: &parser.Operation{Security: first}},
		"/a_b": &parser.PathItem{Get: &parser.Operation{Security: second}},
		"/z":   &parser.PathItem{Get: &parser.Operation{OperationID: "getAB", Security: written}},
	}}
	assert.Equal(t, OperationSecurityRequirements{"GetAB": written, "GetAB2": first, "GetAB3": second}, ExtractOperationSecurityOAS3(doc))
}

func TestMethodNamesAreTheSameOnEveryRun(t *testing.T) {
	for _, tt := range methodNameSpecs {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
		require.NoError(t, err)
		outcomes := make(map[string]int)
		for range 50 {
			b := baseCodeGenerator{g: New(), result: &GenerateResult{}}
			view, behind := withPathItemRefs(*parsed, b.addIssue)
			if doc, ok := view.OAS2Document(); ok {
				b.operations = documentOperations(doc.Paths, parser.OASVersion20, behind.operations)
			} else if doc, ok := view.OAS3Document(); ok {
				b.operations = documentOperations(doc.Paths, doc.OASVersion, behind.operations)
			}
			require.NotEmpty(t, b.operations)
			b.reportOperations()
			lines := issueLines(b.result)
			for i := range b.operations {
				lines = append(lines, b.operations[i].location()+" "+b.operations[i].methodName)
			}
			outcomes[strings.Join(lines, "\n")]++
		}
		assert.Len(t, outcomes, 1, tt.name)
	}
}
