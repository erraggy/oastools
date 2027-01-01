package fixer

import (
	"encoding/json"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/pathutil"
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
			assert.Equal(t, tt.want, holdsRefTarget(entries, tt.rest, true))
		})
	}

	// Behind an encoded prefix only the decoded names count, as the whole
	// reference is then read decoded.
	for rest, want := range map[string]bool{
		"User":                       true,
		"User/properties/age":        true,
		"User%2Fproperties%2Fage":    true,
		"Us%65r":                     true,
		"Us%65r/properties/age":      true,
		"Paged%5BPet%5D":             true,
		"pkg%2Fstore.Pet":            true,
		"pkg/store.Pet":              true,
		"pet~0summary":               true,
		"Foo%2520Bar":                true,
		"Foo%2520Bar/items":          true,
		"Foo%20Bar":                  false,
		"Foo%20Bar/items":            false,
		"Foo%20Bar%2Fitems":          false,
		"a%2Fb":                      false,
		"a%2Fb/properties/id":        false,
		"A%20~0B":                    false,
		"Missing":                    false,
		"Bl%61nk":                    false,
		"Bl%61nk%2Fproperties%2Fage": false,
	} {
		assert.Equal(t, want, holdsRefTarget(entries, rest, false), rest)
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

// renameMapOf returns a rename map of refs and schemas with nothing looked up
// in it yet.
func renameMapOf(refs map[string]string, schemas map[string]*parser.Schema) refRenameMap {
	return refRenameMap{refs: refs, answers: map[string]string{}, mappings: map[string]string{}, schemas: schemas}
}

// TestLookingUpADeepRefBuildsNoString holds the rename lookup, which runs for
// every $ref of a document, to reading a reference that is not renamed without
// allocating once its answer is remembered.
func TestLookingUpADeepRefBuildsNoString(t *testing.T) {
	renames := renameMapOf(map[string]string{"#/components/schemas/Page<User>": "#/components/schemas/Page_User_"}, nil)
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
	renames := renameMapOf(
		map[string]string{"#/components/schemas/Page<User>": "#/components/schemas/Page_User_"},
		map[string]*parser.Schema{"Page<User>": {Properties: map[string]*parser.Schema{"data": {}}}},
	)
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
		renames := renameMapOf(
			map[string]string{"#/definitions/A[x]": "#/definitions/A_x_"},
			map[string]*parser.Schema{"A[x]": {Properties: map[string]*parser.Schema{
				"id": {Properties: map[string]*parser.Schema{"n": {}}},
			}}},
		)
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
			// Every schema holds the member the references go on to, so the
			// names alone decide.
			doc := &parser.OAS2Document{Definitions: map[string]*parser.Schema{}}
			for _, name := range tt.kept {
				doc.Definitions[name] = &parser.Schema{Properties: map[string]*parser.Schema{"x": {}}}
			}
			for _, newName := range tt.renames {
				doc.Definitions[newName] = &parser.Schema{Properties: map[string]*parser.Schema{"x": {}}}
			}
			refRenames := buildRefRenameMap(tt.renames, tt.kept, doc)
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

	target, found := resolvedRef(t, result.Document, ref)
	require.True(t, found)
	assert.Equal(t, "wanted", target["description"])
}

// resolvedRef returns what ref leads to in doc as it is written, read as
// [pathutil.ResolvePointer] reads it, which is how validate reads it.
func resolvedRefValue(t *testing.T, doc any, ref string) (any, bool) {
	t.Helper()
	written, err := json.Marshal(doc)
	require.NoError(t, err)
	var root map[string]any
	require.NoError(t, json.Unmarshal(written, &root))
	return pathutil.ResolvePointer(root, ref)
}

func resolvedRef(t *testing.T, doc any, ref string) (map[string]any, bool) {
	t.Helper()
	target, found := resolvedRefValue(t, doc, ref)
	if !found {
		return nil, false
	}
	object, isObject := target.(map[string]any)
	if !isObject {
		// Found, and no object to tell from another by its description.
		return map[string]any{}, true
	}
	return object, true
}

// TestARenameKeepsADeepRefOnItsTarget holds a reference that goes on past a
// schema's name to what it led to before the rename: the same value where it
// led somewhere, and nothing where it led nowhere. Each case is checked by
// resolving the reference in the document given and in the document returned,
// never by the text of the reference.
func TestARenameKeepsADeepRefOnItsTarget(t *testing.T) {
	tests := []struct {
		name          string
		ref           string
		schemas       string
		want          string // the description of the target, or empty for none
		wantRef       string // the reference written, where the target does not say
		wantEmptyEnum bool   // resolve the actual empty array, not just a non-object target
	}{
		{
			name: "a field the schema as written leaves out gives way to the decoded name",
			ref:  "#/components/schemas/Pet%41/items",
			schemas: `
    "Pet%41": {type: array}
    PetA: {type: array, items: {description: wanted}}`,
			want: "wanted",
		},
		{
			name: "a field written though it is empty comes first",
			ref:  "#/components/schemas/Pet%41/discriminator/propertyName",
			schemas: `
    "Pet%41": {type: object, discriminator: {mapping: {a: b}}}
    PetA: {type: object, discriminator: {propertyName: kind}}`,
			want:    "a string, which has no description",
			wantRef: "#/components/schemas/Pet_41/discriminator/propertyName",
		},
		{
			name: "below a date, which is written as a string",
			ref:  "#/components/schemas/Page<User>/default/x",
			schemas: `
    "Page<User>": {type: string, default: 2020-01-01}`,
		},
		{
			name: "a name with a tilde that escapes nothing is no pointer",
			ref:  "#/components/schemas/a~b/properties/id",
			schemas: `
    a~b: {type: object, properties: {id: {description: other}}}`,
		},
		{
			name: "nor is one that decodes to such a name",
			ref:  "#/components/schemas/a%7Eb/properties/%69d",
			schemas: `
    a~b: {type: object, properties: {id: {description: other}}}`,
		},
		{
			name: "a name that cannot be decoded has no decoded reading",
			ref:  "#/components/schemas/Bad%zz/properties/%69d",
			schemas: `
    "Bad%zz": {type: object, properties: {id: {description: other}}}`,
		},
		{
			name: "a missing member under a name that decodes to no schema follows the rename",
			ref:  "#/components/schemas/Pet%41/properties/missing",
			schemas: `
    "Pet%41": {type: object, properties: {id: {description: other}}}`,
			wantRef: "#/components/schemas/Pet_41/properties/missing",
		},
		{
			name: "a missing member under a decoded name follows the rename",
			ref:  "#/components/schemas/Page%3CUser%3E/properties/%6Dissing",
			schemas: `
    "Page<User>": {type: object, properties: {id: {description: other}}}`,
			wantRef: "#/components/schemas/Page_User_/properties/missing",
		},
		{
			name: "a name as written whose schema lacks the member gives way to the decoded name",
			ref:  "#/components/schemas/Pet%41/properties/id",
			schemas: `
    "Pet%41": {type: object, properties: {name: {description: other}}}
    PetA: {type: object, properties: {id: {description: wanted}}}`,
			want: "wanted",
		},
		{
			name: "a name as written whose schema has the member comes first",
			ref:  "#/components/schemas/Pet%41/properties/id",
			schemas: `
    "Pet%41": {type: object, properties: {id: {description: wanted}}}
    PetA: {type: object, properties: {id: {description: other}}}`,
			want: "wanted",
		},
		{
			name: "neither name's schema has the member",
			ref:  "#/components/schemas/Pet%41/properties/id",
			schemas: `
    "Pet%41": {type: object, properties: {name: {description: other}}}
    PetA: {type: object, properties: {name: {description: other}}}`,
		},
		{
			name: "a decoded rest that holds a percent sign, beside a member spelled as the rest is written",
			ref:  "#/components/schemas/Page%3CUser%3E/properties/50%25",
			schemas: `
    "Page<User>": {type: object, properties: {"50%": {description: wanted}, "50%25": {description: other}}}`,
			want: "wanted",
		},
		{
			name: "a rest that decodes to a member spelled with a percent sign",
			ref:  "#/components/schemas/Page%3CUser%3E/properties/%2569d",
			schemas: `
    "Page<User>": {type: object, properties: {"%69d": {description: wanted}, id: {description: other}}}`,
			want: "wanted",
			// As written, so that a reader that decodes before it looks, and
			// only then, finds the same member.
			wantRef: "#/components/schemas/Page_User_/properties/%2569d",
		},
		{
			name: "the same behind an encoded slash, which becomes a slash",
			ref:  "#/components/schemas/Page%3CUser%3E%2Fproperties%2F%2569d",
			schemas: `
    "Page<User>": {type: object, properties: {"%69d": {description: wanted}, id: {description: other}}}`,
			want:    "wanted",
			wantRef: "#/components/schemas/Page_User_/properties%2F%2569d",
		},
		{
			name: "a rest that leads nowhere decoded once, beside members it names as written and decoded twice",
			ref:  "#/components/schemas/Page%3CUser%3E/properties/%2569d",
			schemas: `
    "Page<User>": {type: object, properties: {"%2569d": {description: other}, id: {description: other}}}`,
		},
		{
			name: "an empty list, which is written, keeps the as-written name",
			ref:  "#/components/schemas/Pet%41/enum",
			schemas: `
    "Pet%41": {type: object, enum: []}
    PetA: {type: object, enum: [other]}`,
			want:          "a list, which has no description",
			wantRef:       "#/components/schemas/Pet_41/enum",
			wantEmptyEnum: true,
		},
		{
			name: "an empty list below a member the rest names decoded, beside one it names as written",
			ref:  "#/components/schemas/Page%3CUser%3E/properties/%2569d/enum",
			schemas: `
    "Page<User>": {type: object, properties: {"%69d": {enum: []}, "%2569d": {enum: [alternative]}, id: {enum: [other]}}}`,
			want:          "a list, which has no description",
			wantRef:       "#/components/schemas/Page_User_/properties/%69d/enum",
			wantEmptyEnum: true,
		},
		{
			name: "a rest that would lead somewhere only decoded twice",
			ref:  "#/components/schemas/Page%3CUser%3E/properties/%2569d",
			schemas: `
    "Page<User>": {type: object, properties: {id: {description: other}}}`,
		},
		{
			name: "a rest that cannot be decoded, beside a member spelled as it is written",
			ref:  "#/components/schemas/Page%3CUser%3E/properties/%zz",
			schemas: `
    "Page<User>": {type: object, properties: {"%zz": {description: other}}}`,
		},
		{
			name: "a name as written before a rest only decoding finds",
			ref:  "#/components/schemas/Page<User>/properties/%69d",
			schemas: `
    "Page<User>": {type: object, properties: {id: {description: wanted}}}`,
			want: "wanted",
		},
		{
			name: "a rest found as written comes before the same rest decoded",
			ref:  "#/components/schemas/Page<User>/properties/%69d",
			schemas: `
    "Page<User>": {type: object, properties: {"%69d": {description: wanted}, id: {description: other}}}`,
			want: "wanted",
		},
		{
			name: "a rest only the renamed schema would hold decoded, under a name that decodes to another",
			ref:  "#/components/schemas/Pet%41/properties/%69d",
			schemas: `
    "Pet%41": {type: object, properties: {id: {description: other}}}
    PetA: {type: object, properties: {name: {description: other}}}`,
		},
		{
			name: "a member that is missing",
			ref:  "#/components/schemas/Page<User>/properties/missing",
			schemas: `
    "Page<User>": {type: object, properties: {id: {description: other}}}`,
		},
		{
			name: "through a list, a tuple and an extension",
			ref:  "#/components/schemas/Page<User>/allOf/1/items/x-kept/0/deep",
			schemas: `
    "Page<User>":
      allOf:
        - {type: object}
        - type: array
          items:
            x-kept: [{deep: {description: wanted}}]`,
			want: "wanted",
		},
		{
			name: "past the end of a list",
			ref:  "#/components/schemas/Page<User>/allOf/2",
			schemas: `
    "Page<User>": {allOf: [{description: other}, {description: other}]}`,
		},
		{
			name: "into a schema written as a boolean",
			ref:  "#/components/schemas/Page<User>/additionalProperties/properties",
			schemas: `
    "Page<User>": {type: object, additionalProperties: false}`,
		},
		{
			name: "a member whose name holds an escaped slash",
			ref:  "#/components/schemas/Page<User>/properties/a~1b",
			schemas: `
    "Page<User>": {type: object, properties: {a/b: {description: wanted}}}`,
			want: "wanted",
		},
		{
			name: "a tilde that escapes nothing",
			ref:  "#/components/schemas/Page<User>/properties/a~b",
			schemas: `
    "Page<User>": {type: object, properties: {a~b: {description: other}}}`,
		},
		{
			name: "a pointer into a schema, beside a schema called all of what it says",
			ref:  "#/components/schemas/User/properties/data",
			schemas: `
    User: {type: object, properties: {data: {description: wanted}}}
    User/properties/data: {description: other}`,
			want:    "wanted",
			wantRef: "#/components/schemas/User/properties/data",
		},
		{
			name: "the same into a schema that is renamed",
			ref:  "#/components/schemas/Page<User>/properties/data",
			schemas: `
    "Page<User>": {type: object, properties: {data: {description: wanted}}}
    "Page<User>/properties/data": {description: other}`,
			want: "wanted",
		},
		{
			name: "the same read decoded",
			ref:  "#/components/schemas/Us%65r%2Fproperties%2Fdata",
			schemas: `
    User: {type: object, properties: {data: {description: wanted}}}
    User/properties/data: {description: other}`,
			want: "wanted",
		},
		{
			name: "an escaped slash is the name's, beside a name that holds the escape",
			ref:  "#/components/schemas/a~1b",
			schemas: `
    a/b: {description: wanted}
    a~1b: {description: other}`,
			want: "wanted",
		},
		{
			name: "an escaped tilde the same",
			ref:  "#/components/schemas/a~0b",
			schemas: `
    a~b: {description: wanted}
    a~0b: {description: other}`,
			want: "wanted",
		},
		{
			name: "an escape beside a percent sign that is the name's own",
			ref:  "#/components/schemas/%7E1~01",
			schemas: `
    "%7E1~1": {description: wanted}`,
			want: "wanted",
		},
		{
			name: "a name as written comes before what it decodes to",
			ref:  "#/components/schemas/Pet%41",
			schemas: `
    "Pet%41": {description: wanted}
    PetA: {description: other}`,
			want: "wanted",
		},
		{
			name: "behind an encoded prefix only what it decodes to counts",
			ref:  "#%2Fcomponents%2Fschemas%2FPet%41",
			schemas: `
    "Pet%41": {description: other}
    PetA: {description: wanted}`,
			want: "wanted",
		},
		{
			name: "an empty examples list beside an extension is written nowhere, so the decoded name has it",
			ref:  "#/components/schemas/Pet%41/examples",
			schemas: `
    "Pet%41": {type: string, examples: [], x-kept: 1}
    PetA: {type: string, examples: [one]}`,
			want:    "a list, which has no description",
			wantRef: "#/components/schemas/Pet%41/examples",
		},
		{
			name: "and with no other schema it leads nowhere before and after",
			ref:  "#/components/schemas/Pet%41/examples",
			schemas: `
    "Pet%41": {type: string, examples: [], x-kept: 1}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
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
              schema: {$ref: "` + tt.ref + `"}
components:
  schemas:` + tt.schemas + "\n"
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
			require.NoError(t, err)
			before, found := resolvedRef(t, parsed.Document, tt.ref)
			require.Equal(t, tt.want != "", found, "the document given")
			if len(before) > 0 {
				require.Equal(t, tt.want, before["description"])
			}
			if tt.wantEmptyEnum {
				value, found := resolvedRefValue(t, parsed.Document, tt.ref)
				require.True(t, found)
				require.Equal(t, []any{}, value)
			}

			result, err := FixWithOptions(WithParsed(*parsed), WithEnabledFixes(FixTypeRenamedGenericSchema))
			require.NoError(t, err)
			require.Positive(t, result.FixCount)

			doc, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)
			ref := doc.Paths["/p"].Get.Responses.Codes["200"].Content["application/json"].Schema.Ref
			after, found := resolvedRef(t, doc, ref)
			assert.Equal(t, tt.want != "", found, ref)
			assert.Equal(t, before, after, ref)
			if tt.wantEmptyEnum {
				value, found := resolvedRefValue(t, doc, ref)
				require.True(t, found)
				assert.Equal(t, []any{}, value)
			}
			if tt.wantRef != "" {
				assert.Equal(t, tt.wantRef, ref)
			}
		})
	}
}

