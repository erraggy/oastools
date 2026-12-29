package fixer

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// allFixes is an empty list of enabled fixes, which enables every fix.
var allFixes []FixType

// TestARefIntoASchemaIsARefToThatSchema holds the stub, prune and rename passes
// to one reading of a local $ref: a pointer that goes on past a component leads
// into that component (#745).
func TestARefIntoASchemaIsARefToThatSchema(t *testing.T) {
	tests := []struct {
		name  string
		spec  string
		fixes []FixType
		// wantSchemas and wantRefs are what the fixed document holds, sorted.
		wantSchemas []string
		wantRefs    []string
		wantFixes   int
		// invalidBefore says the document as given fails validation.
		invalidBefore bool
	}{
		{
			name:  "stub leaves a property of a schema alone",
			fixes: []FixType{FixTypeStubMissingRef},
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/User/properties/age"}
components:
  schemas:
    User:
      type: object
      properties:
        age: {type: integer, minimum: 0}
`,
			wantSchemas: []string{"User"},
			wantRefs:    []string{"#/components/schemas/User/properties/age"},
		},
		{
			name:  "prune keeps the schema a property is read from",
			fixes: []FixType{FixTypePrunedUnusedSchema},
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/User/properties/age"}
components:
  schemas:
    User:
      type: object
      properties:
        age: {type: integer, minimum: 0}
    Orphan: {type: string}
`,
			wantSchemas: []string{"User"},
			wantRefs:    []string{"#/components/schemas/User/properties/age"},
			wantFixes:   1,
		},
		{
			name:  "prune keeps an OAS 2.0 definition a list entry is read from",
			fixes: []FixType{FixTypePrunedUnusedSchema},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/Pet/allOf/0"}
definitions:
  Pet:
    allOf:
      - {type: object, properties: {id: {type: string}}}
  Orphan: {type: string}
`,
			wantSchemas: []string{"Pet"},
			wantRefs:    []string{"#/definitions/Pet/allOf/0"},
			wantFixes:   1,
		},
		{
			name:  "prune follows a deep reference written inside a kept schema",
			fixes: []FixType{FixTypePrunedUnusedSchema},
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/Order"}
components:
  schemas:
    Order:
      type: object
      properties:
        street: {$ref: "#/components/schemas/User/$defs/Address/properties/street"}
    User:
      type: object
      $defs:
        Address:
          type: object
          properties:
            street: {type: string}
`,
			wantSchemas: []string{"Order", "User"},
			wantRefs: []string{
				"#/components/schemas/Order",
				"#/components/schemas/User/$defs/Address/properties/street",
			},
		},
		{
			name:  "prune reads percent-encoded separators as the validator does",
			fixes: []FixType{FixTypePrunedUnusedSchema},
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/User%2Fproperties%2Fage"}
components:
  schemas:
    User:
      type: object
      properties:
        age: {type: integer}
`,
			wantSchemas: []string{"User"},
			wantRefs:    []string{"#/components/schemas/User%2Fproperties%2Fage"},
		},
		{
			name:  "rename keeps the rest of the pointer",
			fixes: []FixType{FixTypeRenamedGenericSchema},
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/Page<User>/$defs/Address"}
components:
  schemas:
    Page<User>:
      type: object
      $defs:
        Address: {type: string}
`,
			wantSchemas:   []string{"Page_User_"},
			wantRefs:      []string{"#/components/schemas/Page_User_/$defs/Address"},
			wantFixes:     1,
			invalidBefore: true,
		},
		{
			name:  "rename follows an encoded name and keeps the rest of the pointer",
			fixes: []FixType{FixTypeRenamedGenericSchema},
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/Page%3CUser%3E/properties/data"}
components:
  schemas:
    Page<User>:
      type: object
      properties:
        data: {type: string}
`,
			wantSchemas:   []string{"Page_User_"},
			wantRefs:      []string{"#/components/schemas/Page_User_/properties/data"},
			wantFixes:     1,
			invalidBefore: true,
		},
		{
			name:  "rename follows a pointer whose separators are all encoded",
			fixes: []FixType{FixTypeRenamedGenericSchema},
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#%2Fcomponents%2Fschemas%2FPage%3CUser%3E%2Fproperties%2Fdata"}
components:
  schemas:
    Page<User>:
      type: object
      properties:
        data: {type: string}
`,
			wantSchemas:   []string{"Page_User_"},
			wantRefs:      []string{"#/components/schemas/Page_User_/properties/data"},
			wantFixes:     1,
			invalidBefore: true,
		},
		{
			name:  "rename follows an OAS 2.0 definition and keeps the rest of the pointer",
			fixes: []FixType{FixTypeRenamedGenericSchema},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/Page[User]/properties/data"}
definitions:
  Page[User]:
    type: object
    properties:
      data: {type: string}
`,
			wantSchemas: []string{"Page_User_"},
			wantRefs:    []string{"#/definitions/Page_User_/properties/data"},
			wantFixes:   1,
		},
		{
			name:  "rename leaves the pointer below a schema that keeps its name",
			fixes: []FixType{FixTypeRenamedGenericSchema},
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/User/properties/Page<User>"}
components:
  schemas:
    User:
      type: object
      properties:
        Page<User>: {type: string}
    Page<User>: {type: string}
`,
			wantSchemas:   []string{"Page_User_", "User"},
			wantRefs:      []string{"#/components/schemas/User/properties/Page<User>"},
			wantFixes:     1,
			invalidBefore: true,
		},
		{
			name:  "stub reads a name that holds an encoded separator as written",
			fixes: []FixType{FixTypeStubMissingRef},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/a%2Fb/properties/id"}
definitions:
  a%2Fb:
    type: object
    properties:
      id: {type: string}
`,
			wantSchemas:   []string{"a%2Fb"},
			wantRefs:      []string{"#/definitions/a%2Fb/properties/id"},
			wantFixes:     0,
			invalidBefore: false,
		},
		{
			name:  "prune reads a name that holds an encoded separator as written",
			fixes: []FixType{FixTypePrunedUnusedSchema},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/a%2Fb/properties/id"}
definitions:
  a%2Fb:
    type: object
    properties:
      id: {type: string}
`,
			wantSchemas:   []string{"a%2Fb"},
			wantRefs:      []string{"#/definitions/a%2Fb/properties/id"},
			wantFixes:     0,
			invalidBefore: false,
		},
		{
			name:  "rename reads a name that holds an encoded separator as written",
			fixes: []FixType{FixTypeRenamedGenericSchema},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/a%2Fb[c]/properties/id"}
definitions:
  a%2Fb[c]:
    type: object
    properties:
      id: {type: string}
`,
			wantSchemas:   []string{"a_2Fb_C_"},
			wantRefs:      []string{"#/definitions/a_2Fb_C_/properties/id"},
			wantFixes:     1,
			invalidBefore: false,
		},
		{
			name:  "prune reads an encoded name before the rest of the pointer",
			fixes: []FixType{FixTypePrunedUnusedSchema},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/P%65t/properties/id"}
definitions:
  Pet:
    type: object
    properties:
      id: {type: string}
`,
			wantSchemas:   []string{"Pet"},
			wantRefs:      []string{"#/definitions/P%65t/properties/id"},
			wantFixes:     0,
			invalidBefore: false,
		},
		{
			name:  "prune reads an escaped name before the rest of the pointer",
			fixes: []FixType{FixTypePrunedUnusedSchema},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/pkg~1Pet/properties/id"}
definitions:
  pkg/Pet:
    type: object
    properties:
      id: {type: string}
`,
			wantSchemas:   []string{"pkg/Pet"},
			wantRefs:      []string{"#/definitions/pkg~1Pet/properties/id"},
			wantFixes:     0,
			invalidBefore: false,
		},
		{
			name:  "prune keeps both schemas a reference can be read as",
			fixes: []FixType{FixTypePrunedUnusedSchema},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/User/properties/id"}
definitions:
  User:
    type: object
    properties:
      id: {type: string}
  User/properties/id: {type: string}
  Orphan: {type: string}
`,
			wantSchemas:   []string{"User", "User/properties/id"},
			wantRefs:      []string{"#/definitions/User/properties/id"},
			wantFixes:     1,
			invalidBefore: false,
		},
		{
			name:  "rename leaves a reference to a schema that keeps its name",
			fixes: []FixType{FixTypeRenamedGenericSchema, FixTypePrunedUnusedSchema},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/Page[User]"}
        "201":
          description: ok
          schema: {$ref: "#/definitions/Page%5BUser%5D%2Fx"}
definitions:
  Page[User]: {type: object}
  Page%5BUser%5D%2Fx: {type: string}
`,
			wantSchemas:   []string{"Page%5BUser%5D%2Fx", "Page_User_"},
			wantRefs:      []string{"#/definitions/Page%5BUser%5D%2Fx", "#/definitions/Page_User_"},
			wantFixes:     1,
			invalidBefore: false,
		},
		{
			name:  "rename leaves a pointer into a schema that keeps its name",
			fixes: []FixType{FixTypeRenamedGenericSchema, FixTypePrunedUnusedSchema},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/Page[User]"}
        "201":
          description: ok
          schema: {$ref: "#/definitions/Page%5BUser%5D%2Fx/properties/id"}
definitions:
  Page[User]: {type: object}
  Page%5BUser%5D%2Fx:
    type: object
    properties:
      id: {type: string}
`,
			wantSchemas:   []string{"Page%5BUser%5D%2Fx", "Page_User_"},
			wantRefs:      []string{"#/definitions/Page%5BUser%5D%2Fx/properties/id", "#/definitions/Page_User_"},
			wantFixes:     1,
			invalidBefore: false,
		},
		{
			name:  "stub reads an escape in a name as the validator does",
			fixes: []FixType{FixTypeStubMissingRef},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/a~1b"}
definitions:
  a~1b: {type: string}
`,
			wantSchemas:   []string{"a/b", "a~1b"},
			wantRefs:      []string{"#/definitions/a~1b"},
			wantFixes:     1,
			invalidBefore: true,
		},
		{
			name:  "rename keeps what follows an encoded separator, and a pointer that begins with another",
			fixes: []FixType{FixTypeRenamedGenericSchema},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/A[x]%2Fproperties%2Fid"}
        "201":
          description: ok
          schema: {$ref: "#/definitions/A[x]%2Fproperties%2Fid/properties/n"}
        "202":
          description: ok
          schema: {$ref: "#/definitions/A[x]%2Fproperties/id"}
definitions:
  A[x]:
    type: object
    properties:
      id:
        type: object
        properties:
          n: {type: string}
`,
			wantSchemas:   []string{"A_X_"},
			wantRefs:      []string{"#/definitions/A_X_/properties/id", "#/definitions/A_X_/properties/id/properties/n"},
			wantFixes:     1,
			invalidBefore: false,
		},
		{
			name:  "rename works out each spelling of one pointer on its own",
			fixes: []FixType{FixTypeRenamedGenericSchema},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/A[x]/properties/id"}
        "201":
          description: ok
          schema: {$ref: "#/definitions/A%5Bx%5D/properties/id"}
        "202":
          description: ok
          schema: {$ref: "#/definitions/A%5Bx%5D/properties/%69d"}
definitions:
  A[x]:
    type: object
    properties:
      id:
        type: object
        properties:
          n: {type: string}
`,
			wantSchemas:   []string{"A_X_"},
			wantRefs:      []string{"#/definitions/A_X_/properties/id"},
			wantFixes:     1,
			invalidBefore: false,
		},
		{
			name:  "prune reads an encoded separator before a written one",
			fixes: []FixType{FixTypePrunedUnusedSchema},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/User%2Fproperties/id"}
definitions:
  User:
    type: object
    properties:
      id: {type: string}
`,
			wantSchemas:   []string{"User"},
			wantRefs:      []string{"#/definitions/User%2Fproperties/id"},
			wantFixes:     0,
			invalidBefore: false,
		},
		{
			name:  "prune reads an encoded name before an encoded separator and a written one",
			fixes: []FixType{FixTypePrunedUnusedSchema},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/Us%65r%2Fproperties/id"}
definitions:
  User:
    type: object
    properties:
      id: {type: string}
`,
			wantSchemas:   []string{"User"},
			wantRefs:      []string{"#/definitions/Us%65r%2Fproperties/id"},
			wantFixes:     0,
			invalidBefore: false,
		},
		{
			name:  "prune reads an encoded name before encoded separators",
			fixes: []FixType{FixTypePrunedUnusedSchema},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/Us%65r%2Fproperties%2Fid"}
definitions:
  User:
    type: object
    properties:
      id: {type: string}
`,
			wantSchemas:   []string{"User"},
			wantRefs:      []string{"#/definitions/Us%65r%2Fproperties%2Fid"},
			wantFixes:     0,
			invalidBefore: false,
		},
		{
			name:  "rename leaves a pointer into a schema whose name another decodes to",
			fixes: []FixType{FixTypeRenamedGenericSchema},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/Pet%3CUser%3E/properties/id"}
        "201":
          description: ok
          schema: {$ref: "#/definitions/Pet%3CUser%3E"}
definitions:
  Pet%3CUser%3E:
    type: object
    properties:
      id: {type: string}
  Pet<User>:
    type: object
    properties:
      name: {type: string}
`,
			wantSchemas: []string{"Pet%3CUser%3E", "Pet_User_"},
			wantRefs:    []string{"#/definitions/Pet%3CUser%3E", "#/definitions/Pet%3CUser%3E/properties/id"},
			wantFixes:   1,
		},
		{
			name:  "rename leaves a pointer into a schema a renamed one decodes to",
			fixes: []FixType{FixTypeRenamedGenericSchema},
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/PetA/properties/id"}
        "201":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/PetA"}
components:
  schemas:
    PetA:
      type: object
      properties:
        id: {type: string}
    Pet%41:
      type: object
      properties:
        name: {type: string}
`,
			wantSchemas:   []string{"PetA", "Pet_41"},
			wantRefs:      []string{"#/components/schemas/PetA", "#/components/schemas/PetA/properties/id"},
			wantFixes:     1,
			invalidBefore: true,
		},
		{
			name:  "every fix together leaves a valid deep reference as it was",
			fixes: allFixes,
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/User/properties/age"}
components:
  schemas:
    User:
      type: object
      properties:
        age: {type: integer, minimum: 0}
`,
			wantSchemas: []string{"User"},
			wantRefs:    []string{"#/components/schemas/User/properties/age"},
		},
		{
			name:  "stub reads an encoded name as the schema it names",
			fixes: []FixType{FixTypeStubMissingRef},
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/P%65t"}
components:
  schemas:
    Pet: {type: string}
`,
			wantSchemas: []string{"Pet"},
			wantRefs:    []string{"#/components/schemas/P%65t"},
		},
		{
			name:  "stub reads a pointer whose separators are encoded",
			fixes: []FixType{FixTypeStubMissingRef},
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#%2Fcomponents%2Fschemas%2FMissing"}
        "201":
          description: ok
          content:
            application/json:
              schema: {$ref: "#%2Fcomponents%2Fschemas%2FPet"}
components:
  schemas:
    Pet: {type: string}
`,
			wantSchemas: []string{"Missing", "Pet"},
			wantRefs: []string{
				"#%2Fcomponents%2Fschemas%2FMissing",
				"#%2Fcomponents%2Fschemas%2FPet",
			},
			wantFixes:     1,
			invalidBefore: true,
		},
		{
			name:  "stub reads an encoded OAS 2.0 definition name as the definition it names",
			fixes: []FixType{FixTypeStubMissingRef},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/P%65t/properties/id"}
definitions:
  Pet:
    type: object
    properties:
      id: {type: string}
`,
			wantSchemas: []string{"Pet"},
			wantRefs:    []string{"#/definitions/P%65t/properties/id"},
		},
		{
			name:  "stub still adds a schema no reading finds",
			fixes: []FixType{FixTypeStubMissingRef},
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/User/properties/age"}
        "201":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/Missing"}
components:
  schemas:
    User:
      type: object
      properties:
        age: {type: integer}
`,
			wantSchemas: []string{"Missing", "User"},
			wantRefs: []string{
				"#/components/schemas/Missing",
				"#/components/schemas/User/properties/age",
			},
			wantFixes:     1,
			invalidBefore: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parseResult, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)
			before, err := validator.New().ValidateParsed(*parseResult)
			require.NoError(t, err)
			require.Equal(t, !tt.invalidBefore, before.Valid, "errors before: %v", before.Errors)

			f := New()
			f.EnabledFixes = tt.fixes
			result, err := f.FixParsed(*parseResult)
			require.NoError(t, err)

			assert.Equal(t, tt.wantSchemas, maputil.SortedKeys(schemaNames(t, result.Document)))
			assert.Equal(t, tt.wantRefs, refsWritten(t, result.Document))
			assert.Len(t, result.Fixes, tt.wantFixes)

			after, err := validator.New().ValidateParsed(*result.ToParseResult())
			require.NoError(t, err)
			assert.True(t, after.Valid, "errors after: %v", after.Errors)
		})
	}
}

// TestAResponseRefIsReadAsTheValidatorReadsIt holds the stub pass to the same
// reading for a response reference.
func TestAResponseRefIsReadAsTheValidatorReadsIt(t *testing.T) {
	tests := []struct {
		name          string
		spec          string
		wantResponses []string
		wantFixes     int
	}{
		{
			name: "an encoded name is the response it names",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "404": {$ref: "#/components/responses/N%6FtFound"}
components:
  responses:
    NotFound: {description: none}
`,
			wantResponses: []string{"NotFound"},
		},
		{
			name: "encoded separators lead to the response",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "404": {$ref: "#%2Fcomponents%2Fresponses%2FNotFound"}
        "410": {$ref: "#%2Fcomponents%2Fresponses%2FGone"}
components:
  responses:
    NotFound: {description: none}
`,
			wantResponses: []string{"Gone", "NotFound"},
			wantFixes:     1,
		},
		{
			name: "an encoded OAS 2.0 name is the response it names",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "404": {$ref: "#/responses/N%6FtFound"}
        "410": {$ref: "#/responses/Gone"}
responses:
  NotFound: {description: none}
`,
			wantResponses: []string{"Gone", "NotFound"},
			wantFixes:     1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parseResult, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)

			f := New()
			f.EnabledFixes = []FixType{FixTypeStubMissingRef}
			result, err := f.FixParsed(*parseResult)
			require.NoError(t, err)

			var responses map[string]*parser.Response
			switch doc := result.Document.(type) {
			case *parser.OAS2Document:
				responses = doc.Responses
			case *parser.OAS3Document:
				require.NotNil(t, doc.Components)
				responses = doc.Components.Responses
			}
			assert.Equal(t, tt.wantResponses, maputil.SortedKeys(responses))
			assert.Len(t, result.Fixes, tt.wantFixes)

			after, err := validator.New().ValidateParsed(*result.ToParseResult())
			require.NoError(t, err)
			assert.True(t, after.Valid, "errors after: %v", after.Errors)
		})
	}
}

