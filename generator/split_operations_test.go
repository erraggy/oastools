package generator

import (
	"fmt"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// splitOperationSpecs hold operations whose tags, first path segments and
// letter ranges all make names that meet in one file name.
var splitOperationSpecs = map[string]string{
	"2.0": `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /user-admin/a:
    get: {operationId: getApples, tags: [Pets], responses: {"200": {description: ok, schema: {$ref: '#/definitions/A'}}}}
    delete: {operationId: getBananas, tags: [pets], responses: {"200": {description: ok, schema: {$ref: '#/definitions/B'}}}}
  /user_admin/b:
    get: {operationId: getCherries, tags: [router], responses: {"200": {description: ok, schema: {$ref: '#/definitions/C'}}}}
    post: {operationId: getDates, tags: [test], responses: {"200": {description: ok, schema: {$ref: '#/definitions/D'}}}}
  /linux/c:
    get: {tags: [windows], responses: {"200": {description: ok, schema: {$ref: '#/definitions/E'}}}}
    patch: {operationId: getFigs, responses: {"200": {description: ok, schema: {$ref: '#/definitions/F'}}}}
definitions:
  A: {type: object, properties: {v: {type: string}}}
  B: {type: object, properties: {v: {type: string}}}
  C: {type: object, properties: {v: {type: string}}}
  D: {type: object, properties: {v: {type: string}}}
  E: {type: object, properties: {v: {type: string}}}
  F: {type: object, properties: {v: {type: string}}}
`,
	"3.0": `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /user-admin/a:
    get: {operationId: getApples, tags: [Pets], responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/A'}}}}}}
    delete: {operationId: getBananas, tags: [pets], responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/B'}}}}}}
  /user_admin/b:
    get: {operationId: getCherries, tags: [router], responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/C'}}}}}}
    post: {operationId: getDates, tags: [test], responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/D'}}}}}}
  /linux/c:
    trace: {tags: [windows], responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/E'}}}}}}
    patch: {operationId: getFigs, responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/F'}}}}}}
components:
  schemas:
    A: {type: object, properties: {v: {type: string}}}
    B: {type: object, properties: {v: {type: string}}}
    C: {type: object, properties: {v: {type: string}}}
    D: {type: object, properties: {v: {type: string}}}
    E: {type: object, properties: {v: {type: string}}}
    F: {type: object, properties: {v: {type: string}}}
`,
	"3.2": `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /user-admin/a:
    get: {operationId: getApples, tags: [Pets], responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/A'}}}}}}
    query: {operationId: getBananas, tags: [pets], responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/B'}}}}}}
  /user_admin/b:
    get: {operationId: getCherries, tags: [router], responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/C'}}}}}}
    query: {operationId: getDates, tags: [test], responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/D'}}}}}}
  /linux/c:
    query: {tags: [windows], responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/E'}}}}}}
    patch: {operationId: getFigs, responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/F'}}}}}}
components:
  schemas:
    A: {type: object, properties: {v: {type: string}}}
    B: {type: object, properties: {v: {type: string}}}
    C: {type: object, properties: {v: {type: string}}}
    D: {type: object, properties: {v: {type: string}}}
    E: {type: object, properties: {v: {type: string}}}
    F: {type: object, properties: {v: {type: string}}}
`,
}

// generatedNames is what the generated files declare once they are written.
type generatedNames struct {
	clientMethods, serverMethods, types []string
}

// readGenerated reads the declarations of the files a directory would hold
// after writing them. A file that takes the name of another, compared ignoring
// case, replaces it.
func readGenerated(t *testing.T, result *GenerateResult) generatedNames {
	t.Helper()
	written := make(map[string]string)
	for _, file := range result.Files {
		if strings.HasSuffix(file.Name, ".go") {
			written[strings.ToLower(file.Name)] = string(file.Content)
		}
	}
	var names generatedNames
	for name, content := range written {
		file, err := goparser.ParseFile(token.NewFileSet(), name, content, 0)
		require.NoError(t, err, name)
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil {
					continue
				}
				if star, ok := d.Recv.List[0].Type.(*ast.StarExpr); ok && d.Name.IsExported() {
					switch star.X.(*ast.Ident).Name {
					case "Client":
						names.clientMethods = append(names.clientMethods, d.Name.Name)
					case "UnimplementedServer":
						names.serverMethods = append(names.serverMethods, d.Name.Name)
					}
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if ts, ok := spec.(*ast.TypeSpec); ok {
						names.types = append(names.types, ts.Name.Name)
					}
				}
			}
		}
	}
	slices.Sort(names.clientMethods)
	slices.Sort(names.serverMethods)
	slices.Sort(names.types)
	return names
}

