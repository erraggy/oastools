package generator

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// typeNameSpecs hold schemas that come to one Go type name, each used by the
// operations of one tag, and what is generated for them.
var typeNameSpecs = []struct {
	name, spec string
	// declared is the name of a type, and a field of the schema that keeps it.
	declared map[string]string
	issues   []string
}{
	{"case, 3.0", `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      tags: [A]
      operationId: getA
      responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/Pet'}}}}}
  /b:
    get:
      tags: [B]
      operationId: getB
      responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/pet'}}}}}
components:
  schemas:
    pet: {type: object, properties: {fromLower: {type: integer}}}
    Pet: {type: object, properties: {fromUpper: {type: string}}}
`, map[string]string{"Pet": "FromUpper"},
		[]string{"warning components.schemas.pet: duplicate type name Pet - skipping"}},
	{"case, 2.0", `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a:
    get: {tags: [A], operationId: getA, responses: {"200": {description: ok, schema: {$ref: '#/definitions/Pet'}}}}
  /b:
    get: {tags: [B], operationId: getB, responses: {"200": {description: ok, schema: {$ref: '#/definitions/pet'}}}}
definitions:
  pet: {type: object, properties: {fromLower: {type: integer}}}
  Pet: {type: object, properties: {fromUpper: {type: string}}}
`, map[string]string{"Pet": "FromUpper"},
		[]string{"warning definitions.pet: duplicate type name Pet - skipping"}},
	{"punctuation, 3.1", `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    get:
      tags: [A]
      operationId: getA
      responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/OrderItem'}}}}}
  /b:
    get:
      tags: [B]
      operationId: getB
      responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/Order-Item'}}}}}
components:
  schemas:
    order_item: {type: object, properties: {fromSnake: {type: string}}}
    OrderItem: {type: object, properties: {fromPlain: {type: string}}}
    Order-Item: {type: object, properties: {fromHyphen: {type: integer}}}
`, map[string]string{"OrderItem": "FromHyphen"},
		[]string{
			"warning components.schemas.OrderItem: duplicate type name OrderItem - skipping",
			"warning components.schemas.order_item: duplicate type name OrderItem - skipping",
		}},
	{"punctuation, 2.0", `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a:
    get: {tags: [A], operationId: getA, responses: {"200": {description: ok, schema: {$ref: '#/definitions/OrderItem'}}}}
  /b:
    get: {tags: [B], operationId: getB, responses: {"200": {description: ok, schema: {$ref: '#/definitions/Order-Item'}}}}
definitions:
  order_item: {type: object, properties: {fromSnake: {type: string}}}
  OrderItem: {type: object, properties: {fromPlain: {type: string}}}
  Order-Item: {type: object, properties: {fromHyphen: {type: integer}}}
`, map[string]string{"OrderItem": "FromHyphen"},
		[]string{
			"warning definitions.OrderItem: duplicate type name OrderItem - skipping",
			"warning definitions.order_item: duplicate type name OrderItem - skipping",
		}},
	{"escaped in a reference, 3.0", `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      tags: [A]
      operationId: getA
      responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/order~0item'}}}}}
  /b:
    get:
      tags: [B]
      operationId: getB
      responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/order~1item'}}}}}
components:
  schemas:
    order~item: {type: object, properties: {fromTilde: {type: string}}}
    order/item: {type: object, properties: {fromSlash: {type: string}}}
    Order-Item: {type: object, properties: {fromHyphen: {type: integer}}}
`, map[string]string{"OrderItem": "FromHyphen"},
		[]string{
			"warning components.schemas.order/item: duplicate type name OrderItem - skipping",
			"warning components.schemas.order~item: duplicate type name OrderItem - skipping",
		}},
	{"escaped in a reference, 2.0", `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a:
    get: {tags: [A], operationId: getA, responses: {"200": {description: ok, schema: {$ref: '#/definitions/order~0item'}}}}
  /b:
    get: {tags: [B], operationId: getB, responses: {"200": {description: ok, schema: {$ref: '#/definitions/order~1item'}}}}
definitions:
  order~item: {type: object, properties: {fromTilde: {type: string}}}
  order/item: {type: object, properties: {fromSlash: {type: string}}}
  Order-Item: {type: object, properties: {fromHyphen: {type: integer}}}
`, map[string]string{"OrderItem": "FromHyphen"},
		[]string{
			"warning definitions.order/item: duplicate type name OrderItem - skipping",
			"warning definitions.order~item: duplicate type name OrderItem - skipping",
		}},
}