// refsWritten returns every $ref the document holds, sorted.
func refsWritten(t *testing.T, doc any) []string {
	t.Helper()

	collector := NewRefCollector()
	switch d := doc.(type) {
	case *parser.OAS2Document:
		collector.CollectOAS2(d)
	case *parser.OAS3Document:
		collector.CollectOAS3(d)
	default:
		require.Fail(t, "unexpected document type", "%T", doc)
	}
	return maputil.SortedKeys(collector.Refs)
}

func TestCutsOfARef(t *testing.T) {
	tests := []struct {
		rest          string
		wantWritten   string
		wantDecoded   string
		wantNoWritten bool
		wantNoDecoded bool
	}{
		{rest: "User", wantWritten: "User", wantDecoded: "User", wantNoWritten: true, wantNoDecoded: true},
		{rest: "", wantNoWritten: true, wantNoDecoded: true},
		{rest: "User/properties/age", wantWritten: "User", wantDecoded: "User"},
		{rest: "User/", wantWritten: "User", wantDecoded: "User"},
		{rest: "/x"},
		{rest: "User%2Fproperties%2Fage", wantWritten: "User%2Fproperties%2Fage", wantDecoded: "User", wantNoWritten: true},
		{rest: "User%2fproperties", wantWritten: "User%2fproperties", wantDecoded: "User", wantNoWritten: true},
		{rest: "User%2F", wantWritten: "User%2F", wantDecoded: "User", wantNoWritten: true},
		{rest: "a%2Fb/properties/id", wantWritten: "a%2Fb", wantDecoded: "a"},
		{rest: "P%65t/properties/id", wantWritten: "P%65t", wantDecoded: "P%65t"},
		{rest: "pet~1summary", wantWritten: "pet~1summary", wantDecoded: "pet~1summary", wantNoWritten: true, wantNoDecoded: true},
		{rest: "pet~1summary/items", wantWritten: "pet~1summary", wantDecoded: "pet~1summary"},
		{rest: "User%2", wantWritten: "User%2", wantDecoded: "User%2", wantNoWritten: true, wantNoDecoded: true},
		{rest: "User%", wantWritten: "User%", wantDecoded: "User%", wantNoWritten: true, wantNoDecoded: true},
		{rest: "User%2G", wantWritten: "User%2G", wantDecoded: "User%2G", wantNoWritten: true, wantNoDecoded: true},
		{rest: "User%3F", wantWritten: "User%3F", wantDecoded: "User%3F", wantNoWritten: true, wantNoDecoded: true},
	}
	for _, tt := range tests {
		t.Run(tt.rest, func(t *testing.T) {
			written, deeper := cutWritten(tt.rest)
			assert.Equal(t, tt.wantWritten, written)
			assert.Equal(t, tt.wantNoWritten, deeper == "")
			assert.Equal(t, tt.rest, written+deeper, "the two parts are the reference as written")

			decoded, deeper := cutDecoded(tt.rest)
			assert.Equal(t, tt.wantDecoded, decoded)
			assert.Equal(t, tt.wantNoDecoded, deeper == "")
			assert.Equal(t, tt.rest, decoded+deeper, "the two parts are the reference as written")
		})
	}
}