// goFileNames is the sorted names of the generated Go files with a prefix.
func goFileNames(result *GenerateResult, prefix string) []string {
	var names []string
	for name := range goFiles(result) {
		if strings.HasPrefix(name, prefix) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// Every operation reaches the client and the server whatever the split
// settings are, and the count says so.
func TestEverySplitGeneratesEveryOperation(t *testing.T) {
	unnamed := map[string]string{"2.0": "GetLinuxC", "3.0": "TraceLinuxC", "3.2": "QueryLinuxC"}
	for version, spec := range splitOperationSpecs {
		methods := []string{"GetApples", "GetBananas", "GetCherries", "GetDates", "GetFigs", unnamed[version]}
		slices.Sort(methods)
		schemas := []string{"A", "B", "C", "D", "E", "F"}

		// The limits on operations, lines and types: none, and each of them as
		// the one that splits.
		for _, limits := range [][3]int{{0, 0, 0}, {1, 0, 0}, {2, 0, 0}, {0, 1, 0}, {0, 0, 1}} {
			for _, split := range [][2]bool{{true, true}, {true, false}, {false, true}, {false, false}} {
				name := fmt.Sprintf("%s ops=%d lines=%d types=%d tag=%t path=%t", version, limits[0], limits[1], limits[2], split[0], split[1])
				t.Run(name, func(t *testing.T) {
					result := generateFromSpec(t, spec, WithClient(true), WithServer(true),
						WithMaxOperationsPerFile(limits[0]), WithMaxLinesPerFile(limits[1]), WithMaxTypesPerFile(limits[2]),
						WithSplitByTag(split[0]), WithSplitByPathPrefix(split[1]))

					got := readGenerated(t, result)
					assert.Equal(t, methods, got.clientMethods)
					assert.Equal(t, methods, got.serverMethods)
					for _, method := range methods {
						assert.Contains(t, got.types, method+"Request")
					}
					assert.Subset(t, got.types, schemas)
					assert.Equal(t, slices.Compact(slices.Clone(got.types)), got.types, "a type is declared twice")
					assert.Equal(t, len(methods), result.GeneratedOperations)
					for file := range goFiles(result) {
						assert.NotRegexp(t, `_(test|windows|linux)\.go$`, file)
					}
				})
			}
		}
	}
}

// The files of a split client and server build, and hold a method and a request
// type for each operation.
func TestSplitOperationsCompile(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping compile check in short mode")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(testModuleGoMod), 0o600))
	splits := map[string][]Option{
		"tag":     {WithMaxOperationsPerFile(2)},
		"path":    {WithMaxOperationsPerFile(2), WithSplitByTag(false)},
		"letters": {WithMaxOperationsPerFile(2), WithSplitByTag(false), WithSplitByPathPrefix(false)},
	}
	for version, spec := range splitOperationSpecs {
		for split, opts := range splits {
			result := generateFromSpec(t, spec, append(opts, WithClient(true), WithServer(true))...)
			pkg := filepath.Join(dir, "v"+strings.ReplaceAll(version, ".", "")+split)
			require.NoError(t, result.WriteFiles(pkg))

			uses := "package api\n\n"
			for _, method := range []string{"GetApples", "GetBananas", "GetCherries", "GetDates", "GetFigs"} {
				uses += fmt.Sprintf("var _ = (*Client).%s\nvar _ %sRequest\n", method, method)
			}
			require.NoError(t, os.WriteFile(filepath.Join(pkg, "uses.go"), []byte(uses), 0o600))
		}
	}
	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}

// Each way two groups can come to one file name gives each a file of its own.
func TestSplitFileNames(t *testing.T) {
	const twoTags = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get: {operationId: opA, tags: ["%s"], responses: {"204": {description: ok}}}
  /b:
    get: {operationId: opB, tags: ["%s"], responses: {"204": {description: ok}}}
  /c:
    get: {operationId: opC, tags: [plain], responses: {"204": {description: ok}}}
`
	const twoSegments = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /user-x/a:
    get: {operationId: opA, responses: {"204": {description: ok}}}
  /user_x/b:
    get: {operationId: opB, responses: {"204": {description: ok}}}
  /plain/c:
    get: {operationId: opC, responses: {"204": {description: ok}}}
`
	const letters = `
openapi: 3.0.3
info: {title: items, version: "1"}
paths:
  /v1/apples:
    get: {operationId: getApples, responses: {"204": {description: ok}}}
  /v1/bananas:
    get: {operationId: getBananas, responses: {"204": {description: ok}}}
  /v1/cherries:
    get: {operationId: getCherries, responses: {"204": {description: ok}}}
  /v1/dates:
    get: {operationId: getDates, responses: {"204": {description: ok}}}
  /v1/figs:
    get: {operationId: getFigs, responses: {"204": {description: ok}}}
`
	const namedAfterItsPath = `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /v1/a: {$ref: '#/components/pathItems/Item'}
  /v1/b: {$ref: '#/components/pathItems/Item'}
  /v1/c:
    get: {operationId: all, responses: {"204": {description: ok}}}
components:
  pathItems:
    Item:
      get: {operationId: getItem, responses: {"204": {description: ok}}}
`
	tests := []struct {
		name string
		spec string
		want []string
	}{
		{"letter ranges", letters,
			[]string{"client_g.go", "client_g_2.go", "client_getfigs.go"}},
		{"a letter range of an operation named after its path", namedAfterItsPath,
			[]string{"client_g_a.go", "client_getitem.go"}},
		{"no two groups meet", fmt.Sprintf(twoTags, "user admin", "pets"),
			[]string{"client_pets.go", "client_plain.go", "client_user_admin.go"}},
		{"tags differing in punctuation", fmt.Sprintf(twoTags, "user admin", "user-admin"),
			[]string{"client_plain.go", "client_user_admin.go", "client_user_admin_2.go"}},
		{"tags differing in case", fmt.Sprintf(twoTags, "Pets", "pets"),
			[]string{"client_pets.go", "client_pets_2.go", "client_plain.go"}},
		{"tags with no letter a file name keeps", fmt.Sprintf(twoTags, "宠物", "用户"),
			[]string{"client_misc.go", "client_misc_2.go", "client_plain.go"}},
		{"path segments", twoSegments,
			[]string{"client_plain.go", "client_user_x.go", "client_user_x_2.go"}},
		{"a group keeps a name that looks numbered", strings.Replace(fmt.Sprintf(twoTags, "Pets", "pets"), "plain", "pets 2", 1),
			[]string{"client_pets.go", "client_pets_2.go", "client_pets_3.go"}},
		{"names go build leaves out", fmt.Sprintf(twoTags, "load test", "windows"),
			[]string{"client_load_test_2.go", "client_plain.go", "client_windows_2.go"}},
		{"architecture names go build leaves out", fmt.Sprintf(twoTags, "arm64", "AMD64"),
			[]string{"client_amd64_2.go", "client_arm64_2.go", "client_plain.go"}},
		{"a server file that is not generated", fmt.Sprintf(twoTags, "router", "stubs"),
			[]string{"client_plain.go", "client_router.go", "client_stubs.go"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := generateFromSpec(t, tt.spec, WithClient(true), WithMaxOperationsPerFile(2))
			assert.Equal(t, tt.want, goFileNames(result, "client_"))
			assert.Len(t, readGenerated(t, result).clientMethods, result.GeneratedOperations)
		})
	}

	t.Run("chunks with one letter range are told apart in the text", func(t *testing.T) {
		files := goFiles(generateFromSpec(t, letters, WithClient(true), WithMaxOperationsPerFile(2)))
		assert.Contains(t, files["client_g.go"], "// This file contains g operations.")
		assert.Contains(t, files["client_g_2.go"], "// This file contains g_2 operations.")
	})

	t.Run("a chunk is named after whole letters", func(t *testing.T) {
		result := generateFromSpec(t, `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /v1/a:
    get: {operationId: _alpha, responses: {"204": {description: ok}}}
  /v1/b:
    get: {operationId: _beta, responses: {"204": {description: ok}}}
  /v1/c:
    get: {operationId: Élan, responses: {"204": {description: ok}}}
  /v1/d:
    get: {operationId: Öffnen, responses: {"204": {description: ok}}}
`, WithClient(true), WithReadme(true), WithMaxOperationsPerFile(2))
		assert.Equal(t, []string{"client_misc.go", "client_misc_2.go"}, goFileNames(result, "client_"))
		files := goFiles(result)
		assert.Contains(t, files["client_misc.go"], "// This file contains _ operations.")
		assert.Contains(t, files["client_misc_2.go"], "// This file contains é_ö operations.")
		for _, file := range result.Files {
			assert.NotContains(t, string(file.Content), "\uFFFD", file.Name)
		}
	})

	t.Run("chunks are in the order of their names", func(t *testing.T) {
		result := generateFromSpec(t, `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /v1/a:
    get: {operationId: Zebra, responses: {"204": {description: ok}}}
  /v1/b:
    get: {operationId: Zoo, responses: {"204": {description: ok}}}
  /v1/c:
    get: {operationId: apple, responses: {"204": {description: ok}}}
  /v1/d:
    get: {operationId: axe, responses: {"204": {description: ok}}}
`, WithClient(true), WithMaxOperationsPerFile(2))
		var names []string
		for _, file := range result.Files {
			if strings.HasPrefix(file.Name, "client") {
				names = append(names, file.Name)
			}
		}
		assert.Equal(t, []string{"client.go", "client_a.go", "client_z.go"}, names)
	})

	t.Run("server options without a server reserve no name", func(t *testing.T) {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(fmt.Sprintf(twoTags, "router", "stubs"))))
		require.NoError(t, err)
		g := New()
		g.GenerateClient, g.MaxOperationsPerFile, g.ServerRouter, g.ServerStubs = true, 2, "stdlib", true
		result, err := g.GenerateParsed(*parsed)
		require.NoError(t, err)
		assert.Equal(t, []string{"client_plain.go", "client_router.go", "client_stubs.go"}, goFileNames(result, "client_"))
	})

	for tag, opt := range map[string]Option{
		"router":     WithServerRouter("stdlib"),
		"middleware": WithServerMiddleware(true),
		"binder":     WithServerBinder(true),
		"responses":  WithServerResponses(true),
		"stubs":      WithServerStubs(true),
	} {
		t.Run("server file "+tag, func(t *testing.T) {
			spec := fmt.Sprintf(twoTags, tag, "pets")
			result := generateFromSpec(t, spec, WithServer(true), WithMaxOperationsPerFile(2), opt)
			assert.Equal(t, []string{"server_" + tag + ".go", "server_" + tag + "_2.go"}, goFileNames(result, "server_"+tag))
			assert.Equal(t, 3, result.GeneratedOperations)

			result = generateFromSpec(t, spec, WithServer(true), WithMaxOperationsPerFile(2))
			assert.Equal(t, []string{"server_" + tag + ".go"}, goFileNames(result, "server_"+tag))

			spec = strings.Replace(spec, "openapi: 3.0.3", `swagger: "2.0"`, 1)
			result = generateFromSpec(t, spec, WithServer(true), WithMaxOperationsPerFile(2), opt)
			assert.Equal(t, []string{"server_" + tag + ".go", "server_" + tag + "_2.go"}, goFileNames(result, "server_"+tag))
		})
	}
}

