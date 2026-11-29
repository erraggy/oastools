package validator

import (
	"math"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ========================================
// Enum Validation Edge Case Tests
// ========================================

// TestValidateEnumEdgeCases tests enum validation for various edge cases
// including type mismatches, null enums (OAS 3.1+), and array-type schemas.
func TestValidateEnumEdgeCases(t *testing.T) {
	tests := []struct {
		name          string
		schemaType    string
		enumValues    []any
		expectError   bool
		errorContains string
	}{
		{
			name:        "string enum - valid",
			schemaType:  "string",
			enumValues:  []any{"red", "green", "blue"},
			expectError: false,
		},
		{
			name:          "string enum - integer value",
			schemaType:    "string",
			enumValues:    []any{"red", 42, "blue"},
			expectError:   true,
			errorContains: "must be a string",
		},
		{
			name:        "integer enum - valid",
			schemaType:  "integer",
			enumValues:  []any{1, 2, 3},
			expectError: false,
		},
		{
			name:        "integer enum - float64 whole number (valid from JSON parsing)",
			schemaType:  "integer",
			enumValues:  []any{float64(1), float64(2), float64(3)},
			expectError: false,
		},
		{
			name:        "integer enum - every Go integer width",
			schemaType:  "integer",
			enumValues:  []any{int8(1), int16(2), int32(3), int64(4), uint(5), uint8(6), uint16(7), uint32(8), uint64(9)},
			expectError: false,
		},
		{
			name:        "integer enum - uint64 above the int64 range (YAML decodes it so)",
			schemaType:  "integer",
			enumValues:  []any{uint64(0), uint64(math.MaxUint64)},
			expectError: false,
		},
		{
			name:        "number enum - uint64 above the int64 range",
			schemaType:  "number",
			enumValues:  []any{uint64(math.MaxUint64), float32(1.5)},
			expectError: false,
		},
		{
			name:        "integer enum - integer-valued float64 beyond the int64 range (JSON decodes it so)",
			schemaType:  "integer",
			enumValues:  []any{float64(1e20), float64(math.MaxUint64), float64(-1e20)},
			expectError: false,
		},
		{
			name:          "integer enum - infinity is not an integer",
			schemaType:    "integer",
			enumValues:    []any{math.Inf(1)},
			expectError:   true,
			errorContains: "must be an integer",
		},
		{
			name:          "integer enum - NaN is not an integer",
			schemaType:    "integer",
			enumValues:    []any{math.NaN()},
			expectError:   true,
			errorContains: "must be an integer",
		},
		{
			name:          "number enum - infinity is not a JSON number",
			schemaType:    "number",
			enumValues:    []any{math.Inf(-1)},
			expectError:   true,
			errorContains: "must be a number",
		},
		{
			name:          "number enum - NaN is not a JSON number",
			schemaType:    "number",
			enumValues:    []any{math.NaN()},
			expectError:   true,
			errorContains: "must be a number",
		},
		{
			name:          "number enum - float32 infinity is not a JSON number",
			schemaType:    "number",
			enumValues:    []any{float32(math.Inf(1))},
			expectError:   true,
			errorContains: "must be a number",
		},
		{
			name:          "number enum - float32 NaN is not a JSON number",
			schemaType:    "number",
			enumValues:    []any{float32(math.NaN())},
			expectError:   true,
			errorContains: "must be a number",
		},
		{
			name:        "number enum - finite fractions and the largest finite float stay valid",
			schemaType:  "number",
			enumValues:  []any{1.5, float32(2.5), math.MaxFloat64, 3},
			expectError: false,
		},
		{
			name:          "integer enum - float with decimal",
			schemaType:    "integer",
			enumValues:    []any{1, 2.5, 3},
			expectError:   true,
			errorContains: "must be an integer",
		},
		{
			name:          "integer enum - string value",
			schemaType:    "integer",
			enumValues:    []any{1, "two", 3},
			expectError:   true,
			errorContains: "must be an integer",
		},
		{
			name:        "number enum - valid integers",
			schemaType:  "number",
			enumValues:  []any{1, 2, 3},
			expectError: false,
		},
		{
			name:        "number enum - valid floats",
			schemaType:  "number",
			enumValues:  []any{1.5, 2.5, 3.5},
			expectError: false,
		},
		{
			name:        "number enum - mixed int and float",
			schemaType:  "number",
			enumValues:  []any{1, 2.5, 3},
			expectError: false,
		},
		{
			name:          "number enum - string value",
			schemaType:    "number",
			enumValues:    []any{1.5, "not a number", 3.5},
			expectError:   true,
			errorContains: "must be a number",
		},
		{
			name:        "boolean enum - valid",
			schemaType:  "boolean",
			enumValues:  []any{true, false},
			expectError: false,
		},
		{
			name:          "boolean enum - string value",
			schemaType:    "boolean",
			enumValues:    []any{true, "false"},
			expectError:   true,
			errorContains: "must be a boolean",
		},
		{
			name:        "null enum - valid nil (OAS 3.1+)",
			schemaType:  "null",
			enumValues:  []any{nil},
			expectError: false,
		},
		{
			name:          "null enum - non-nil value",
			schemaType:    "null",
			enumValues:    []any{"not null"},
			expectError:   true,
			errorContains: "must be null",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := &parser.OAS3Document{
				OpenAPI: "3.1.0",
				Info: &parser.Info{
					Title:   "Test API",
					Version: "1.0.0",
				},
				Paths: make(map[string]*parser.PathItem),
				Components: &parser.Components{
					Schemas: map[string]*parser.Schema{
						"TestEnum": {
							Type: tt.schemaType,
							Enum: tt.enumValues,
						},
					},
				},
			}

			parseResult := &parser.ParseResult{
				Version:    "3.1.0",
				OASVersion: parser.OASVersion310,
				Document:   doc,
			}

			v := New()
			result, err := v.ValidateParsed(*parseResult)
			require.NoError(t, err)

			// An enum member of the wrong type is a warning and never an error.
			assert.True(t, result.Valid, "got errors: %v", result.Errors)

			if tt.expectError {
				// Find the enum-related warning
				foundEnumWarning := false
				for _, w := range result.Warnings {
					if strings.Contains(w.Path, "enum") && strings.Contains(w.Message, tt.errorContains) {
						foundEnumWarning = true
						break
					}
				}
				assert.True(t, foundEnumWarning, "Expected enum warning containing %q, got warnings: %v", tt.errorContains, result.Warnings)
			} else {
				// Should have no enum-related warnings
				for _, w := range result.Warnings {
					if strings.Contains(w.Path, "enum") {
						t.Errorf("Unexpected enum warning: %s", w.String())
					}
				}
			}
		})
	}
}