func TestHoldsRefTarget(t *testing.T) {
	entries := map[string]*parser.Schema{
		"User":          {},
		"pkg/store.Pet": {},
		"pet~summary":   {},
		"Foo%20Bar":     {},
		"Paged[Pet]":    {},
		"A%20~B":        {},
		"a%2Fb":         {},
		"pet~1summary":  {},
		"Blank":         nil,
		"Bl nk":         nil,
		"bl/nk":         nil,
	}
	tests := []struct {
		rest string
		want bool
	}{
		{rest: "User", want: true},
		{rest: "User/properties/age", want: true},
		{rest: "User%2Fproperties%2Fage", want: true},
		{rest: "Us%65r", want: true},
		{rest: "Us%65r/properties/age", want: true},
		{rest: "pkg/store.Pet", want: true},
		{rest: "pkg~1store.Pet", want: true},
		{rest: "pkg~1store.Pet/properties/id", want: true},
		{rest: "pkg%2Fstore.Pet", want: true},
		{rest: "pet~0summary", want: true},
		{rest: "pet~0summary/items", want: true},
		{rest: "Foo%20Bar", want: true},
		{rest: "a%2Fb", want: true},
		{rest: "a%2Fb/properties/id", want: true},
		{rest: "pet~1summary", want: false},
		{rest: "pet~1summary/items", want: false},
		{rest: "Foo%20Bar/items", want: true},
		{rest: "Paged%5BPet%5D", want: true},
		{rest: "Paged%5BPet%5D/items", want: true},
		{rest: "A%20~0B", want: true},
		{rest: "A%20~0B/items", want: true},
		{rest: "Missing", want: false},
		{rest: "Missing/properties/age", want: false},
		{rest: "pkg", want: false},
		{rest: "pkg/store", want: false},
		{rest: "properties/User", want: false},
		{rest: "Blank", want: false},
		{rest: "Blank/properties/age", want: false},
		{rest: "Bl%20nk", want: false},
		{rest: "bl~1nk", want: false},
		{rest: "", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.rest, func(t *testing.T) {
			assert.Equal(t, tt.want, holdsRefTarget(entries, tt.rest))
		})
	}
}