// typeNameSplits are the flags that put all types in one file, and those that
// put the types of each tag in its own.
var typeNameSplits = map[string][]Option{
	"one file": {WithClient(true), WithServer(true)},
	"split":    {WithClient(true), WithServer(true), WithMaxOperationsPerFile(1)},
}

// Of the schemas that come to one Go type name, the first by name has the type,
// and it is declared once.
func TestOneTypeForEachName(t *testing.T) {
	declaration := regexp.MustCompile(`(?m)^type (Pet|OrderItem) struct \{\n\t(\w+)`)
	for _, tt := range typeNameSpecs {
		for split, opts := range typeNameSplits {
			t.Run(tt.name+", "+split, func(t *testing.T) {
				result := generateFromSpec(t, tt.spec, opts...)
				declared := make(map[string]string)
				count := 0
				for _, content := range goFiles(result) {
					for _, match := range declaration.FindAllStringSubmatch(content, -1) {
						declared[match[1]] = match[2]
						count++
					}
				}
				assert.Equal(t, tt.declared, declared)
				assert.Equal(t, len(tt.declared), count, "declarations")
				assert.Equal(t, len(tt.declared), result.GeneratedTypes)
				assert.Equal(t, tt.issues, issueLines(result))
			})
		}
	}
}

func TestOneTypeForEachNameCompiles(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping compile check in short mode")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(testModuleGoMod), 0o600))
	for i, tt := range typeNameSpecs {
		for split, opts := range typeNameSplits {
			pkg := filepath.Join(dir, strings.ReplaceAll(split, " ", "")+strconv.Itoa(i))
			require.NoError(t, generateFromSpec(t, tt.spec, opts...).WriteFiles(pkg))
		}
	}
	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}

// outcomesOf generates 50 times from one parse of spec, and counts each distinct
// set of files, issues and counts.
func outcomesOf(t *testing.T, spec string, opts ...Option) map[string]int {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	require.Empty(t, parsed.Errors)
	opts = append([]Option{WithParsed(*parsed), WithPackageName("api")}, opts...)
	outcomes := make(map[string]int)
	for range 50 {
		result, err := GenerateWithOptions(opts...)
		require.NoError(t, err)
		var all strings.Builder
		for _, file := range result.Files {
			all.WriteString(file.Name + "\n" + stripGeneratedTimestamp(string(file.Content)) + "\n")
		}
		all.WriteString(strings.Join(issueLines(result), "\n"))
		all.WriteString("\n" + strconv.Itoa(result.GeneratedTypes) + " " + strconv.Itoa(result.GeneratedOperations))
		outcomes[all.String()]++
	}
	return outcomes
}

func TestTypeNamesAreTheSameOnEveryRun(t *testing.T) {
	for _, tt := range typeNameSpecs {
		for _, maxOperations := range []int{100, 1} {
			outcomes := outcomesOf(t, tt.spec, WithTypes(true), WithMaxOperationsPerFile(maxOperations))
			assert.Equal(t, 1, len(outcomes), "%s, %d operations in a file", tt.name, maxOperations)
		}
	}
}