// TestValidateEnumFromDocuments runs enum validation on parsed documents, since
// what an enum member's Go type is depends on the decoder: YAML yields int,
// uint64 or float64 by magnitude, and JSON yields float64 for every number.
func TestValidateEnumFromDocuments(t *testing.T) {
	tests := []struct {
		name string
		spec string
		// wantMessage is empty when the document must have no enum error.
		wantMessage string
	}{
		{
			name: "3.0 nullable string enum lists null",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Color:
      type: string
      nullable: true
      enum: [red, green, null]
`,
		},
		{
			name: "3.0 nullable integer, number and boolean enums list null",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    I: {type: integer, nullable: true, enum: [1, 2, null]}
    N: {type: number, nullable: true, enum: [1.5, null]}
    B: {type: boolean, nullable: true, enum: [true, null]}
`,
		},
		{
			name: "3.0 nullable enum in JSON",
			spec: `{"openapi": "3.0.3", "info": {"title": "t", "version": "1"}, "paths": {},
  "components": {"schemas": {"Color": {"type": "string", "nullable": true, "enum": ["red", null]}}}}`,
		},
		{
			name: "3.0 null without nullable is still rejected",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Color: {type: string, enum: [red, null]}
`,
			wantMessage: "Enum value must be a string",
		},
		{
			name: "3.0 nullable false does not admit null",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Color: {type: string, nullable: false, enum: [red, null]}
`,
			wantMessage: "Enum value must be a string",
		},
		{
			name: "3.0 nullable does not excuse a member of the wrong type",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Color: {type: string, nullable: true, enum: [red, 7, null]}
`,
			wantMessage: "Enum value must be a string",
		},
		{
			name: "2.0 x-nullable enum lists null",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Color:
    type: string
    x-nullable: true
    enum: [red, green, null]
`,
		},
		{
			name: "2.0 null without x-nullable is still reported",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Color: {type: string, enum: [red, null]}
`,
			wantMessage: "Enum value must be a string",
		},
		{
			name: "2.0 x-nullable false does not admit null",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Color: {type: string, x-nullable: false, enum: [red, null]}
`,
			wantMessage: "Enum value must be a string",
		},
		{
			name: "3.0 x-nullable is not the 3.0 spelling and admits nothing",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Color: {type: string, x-nullable: true, enum: [red, null]}
`,
			wantMessage: "Enum value must be a string",
		},
		{
			name: "3.1 nullable is not a keyword and admits nothing",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Color: {type: string, nullable: true, enum: [red, null]}
`,
			wantMessage: "Enum value must be a string",
		},
		{
			name: "yaml integer above the int64 range",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Counter:
      type: integer
      format: uint64
      enum: [0, 18446744073709551615]
`,
		},
		{
			name: "yaml number above the int64 range",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Big: {type: number, enum: [18446744073709551615, 0.5]}
`,
		},
		{
			name: "json integers above the int64 range",
			spec: `{"openapi": "3.0.3", "info": {"title": "t", "version": "1"}, "paths": {},
  "components": {"schemas": {"Counter": {"type": "integer", "enum": [0, 18446744073709551615, 1e20]}}}}`,
		},
		{
			name: "a fractional member of an integer enum is still rejected",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Counter: {type: integer, enum: [1, 1.5]}
`,
			wantMessage: "Enum value must be an integer",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := validateSpec(t, tt.spec)
			var enumErrors []string
			for _, e := range append(append([]ValidationError{}, result.Errors...), result.Warnings...) {
				if strings.Contains(e.Message, "Enum value must") {
					enumErrors = append(enumErrors, e.String())
				}
			}
			if tt.wantMessage == "" {
				assert.Empty(t, enumErrors)
				return
			}
			require.NotEmpty(t, enumErrors)
			assert.Contains(t, enumErrors[0], tt.wantMessage)
		})
	}
}

// TestEnumTypeMismatchIsAWarning pins the severity of an enum member that does
// not match the schema's type. JSON Schema lets an enum hold a value of any
// type, so such a schema is valid, only with a member no instance can match, and
// that is something to point out and not something to fail a document for.
// Spectral and vacuum report it as a warning, and Redocly's spec-only ruleset
// leaves it off.
func TestEnumTypeMismatchIsAWarning(t *testing.T) {
	const spec = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Color: {type: string, enum: [red, 7]}
`
	parsed, err := parser.New().ParseBytes([]byte(spec))
	require.NoError(t, err, "ParseBytes")

	t.Run("reported as a warning, and the document stays valid", func(t *testing.T) {
		result, err := New().ValidateParsed(*parsed)
		require.NoError(t, err)

		assert.True(t, result.Valid)
		assert.Empty(t, result.Errors)
		require.Len(t, result.Warnings, 1)
		assert.Equal(t, "components.schemas.Color.enum[1]", result.Warnings[0].Path)
		assert.Contains(t, result.Warnings[0].Message, "Enum value must be a string")
	})

	t.Run("not reported when warnings are off", func(t *testing.T) {
		v := New()
		v.IncludeWarnings = false
		result, err := v.ValidateParsed(*parsed)
		require.NoError(t, err)

		assert.True(t, result.Valid)
		assert.Empty(t, result.Errors)
		assert.Empty(t, result.Warnings)
	})
}

// TestValidateEnumWithArrayType tests that array-type enums work correctly.
// In array schemas, the enum applies to individual array items.
func TestValidateEnumWithArrayType(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.1.0",
		Info: &parser.Info{
			Title:   "Test API",
			Version: "1.0.0",
		},
		Paths: make(map[string]*parser.PathItem),
		Components: &parser.Components{
			Schemas: map[string]*parser.Schema{
				"ColorArray": {
					Type: "array",
					Items: &parser.Schema{
						Type: "string",
						Enum: []any{"red", "green", "blue"},
					},
				},
			},
		},
	}

	parseResult := &parser.ParseResult{
		Version:    "3.1.0",
		OASVersion: parser.OASVersion310,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(*parseResult)
	require.NoError(t, err)

	// Array with enum items should not produce errors
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "ColorArray") {
			t.Errorf("Unexpected error for ColorArray: %s", e.String())
		}
	}
}