const sameMethodNameSpec = `
openapi: 3.2.0
info: {title: T, version: "1"}
security: [{key: []}]
paths:
  /a:
    get: {operationId: get_pet, tags: [Z], responses: {"204": {description: ok}}}
  /b:
    get: {operationId: getPet, tags: [y], security: [], responses: {"204": {description: ok}}}
  /c:
    get: {operationId: opC, tags: [z], responses: {"204": {description: ok}}}
    additionalOperations:
      PURGE: {operationId: GetPet, responses: {"204": {description: ok}}}
      COPY: {responses: {"204": {description: ok}}}
      LOCK: {responses: {"204": {description: ok}}}
      MOVE: {responses: {"204": {description: ok}}}
  /d:
    query: {operationId: opD, tags: [z], responses: {"204": {description: ok}}}
components:
  securitySchemes:
    key: {type: apiKey, in: header, name: X-Key}
`

// An operation that gets no code is reported, once, wherever it is left out.
func TestOperationsLeftOutAreReported(t *testing.T) {
	want := []string{
		"paths./b.get: duplicate method name GetPet - skipping",
		"paths./c.additionalOperations.COPY: custom method COPY is not supported: no code is generated for the operation",
		"paths./c.additionalOperations.LOCK: custom method LOCK is not supported: no code is generated for the operation",
		"paths./c.additionalOperations.MOVE: custom method MOVE is not supported: no code is generated for the operation",
		"paths./c.additionalOperations.PURGE: custom method PURGE is not supported: no code is generated for the operation",
	}
	for name, opts := range map[string][]Option{
		"client":            {WithClient(true)},
		"server":            {WithServer(true)},
		"client and server": {WithClient(true), WithServer(true)},
	} {
		for _, limit := range []int{0, 1} {
			t.Run(fmt.Sprintf("%s ops=%d", name, limit), func(t *testing.T) {
				result := generateFromSpec(t, sameMethodNameSpec, append(opts, WithMaxOperationsPerFile(limit))...)
				var got []string
				for _, issue := range result.Issues {
					assert.Equal(t, SeverityWarning, issue.Severity)
					got = append(got, issue.Path+": "+issue.Message)
				}
				assert.ElementsMatch(t, want, got)
				assert.Equal(t, 3, result.GeneratedOperations)
			})
		}
	}

	t.Run("an entry named after a field of the path item", func(t *testing.T) {
		// The parser reports the key only when it checks the structure.
		doc := &parser.OAS3Document{OpenAPI: "3.2.0", OASVersion: parser.OASVersion320, Paths: parser.Paths{"/a": &parser.PathItem{
			Get: &parser.Operation{OperationID: "getA"},
			AdditionalOperations: map[string]*parser.Operation{
				"get": {OperationID: "other"}, "post": {OperationID: "postA"}, "blank": nil,
				"DELETE": {OperationID: "deleteA"}, "Trace": {OperationID: "traceA"},
			},
		}}}
		for _, version := range []parser.OASVersion{parser.OASVersion320, parser.OASVersion310} {
			doc.OASVersion = version
			result, err := GenerateWithOptions(WithClient(true), WithParsed(parser.ParseResult{OASVersion: version, Document: doc}))
			require.NoError(t, err)
			assert.Equal(t, []string{"GetA"}, readGenerated(t, result).clientMethods)
			var want []string
			if version == parser.OASVersion320 {
				want = []string{
					"warning paths./a.additionalOperations.DELETE: additionalOperations cannot hold DELETE, which is a field of the path item: no code is generated for the operation",
					"warning paths./a.additionalOperations.Trace: additionalOperations cannot hold Trace, which is a field of the path item: no code is generated for the operation",
					"warning paths./a.additionalOperations.get: additionalOperations cannot hold get, which is a field of the path item: no code is generated for the operation",
					"warning paths./a.additionalOperations.post: additionalOperations cannot hold post, which is a field of the path item: no code is generated for the operation",
				}
			}
			assert.Equal(t, want, issueLines(result))
		}
	})

	t.Run("types alone generate no operation", func(t *testing.T) {
		result := generateFromSpec(t, sameMethodNameSpec, WithTypes(true))
		assert.Empty(t, result.Issues)
		assert.Zero(t, result.GeneratedOperations)
	})
}