// TestStubFillsAnEntryWrittenWithNoValue holds the stub pass to adding a schema
// for an entry the document names and leaves blank.
func TestStubFillsAnEntryWrittenWithNoValue(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/A"}
components:
  schemas:
    A:
`
	parseResult, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)

	f := New()
	f.EnabledFixes = []FixType{FixTypeStubMissingRef}
	result, err := f.FixParsed(*parseResult)
	require.NoError(t, err)

	schemas := schemaNames(t, result.Document)
	assert.Equal(t, []string{"A"}, maputil.SortedKeys(schemas))
	assert.NotNil(t, schemas["A"])
	assert.Len(t, result.Fixes, 1)
}

// TestAMappingValueIsOneName holds a bare discriminator mapping value to being
// a schema name whatever it holds: a "/" in it starts no pointer.
func TestAMappingValueIsOneName(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /pets:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/Pet"}
components:
  schemas:
    Pet:
      type: object
      discriminator:
        propertyName: kind
        mapping:
          plain: "Dog<T>/properties/kind"
          deep: "#/components/schemas/Dog<T>/properties/kind"
      properties:
        kind: {type: string}
    Dog<T>:
      type: object
      properties:
        kind: {type: string}
`
	parseResult, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)

	f := New()
	f.EnabledFixes = []FixType{FixTypeRenamedGenericSchema}
	result, err := f.FixParsed(*parseResult)
	require.NoError(t, err)

	schemas := schemaNames(t, result.Document)
	require.Contains(t, schemas, "Pet")
	assert.Equal(t, map[string]string{
		"plain": "Dog<T>/properties/kind",
		"deep":  "#/components/schemas/Dog_T_/properties/kind",
	}, schemas["Pet"].Discriminator.Mapping)
}

