package differ

import (
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDiffParameterUnified tests parameter comparison with all covered paths
func TestDiffParameterUnified(t *testing.T) {
	tests := []struct {
		name          string
		source        *parser.Parameter
		target        *parser.Parameter
		mode          DiffMode
		expectedCount int
		checkSeverity Severity
		checkPath     string
		checkMessage  string
	}{
		{
			name: "required changed optional to required - error",
			source: &parser.Parameter{
				Name:     "id",
				In:       "query",
				Required: false,
			},
			target: &parser.Parameter{
				Name:     "id",
				In:       "query",
				Required: true,
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkSeverity: SeverityError,
			checkPath:     "test.param.required",
		},
		{
			name: "required changed required to optional - info",
			source: &parser.Parameter{
				Name:     "id",
				In:       "query",
				Required: true,
			},
			target: &parser.Parameter{
				Name:     "id",
				In:       "query",
				Required: false,
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkSeverity: SeverityInfo,
			checkPath:     "test.param.required",
		},
		{
			name: "type changed - incompatible",
			source: &parser.Parameter{
				Name: "id",
				In:   "query",
				Type: "string",
			},
			target: &parser.Parameter{
				Name: "id",
				In:   "query",
				Type: "integer",
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkSeverity: SeverityError,
			checkPath:     "test.param.type",
		},
		{
			name: "type changed - compatible (integer to number)",
			source: &parser.Parameter{
				Name: "id",
				In:   "query",
				Type: "integer",
			},
			target: &parser.Parameter{
				Name: "id",
				In:   "query",
				Type: "number",
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkSeverity: SeverityWarning,
			checkPath:     "test.param.type",
		},
		{
			name: "format changed",
			source: &parser.Parameter{
				Name:   "id",
				In:     "query",
				Format: "int32",
			},
			target: &parser.Parameter{
				Name:   "id",
				In:     "query",
				Format: "int64",
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkSeverity: SeverityWarning,
			checkPath:     "test.param.format",
		},
		{
			name: "schema added",
			source: &parser.Parameter{
				Name:   "id",
				In:     "query",
				Schema: nil,
			},
			target: &parser.Parameter{
				Name:   "id",
				In:     "query",
				Schema: &parser.Schema{Type: "string"},
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkSeverity: SeverityError,
			checkPath:     "test.param.schema",
		},
		{
			name: "schema removed",
			source: &parser.Parameter{
				Name:   "id",
				In:     "query",
				Schema: &parser.Schema{Type: "string"},
			},
			target: &parser.Parameter{
				Name:   "id",
				In:     "query",
				Schema: nil,
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkSeverity: SeverityWarning,
			checkPath:     "test.param.schema",
		},
		{
			name: "schema modified - type change",
			source: &parser.Parameter{
				Name:   "id",
				In:     "query",
				Schema: &parser.Schema{Type: "string"},
			},
			target: &parser.Parameter{
				Name:   "id",
				In:     "query",
				Schema: &parser.Schema{Type: "integer"},
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkSeverity: SeverityError,
			checkPath:     "test.param.schema.type",
		},
		{
			name: "no changes",
			source: &parser.Parameter{
				Name:     "id",
				In:       "query",
				Required: true,
				Type:     "string",
			},
			target: &parser.Parameter{
				Name:     "id",
				In:       "query",
				Required: true,
				Type:     "string",
			},
			mode:          ModeBreaking,
			expectedCount: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := New()
			d.Mode = tt.mode
			d.at = position{fixed: sent}
			result := &DiffResult{}

			d.diffParameterUnified(tt.source, tt.target, docpath.RouteOf("test.param"), result)

			require.Len(t, result.Changes, tt.expectedCount, "Expected %d changes, got %d", tt.expectedCount, len(result.Changes))

			if tt.expectedCount > 0 && tt.checkPath != "" {
				found := false
				for _, c := range result.Changes {
					if c.Path == tt.checkPath {
						found = true
						assert.Equal(t, tt.checkSeverity, c.Severity, "Expected severity %v, got %v for path %s", tt.checkSeverity, c.Severity, c.Path)
						break
					}
				}
				assert.True(t, found, "Expected change at path %s not found", tt.checkPath)
			}
		})
	}
}

// TestDiffRequestBodyUnified tests request body comparison
func TestDiffRequestBodyUnified(t *testing.T) {
	tests := []struct {
		name          string
		source        *parser.RequestBody
		target        *parser.RequestBody
		mode          DiffMode
		expectedCount int
		checkSeverity Severity
		checkPath     string
	}{
		{
			name:          "both nil - no changes",
			source:        nil,
			target:        nil,
			mode:          ModeBreaking,
			expectedCount: 0,
		},
		{
			name:   "request body added - optional",
			source: nil,
			target: &parser.RequestBody{
				Required: false,
				Content: map[string]*parser.MediaType{
					"application/json": {Schema: &parser.Schema{Type: "object"}},
				},
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkSeverity: SeverityInfo,
			checkPath:     "test.requestBody",
		},
		{
			name:   "request body added - required",
			source: nil,
			target: &parser.RequestBody{
				Required: true,
				Content: map[string]*parser.MediaType{
					"application/json": {Schema: &parser.Schema{Type: "object"}},
				},
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkSeverity: SeverityError,
			checkPath:     "test.requestBody",
		},
		{
			name: "request body removed - optional",
			source: &parser.RequestBody{
				Required: false,
				Content: map[string]*parser.MediaType{
					"application/json": {Schema: &parser.Schema{Type: "object"}},
				},
			},
			target:        nil,
			mode:          ModeBreaking,
			expectedCount: 1,
			checkSeverity: SeverityError,
			checkPath:     "test.requestBody",
		},
		{
			name: "request body removed - required",
			source: &parser.RequestBody{
				Required: true,
				Content: map[string]*parser.MediaType{
					"application/json": {Schema: &parser.Schema{Type: "object"}},
				},
			},
			target:        nil,
			mode:          ModeBreaking,
			expectedCount: 1,
			checkSeverity: SeverityError,
			checkPath:     "test.requestBody",
		},
		{
			name: "required changed optional to required - error",
			source: &parser.RequestBody{
				Required: false,
				Content:  map[string]*parser.MediaType{},
			},
			target: &parser.RequestBody{
				Required: true,
				Content:  map[string]*parser.MediaType{},
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkSeverity: SeverityError,
			checkPath:     "test.requestBody.required",
		},
		{
			name: "required changed required to optional - info",
			source: &parser.RequestBody{
				Required: true,
				Content:  map[string]*parser.MediaType{},
			},
			target: &parser.RequestBody{
				Required: false,
				Content:  map[string]*parser.MediaType{},
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkSeverity: SeverityInfo,
			checkPath:     "test.requestBody.required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := New()
			d.Mode = tt.mode
			d.at = position{fixed: sent}
			result := &DiffResult{}

			d.diffRequestBodyUnified(tt.source, tt.target, docpath.RouteOf("test.requestBody"), result)

			require.Len(t, result.Changes, tt.expectedCount, "Expected %d changes, got %d", tt.expectedCount, len(result.Changes))

			if tt.expectedCount > 0 && tt.checkPath != "" {
				found := false
				for _, c := range result.Changes {
					if c.Path == tt.checkPath {
						found = true
						assert.Equal(t, tt.checkSeverity, c.Severity, "Expected severity %v, got %v for path %s", tt.checkSeverity, c.Severity, c.Path)
						break
					}
				}
				assert.True(t, found, "Expected change at path %s not found", tt.checkPath)
			}
		})
	}
}

// TestDiffRequestBodyMediaTypeUnified tests request body media type comparison
func TestDiffRequestBodyMediaTypeUnified(t *testing.T) {
	tests := []struct {
		name           string
		source         *parser.MediaType
		target         *parser.MediaType
		mode           DiffMode
		expectedCount  int
		checkPath      string
		assertSeverity bool
		checkSeverity  Severity
	}{
		{
			name: "schema added",
			source: &parser.MediaType{
				Schema: nil,
			},
			target: &parser.MediaType{
				Schema: &parser.Schema{Type: "object"},
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.schema",
		},
		{
			name: "schema removed",
			source: &parser.MediaType{
				Schema: &parser.Schema{Type: "object"},
			},
			target: &parser.MediaType{
				Schema: nil,
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.schema",
		},
		{
			name: "schema changed",
			source: &parser.MediaType{
				Schema: &parser.Schema{Type: "string"},
			},
			target: &parser.MediaType{
				Schema: &parser.Schema{Type: "object"},
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.schema.type",
		},
		{
			name: "no changes",
			source: &parser.MediaType{
				Schema: &parser.Schema{Type: "object"},
			},
			target: &parser.MediaType{
				Schema: &parser.Schema{Type: "object"},
			},
			mode:          ModeBreaking,
			expectedCount: 0,
		},
		{
			name: "itemSchema required field added",
			source: &parser.MediaType{
				ItemSchema: &parser.Schema{
					Type: "object",
					Properties: map[string]*parser.Schema{
						"name": {Type: "string"},
					},
				},
			},
			target: &parser.MediaType{
				ItemSchema: &parser.Schema{
					Type: "object",
					Properties: map[string]*parser.Schema{
						"name": {Type: "string"},
					},
					Required: []string{"name"},
				},
			},
			mode:           ModeBreaking,
			expectedCount:  1,
			checkPath:      "test.itemSchema.required[name]",
			assertSeverity: true,
			checkSeverity:  SeverityError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := New()
			d.Mode = tt.mode
			d.at = position{fixed: sent}
			result := &DiffResult{}

			d.diffRequestBodyMediaTypeUnified(tt.source, tt.target, docpath.RouteOf("test"), result)

			require.Len(t, result.Changes, tt.expectedCount, "Expected %d changes, got %d", tt.expectedCount, len(result.Changes))

			if tt.expectedCount > 0 && tt.checkPath != "" {
				found := false
				for _, c := range result.Changes {
					if c.Path == tt.checkPath {
						found = true
						if tt.assertSeverity {
							assert.Equal(t, tt.checkSeverity, c.Severity, "path %s", c.Path)
						}
						break
					}
				}
				assert.True(t, found, "Expected change at path %s not found", tt.checkPath)
			}
		})
	}
}

// TestDiffRequestBodyContentUnified tests request body content map comparison
func TestDiffRequestBodyContentUnified(t *testing.T) {
	tests := []struct {
		name          string
		source        map[string]*parser.MediaType
		target        map[string]*parser.MediaType
		mode          DiffMode
		expectedCount int
	}{
		{
			name:          "both empty - no changes",
			source:        map[string]*parser.MediaType{},
			target:        map[string]*parser.MediaType{},
			mode:          ModeBreaking,
			expectedCount: 0,
		},
		{
			name:   "media type added",
			source: map[string]*parser.MediaType{},
			target: map[string]*parser.MediaType{
				"application/json": {Schema: &parser.Schema{Type: "object"}},
			},
			mode:          ModeBreaking,
			expectedCount: 1,
		},
		{
			name: "media type removed",
			source: map[string]*parser.MediaType{
				"application/json": {Schema: &parser.Schema{Type: "object"}},
			},
			target:        map[string]*parser.MediaType{},
			mode:          ModeBreaking,
			expectedCount: 1,
		},
		{
			name: "media type modified",
			source: map[string]*parser.MediaType{
				"application/json": {Schema: &parser.Schema{Type: "string"}},
			},
			target: map[string]*parser.MediaType{
				"application/json": {Schema: &parser.Schema{Type: "object"}},
			},
			mode:          ModeBreaking,
			expectedCount: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := New()
			d.Mode = tt.mode
			d.at = position{fixed: sent}
			result := &DiffResult{}

			d.diffRequestBodyContentUnified(tt.source, tt.target, docpath.RouteOf("test"), result)

			assert.Len(t, result.Changes, tt.expectedCount, "Expected %d changes, got %d", tt.expectedCount, len(result.Changes))
		})
	}
}

// TestDiffOperationUnified_OperationId tests operation comparison focusing on operationId
func TestDiffOperationUnified_OperationId(t *testing.T) {
	tests := []struct {
		name          string
		source        *parser.Operation
		target        *parser.Operation
		mode          DiffMode
		expectedCount int
		checkPath     string
	}{
		{
			name: "operationId changed",
			source: &parser.Operation{
				OperationID: "getUsers",
			},
			target: &parser.Operation{
				OperationID: "listUsers",
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.op.operationId",
		},
		{
			name: "deprecated changed false to true",
			source: &parser.Operation{
				Deprecated: false,
			},
			target: &parser.Operation{
				Deprecated: true,
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.op.deprecated",
		},
		{
			name: "deprecated changed true to false",
			source: &parser.Operation{
				Deprecated: true,
			},
			target: &parser.Operation{
				Deprecated: false,
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.op.deprecated",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := New()
			d.Mode = tt.mode
			d.at = position{fixed: sent}
			result := &DiffResult{}

			d.diffOperationUnified(tt.source, tt.target, inheritedParams{}, docpath.RouteOf("test.op"), result)

			require.GreaterOrEqual(t, len(result.Changes), tt.expectedCount, "Expected at least %d changes, got %d", tt.expectedCount, len(result.Changes))

			if tt.checkPath != "" {
				found := false
				for _, c := range result.Changes {
					if c.Path == tt.checkPath {
						found = true
						break
					}
				}
				assert.True(t, found, "Expected change at path %s not found", tt.checkPath)
			}
		})
	}
}

// TestDiffParametersUnified tests parameter slice comparison
func TestDiffParametersUnified(t *testing.T) {
	tests := []struct {
		name          string
		source        []*parser.Parameter
		target        []*parser.Parameter
		mode          DiffMode
		expectedCount int
	}{
		{
			name:          "both empty - no changes",
			source:        []*parser.Parameter{},
			target:        []*parser.Parameter{},
			mode:          ModeBreaking,
			expectedCount: 0,
		},
		{
			name:   "required parameter added",
			source: []*parser.Parameter{},
			target: []*parser.Parameter{
				{Name: "id", In: "query", Required: true},
			},
			mode:          ModeBreaking,
			expectedCount: 1,
		},
		{
			name:   "optional parameter added",
			source: []*parser.Parameter{},
			target: []*parser.Parameter{
				{Name: "id", In: "query", Required: false},
			},
			mode:          ModeBreaking,
			expectedCount: 1,
		},
		{
			name: "required parameter removed",
			source: []*parser.Parameter{
				{Name: "id", In: "query", Required: true},
			},
			target:        []*parser.Parameter{},
			mode:          ModeBreaking,
			expectedCount: 1,
		},
		{
			name: "optional parameter removed",
			source: []*parser.Parameter{
				{Name: "id", In: "query", Required: false},
			},
			target:        []*parser.Parameter{},
			mode:          ModeBreaking,
			expectedCount: 1,
		},
		{
			name: "parameter modified",
			source: []*parser.Parameter{
				{Name: "id", In: "query", Type: "string"},
			},
			target: []*parser.Parameter{
				{Name: "id", In: "query", Type: "integer"},
			},
			mode:          ModeBreaking,
			expectedCount: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := New()
			d.Mode = tt.mode
			d.at = position{fixed: sent}
			result := &DiffResult{}

			d.diffParametersUnified(tt.source, tt.target, docpath.RouteOf("test.params"), result)

			assert.Len(t, result.Changes, tt.expectedCount, "Expected %d changes, got %d", tt.expectedCount, len(result.Changes))
		})
	}
}

// OAS 3 says that a header parameter named Accept, Content-Type or Authorization,
// and a response header named Content-Type, SHALL be ignored, so removing one takes
// nothing from a client. OAS 2.0 has no such rule.
func TestDiffIgnoredHeaderRemoved(t *testing.T) {
	oas3 := func(parameters, headers string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    get:
      parameters: [` + parameters + `]
      responses:
        "200":
          description: ok
          headers: {` + headers + `}
`
	}
	oas2 := func(parameters, headers string) string {
		return `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a:
    get:
      parameters: [` + parameters + `]
      responses:
        "200":
          description: ok
          headers: {` + headers + `}
`
	}
	for _, tt := range []struct {
		name                string
		doc                 func(parameters, headers string) string
		parameters, headers string
		want                string
	}{
		{"Accept", oas3, `{name: Accept, in: header, schema: {type: string}}`, "", "warning removed document.paths./a.get.parameters[Accept:header]"},
		{"Content-Type in another case", oas3, `{name: content-type, in: header, schema: {type: string}}`, "", "warning removed document.paths./a.get.parameters[content-type:header]"},
		{"Authorization", oas3, `{name: Authorization, in: header, schema: {type: string}}`, "", "warning removed document.paths./a.get.parameters[Authorization:header]"},
		{"another header", oas3, `{name: X-Opt, in: header, schema: {type: string}}`, "", "error removed document.paths./a.get.parameters[X-Opt:header]"},
		{"a query parameter named Accept", oas3, `{name: Accept, in: query, schema: {type: string}}`, "", "error removed document.paths./a.get.parameters[Accept:query]"},
		{"Accept in OAS 2.0", oas2, `{name: Accept, in: header, type: string}`, "", "error removed document.paths./a.get.parameters[Accept:header]"},
		{"a Content-Type response header", oas3, "", `Content-Type: {schema: {type: string}}`, "warning removed document.paths./a.get.responses[200].headers.Content-Type"},
		{"an Accept response header", oas3, "", `Accept: {schema: {type: string}}`, "error removed document.paths./a.get.responses[200].headers.Accept"},
		{"a Content-Type response header in OAS 2.0", oas2, "", `Content-Type: {type: string}`, "error removed document.paths./a.get.responses[200].headers.Content-Type"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result := diffCaseSpecs(t, tt.doc(tt.parameters, tt.headers), tt.doc("", ""))
			assert.Equal(t, []string{tt.want}, gradedSummaries(result))
		})
	}
}

// A header OAS 3 says SHALL be ignored describes nothing, so adding one as required,
// making one required and changing its schema break no client either. OAS 2.0 has no
// such rule, and any other header is graded as before.
func TestDiffIgnoredHeaderAddedOrChanged(t *testing.T) {
	doc := func(version, root, parameters, headers string) string {
		return version + `
info: {title: T, version: "1"}
` + root + `:
  /a:
    post:
      parameters: [` + parameters + `]
      responses:
        "200":
          description: ok
          headers: {` + headers + `}
`
	}
	const oas3, oas2 = `openapi: 3.1.0`, `swagger: "2.0"`
	const parameter, header = "parameters", "headers"
	for _, tt := range []struct {
		name, version, root, where string
		before, after              string
		want                       []string
	}{
		{"a required Accept added", oas3, "paths", parameter, ``, `{name: Accept, in: header, required: true, schema: {type: string}}`,
			[]string{"info added document.paths./a.post.parameters[Accept:header]"}},
		{"Accept made required", oas3, "paths", parameter, `{name: accept, in: header, schema: {type: string}}`, `{name: Accept, in: header, required: true, schema: {type: string}}`,
			[]string{"info modified document.paths./a.post.parameters[accept:header].required"}},
		{"a value removed from Authorization", oas3, "paths", parameter, `{name: Authorization, in: header, schema: {enum: [a, b]}}`, `{name: Authorization, in: header, schema: {enum: [a]}}`,
			[]string{"info removed document.paths./a.post.parameters[Authorization:header].schema.enum"}},
		{"the schema of Accept made readOnly", oas3, "paths", parameter, `{name: Accept, in: header, schema: {type: string}}`, `{name: Accept, in: header, schema: {type: string, readOnly: true}}`,
			[]string{"warning modified document.paths./a.post.parameters[Accept:header].schema.readOnly"}},
		{"the schema of another header made readOnly", oas3, "paths", parameter, `{name: X-Opt, in: header, schema: {type: string}}`, `{name: X-Opt, in: header, schema: {type: string, readOnly: true}}`,
			[]string{"error modified document.paths./a.post.parameters[X-Opt:header].schema.readOnly"}},
		{"another required header added", oas3, "paths", parameter, ``, `{name: X-Opt, in: header, required: true, schema: {type: string}}`,
			[]string{"error added document.paths./a.post.parameters[X-Opt:header]"}},
		{"another header made required", oas3, "paths", parameter, `{name: X-Opt, in: header, schema: {type: string}}`, `{name: X-Opt, in: header, required: true, schema: {type: string}}`,
			[]string{"error modified document.paths./a.post.parameters[X-Opt:header].required"}},
		{"a required query parameter named Accept added", oas3, "paths", parameter, ``, `{name: Accept, in: query, required: true, schema: {type: string}}`,
			[]string{"error added document.paths./a.post.parameters[Accept:query]"}},
		{"a required Accept added in OAS 2.0", oas2, "paths", parameter, ``, `{name: Accept, in: header, required: true, type: string}`,
			[]string{"error added document.paths./a.post.parameters[Accept:header]"}},
		{"Accept made required in OAS 2.0", oas2, "paths", parameter, `{name: Accept, in: header, type: string}`, `{name: Accept, in: header, required: true, type: string}`,
			[]string{"error modified document.paths./a.post.parameters[Accept:header].required"}},

		{"a required Content-Type added to a webhook response", oas3, "webhooks", header, ``, `Content-Type: {required: true, schema: {type: string}}`,
			[]string{"info added document.webhooks./a.post.responses[200].headers.Content-Type"}},
		{"Content-Type made required in a webhook response", oas3, "webhooks", header, `content-type: {schema: {type: string}}`, `Content-Type: {required: true, schema: {type: string}}`,
			[]string{"info modified document.webhooks./a.post.responses[200].headers.content-type.required"}},
		{"a value added to Content-Type in a response", oas3, "paths", header, `Content-Type: {schema: {enum: [a]}}`, `Content-Type: {schema: {enum: [a, b]}}`,
			[]string{"info added document.paths./a.post.responses[200].headers.Content-Type.schema.enum"}},
		{"another required header added to a webhook response", oas3, "webhooks", header, ``, `X-A: {required: true, schema: {type: string}}`,
			[]string{"error added document.webhooks./a.post.responses[200].headers.X-A"}},
		{"another header made required in a webhook response", oas3, "webhooks", header, `X-A: {schema: {type: string}}`, `X-A: {required: true, schema: {type: string}}`,
			[]string{"error modified document.webhooks./a.post.responses[200].headers.X-A.required"}},
		{"a value added to another header in a response", oas3, "paths", header, `X-A: {schema: {enum: [a]}}`, `X-A: {schema: {enum: [a, b]}}`,
			[]string{"error added document.paths./a.post.responses[200].headers.X-A.schema.enum"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			build := func(entry string) string {
				if tt.where == parameter {
					return doc(tt.version, tt.root, entry, "")
				}
				return doc(tt.version, tt.root, "", entry)
			}
			assert.Equal(t, tt.want, gradedSummaries(diffCaseSpecs(t, build(tt.before), build(tt.after))))
		})
	}

	reusable := func(name, required string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    post:
      parameters: [{$ref: "#/components/parameters/P"}]
      responses: {"200": {description: ok}}
components:
  parameters:
    P: {name: ` + name + `, in: header, required: ` + required + `, schema: {type: string}}
`
	}
	for name, want := range map[string]string{"Accept": "info", "X-Opt": "error"} {
		t.Run("a reusable "+name+" made required", func(t *testing.T) {
			result := diffCaseSpecs(t, reusable(name, "false"), reusable(name, "true"))
			assert.Equal(t, []string{want + " modified document.components.parameters.P.required"}, gradedSummaries(result))
		})
	}
}

// A $ref changed alike in an ignored header and in another one is compared for each,
// and a keyword around the reference in the ignored one refuses nothing a client sent.
func TestDiffIgnoredHeaderBehindChangedRef(t *testing.T) {
	doc := func(name, accept string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    post:
      parameters:
        - {name: Accept, in: header, schema: ` + strings.Replace(accept, "NAME", name, 1) + `}
        - {name: X-Opt, in: header, schema: {$ref: "#/components/schemas/` + name + `"}}
      responses: {"200": {description: ok}}
components:
  schemas:
    Old: {properties: {a: {enum: [a, b]}, b: {type: string}}}
    New: {properties: {a: {enum: [a]}}}
`
	}
	const at = "document.paths./a.post.parameters["
	for _, accept := range []string{`{$ref: "#/components/schemas/NAME"}`, `{allOf: [{$ref: "#/components/schemas/NAME"}], unevaluatedProperties: false}`} {
		graded := gradedSummaries(diffCaseSpecs(t, doc("Old", accept), doc("New", accept)))
		assert.Contains(t, graded, "error removed "+at+"X-Opt:header].schema.properties.a.enum", accept)
		ignored := 0
		for _, summary := range graded {
			if strings.Contains(summary, at+"Accept:header]") {
				ignored++
				assert.NotContains(t, summary, "error", accept)
			}
		}
		assert.NotZero(t, ignored, accept)
	}
}

// The mark of a header OAS 3 says is ignored holds for that header only: what is
// compared after it in the operation is graded as it is without one.
func TestDiffIgnoredHeaderMarkEndsWithTheHeader(t *testing.T) {
	doc := func(sent, received string) string {
		return `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    post:
      parameters:
        - {name: Accept, in: header, schema: {type: string}}
      requestBody: {content: {application/json: {schema: {type: string, enum: ` + sent + `}}}}
      responses:
        "200":
          description: ok
          headers:
            Content-Type: {schema: {type: string}}
            X-Kind: {schema: {type: string, enum: ` + received + `}}
          content: {application/json: {schema: {type: string, enum: ` + received + `}}}
`
	}
	source, target := parseCase(t, doc(`[a, b]`, `[a]`)), parseCase(t, doc(`[a]`, `[a, b]`))
	d := New()
	d.Mode = ModeBreaking
	for range 50 {
		result, err := d.DiffParsed(source, target)
		require.NoError(t, err)
		require.ElementsMatch(t, []string{
			"error removed document.paths./a.post.requestBody.content.application/json.schema.enum",
			"error added document.paths./a.post.responses[200].content.application/json.schema.enum",
			"error added document.paths./a.post.responses[200].headers.X-Kind.schema.enum",
		}, gradedSummaries(result))
	}
}

// OAS 2.0 ignores no header, so a header that only one of two documents ignores is
// graded as any other is, whichever of the two is the 2.0 one.
func TestDiffHeaderIgnoredByOneDocumentOnly(t *testing.T) {
	older := func(required string) string {
		return `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: Accept, in: header, required: ` + required + `, type: string}
        - {$ref: "#/parameters/Auth"}
      responses:
        "200":
          description: ok
          headers:
            Content-Type: {type: string}
parameters:
  Auth: {name: Authorization, in: header, required: ` + required + `, type: string}
`
	}
	newer := func(required string) string {
		return `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: Accept, in: header, required: ` + required + `, schema: {type: string}}
        - {$ref: "#/components/parameters/Auth"}
      responses:
        "200":
          description: ok
          headers:
            Content-Type: {schema: {type: string}}
components:
  parameters:
    Auth: {name: Authorization, in: header, required: ` + required + `, schema: {type: string}}
`
	}
	for _, pair := range [][2]string{{older("false"), newer("true")}, {newer("false"), older("true")}} {
		graded := gradedSummaries(diffCaseSpecs(t, pair[0], pair[1]))
		assert.Contains(t, graded, "error modified document.paths./a.get.parameters[Accept:header].required")
		assert.Contains(t, graded, "error modified document.paths./a.get.parameters[Authorization:header].required")
		assert.Contains(t, graded, "error modified document.paths./a.get.responses[200].headers.Content-Type.type")
	}
}

// A component an ignored header names is graded where it is declared, where any
// other header or body may use it.
func TestDiffComponentOfAnIgnoredHeader(t *testing.T) {
	doc := func(received, sent string) string {
		return `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: Accept, in: header, schema: {$ref: "#/components/schemas/Kind"}}
      responses:
        "200":
          description: ok
          headers:
            Content-Type: {$ref: "#/components/headers/CT"}
components:
  headers:
    CT: {schema: {type: string, enum: ` + received + `}}
  schemas:
    Kind: {type: string, enum: ` + sent + `}
`
	}
	graded := gradedSummaries(diffCaseSpecs(t, doc(`[a]`, `[a, b]`), doc(`[a, b]`, `[a]`)))
	require.Len(t, graded, 2)
	for _, summary := range graded {
		grade, _, _ := strings.Cut(summary, " ")
		assertGrade(t, careful, grade)
	}
}