// everyMapSpecs hold two or more entries in the maps generation reads, with
// names that come to one Go name where the maps allow it.
var everyMapSpecs = map[string]string{
	"2.0": `
swagger: "2.0"
info: {title: T, version: "1"}
security: [{key-one: [], key_one: []}]
paths:
  /pets/{id}:
    parameters: [{$ref: '#/parameters/id'}]
    get:
      tags: [Pets]
      operationId: get-pet
      parameters: [{$ref: '#/parameters/limit'}, {name: X-Limit, in: header, type: integer}]
      responses:
        "200": {description: ok, schema: {$ref: '#/definitions/pet'}, headers: {X-B: {type: string}, X-A: {type: integer}}}
        "404": {$ref: '#/responses/missing'}
        default: {$ref: '#/responses/Missing'}
    put:
      tags: [pets]
      parameters: [{$ref: '#/parameters/body'}]
      security: [{flow-a: [write, read]}, {flow_a: [read]}]
      responses: {"201": {description: ok, schema: {$ref: '#/definitions/Pet'}}}
  /pets/{id}/toys:
    get:
      operationId: getPet
      parameters: [{$ref: '#/parameters/id'}]
      responses: {"204": {description: ok}}
  /pets-toys: {get: {responses: {"204": {description: ok}}}}
  /pets_toys: {get: {responses: {"204": {description: ok}}}}
parameters:
  id: {name: id, in: path, required: true, type: string}
  limit: {name: limit, in: query, type: integer}
  body: {name: body, in: body, schema: {$ref: '#/definitions/pet'}}
responses:
  missing: {description: a, schema: {$ref: '#/definitions/order_item'}}
  Missing: {description: b, schema: {$ref: '#/definitions/Order-Item'}}
definitions:
  pet: {type: object, properties: {a: {type: integer}, "@a": {type: string, format: date-time}}}
  Pet: {type: object, properties: {b: {$ref: '#/definitions/OrderItem'}, c: {type: array, items: [{type: string}, {type: integer}]}}}
  Order-Item: {type: object, properties: {d: {type: integer}}}
  OrderItem: {type: object, properties: {e: {type: string}}}
  order_item: {type: string, enum: [x, y]}
securityDefinitions:
  key-one: {type: apiKey, in: header, name: X-One}
  key_one: {type: apiKey, in: header, name: X-Two}
  flow-a: {type: oauth2, flow: implicit, authorizationUrl: https://a.test/auth, scopes: {write: w, read: r}}
  flow_a: {type: oauth2, flow: password, tokenUrl: https://b.test/token, scopes: {read: r, admin: a}}
`,
	"3.1": `
openapi: 3.1.0
info: {title: T, version: "1"}
security: [{key-one: [], key_one: []}]
paths:
  /pets/{id}:
    parameters: [{$ref: '#/components/parameters/id'}]
    get:
      tags: [Pets]
      operationId: get-pet
      parameters:
        - {$ref: '#/components/parameters/limit'}
        - {name: X-Limit, in: header, schema: {type: integer}}
        - {name: limit, in: cookie, schema: {type: string}}
      responses:
        "200":
          description: ok
          headers: {X-B: {schema: {type: string}}, X-A: {schema: {type: integer}}}
          content:
            application/b+json: {schema: {$ref: '#/components/schemas/pet'}}
            application/a+json: {schema: {$ref: '#/components/schemas/Order-Item'}}
        "404": {description: no, content: {text/b: {schema: {type: string}}, text/a: {schema: {type: integer}}}}
        default: {description: no, content: {text/b: {schema: {type: string}}, text/a: {schema: {type: integer}}}}
    put:
      tags: [pets]
      security: [{flow-a: [write, read]}, {flow_a: [read]}]
      requestBody:
        content:
          application/b+json: {schema: {type: string}}
          application/a+json: {schema: {type: integer}}
          text/plain: {schema: {type: boolean}}
      responses: {"201": {description: ok}}
      callbacks:
        done: {'{$request.query.a}': {post: {responses: {"204": {description: ok}}}}}
        Done: {'{$request.query.b}': {post: {responses: {"204": {description: ok}}}}}
  /pets/{id}/toys:
    get:
      operationId: getPet
      parameters: [{$ref: '#/components/parameters/id'}]
      responses: {"200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/Pet'}}}}}
  /pets-toys: {$ref: '#/components/pathItems/toys'}
  /pets_toys: {$ref: '#/components/pathItems/Toys'}
components:
  pathItems:
    toys: {get: {responses: {"204": {description: ok}}}}
    Toys: {get: {responses: {"204": {description: ok}}}}
  parameters:
    id: {name: id, in: path, required: true, schema: {type: string}}
    limit: {name: limit, in: query, schema: {$ref: '#/components/schemas/order_item'}}
  schemas:
    pet: {type: object, properties: {a: {type: integer}, "@a": {type: string, format: date-time}}}
    Pet:
      oneOf: [{$ref: '#/components/schemas/pet'}, {$ref: '#/components/schemas/OrderItem'}]
      discriminator:
        propertyName: kind
        mapping: {b: '#/components/schemas/pet', a: '#/components/schemas/OrderItem'}
    Order-Item: {type: object, properties: {d: {type: integer}}}
    OrderItem: {type: object, properties: {e: {type: string}}}
    order_item: {type: string, enum: [x, y]}
  securitySchemes:
    key-one: {type: apiKey, in: header, name: X-One}
    key_one: {type: apiKey, in: header, name: X-Two}
    flow-a:
      type: oauth2
      flows:
        implicit: {authorizationUrl: https://a.test/auth, scopes: {write: w, read: r}}
        password: {tokenUrl: https://a.test/token, scopes: {read: r, admin: a}}
    flow_a: {type: oauth2, flows: {password: {tokenUrl: https://b.test/token, scopes: {read: r}}}}
    open-b: {type: openIdConnect, openIdConnectUrl: https://b.test/.well-known/openid-configuration}
    open-a: {type: openIdConnect, openIdConnectUrl: https://a.test/.well-known/openid-configuration}
`,
}