// The first operation in path order holds the shared method name, in the client
// and in the security requirements.
func TestFirstOperationKeepsASharedMethodName(t *testing.T) {
	result := generateFromSpec(t, sameMethodNameSpec, WithClient(true), WithSecurityEnforce(true), WithMaxOperationsPerFile(1))
	files := goFiles(result)
	assert.Contains(t, files["client_z.go"], `path := "/a"`)
	assert.Contains(t, files["security_enforce_z.go"], `OperationSecurity["GetPet"]`)
	assert.Contains(t, files["security_enforce_z_2.go"], `OperationSecurity["OpD"]`)
}

func TestSplitIsTheSameOnEveryRun(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(sameMethodNameSpec)))
	require.NoError(t, err)
	outcomes := make(map[string]int)
	for range 50 {
		result, err := GenerateWithOptions(WithParsed(*parsed), WithClient(true), WithSecurityEnforce(true),
			WithReadme(false), WithMaxOperationsPerFile(1))
		require.NoError(t, err)
		var all strings.Builder
		for _, file := range result.Files {
			fmt.Fprintf(&all, "%s\n%s\n", file.Name, file.Content)
		}
		fmt.Fprintf(&all, "%v", result.Issues)
		outcomes[all.String()]++
	}
	assert.Len(t, outcomes, 1)
}