// TestValidateEnumEmptyArray tests that empty enum arrays are handled.
func TestValidateEnumEmptyArray(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.1.0",
		Info: &parser.Info{
			Title:   "Test API",
			Version: "1.0.0",
		},
		Paths: make(map[string]*parser.PathItem),
		Components: &parser.Components{
			Schemas: map[string]*parser.Schema{
				"EmptyEnum": {
					Type: "string",
					Enum: []any{}, // Empty enum array
				},
			},
		},
	}

	parseResult := &parser.ParseResult{
		Version:    "3.1.0",
		OASVersion: parser.OASVersion310,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(*parseResult)
	require.NoError(t, err)

	// Empty enum should not cause validation errors in the enum validator itself
	// (it may cause other warnings about being pointless, but not type errors)
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "EmptyEnum") && strings.Contains(e.Message, "must be") {
			t.Errorf("Unexpected type error for empty enum: %s", e.String())
		}
	}
}

// ========================================
// Schema Name Validation Tests
// ========================================

// TestValidate_EmptySchemaName_OAS2 tests that empty schema names in definitions report an error
func TestValidate_EmptySchemaName_OAS2(t *testing.T) {
	doc := &parser.OAS2Document{
		Swagger: "2.0",
		Info: &parser.Info{
			Title:   "Test API",
			Version: "1.0.0",
		},
		Paths: map[string]*parser.PathItem{},
		Definitions: map[string]*parser.Schema{
			"": { // Empty schema name
				Type: "object",
			},
		},
	}

	parseResult := &parser.ParseResult{
		Version:    "2.0",
		OASVersion: parser.OASVersion20,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(*parseResult)
	require.NoError(t, err)

	assert.False(t, result.Valid, "Document should be invalid with empty schema name")
	assert.NotEmpty(t, result.Errors, "Should have validation errors")

	// Check for empty schema name error
	foundError := false
	for _, e := range result.Errors {
		if e.Path == "definitions" && strings.Contains(e.Message, "schema name cannot be empty") {
			foundError = true
			break
		}
	}
	assert.True(t, foundError, "Should have error about empty schema name")
}

// TestValidate_WhitespaceSchemaName_OAS2 tests that whitespace-only schema names report an error
func TestValidate_WhitespaceSchemaName_OAS2(t *testing.T) {
	doc := &parser.OAS2Document{
		Swagger: "2.0",
		Info: &parser.Info{
			Title:   "Test API",
			Version: "1.0.0",
		},
		Paths: map[string]*parser.PathItem{},
		Definitions: map[string]*parser.Schema{
			"   ": { // Whitespace-only schema name
				Type: "object",
			},
		},
	}

	parseResult := &parser.ParseResult{
		Version:    "2.0",
		OASVersion: parser.OASVersion20,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(*parseResult)
	require.NoError(t, err)

	assert.False(t, result.Valid, "Document should be invalid with whitespace-only schema name")
	assert.NotEmpty(t, result.Errors, "Should have validation errors")

	// Check for whitespace schema name error
	foundError := false
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "definitions") && strings.Contains(e.Message, "whitespace-only") {
			foundError = true
			break
		}
	}
	assert.True(t, foundError, "Should have error about whitespace-only schema name")
}