func TestMissingRefName(t *testing.T) {
	entries := map[string]*parser.Schema{"Pet": {}}
	tests := []struct {
		name   string
		ref    string
		prefix string
		want   string
	}{
		{name: "held", ref: "#/components/schemas/Pet", prefix: "#/components/schemas/"},
		{name: "held, pointer into it", ref: "#/components/schemas/Pet/properties/id", prefix: "#/components/schemas/"},
		{name: "missing", ref: "#/components/schemas/Dog", prefix: "#/components/schemas/", want: "Dog"},
		{name: "missing, escaped", ref: "#/definitions/pkg~1Dog", prefix: "#/definitions/", want: "pkg/Dog"},
		{name: "missing, name as written", ref: "#/definitions/D%6Fg", prefix: "#/definitions/", want: "D%6Fg"},
		{name: "missing, encoded prefix", ref: "#%2Fdefinitions%2FD%6Fg", prefix: "#/definitions/", want: "Dog"},
		{name: "missing, encoded prefix and escaped", ref: "#%2Fdefinitions%2Fpkg~1Dog", prefix: "#/definitions/", want: "pkg/Dog"},
		{name: "missing, one token as written", ref: "#/definitions/Dog%2Fproperties%2Fx", prefix: "#/definitions/", want: "Dog%2Fproperties%2Fx"},
		{name: "missing, a pointer as written", ref: "#/definitions/Dog/properties/x", prefix: "#/definitions/", want: "Dog/properties/x"},
		// Read decoded as a whole, this leads into Dog, and no stub is reached by it.
		{name: "missing, encoded prefix, pointer past the name", ref: "#%2Fdefinitions%2FDog%2Fproperties%2Fx", prefix: "#/definitions/"},
		{name: "missing, encoded prefix, written pointer past the name", ref: "#%2Fdefinitions%2FDog/properties/x", prefix: "#/definitions/"},
		{name: "no name", ref: "#/components/schemas/", prefix: "#/components/schemas/"},
		{name: "another kind", ref: "#/components/responses/Dog", prefix: "#/components/schemas/"},
		{name: "another document", ref: "other.yaml#/components/schemas/Dog", prefix: "#/components/schemas/"},
		{name: "an escaped hash is no fragment", ref: "%23/components/schemas/Dog", prefix: "#/components/schemas/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, missingRefName(entries, tt.ref, tt.prefix))
		})
	}
}