// A plan that loses a group is an error, not a smaller client or server.
func TestLostOperationsAreAnError(t *testing.T) {
	g := New()
	g.MaxOperationsPerFile = 2
	generators := map[string]func(*parser.ParseResult) (codeGenerator, *SplitPlan){
		"2.0": func(parsed *parser.ParseResult) (codeGenerator, *SplitPlan) {
			doc, ok := parsed.OAS2Document()
			require.True(t, ok)
			cg := newOAS2CodeGenerator(g, doc, nil, &GenerateResult{PackageName: "api"})
			return cg, cg.splitPlan
		},
		"3.0": func(parsed *parser.ParseResult) (codeGenerator, *SplitPlan) {
			doc, ok := parsed.OAS3Document()
			require.True(t, ok)
			cg := newOAS3CodeGenerator(g, doc, nil, &GenerateResult{PackageName: "api"})
			return cg, cg.splitPlan
		},
	}
	for version, newGenerator := range generators {
		t.Run(version, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(splitOperationSpecs[version])))
			require.NoError(t, err)

			cg, _ := newGenerator(parsed)
			require.NoError(t, cg.generateClient())
			require.NoError(t, cg.generateServer())

			cg, plan := newGenerator(parsed)
			plan.Groups = plan.Groups[1:]
			require.EqualError(t, cg.generateClient(), "generated 5 client method(s) for 6 operation(s)")
			require.EqualError(t, cg.generateServer(), "generated 5 server request type(s) for 6 operation(s)")
		})
	}
}