// TestValidate_EmptySchemaName_OAS3 tests that empty schema names in components.schemas report an error
func TestValidate_EmptySchemaName_OAS3(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.0.3",
		Info: &parser.Info{
			Title:   "Test API",
			Version: "1.0.0",
		},
		Paths: map[string]*parser.PathItem{},
		Components: &parser.Components{
			Schemas: map[string]*parser.Schema{
				"": { // Empty schema name
					Type: "object",
				},
			},
		},
	}

	parseResult := &parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(*parseResult)
	require.NoError(t, err)

	assert.False(t, result.Valid, "Document should be invalid with empty schema name")
	assert.NotEmpty(t, result.Errors, "Should have validation errors")

	// Check for empty schema name error
	foundError := false
	for _, e := range result.Errors {
		if e.Path == "components.schemas" && strings.Contains(e.Message, "schema name cannot be empty") {
			foundError = true
			break
		}
	}
	assert.True(t, foundError, "Should have error about empty schema name")
}

// TestValidate_WhitespaceSchemaName_OAS3 tests that whitespace-only schema names report an error
func TestValidate_WhitespaceSchemaName_OAS3(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.0.3",
		Info: &parser.Info{
			Title:   "Test API",
			Version: "1.0.0",
		},
		Paths: map[string]*parser.PathItem{},
		Components: &parser.Components{
			Schemas: map[string]*parser.Schema{
				"\t": { // Whitespace-only schema name (tab)
					Type: "object",
				},
			},
		},
	}

	parseResult := &parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(*parseResult)
	require.NoError(t, err)

	assert.False(t, result.Valid, "Document should be invalid with whitespace-only schema name")
	assert.NotEmpty(t, result.Errors, "Should have validation errors")

	// Check for whitespace schema name error
	foundError := false
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "components.schemas") && strings.Contains(e.Message, "whitespace-only") {
			foundError = true
			break
		}
	}
	assert.True(t, foundError, "Should have error about whitespace-only schema name")
}