func TestEveryOptionIsTheSameOnEveryRun(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 100 full generations in short mode")
	}
	for version, maxOperations := range map[string]int{"2.0": 100, "3.1": 1} {
		outcomes := outcomesOf(t, everyMapSpecs[version], WithClient(true), WithServer(true), WithServerAll(),
			WithSecurity(true), WithOAuth2Flows(true), WithOIDCDiscovery(true), WithCredentialMgmt(true),
			WithSecurityEnforce(true), WithReadme(true), WithMaxOperationsPerFile(maxOperations))
		assert.Equal(t, 1, len(outcomes), version)
	}
}

// Of the media types of a request body, the binder data has the type of the one
// ranked first.
func TestBinderBodyTypeIsTheSameOnEveryRun(t *testing.T) {
	doc := &parser.OAS3Document{}
	cg := newOAS3CodeGenerator(New(), doc, nil, &GenerateResult{})
	op := &parser.Operation{RequestBody: &parser.RequestBody{Content: map[string]*parser.MediaType{
		"application/xml":    {Schema: &parser.Schema{Type: "boolean"}},
		"application/a+json": {Schema: &parser.Schema{Type: "integer"}},
		"application/json":   {Schema: &parser.Schema{Type: "string"}},
	}}}
	outcomes := make(map[string]int)
	for range 50 {
		outcomes[cg.buildBinderOperationData("PostA", op).BodyType]++
	}
	assert.Equal(t, map[string]int{"string": 50}, outcomes)
}

// The generated router names one malformed path template in its error: the first
// in sorted order.
func TestGeneratedRouterNamesTheFirstMalformedPath(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping compile check in short mode")
	}
	specs := map[string]string{
		"spec3.yaml": `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /b/{x}/{x}: {get: {operationId: getB, responses: {"204": {description: ok}}}}
  /a/{x}/{x}: {get: {operationId: getA, responses: {"204": {description: ok}}}}
  /c: {get: {operationId: getC, responses: {"204": {description: ok}}}}
`,
		"spec2.yaml": `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /b/{x}/{x}: {get: {operationId: getB, responses: {"204": {description: ok}}}}
  /a/{x}/{x}: {get: {operationId: getA, responses: {"204": {description: ok}}}}
  /c: {get: {operationId: getC, responses: {"204": {description: ok}}}}
`,
	}
	result := generateFromSpec(t, specs["spec3.yaml"], WithServer(true), WithServerRouter("stdlib"))
	dir := writeServerModule(t, result)
	for name, spec := range specs {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(spec), 0o600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "paths_test.go"), []byte(`package api

import (
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMalformedPaths(t *testing.T) {
	for _, name := range []string{"spec3.yaml", "spec2.yaml"} {
		parsed, err := parser.ParseWithOptions(parser.WithFilePath(name))
		require.NoError(t, err)
		outcomes := make(map[string]int)
		for range 50 {
			_, err := NewServerRouter(&UnimplementedServer{}, parsed)
			require.Error(t, err)
			outcomes[err.Error()]++
		}
		assert.Equal(t, map[string]int{`+"`httpvalidator: duplicate path parameter \"x\" in template \"/a/{x}/{x}\"`"+`: 50}, outcomes, name)
	}
}
`), 0o600))
	goInModule(t, dir, "test", "./...")
}