// An operation reported as failed is not also an operation that was lost.
func TestFailedOperationsAreNotLost(t *testing.T) {
	b := &baseCodeGenerator{
		operations: documentOperations(parser.Paths{"/a": &parser.PathItem{
			Get:  &parser.Operation{OperationID: "getA"},
			Post: &parser.Operation{OperationID: "postA"},
		}}, parser.OASVersion300, nil),
		result: &GenerateResult{GeneratedOperations: 1},
	}
	require.EqualError(t, b.checkClientOperations(), "generated 1 client method(s) for 2 operation(s)")
	b.failedOperations = 1
	require.NoError(t, b.checkClientOperations())
}

// A document built in Go may leave its version to the parse result.
func TestDocumentWithoutItsOwnVersion(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.2.0",
		Info:    &parser.Info{Title: "T", Version: "1"},
		Paths: parser.Paths{"/a": &parser.PathItem{
			Trace: &parser.Operation{OperationID: "traceA"},
			Query: &parser.Operation{OperationID: "queryA"},
		}},
	}
	result, err := GenerateWithOptions(WithClient(true),
		WithParsed(parser.ParseResult{Version: "3.2.0", OASVersion: parser.OASVersion320, Document: doc}))
	require.NoError(t, err)
	assert.Equal(t, []string{"QueryA", "TraceA"}, readGenerated(t, result).clientMethods)
	assert.Equal(t, parser.Unknown, doc.OASVersion, "the caller's document is changed")
}