// ========================================
// Schema Type "null" Validation Tests (OAS 3.0 vs 3.1+)
// ========================================

// TestValidate_NullType_OAS30_Rejected verifies that schemas declaring
// type: "null" are rejected in OAS 3.0.x, where the only valid types are
// array, boolean, integer, number, object, string. Nullability in 3.0 is
// expressed via "nullable: true". See issue #362.
func TestValidate_NullType_OAS30_Rejected(t *testing.T) {
	tests := []struct {
		name       string
		version    string
		oasVersion parser.OASVersion
	}{
		{"OAS 3.0.0", "3.0.0", parser.OASVersion300},
		{"OAS 3.0.1", "3.0.1", parser.OASVersion301},
		{"OAS 3.0.2", "3.0.2", parser.OASVersion302},
		{"OAS 3.0.3", "3.0.3", parser.OASVersion303},
		{"OAS 3.0.4", "3.0.4", parser.OASVersion304},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := &parser.OAS3Document{
				OpenAPI: tt.version,
				Info: &parser.Info{
					Title:   "Test API",
					Version: "1.0.0",
				},
				Paths: map[string]*parser.PathItem{},
				Components: &parser.Components{
					Schemas: map[string]*parser.Schema{
						"BadNull": {
							Type: "null",
						},
					},
				},
			}

			parseResult := &parser.ParseResult{
				Version:    tt.version,
				OASVersion: tt.oasVersion,
				Document:   doc,
			}

			v := New()
			result, err := v.ValidateParsed(*parseResult)
			require.NoError(t, err)

			foundNullTypeError := false
			for _, e := range result.Errors {
				if strings.Contains(e.Path, "components.schemas.BadNull") &&
					strings.Contains(e.Message, `"null" is not a valid type for OpenAPI 3.0`) {
					foundNullTypeError = true
					assert.Equal(t, "type", e.Field, "Error should set Field to 'type'")
					assert.Equal(t, "null", e.Value, "Error should set Value to 'null'")
					assert.Contains(t, e.SpecRef, "spec.openapis.org/oas/v3.0.0.html#data-types",
						"Error should reference OAS 3.0 data-types spec section")
					break
				}
			}
			assert.True(t, foundNullTypeError,
				"Expected error about 'null' not being a valid OAS 3.0 type, got errors: %v",
				result.Errors)
			assert.False(t, result.Valid, "Document should be invalid")
		})
	}
}