// TestLookingUpADeepRefBuildsNoString holds the rename lookup, which runs for
// every $ref of a document, to reading a reference that is not renamed without
// allocating.
func TestLookingUpADeepRefBuildsNoString(t *testing.T) {
	renames := map[string]string{"#/components/schemas/Page<User>": "#/components/schemas/Page_User_"}
	for _, ref := range []string{
		"#/components/schemas/User",
		"#/components/schemas/User/properties/age",
		"#/components/responses/NotFound",
	} {
		allocs := testing.AllocsPerRun(100, func() {
			_, _ = lookupRenamedRef(ref, renames)
		})
		assert.Zero(t, allocs, ref)
	}
}

// TestARewrittenDeepRefIsOneString holds the rename to writing one string for
// every use of one reference, as a YAML alias gives one text to many places.
func TestARewrittenDeepRefIsOneString(t *testing.T) {
	renames := map[string]string{"#/components/schemas/Page<User>": "#/components/schemas/Page_User_"}
	ref := "#/components/schemas/Page<User>/properties/data"

	first, ok := lookupRenamedRef(ref, renames)
	require.True(t, ok)
	require.Equal(t, "#/components/schemas/Page_User_/properties/data", first)

	allocs := testing.AllocsPerRun(100, func() {
		again, _ := lookupRenamedRef(ref, renames)
		if again != first {
			panic("the second answer differs from the first")
		}
	})
	assert.Zero(t, allocs)
}

// TestAnAliasedRefIsReadOnce builds documents that write one long reference at
// many places, as a YAML alias allows for a few bytes each, and holds the prune
// and rename passes to working the reference out once, not once for each place.
func TestAnAliasedRefIsReadOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("builds large documents")
	}
	const (
		uses    = 2000
		refSize = 100_000
	)
	long := strings.Repeat("x", refSize)
	tests := []struct {
		name string
		fix  FixType
		// ref is the reference written at every place, and wantRef what the
		// fixed document holds there.
		ref     string
		wantRef string
	}{
		{
			name:    "rename, a pointer into a renamed schema",
			fix:     FixTypeRenamedGenericSchema,
			ref:     "#/definitions/Page[User]/properties/" + long,
			wantRef: "#/definitions/Page_User_/properties/" + long,
		},
		{
			name:    "rename, an encoded pointer into a schema that keeps its name",
			fix:     FixTypeRenamedGenericSchema,
			ref:     "#/definitions/H%6Flder%2Fproperties/" + long,
			wantRef: "#/definitions/H%6Flder%2Fproperties/" + long,
		},
		{
			name:    "rename, an encoded name no schema has",
			fix:     FixTypeRenamedGenericSchema,
			ref:     "#/definitions/%41" + long,
			wantRef: "#/definitions/%41" + long,
		},
		{
			name:    "prune, an encoded name before a pointer that cannot be decoded",
			fix:     FixTypePrunedUnusedSchema,
			ref:     "#/definitions/%41" + long + "%2Fq/%zz",
			wantRef: "#/definitions/%41" + long + "%2Fq/%zz",
		},
		{
			name:    "prune, an encoded pointer",
			fix:     FixTypePrunedUnusedSchema,
			ref:     "#/definitions/H%6Flder%2Fproperties/" + long,
			wantRef: "#/definitions/H%6Flder%2Fproperties/" + long,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var spec strings.Builder
			spec.WriteString("swagger: \"2.0\"\ninfo: {title: t, version: \"1\"}\n")
			spec.WriteString("x-ref: &ref \"" + tt.ref + "\"\n")
			spec.WriteString("paths:\n  /a:\n    get:\n      responses:\n        \"200\":\n          description: ok\n")
			spec.WriteString("          schema: {$ref: \"#/definitions/Holder\"}\n")
			spec.WriteString("definitions:\n  Page[User]: {type: object}\n  Holder:\n    type: object\n    properties:\n")
			for i := range uses {
				fmt.Fprintf(&spec, "      p%d: {$ref: *ref}\n", i)
			}
			parseResult, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec.String())))
			require.NoError(t, err)

			f := New()
			f.EnabledFixes = []FixType{tt.fix}
			f.MutableInput = true

			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			result, err := f.FixParsed(*parseResult)
			runtime.ReadMemStats(&after)
			require.NoError(t, err)

			holder := schemaNames(t, result.Document)["Holder"]
			require.NotNil(t, holder)
			require.Len(t, holder.Properties, uses)
			for name, property := range holder.Properties {
				require.Equal(t, tt.wantRef, property.Ref, name)
			}
			// A string for each use would be uses times refSize, 200 MB.
			assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(30*refSize))
		})
	}
}