// TestAnEmptyListOrMapIsHeldWhereItIsWritten sets each list and map a schema
// can reach, in turn, to an empty one that is not nil, with and without an
// extension beside it, and holds the walk to what the JSON writer writes: the
// writer has its own rule for each field, and a tag does not say which.
func TestAnEmptyListOrMapIsHeldWhereItIsWritten(t *testing.T) {
	seen := map[reflect.Type]bool{}
	checked := 0
	var visit func(reflect.Type)
	visit = func(typ reflect.Type) {
		for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Map {
			typ = typ.Elem()
		}
		if typ.Kind() != reflect.Struct || seen[typ] || typ.PkgPath() != reflect.TypeFor[parser.Schema]().PkgPath() {
			return
		}
		seen[typ] = true
		fields := writtenFields(typ)
		for _, name := range maputil.SortedKeys(fields.byName) {
			field := fields.byName[name]
			fieldType := typ.Field(field.index).Type
			visit(fieldType)
			if fieldType.Kind() != reflect.Slice && fieldType.Kind() != reflect.Map {
				continue
			}
			for _, extension := range []bool{false, true} {
				if extension && fields.extra < 0 {
					continue
				}
				held := reflect.New(typ)
				if fieldType.Kind() == reflect.Slice {
					held.Elem().Field(field.index).Set(reflect.MakeSlice(fieldType, 0, 0))
				} else {
					held.Elem().Field(field.index).Set(reflect.MakeMap(fieldType))
				}
				if extension {
					held.Elem().Field(fields.extra).Set(reflect.ValueOf(map[string]any{"x-kept": 1}))
				}
				text, err := json.Marshal(held.Interface())
				require.NoError(t, err)
				var written map[string]any
				require.NoError(t, json.Unmarshal(text, &written))
				_, isWritten := written[name]
				_, isHeld := member(held.Elem(), name)
				assert.Equal(t, isWritten, isHeld, "%s.%s, extension beside it: %v", typ.Name(), name, extension)
				checked++
			}
		}
	}
	visit(reflect.TypeFor[parser.Schema]())
	assert.Greater(t, checked, 20, "the lists and maps of a schema and of what it holds")
}