// With no version anywhere, an OAS 3 document has the methods of 3.0, in a plan
// and in the output, whether it is split or not.
func TestDocumentWithoutAnyVersion(t *testing.T) {
	security := []parser.SecurityRequirement{{"key": {}}}
	doc := &parser.OAS3Document{
		OpenAPI:  "3.0.3",
		Security: security,
		Paths: parser.Paths{
			"/a": &parser.PathItem{Get: &parser.Operation{OperationID: "getA"}, Trace: &parser.Operation{OperationID: "traceA"}},
			"/b": &parser.PathItem{Get: &parser.Operation{OperationID: "getB"}},
		},
	}
	assert.Equal(t, 3, NewFileSplitter().AnalyzeOAS3(doc).TotalOperations)
	assert.Len(t, ExtractOperationSecurityOAS3(doc), 3)

	for _, limit := range []int{0, 1} {
		result, err := GenerateWithOptions(WithClient(true), WithServer(true), WithMaxOperationsPerFile(limit),
			WithParsed(parser.ParseResult{Version: "3.0.3", Document: doc}))
		require.NoError(t, err)
		got := readGenerated(t, result)
		assert.Equal(t, []string{"GetA", "GetB", "TraceA"}, got.clientMethods)
		assert.Equal(t, []string{"GetA", "GetB", "TraceA"}, got.serverMethods)
	}
}

// The numbers that are themselves the name of an architecture are not used.
func TestAssignFileNamesSkipsNumbersGoReads(t *testing.T) {
	names := assignFileNames(slices.Repeat([]string{"g"}, 387), nil)
	assert.Equal(t, "g_385", names[384])
	assert.Equal(t, "g_387", names[385])
	assert.Equal(t, "g_388", names[386])
}

func TestExtractOperationSecurityFollowsTheGeneratedOperations(t *testing.T) {
	global := []parser.SecurityRequirement{{"global": {}}}
	own := []parser.SecurityRequirement{{"own": {}}}
	paths := parser.Paths{
		"/a": &parser.PathItem{
			Trace:                &parser.Operation{OperationID: "traceA"},
			Query:                &parser.Operation{OperationID: "queryA", Security: own},
			AdditionalOperations: map[string]*parser.Operation{"PURGE": {OperationID: "purgeA"}},
		},
		"/b": &parser.PathItem{Get: &parser.Operation{OperationID: "trace_a", Security: own}},
	}

	doc := &parser.OAS3Document{OASVersion: parser.OASVersion320, Paths: paths, Security: global}
	assert.Equal(t, OperationSecurityRequirements{"TraceA": global, "QueryA": own}, ExtractOperationSecurityOAS3(doc))

	doc.OASVersion = parser.Unknown
	assert.Equal(t, OperationSecurityRequirements{"TraceA": global}, ExtractOperationSecurityOAS3(doc))
}

func TestCheckFileNames(t *testing.T) {
	require.NoError(t, checkFileNames([]GeneratedFile{{Name: "client_a.go"}, {Name: "client_b.go"}}))
	require.EqualError(t, checkFileNames([]GeneratedFile{{Name: "client_a.go"}, {Name: "client_A.go"}}),
		"two generated files would be written as one: client_a.go and client_A.go")
}