// TestARememberedRewriteAnswersOnlyItsOwnRef holds a rewritten pointer kept in
// the rename map to answering for the reference it was worked out for and no
// other, in whichever order the references are read.
func TestARememberedRewriteAnswersOnlyItsOwnRef(t *testing.T) {
	want := map[string]string{
		// The second begins with the first, and the third decodes to the fourth.
		"#/definitions/A[x]%2Fproperties%2Fid":              "#/definitions/A_x_/properties/id",
		"#/definitions/A[x]%2Fproperties%2Fid/properties/n": "#/definitions/A_x_/properties/id/properties/n",
		"#/definitions/A%5Bx%5D/properties/%69d":            "#/definitions/A_x_/properties/id",
		"#/definitions/A[x]/properties/id":                  "#/definitions/A_x_/properties/id",
	}
	refs := maputil.SortedKeys(want)
	for _, order := range [][]string{refs, {refs[3], refs[2], refs[1], refs[0]}} {
		renames := map[string]string{"#/definitions/A[x]": "#/definitions/A_x_"}
		// Twice, so that every reference is read with every other remembered.
		for range 2 {
			for _, ref := range order {
				got, ok := lookupRenamedRef(ref, renames)
				require.True(t, ok, ref)
				assert.Equal(t, want[ref], got, ref)
			}
		}
	}
}

// TestAMappingValueNamingAKeptSchemaStands holds a bare mapping value that
// names a schema which keeps its name to staying as it is.
func TestAMappingValueNamingAKeptSchemaStands(t *testing.T) {
	doc := &parser.OAS2Document{}
	refRenames := buildRefRenameMap(map[string]string{"Page[User]": "Page_User_"}, []string{"pkg/Pet", "Plain"}, doc)

	for _, value := range []string{"pkg/Pet", "#/definitions/pkg/Pet", "#/definitions/pkg~1Pet", "Plain", "Other"} {
		_, ok := lookupRenamedMappingValue(value, refRenames)
		assert.False(t, ok, value)
	}
	got, ok := lookupRenamedMappingValue("Page[User]", refRenames)
	require.True(t, ok)
	assert.Equal(t, "Page_User_", got)

	// A value that is what a renamed schema's name decodes to follows it too.
	refRenames = buildRefRenameMap(map[string]string{"%5B%41": "Literal"}, nil, doc)
	for _, value := range []string{"[A", "%5B%41", "%5BA"} {
		got, ok = lookupRenamedMappingValue(value, refRenames)
		require.True(t, ok, value)
		assert.Equal(t, "Literal", got, value)
	}
}