// TestValidate_NullType_OAS31_Allowed verifies that schemas declaring
// type: "null" are accepted in OAS 3.1+ (JSON Schema 2020-12).
func TestValidate_NullType_OAS31_Allowed(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.1.0",
		Info: &parser.Info{
			Title:   "Test API",
			Version: "1.0.0",
		},
		Paths: map[string]*parser.PathItem{},
		Components: &parser.Components{
			Schemas: map[string]*parser.Schema{
				"NullSchema": {
					Type: "null",
				},
			},
		},
	}

	parseResult := &parser.ParseResult{
		Version:    "3.1.0",
		OASVersion: parser.OASVersion310,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(*parseResult)
	require.NoError(t, err)

	// No error about "null" being invalid should be present under OAS 3.1.
	for _, e := range result.Errors {
		if strings.Contains(e.Message, `"null" is not a valid type for OpenAPI 3.0`) {
			t.Errorf("Unexpected OAS 3.0 null-type error under OAS 3.1: %s", e.String())
		}
	}
}

// TestValidate_StringType_OAS30_Allowed is a regression guard ensuring that
// the OAS 3.0 null-type rejection does not flag other legitimate types.
func TestValidate_StringType_OAS30_Allowed(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.0.0",
		Info: &parser.Info{
			Title:   "Test API",
			Version: "1.0.0",
		},
		Paths: map[string]*parser.PathItem{},
		Components: &parser.Components{
			Schemas: map[string]*parser.Schema{
				"Plain": {
					Type: "string",
				},
			},
		},
	}

	parseResult := &parser.ParseResult{
		Version:    "3.0.0",
		OASVersion: parser.OASVersion300,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(*parseResult)
	require.NoError(t, err)

	for _, e := range result.Errors {
		if strings.Contains(e.Path, "components.schemas.Plain") {
			t.Errorf("Unexpected error for valid string schema under OAS 3.0: %s", e.String())
		}
	}
}

// TestValidate_ValidSchemaNames tests that valid schema names pass validation
func TestValidate_ValidSchemaNames(t *testing.T) {
	tests := []struct {
		name       string
		schemaName string
	}{
		{"simple", "Pet"},
		{"with underscore", "Pet_Model"},
		{"with numbers", "Pet123"},
		{"camelCase", "petModel"},
		{"snake_case", "pet_model"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := &parser.OAS3Document{
				OpenAPI: "3.0.3",
				Info: &parser.Info{
					Title:   "Test API",
					Version: "1.0.0",
				},
				Paths: map[string]*parser.PathItem{},
				Components: &parser.Components{
					Schemas: map[string]*parser.Schema{
						tt.schemaName: {
							Type: "object",
						},
					},
				},
			}

			parseResult := &parser.ParseResult{
				Version:    "3.0.3",
				OASVersion: parser.OASVersion303,
				Document:   doc,
			}

			v := New()
			result, err := v.ValidateParsed(*parseResult)
			require.NoError(t, err)

			// Should not have schema name errors
			for _, e := range result.Errors {
				if strings.Contains(e.Message, "schema name") {
					t.Errorf("Unexpected schema name error for %q: %s", tt.schemaName, e.Message)
				}
			}
		})
	}
}