// TestLeadsInsideFindsEveryWrittenMember holds the walk the rename makes inside
// a schema to the document as it is written: every pointer that leads somewhere
// in a schema's JSON leads somewhere in the schema as it is held, and nothing
// is found below a value written as a scalar, for each schema of four committed
// documents and for one that holds the shapes they lack: values of every kind
// in fields that take any, extensions, and fields written though empty.
func TestLeadsInsideFindsEveryWrittenMember(t *testing.T) {
	inline := `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Every:
      $id: https://example.com/every
      $defs: {inner: {type: string, x-inner: {a: [1, {b: null}]}}}
      type: [object, "null"]
      enum: [{a: 1}, [2, 3], null, 2020-01-01]
      const: {deep: {deeper: [true]}}
      default: {a: {b: 1}}
      examples: [{a: 1}]
      required: [a]
      dependentRequired: {a: [b, c]}
      dependentSchemas: {a: {type: object}}
      patternProperties: {"^x": {type: string}}
      properties:
        "": {description: the empty name}
        a/b: {description: a slash}
        a~b: {description: a tilde}
        tuple: {type: array, prefixItems: [{type: string}, false], items: true, contains: {type: string}}
      additionalProperties: {type: string}
      unevaluatedProperties: false
      propertyNames: {pattern: "^[a-z]"}
      if: {type: object}
      then: {type: object}
      else: {not: {type: string}}
      allOf: [{type: object}]
      anyOf: [true, {type: object}]
      oneOf:
        - {type: object, discriminator: {propertyName: kind, mapping: {a: "#/components/schemas/Every"}, x-d: {k: 1}}}
        - {type: object, discriminator: {mapping: {a: "#/components/schemas/Every"}}}
        - {type: object, externalDocs: {description: no url}}
      xml: {name: every, x-xml: [1]}
      externalDocs: {url: https://example.com, x-docs: {k: 1}}
      contentSchema: {type: string}
      x-extension: {list: [{k: v}], text: t, when: 2020-01-01}
      unknownKeyword: {k: [1, 2]}
`
	sources := []parser.Option{
		parser.WithBytes([]byte(inline)),
		parser.WithFilePath("../testdata/discriminator-2.0.yaml"),
		parser.WithFilePath("../testdata/circular-schema.yaml"),
		parser.WithFilePath("../testdata/corpus/vendored/petstore-swagger.json"),
		parser.WithFilePath("../testdata/bench/large-oas3.yaml"),
	}
	checked := 0
	for _, source := range sources {
		parsed, err := parser.ParseWithOptions(source)
		require.NoError(t, err)
		accessor := parsed.AsAccessor()
		require.NotNil(t, accessor)
		for _, name := range maputil.SortedKeys(accessor.GetSchemas()) {
			schema := accessor.GetSchemas()[name]
			written, err := json.Marshal(schema)
			require.NoError(t, err)
			var root any
			require.NoError(t, json.Unmarshal(written, &root))
			renames := refRenameMap{schemas: map[string]*parser.Schema{name: schema}}
			var walk func(at any, pointer string)
			walk = func(at any, pointer string) {
				if pointer != "" {
					checked++
					if !renames.leads(name, pointer) {
						assert.Fail(t, "a written member is not found", "%s: %s", name, pointer)
					}
				}
				switch node := at.(type) {
				case map[string]any:
					for _, key := range maputil.SortedKeys(node) {
						walk(node[key], pointer+"/"+pathutil.EscapeRefToken(key))
					}
				case []any:
					for i, item := range node {
						walk(item, fmt.Sprintf("%s/%d", pointer, i))
					}
					assert.False(t, renames.leads(name, fmt.Sprintf("%s/%d", pointer, len(node))), "%s: past the end of %s", name, pointer)
				default:
					// Nothing is below a value written as a scalar, whatever holds it.
					for _, below := range []string{"/x", "/0", "/propertyName", "/-", "/"} {
						assert.False(t, renames.leads(name, pointer+below), "%s: %s", name, pointer+below)
					}
				}
				assert.False(t, renames.leads(name, pointer+"/x-no-such-member"), "%s: %s", name, pointer)
				assert.False(t, renames.leads(name, pointer+"/-"), "%s: %s/-", name, pointer)
			}
			walk(root, "")
			assert.False(t, renames.leads(name, "/x-no-such-member"), name)
		}
	}
	assert.Greater(t, checked, 1000)

	// A value built in Go can point at itself, which no document does. The
	// walk gives up on it and returns.
	var loop any
	loop = &loop
	renames := refRenameMap{schemas: map[string]*parser.Schema{"Loop": {Extra: map[string]any{"x-loop": loop}}}}
	assert.True(t, renames.leads("Loop", "/x-loop"))
	assert.False(t, renames.leads("Loop", "/x-loop/a"))

	// Nor does a parsed document hold these: a key of Extra that a field has
	// too, which the writer lets replace the field, a schema written as a
	// boolean that has keywords set, and a map keyed by anything but text,
	// which is not looked into.
	no := false
	renames = refRenameMap{schemas: map[string]*parser.Schema{
		"Shadow": {Extra: map[string]any{"title": map[string]any{"a": 1}, "x-ints": map[int]any{1: 1}}},
		"Bool":   {BoolForm: &no, Properties: map[string]*parser.Schema{"id": {}}},
	}}
	assert.True(t, renames.leads("Shadow", "/title/a"))
	assert.NotPanics(t, func() { renames.leads("Shadow", "/x-ints/1") })
	assert.False(t, renames.leads("Bool", "/properties"))

	// Explicitly empty collections are written and reachable regardless of
	// extensions, but omitted collections or members past their end are not.
	renames = refRenameMap{schemas: map[string]*parser.Schema{
		"Bare":        {Enum: []any{}, Properties: map[string]*parser.Schema{}},
		"Extra":       {Enum: []any{}, Properties: map[string]*parser.Schema{}, Extra: map[string]any{"x-a": 1}},
		"Absent":      {},
		"AbsentExtra": {Extra: map[string]any{"x-a": 1}},
	}}
	for name, written := range map[string]bool{"Bare": true, "Extra": true, "Absent": false, "AbsentExtra": false} {
		for _, field := range []string{"enum", "properties"} {
			held, err := json.Marshal(renames.schemas[name])
			require.NoError(t, err)
			assert.Equal(t, written, strings.Contains(string(held), `"`+field+`"`), "%s as written: %s", name, field)
			assert.Equal(t, written, renames.leads(name, "/"+field), "%s: %s", name, field)
		}
		assert.False(t, renames.leads(name, "/enum/0"))
		assert.False(t, renames.leads(name, "/properties/missing"))
	}

	// A struct from elsewhere is read by its tags alone: fields called as the
	// parser calls its own are fields like any other.
	type foreign struct {
		Extra      map[string]any `json:"more"`
		StringForm bool           `json:"form"`
		Inner      map[string]any `json:"inner"`
		Bare       map[string]any
		Unnamed    map[string]any `json:",omitempty"`
		Hidden     map[string]any `json:"-"`
		Empty      map[string]any `json:"empty,omitempty"`
	}
	type marked struct {
		StringForm bool           `json:"-"`
		BoolForm   bool           `json:"-"`
		ID         map[string]any `json:"id"`
	}
	one := map[string]any{"a": 1}
	renames = refRenameMap{schemas: map[string]*parser.Schema{"Foreign": {Extra: map[string]any{
		"x-f": foreign{Extra: map[string]any{"in": 1}, StringForm: true, Inner: one, Bare: one, Unnamed: one, Hidden: one, Empty: map[string]any{}},
		"x-m": marked{StringForm: true, BoolForm: true, ID: one},
	}}}}
	assert.True(t, renames.leads("Foreign", "/x-f/more/in"))
	assert.False(t, renames.leads("Foreign", "/x-f/in"))
	for _, written := range []string{"/x-f/inner/a", "/x-f/Bare/a", "/x-f/Unnamed/a", "/x-m/id/a"} {
		assert.True(t, renames.leads("Foreign", written), written)
	}
	for _, unwritten := range []string{"/x-f/Hidden", "/x-f/empty", "/x-m/StringForm"} {
		assert.False(t, renames.leads("Foreign", unwritten), unwritten)
	}
}