// TestARenameReadsACutNameAsTheValidatorDoes holds the two readings of a
// pointer that goes on past a name to the names [pathutil.ResolvePointer] gives
// them: before a "/" the name as written, with only "~1" and "~0" undone, and
// then the name decoded.
func TestARenameReadsACutNameAsTheValidatorDoes(t *testing.T) {
	tests := []struct {
		name    string
		renames map[string]string
		kept    []string
		ref     string
		want    string // empty: the reference stands
	}{
		{
			name:    "a decoded cut names a kept schema, though the token decodes to a renamed one",
			renames: map[string]string{"pkg/properties/a<b": "Renamed"},
			kept:    []string{"pkg"},
			ref:     "#/definitions/pkg%2Fproperties%2Fa%3Cb/properties/x",
		},
		{
			name:    "an escaped slash is undone before the name is looked up",
			renames: map[string]string{"a/b[": "Slash", "a~1b[": "Literal"},
			ref:     "#/definitions/a~1b[/properties/x",
			want:    "#/definitions/Slash/properties/x",
		},
		{
			name:    "an escaped tilde is undone before the name is looked up",
			renames: map[string]string{"a~b[": "Tilde", "a~0b[": "Literal"},
			ref:     "#/definitions/a~0b[/properties/x",
			want:    "#/definitions/Tilde/properties/x",
		},
		{
			name:    "before a slash the name as written comes first",
			renames: map[string]string{"A%41[": "Literal", "AA[": "Decoded"},
			ref:     "#/definitions/A%41[/properties/x",
			want:    "#/definitions/Literal/properties/x",
		},
		{
			name:    "before an encoded slash the name is decoded",
			renames: map[string]string{"A%41[": "Literal", "AA[": "Decoded"},
			ref:     "#/definitions/A%41[%2Fproperties%2Fx",
			want:    "#/definitions/Decoded/properties/x",
		},
		{
			name:    "before a slash a name only the decoding finds is followed",
			renames: map[string]string{"AA[": "Decoded"},
			ref:     "#/definitions/A%41[/properties/x",
			want:    "#/definitions/Decoded/properties/x",
		},
		{
			name:    "a schema whose name only decodes to the cut name is not led into",
			renames: map[string]string{"%5B%41": "Literal"},
			ref:     "#/definitions/%5B%41%2Fproperties%2Fx",
		},
		{
			name:    "nor is it before a slash",
			renames: map[string]string{"%5B%41": "Literal"},
			ref:     "#/definitions/[A/properties/x",
		},
		{
			name:    "a reference that is the decoded spelling as a whole still follows it",
			renames: map[string]string{"%5B%41": "Literal"},
			ref:     "#/definitions/[A",
			want:    "#/definitions/Literal",
		},
		{
			name:    "so does one that decodes to it",
			renames: map[string]string{"%5B%41": "Literal"},
			ref:     "#/definitions/%5BA",
			want:    "#/definitions/Literal",
		},
		{
			name:    "an encoded prefix before a name written as it is called",
			renames: map[string]string{"A[": "Renamed"},
			ref:     "#%2Fdefinitions%2FA[%2Fproperties%2Fx",
			want:    "#/definitions/Renamed/properties/x",
		},
		{
			name:    "an encoded prefix is never read as written",
			renames: map[string]string{"A%41[": "Literal", "AA[": "Decoded"},
			ref:     "#%2Fdefinitions%2FA%41[/properties/x",
			want:    "#/definitions/Decoded/properties/x",
		},
		{
			name:    "an encoded prefix",
			renames: map[string]string{"a/b[": "Slash", "a~1b[": "Literal"},
			ref:     "#%2Fdefinitions%2Fa~1b[%2Fproperties%2Fx",
			want:    "#/definitions/Slash/properties/x",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			refRenames := buildRefRenameMap(tt.renames, tt.kept, &parser.OAS2Document{})
			// Twice: the second answer is the remembered one.
			for range 2 {
				got, ok := lookupRenamedRef(tt.ref, refRenames)
				assert.Equal(t, tt.want != "", ok)
				assert.Equal(t, tt.want, got)
			}
		})
	}
}

// TestMissingRefNamesAreDecidedBeforeAnyStubIsAdded holds what is stubbed to
// the document as it was given: a stub added in the run is not an entry another
// reference is then taken to lead into, which would make the stubs depend on
// the order the references sort in.
func TestMissingRefNamesAreDecidedBeforeAnyStubIsAdded(t *testing.T) {
	spec := `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /p:
    get:
      responses:
        "200":
          description: ok
          schema:
            type: object
            properties:
              a: {$ref: "#/definitions/Pet"}
              b: {$ref: "#/definitions/P%65t%2Fproperties%2Fx"}
              c: {$ref: "#/definitions/Pet%2Fproperties%2Fx"}
              d: {$ref: "#%2Fdefinitions%2FPet"}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(FixTypeStubMissingRef))
	require.NoError(t, err)

	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	assert.Equal(t,
		[]string{"P%65t%2Fproperties%2Fx", "Pet", "Pet%2Fproperties%2Fx"},
		maputil.SortedKeys(doc.Definitions))
	assert.Equal(t, 3, result.FixCount)
}

// TestARenamedDecodedRefKeepsItsTarget holds a reference whose schema is found
// only by decoding to the property it led to. Read decoded, its "%69d" is "id";
// behind a new name that is found as written, the same text would be the
// property called "%69d".
func TestARenamedDecodedRefKeepsItsTarget(t *testing.T) {
	spec := `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/Page%3CUser%3E/properties/%69d"}
components:
  schemas:
    Page<User>:
      type: object
      properties:
        id: {type: string, description: wanted}
        "%69d": {type: integer, description: twin}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(FixTypeRenamedGenericSchema))
	require.NoError(t, err)

	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)
	ref := doc.Paths["/p"].Get.Responses.Codes["200"].Content["application/json"].Schema.Ref
	assert.Equal(t, "#/components/schemas/Page_User_/properties/id", ref)

	// A rest that cannot be decoded is kept as it was written.
	renames := map[string]string{"#/definitions/A[x]": "#/definitions/A_x_"}
	got, ok := lookupRenamedRef("#/definitions/A%5Bx%5D/properties/%zz", renames)
	require.True(t, ok)
	assert.Equal(t, "#/definitions/A_x_/properties/%zz", got)
	// So is a rest that holds a percent sign once decoded: written decoded,
	// "%2569d" would be "%69d", which is read as "id" where no property is
	// called "%69d".
	for _, rest := range []string{"/properties/%2569d", "/properties/50%25", "/properties/o%252Fproperties"} {
		got, ok = lookupRenamedRef("#/definitions/A%5Bx%5D"+rest, renames)
		require.True(t, ok, rest)
		assert.Equal(t, "#/definitions/A_x_"+rest, got)
	}
	// A name found as written leaves the rest as written.
	got, ok = lookupRenamedRef("#/definitions/A[x]/properties/%69d", renames)
	require.True(t, ok)
	assert.Equal(t, "#/definitions/A_x_/properties/%69d", got)
}