// TestRequiredNeedNotBeDeclaredLocally covers the removal of the
// "Required field '<name>' not found in properties" rule (#605).
//
// `required` constrains the instance, not the schema that lists it: JSON Schema
// 2020-12 section 6.5.3 makes an object valid when every listed name is a
// property of the instance, and draft 4 (OAS 2.0 and 3.0) says the same. A name
// may be supplied by a sibling in `allOf`, by `additionalProperties`, by
// `patternProperties`, or by a schema that is composed into another one, so no
// check that looks at one schema's `properties` can tell a mistake from valid
// composition.
func TestRequiredNeedNotBeDeclaredLocally(t *testing.T) {
	tests := []struct {
		name string
		spec string
	}{
		{
			name: "3.0 required supplied by an allOf sibling",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Base:
      type: object
      properties:
        id: {type: string}
    Derived:
      allOf:
        - $ref: '#/components/schemas/Base'
        - required: [id]
`,
		},
		{
			name: "3.0 required admitted through additionalProperties",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Labels:
      type: object
      required: [owner]
      additionalProperties: {type: string}
`,
		},
		{
			name: "3.1 required admitted through patternProperties",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Extensions:
      type: object
      required: [x-team]
      patternProperties:
        "^x-": {type: string}
`,
		},
		{
			name: "3.1 required beside an unevaluatedProperties schema",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Open:
      type: object
      required: [anything]
      unevaluatedProperties: {type: string}
`,
		},
		{
			name: "2.0 required supplied by an allOf sibling",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Base:
    type: object
    properties:
      id: {type: string}
  Derived:
    allOf:
      - $ref: '#/definitions/Base'
      - required: [id]
`,
		},
		{
			name: "3.0 required with no properties at all, as a bare fragment",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    NeedsId:
      required: [id]
`,
		},
		{
			name: "3.0 JSON document",
			spec: `{
  "openapi": "3.0.3",
  "info": {"title": "t", "version": "1"},
  "paths": {},
  "components": {
    "schemas": {
      "Derived": {
        "allOf": [
          {"type": "object", "properties": {"id": {"type": "string"}}},
          {"required": ["id"]}
        ]
      }
    }
  }
}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := validateSpec(t, tt.spec)
			require.Empty(t, result.Errors, "a required name is checked against the instance, not the schema")
			assert.True(t, result.Valid)
			assert.False(t, resultHasMessage(result, "not found in properties"))
		})
	}
}

// TestRequiredWarnsNothingUnderStrict pins that the removal is not a downgrade
// to a warning either: strict mode and warnings enabled still report nothing
// about a required name the schema does not declare, because the same
// composition makes that name valid.
func TestRequiredWarnsNothingUnderStrict(t *testing.T) {
	const spec = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Derived:
      allOf:
        - type: object
          properties:
            id: {type: string}
        - required: [id]
`
	v := New()
	v.StrictMode = true
	v.IncludeWarnings = true

	parsed, err := parser.New().ParseBytes([]byte(spec))
	require.NoError(t, err, "ParseBytes")
	result, err := v.ValidateParsed(*parsed)
	require.NoError(t, err)

	for _, w := range result.Warnings {
		assert.NotContains(t, w.Message, "required", "no warning about a required name: %s", w.Message)
	}
	for _, e := range result.Errors {
		assert.NotContains(t, e.Message, "Required field", "no error about a required name: %s", e.Message)
	}
}

// TestContradictoryBoundsAreWarnings pins the severity of a schema whose bounds
// contradict each other. A minimum above its maximum, or a minLength above its
// maxLength, is a valid schema that no value can satisfy, which is the same shape
// as an enum member of the wrong type: worth pointing out and not a reason to fail
// a document. Neither Redocly, Spectral nor vacuum reports it at all.
func TestContradictoryBoundsAreWarnings(t *testing.T) {
	const spec = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Name: {type: string, minLength: 5, maxLength: 1}
    Count: {type: integer, minimum: 10, maximum: 1}
    Fine: {type: string, minLength: 1, maxLength: 1}
`
	parsed, err := parser.New().ParseBytes([]byte(spec))
	require.NoError(t, err, "ParseBytes")

	t.Run("reported as warnings, and the document stays valid", func(t *testing.T) {
		result, err := New().ValidateParsed(*parsed)
		require.NoError(t, err)

		assert.True(t, result.Valid)
		assert.Empty(t, result.Errors)
		paths := make([]string, 0, len(result.Warnings))
		for _, w := range result.Warnings {
			paths = append(paths, w.Path)
		}
		assert.ElementsMatch(t, []string{"components.schemas.Name", "components.schemas.Count"}, paths)
	})

	t.Run("not reported when warnings are off", func(t *testing.T) {
		v := New()
		v.IncludeWarnings = false
		result, err := v.ValidateParsed(*parsed)
		require.NoError(t, err)

		assert.True(t, result.Valid)
		assert.Empty(t, result.Errors)
		assert.Empty(t, result.Warnings)
	})
}
