package converter

import (
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestConvertParametersToOAS2 tests the convertParametersToOAS2 method.
func TestConvertParametersToOAS2(t *testing.T) {
	tests := []struct {
		name      string
		params    []*parser.Parameter
		wantCount int
		wantNil   bool
	}{
		{
			name:      "nil parameters",
			params:    nil,
			wantNil:   true,
			wantCount: 0,
		},
		{
			name:      "empty parameters",
			params:    []*parser.Parameter{},
			wantNil:   true,
			wantCount: 0,
		},
		{
			name: "single parameter",
			params: []*parser.Parameter{
				{
					Name:        "id",
					In:          "path",
					Description: "User ID",
					Required:    true,
					Schema: &parser.Schema{
						Type: "string",
					},
				},
			},
			wantNil:   false,
			wantCount: 1,
		},
		{
			name: "multiple parameters",
			params: []*parser.Parameter{
				{
					Name: "id",
					In:   "path",
					Schema: &parser.Schema{
						Type: "integer",
					},
				},
				{
					Name: "filter",
					In:   "query",
					Schema: &parser.Schema{
						Type: "string",
					},
				},
			},
			wantNil:   false,
			wantCount: 2,
		},
		{
			name: "parameters with nil entries",
			params: []*parser.Parameter{
				{
					Name: "id",
					In:   "path",
					Schema: &parser.Schema{
						Type: "string",
					},
				},
				nil,
				{
					Name: "filter",
					In:   "query",
					Schema: &parser.Schema{
						Type: "string",
					},
				},
			},
			wantNil:   false,
			wantCount: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := New()
			result := &ConversionResult{}
			converted := c.convertParametersToOAS2(tt.params, result, "test.path")

			if tt.wantNil {
				assert.Nil(t, converted, "Expected nil result for empty parameters")
			} else {
				require.NotNil(t, converted, "Expected non-nil result")
				assert.Len(t, converted, tt.wantCount, "Expected %d converted parameters", tt.wantCount)
			}
		})
	}
}

// TestConvertSecuritySchemes tests the convertSecuritySchemes method.
func TestConvertSecuritySchemes(t *testing.T) {
	tests := []struct {
		name         string
		src          *parser.OAS3Document
		wantSchemes  int
		checkIssues  bool
		expectedType string
		schemeName   string
	}{
		{
			name: "no security schemes",
			src: &parser.OAS3Document{
				Components: nil,
			},
			wantSchemes: 0,
		},
		{
			name: "basic http auth",
			src: &parser.OAS3Document{
				Components: &parser.Components{
					SecuritySchemes: map[string]*parser.SecurityScheme{
						"basicAuth": {
							Type:   "http",
							Scheme: "basic",
						},
					},
				},
			},
			wantSchemes:  1,
			expectedType: "basic",
			schemeName:   "basicAuth",
		},
		{
			name: "non-basic http auth",
			src: &parser.OAS3Document{
				Components: &parser.Components{
					SecuritySchemes: map[string]*parser.SecurityScheme{
						"bearerAuth": {
							Type:   "http",
							Scheme: "bearer",
						},
					},
				},
			},
			wantSchemes:  1,
			checkIssues:  true,
			expectedType: "basic", // Converted to basic
			schemeName:   "bearerAuth",
		},
		{
			name: "oauth2 implicit flow",
			src: &parser.OAS3Document{
				Components: &parser.Components{
					SecuritySchemes: map[string]*parser.SecurityScheme{
						"oauth2": {
							Type: "oauth2",
							Flows: &parser.OAuthFlows{
								Implicit: &parser.OAuthFlow{
									AuthorizationURL: "https://example.com/oauth/authorize",
									Scopes: map[string]string{
										"read":  "Read access",
										"write": "Write access",
									},
								},
							},
						},
					},
				},
			},
			wantSchemes:  1,
			expectedType: "oauth2",
			schemeName:   "oauth2",
		},
		{
			name: "oauth2 password flow",
			src: &parser.OAS3Document{
				Components: &parser.Components{
					SecuritySchemes: map[string]*parser.SecurityScheme{
						"oauth2": {
							Type: "oauth2",
							Flows: &parser.OAuthFlows{
								Password: &parser.OAuthFlow{
									TokenURL: "https://example.com/oauth/token",
									Scopes: map[string]string{
										"read": "Read access",
									},
								},
							},
						},
					},
				},
			},
			wantSchemes:  1,
			expectedType: "oauth2",
			schemeName:   "oauth2",
		},
		{
			name: "oauth2 client credentials flow",
			src: &parser.OAS3Document{
				Components: &parser.Components{
					SecuritySchemes: map[string]*parser.SecurityScheme{
						"oauth2": {
							Type: "oauth2",
							Flows: &parser.OAuthFlows{
								ClientCredentials: &parser.OAuthFlow{
									TokenURL: "https://example.com/oauth/token",
									Scopes: map[string]string{
										"admin": "Admin access",
									},
								},
							},
						},
					},
				},
			},
			wantSchemes:  1,
			expectedType: "oauth2",
			schemeName:   "oauth2",
		},
		{
			name: "oauth2 authorization code flow",
			src: &parser.OAS3Document{
				Components: &parser.Components{
					SecuritySchemes: map[string]*parser.SecurityScheme{
						"oauth2": {
							Type: "oauth2",
							Flows: &parser.OAuthFlows{
								AuthorizationCode: &parser.OAuthFlow{
									AuthorizationURL: "https://example.com/oauth/authorize",
									TokenURL:         "https://example.com/oauth/token",
									Scopes: map[string]string{
										"read": "Read access",
									},
								},
							},
						},
					},
				},
			},
			wantSchemes:  1,
			expectedType: "oauth2",
			schemeName:   "oauth2",
		},
		{
			name: "oauth2 multiple flows",
			src: &parser.OAS3Document{
				Components: &parser.Components{
					SecuritySchemes: map[string]*parser.SecurityScheme{
						"oauth2": {
							Type: "oauth2",
							Flows: &parser.OAuthFlows{
								Implicit: &parser.OAuthFlow{
									AuthorizationURL: "https://example.com/oauth/authorize",
									Scopes:           map[string]string{"read": "Read"},
								},
								Password: &parser.OAuthFlow{
									TokenURL: "https://example.com/oauth/token",
									Scopes:   map[string]string{"write": "Write"},
								},
							},
						},
					},
				},
			},
			wantSchemes:  1,
			checkIssues:  true, // Should warn about multiple flows
			expectedType: "oauth2",
			schemeName:   "oauth2",
		},
		{
			name: "oauth2 no flows",
			src: &parser.OAS3Document{
				Components: &parser.Components{
					SecuritySchemes: map[string]*parser.SecurityScheme{
						"oauth2": {
							Type:  "oauth2",
							Flows: &parser.OAuthFlows{},
						},
					},
				},
			},
			wantSchemes:  1,
			checkIssues:  true, // Should warn about no flows
			expectedType: "oauth2",
			schemeName:   "oauth2",
		},
		{
			name: "openIdConnect",
			src: &parser.OAS3Document{
				Components: &parser.Components{
					SecuritySchemes: map[string]*parser.SecurityScheme{
						"openId": {
							Type:             "openIdConnect",
							OpenIDConnectURL: "https://example.com/.well-known/openid-configuration",
						},
					},
				},
			},
			wantSchemes: 0, // Should be skipped with critical issue
			checkIssues: true,
		},
		{
			name: "apiKey scheme",
			src: &parser.OAS3Document{
				Components: &parser.Components{
					SecuritySchemes: map[string]*parser.SecurityScheme{
						"apiKey": {
							Type: "apiKey",
							Name: "X-API-Key",
							In:   "header",
						},
					},
				},
			},
			wantSchemes:  1,
			expectedType: "apiKey",
			schemeName:   "apiKey",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := New()
			dst := &parser.OAS2Document{}
			result := &ConversionResult{}

			c.convertSecuritySchemes(tt.src, dst, result)

			if tt.wantSchemes == 0 {
				if dst.SecurityDefinitions != nil {
					assert.Len(t, dst.SecurityDefinitions, 0, "Expected no security definitions")
				}
			} else {
				require.NotNil(t, dst.SecurityDefinitions, "Expected security definitions to be created")
				require.Len(t, dst.SecurityDefinitions, tt.wantSchemes, "Expected %d security schemes", tt.wantSchemes)

				if tt.schemeName != "" && tt.expectedType != "" {
					scheme, exists := dst.SecurityDefinitions[tt.schemeName]
					require.True(t, exists, "Expected scheme %s to exist", tt.schemeName)
					assert.Equal(t, tt.expectedType, scheme.Type, "Expected type %s", tt.expectedType)
				}
			}

			if tt.checkIssues {
				assert.NotEmpty(t, result.Issues, "Expected conversion issues")
			}
		})
	}
}

// TestConvertOAS3OperationToOAS2_EdgeCases tests edge cases in convertOAS3OperationToOAS2.
func TestConvertOAS3OperationToOAS2_EdgeCases(t *testing.T) {
	tests := []struct {
		name        string
		operation   *parser.Operation
		doc         *parser.OAS2Document
		checkResult func(*testing.T, *parser.Operation, *ConversionResult)
	}{
		{
			name: "operation with callbacks",
			operation: &parser.Operation{
				Summary:   "Create webhook",
				Responses: &parser.Responses{},
				Callbacks: map[string]*parser.Callback{
					"onData": {
						"{$request.body#/callbackUrl}": &parser.PathItem{
							Post: &parser.Operation{
								Summary: "Callback",
							},
						},
					},
				},
			},
			doc: &parser.OAS2Document{},
			checkResult: func(t *testing.T, op *parser.Operation, result *ConversionResult) {
				assert.NotNil(t, op)
				assert.NotEmpty(t, result.Issues, "Expected issue about callbacks")
				foundCallback := false
				for _, issue := range result.Issues {
					if issue.Severity == SeverityCritical && strings.Contains(issue.Message, "callbacks") {
						foundCallback = true
						break
					}
				}
				assert.True(t, foundCallback, "Expected critical issue about callbacks")
			},
		},
		{
			name: "operation with requestBody and consumes",
			operation: &parser.Operation{
				Summary: "Upload file",
				RequestBody: &parser.RequestBody{
					Content: map[string]*parser.MediaType{
						"application/json": {
							Schema: &parser.Schema{Type: "object"},
						},
						"application/xml": {
							Schema: &parser.Schema{Type: "object"},
						},
					},
				},
				Responses: &parser.Responses{},
			},
			doc: &parser.OAS2Document{},
			checkResult: func(t *testing.T, op *parser.Operation, result *ConversionResult) {
				assert.NotNil(t, op)
				assert.NotEmpty(t, op.Parameters, "Expected body parameter")
				assert.NotEmpty(t, op.Consumes, "Expected consumes to be set")
			},
		},
		{
			name: "operation with response produces",
			operation: &parser.Operation{
				Summary: "Get data",
				Responses: &parser.Responses{
					Default: &parser.Response{
						Description: "Default response",
						Content: map[string]*parser.MediaType{
							"application/json": {
								Schema: &parser.Schema{Type: "object"},
							},
						},
					},
					Codes: map[string]*parser.Response{
						"200": {
							Description: "Success",
							Content: map[string]*parser.MediaType{
								"application/xml": {
									Schema: &parser.Schema{Type: "object"},
								},
							},
						},
					},
				},
			},
			doc: &parser.OAS2Document{},
			checkResult: func(t *testing.T, op *parser.Operation, result *ConversionResult) {
				assert.NotNil(t, op)
				assert.NotEmpty(t, op.Produces, "Expected produces to be set")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := New()
			result := &ConversionResult{}
			converted := c.convertOAS3OperationToOAS2(tt.operation, tt.doc, result, "paths./test.get")

			tt.checkResult(t, converted, result)
		})
	}
}

// TestConvertServersToHostBasePath tests the convertServersToHostBasePath method.
func TestConvertServersToHostBasePath(t *testing.T) {
	tests := []struct {
		name           string
		src            *parser.OAS3Document
		expectedHost   string
		expectedBase   string
		expectedScheme []string
		checkIssues    bool
	}{
		{
			name: "no servers",
			src: &parser.OAS3Document{
				Servers: []*parser.Server{},
			},
			expectedHost:   "localhost",
			expectedBase:   "/",
			expectedScheme: []string{"https"},
			checkIssues:    true,
		},
		{
			name: "single server",
			src: &parser.OAS3Document{
				Servers: []*parser.Server{
					{URL: "https://api.example.com/v1"},
				},
			},
			expectedHost:   "api.example.com",
			expectedBase:   "/v1",
			expectedScheme: []string{"https"},
		},
		{
			name: "multiple servers",
			src: &parser.OAS3Document{
				Servers: []*parser.Server{
					{URL: "https://api.example.com/v1"},
					{URL: "http://staging.example.com/v1"},
				},
			},
			expectedHost:   "api.example.com",
			expectedBase:   "/v1",
			expectedScheme: []string{"https"},
			checkIssues:    true, // Should warn about multiple servers
		},
		{
			name: "server with variables",
			src: &parser.OAS3Document{
				Servers: []*parser.Server{
					{
						URL: "https://api.example.com/v1",
						Variables: map[string]parser.ServerVariable{
							"version": {
								Default: "v1",
							},
						},
					},
				},
			},
			expectedHost:   "api.example.com",
			expectedBase:   "/v1",
			expectedScheme: []string{"https"},
			checkIssues:    true, // Should warn about variables
		},
		{
			name: "invalid server URL",
			src: &parser.OAS3Document{
				Servers: []*parser.Server{
					{URL: "://invalid-url"},
				},
			},
			expectedHost:   "localhost",
			expectedBase:   "/",
			expectedScheme: []string{"https"},
			checkIssues:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := New()
			dst := &parser.OAS2Document{}
			result := &ConversionResult{}

			c.convertServersToHostBasePath(tt.src, dst, result)

			assert.Equal(t, tt.expectedHost, dst.Host, "Expected host %s", tt.expectedHost)
			assert.Equal(t, tt.expectedBase, dst.BasePath, "Expected basePath %s", tt.expectedBase)
			assert.Equal(t, tt.expectedScheme, dst.Schemes, "Expected schemes %v", tt.expectedScheme)

			if tt.checkIssues {
				assert.NotEmpty(t, result.Issues, "Expected conversion issues")
			}
		})
	}
}

// TestConvertOAS3PathItemToOAS2_Trace tests TRACE method handling in convertOAS3PathItemToOAS2.
func TestConvertOAS3PathItemToOAS2_Trace(t *testing.T) {
	c := New()
	pathItem := &parser.PathItem{
		Trace: &parser.Operation{
			Summary:   "Trace endpoint",
			Responses: &parser.Responses{},
		},
	}
	doc := &parser.OAS2Document{}
	result := &ConversionResult{}

	converted := c.convertOAS3PathItemToOAS2(pathItem, doc, result, "paths./test")

	assert.NotNil(t, converted)
	assert.Nil(t, converted.Trace, "TRACE should not be in OAS 2.0")
	require.NotEmpty(t, result.Issues, "Expected issue about TRACE method")

	foundTrace := false
	for _, issue := range result.Issues {
		if issue.Severity == SeverityCritical && strings.Contains(issue.Message, "TRACE") {
			foundTrace = true
			break
		}
	}
	assert.True(t, foundTrace, "Expected critical issue about TRACE method")
}

// TestConvertOAS3PathItemToOAS2_Query tests QUERY method handling in convertOAS3PathItemToOAS2.
func TestConvertOAS3PathItemToOAS2_Query(t *testing.T) {
	c := New()
	pathItem := &parser.PathItem{
		Query: &parser.Operation{
			Summary:   "Query endpoint",
			Responses: &parser.Responses{},
		},
	}
	doc := &parser.OAS2Document{}
	result := &ConversionResult{}

	converted := c.convertOAS3PathItemToOAS2(pathItem, doc, result, "paths./search")

	assert.NotNil(t, converted)
	assert.Nil(t, converted.Query, "QUERY should not be in OAS 2.0")
	require.NotEmpty(t, result.Issues, "Expected issue about QUERY method")

	foundQuery := false
	for _, issue := range result.Issues {
		if issue.Severity == SeverityCritical && strings.Contains(issue.Message, "QUERY") {
			foundQuery = true
			break
		}
	}
	assert.True(t, foundQuery, "Expected critical issue about QUERY method")
}

// TestConvertOAS3ToOAS2_SchemaFeatureDetection tests end-to-end detection of OAS 3.x
// schema features during conversion to OAS 2.0 via ConvertParsed.
func TestConvertOAS3ToOAS2_SchemaFeatureDetection(t *testing.T) {
	tests := []struct {
		name            string
		schema          *parser.Schema
		expectedKeyword string
	}{
		{
			name:            "writeOnly in component schema",
			schema:          &parser.Schema{Type: "string", WriteOnly: true},
			expectedKeyword: "writeOnly",
		},
		{
			name:            "deprecated in component schema",
			schema:          &parser.Schema{Type: "object", Deprecated: true},
			expectedKeyword: "deprecated",
		},
		{
			name: "if in component schema",
			schema: &parser.Schema{
				Type: "object",
				If:   &parser.Schema{Properties: map[string]*parser.Schema{"x": {Type: "string"}}},
			},
			expectedKeyword: "if",
		},
		{
			name: "contains in component schema",
			schema: &parser.Schema{
				Type:     "array",
				Contains: &parser.Schema{Type: "integer"},
			},
			expectedKeyword: "contains",
		},
		{
			name: "propertyNames in component schema",
			schema: &parser.Schema{
				Type:          "object",
				PropertyNames: &parser.Schema{Pattern: "^[a-z]+$"},
			},
			expectedKeyword: "propertyNames",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := &parser.OAS3Document{
				OpenAPI: "3.1.0",
				Info:    &parser.Info{Title: "Test API", Version: "1.0.0"},
				Paths:   map[string]*parser.PathItem{},
				Components: &parser.Components{
					Schemas: map[string]*parser.Schema{
						"TestSchema": tt.schema,
					},
				},
			}

			parseResult := parser.ParseResult{
				Document:   doc,
				Version:    "3.1.0",
				OASVersion: parser.OASVersion310,
				Data:       make(map[string]any),
				SourcePath: "test.yaml",
			}

			c := New()
			result, err := c.ConvertParsed(parseResult, "2.0")

			require.NoError(t, err)
			require.NotNil(t, result)

			found := false
			for _, issue := range result.Issues {
				if strings.Contains(issue.Message, tt.expectedKeyword) {
					found = true
					assert.Equal(t, SeverityWarning, issue.Severity,
						"Feature detection issues should be warnings")
					assert.Contains(t, issue.Path, "components.schemas.TestSchema",
						"Issue path should reference the schema")
					break
				}
			}
			assert.True(t, found, "Should have issue for %s", tt.expectedKeyword)
		})
	}
}

// TestConvertOAS3ParameterToOAS2_TypeFallback tests type inference from composite schemas.
func TestConvertOAS3ParameterToOAS2_TypeFallback(t *testing.T) {
	tests := []struct {
		name         string
		param        *parser.Parameter
		expectedType string
		// lossless marks a schema an inline declaration carries in full.
		lossless bool
	}{
		{
			name: "allOf with concrete type",
			param: &parser.Parameter{
				Name: "filter",
				In:   "query",
				Schema: &parser.Schema{
					AllOf: []*parser.Schema{
						{Type: "string"},
						{Description: "filter constraint"},
					},
				},
			},
			expectedType: "string",
			lossless:     true,
		},
		{
			name: "oneOf with concrete types",
			param: &parser.Parameter{
				Name: "id",
				In:   "query",
				Schema: &parser.Schema{
					OneOf: []*parser.Schema{
						{Type: "string"},
						{Type: "integer"},
					},
				},
			},
			expectedType: "string",
		},
		{
			name: "no type defaults to string",
			param: &parser.Parameter{
				Name:   "unknown",
				In:     "query",
				Schema: &parser.Schema{},
			},
			expectedType: "string",
		},
		{
			name: "anyOf with concrete type",
			param: &parser.Parameter{
				Name: "value",
				In:   "query",
				Schema: &parser.Schema{
					AnyOf: []*parser.Schema{
						{Type: "number"},
						{Type: "string"},
					},
				},
			},
			expectedType: "number",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &Converter{}
			result := &ConversionResult{}
			converted := c.convertOAS3ParameterToOAS2(tt.param, result, "parameters.test")

			require.NotNil(t, converted)
			assert.Equal(t, tt.expectedType, converted.Type)
			if tt.lossless {
				assert.Empty(t, result.Issues)
				return
			}
			assert.NotEmpty(t, result.Issues, "expected conversion issue")
		})
	}
}

// TestConvertOAS3ToOAS2_InlineHeaderRefs tests that component header $refs are inlined
// during 3.0-to-2.0 conversion.
func TestConvertOAS3ToOAS2_InlineHeaderRefs(t *testing.T) {
	c := &Converter{}
	result := &ConversionResult{}

	src := parser.ParseResult{
		Version:    "3.0.0",
		OASVersion: parser.OASVersion300,
		Document: &parser.OAS3Document{
			OpenAPI:    "3.0.0",
			OASVersion: parser.OASVersion300,
			Info:       &parser.Info{Title: "Test", Version: "1.0.0"},
			Paths: parser.Paths{
				"/test": &parser.PathItem{
					Get: &parser.Operation{
						OperationID: "getTest",
						Responses: &parser.Responses{
							Codes: map[string]*parser.Response{
								"200": {
									Description: "OK",
									Headers: map[string]*parser.Header{
										"X-Rate-Limit": {
											Ref: "#/components/headers/X-Rate-Limit",
										},
									},
								},
							},
						},
					},
				},
			},
			Components: &parser.Components{
				Headers: map[string]*parser.Header{
					"X-Rate-Limit": {
						Description: "Rate limit",
						Schema:      &parser.Schema{Type: "integer"},
					},
				},
			},
		},
	}

	err := c.convertOAS3ToOAS2(src, result)
	require.NoError(t, err)

	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)

	pathItem, ok := doc.Paths["/test"]
	require.True(t, ok, "path /test should exist")
	require.NotNil(t, pathItem.Get, "GET operation should exist")
	require.NotNil(t, pathItem.Get.Responses, "responses should exist")
	require.NotNil(t, pathItem.Get.Responses.Codes, "response codes should exist")
	resp, ok := pathItem.Get.Responses.Codes["200"]
	require.True(t, ok, "200 response should exist")
	require.NotNil(t, resp.Headers, "headers should exist")
	require.Contains(t, resp.Headers, "X-Rate-Limit")

	header := resp.Headers["X-Rate-Limit"]
	assert.Empty(t, header.Ref, "ref should be resolved")
	assert.Equal(t, "Rate limit", header.Description)
}

// TestConvertOAS3ToOAS2_NestedSchemaFeatureDetection tests end-to-end detection of OAS 3.x
// schema features in nested schemas during conversion to OAS 2.0 via ConvertParsed.
func TestConvertOAS3ToOAS2_NestedSchemaFeatureDetection(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.1.0",
		Info:    &parser.Info{Title: "Test API", Version: "1.0.0"},
		Paths:   map[string]*parser.PathItem{},
		Components: &parser.Components{
			Schemas: map[string]*parser.Schema{
				"User": {
					Type: "object",
					Properties: map[string]*parser.Schema{
						"name":     {Type: "string"},
						"password": {Type: "string", WriteOnly: true},
					},
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Document:   doc,
		Version:    "3.1.0",
		OASVersion: parser.OASVersion310,
		Data:       make(map[string]any),
		SourcePath: "test.yaml",
	}

	c := New()
	result, err := c.ConvertParsed(parseResult, "2.0")

	require.NoError(t, err)
	require.NotNil(t, result)

	// Verify that the nested writeOnly feature was detected
	found := false
	for _, issue := range result.Issues {
		if strings.Contains(issue.Message, "writeOnly") &&
			strings.Contains(issue.Path, "properties.password") {
			found = true
			assert.Equal(t, SeverityWarning, issue.Severity,
				"Nested feature detection issues should be warnings")
			break
		}
	}
	assert.True(t, found,
		"Should detect writeOnly in nested property User.properties.password")
}

// TestOAS2ResponseKey pins the mapping a wildcard range takes on its way to OAS
// 2.0, which admits one property per HTTP status code and so cannot spell a
// range. The collision case is what makes the result order-independent: map
// iteration is random, so the decision has to read the source map rather than
// whatever the destination happens to hold when the range is reached.
func TestOAS2ResponseKey(t *testing.T) {
	tests := []struct {
		name        string
		code        string
		codes       map[string]*parser.Response
		wantKey     string
		wantCarried bool
	}{
		{
			name:        "numeric code is carried as written",
			code:        "404",
			codes:       map[string]*parser.Response{"404": {}},
			wantKey:     "404",
			wantCarried: true,
		},
		{
			name:        "2XX becomes 200",
			code:        "2XX",
			codes:       map[string]*parser.Response{"2XX": {}},
			wantKey:     "200",
			wantCarried: true,
		},
		{
			name:        "5XX becomes 500",
			code:        "5XX",
			codes:       map[string]*parser.Response{"5XX": {}},
			wantKey:     "500",
			wantCarried: true,
		},
		{
			name:        "1XX becomes 100",
			code:        "1XX",
			codes:       map[string]*parser.Response{"1XX": {}},
			wantKey:     "100",
			wantCarried: true,
		},
		{
			name:        "2XX is dropped when 200 is already declared",
			code:        "2XX",
			codes:       map[string]*parser.Response{"200": {}, "2XX": {}},
			wantCarried: false,
		},
		{
			name:        "2XX survives a 201 that does not collide with it",
			code:        "2XX",
			codes:       map[string]*parser.Response{"201": {}, "2XX": {}},
			wantKey:     "200",
			wantCarried: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key, carried := oas2ResponseKey(tt.code, tt.codes)
			assert.Equal(t, tt.wantCarried, carried)
			if tt.wantCarried {
				assert.Equal(t, tt.wantKey, key)
			}
		})
	}
}

// TestDownconvertWildcardRangesProduceValidOAS2 is the end-to-end assertion the
// unit table above cannot make: the converted document must be one OAS 2.0
// accepts. Carrying "2XX" across as written produced a document oastools itself
// rejects while reporting the conversion successful.
func TestDownconvertWildcardRangesProduceValidOAS2(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.4",
		OASVersion: parser.OASVersion304,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Paths: parser.Paths{
			"/pets": {
				Get: &parser.Operation{
					OperationID: "listPets",
					Responses: &parser.Responses{
						Codes: map[string]*parser.Response{
							"2XX": {Description: "ranged success"},
							"5XX": {Description: "ranged failure"},
						},
					},
				},
			},
		},
	}

	c := New()
	result, err := c.ConvertParsed(parser.ParseResult{
		Document:   doc,
		Version:    "3.0.4",
		OASVersion: parser.OASVersion304,
		Data:       make(map[string]any),
		SourcePath: "test.yaml",
	}, "2.0")
	require.NoError(t, err)
	require.NotNil(t, result)

	converted, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok, "converting to 2.0 must produce an OAS2Document")

	codes := converted.Paths["/pets"].Get.Responses.Codes
	assert.Contains(t, codes, "200", "2XX carries across as the first code it covers")
	assert.Contains(t, codes, "500", "5XX carries across as the first code it covers")
	assert.NotContains(t, codes, "2XX", "OAS 2.0 cannot spell a wildcard range")
	assert.NotContains(t, codes, "5XX", "OAS 2.0 cannot spell a wildcard range")

	// The response itself must survive the rename, or the conversion has
	// dropped what the document described.
	require.NotNil(t, codes["200"])
	assert.Equal(t, "ranged success", codes["200"].Description)

	messages := make([]string, 0, len(result.Issues))
	for _, issue := range result.Issues {
		messages = append(messages, issue.Message)
	}
	joined := strings.Join(messages, "\n")
	assert.Contains(t, joined, "Wildcard response range '2XX' is not supported in OAS 2.0")
	assert.Contains(t, joined, "Wildcard response range '5XX' is not supported in OAS 2.0")
}

// TestDownconvertWildcardRangeYieldsToASpecificCode covers the collision: the
// document declares both the range and the code the range would become, and the
// specific one describes the same response more precisely.
func TestDownconvertWildcardRangeYieldsToASpecificCode(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.4",
		OASVersion: parser.OASVersion304,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Paths: parser.Paths{
			"/pets": {
				Get: &parser.Operation{
					OperationID: "listPets",
					Responses: &parser.Responses{
						Codes: map[string]*parser.Response{
							"200": {Description: "the specific one"},
							"2XX": {Description: "the range"},
						},
					},
				},
			},
		},
	}

	c := New()
	result, err := c.ConvertParsed(parser.ParseResult{
		Document:   doc,
		Version:    "3.0.4",
		OASVersion: parser.OASVersion304,
		Data:       make(map[string]any),
		SourcePath: "test.yaml",
	}, "2.0")
	require.NoError(t, err)

	converted, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)

	codes := converted.Paths["/pets"].Get.Responses.Codes
	require.NotNil(t, codes["200"])
	assert.Equal(t, "the specific one", codes["200"].Description,
		"the declared code wins over the range that would overwrite it")
	assert.Len(t, codes, 1)

	messages := make([]string, 0, len(result.Issues))
	for _, issue := range result.Issues {
		messages = append(messages, issue.Message+" "+issue.Context)
	}
	assert.Contains(t, strings.Join(messages, "\n"), "more specific, so the range was dropped")
}

// TestNonBodyParameterDemotesToTypeDeclaration pins that a parameter outside the
// body carries an OAS 2.0 type declaration and no Schema Object. Swagger 2.0
// defines 'schema' only for `in: body`, and the validation keywords are lost
// with it if the schema is carried alongside instead of read into the parameter.
func TestNonBodyParameterDemotesToTypeDeclaration(t *testing.T) {
	const source = `openapi: 3.1.0
info:
  title: t
  version: "1.0.0"
paths:
  /a:
    get:
      operationId: a
      parameters:
        - name: q
          in: query
          schema:
            type: string
            maxLength: 5
        - name: tags
          in: query
          schema:
            type: array
            items:
              type: string
              maxLength: 3
      responses:
        "200":
          description: OK
`

	parsed, err := parser.New().ParseBytes([]byte(source))
	require.NoError(t, err)

	result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"))
	require.NoError(t, err)

	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)

	params := doc.Paths["/a"].Get.Parameters
	require.Len(t, params, 2)

	byName := make(map[string]*parser.Parameter, len(params))
	for _, p := range params {
		byName[p.Name] = p
	}

	scalar := byName["q"]
	require.NotNil(t, scalar)
	assert.Nil(t, scalar.Schema, "Swagger 2.0 defines 'schema' only for a body parameter")
	assert.Equal(t, "string", scalar.Type)
	require.NotNil(t, scalar.MaxLength, "the validation keywords move onto the parameter")
	assert.Equal(t, 5, *scalar.MaxLength)

	array := byName["tags"]
	require.NotNil(t, array)
	assert.Nil(t, array.Schema)
	assert.Equal(t, "array", array.Type)
	require.NotNil(t, array.Items, "an array parameter needs an OAS 2.0 Items Object")
	assert.Equal(t, "string", array.Items.Type)
	require.NotNil(t, array.Items.MaxLength)
	assert.Equal(t, 3, *array.Items.MaxLength)
}

// TestBodyParameterKeepsItsSchema is the counterpart: the demotion must not
// reach the one position OAS 2.0 does describe with a Schema Object.
func TestBodyParameterKeepsItsSchema(t *testing.T) {
	const source = `openapi: 3.1.0
info:
  title: t
  version: "1.0.0"
paths:
  /a:
    post:
      operationId: a
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                n: {type: string}
      responses:
        "200":
          description: OK
`

	parsed, err := parser.New().ParseBytes([]byte(source))
	require.NoError(t, err)

	result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"))
	require.NoError(t, err)

	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)

	params := doc.Paths["/a"].Post.Parameters
	require.Len(t, params, 1)
	assert.Equal(t, "body", params[0].In)
	require.NotNil(t, params[0].Schema, "a body parameter is described by a Schema Object")
	assert.Equal(t, "object", params[0].Schema.Type)
	assert.Empty(t, params[0].Type, "a body parameter has no type declaration")
}

// TestNonBodyParameterTypeIsOneOAS2CanName covers the type declaration itself.
// Swagger 2.0 accepts only string, number, integer, boolean and array outside
// the body, so an object type has no spelling there whether it arrives directly
// or through a composite.
func TestNonBodyParameterTypeIsOneOAS2CanName(t *testing.T) {
	const source = `openapi: 3.1.0
info:
  title: t
  version: "1.0.0"
paths:
  /a:
    get:
      operationId: a
      parameters:
        - name: direct
          in: query
          schema:
            type: object
        - name: composite
          in: query
          schema:
            anyOf:
              - type: object
                properties:
                  gt: {type: integer}
              - type: integer
      responses:
        "200":
          description: OK
`

	parsed, err := parser.New().ParseBytes([]byte(source))
	require.NoError(t, err)

	result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"))
	require.NoError(t, err)

	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)

	byName := make(map[string]*parser.Parameter)
	for _, p := range doc.Paths["/a"].Get.Parameters {
		byName[p.Name] = p
	}

	permitted := map[string]bool{"string": true, "number": true, "integer": true, "boolean": true, "array": true}

	direct := byName["direct"]
	require.NotNil(t, direct)
	assert.True(t, permitted[direct.Type], "got type %q, which Swagger 2.0 does not accept here", direct.Type)

	// The composite carries an integer branch beside the object one, and the
	// alternatives are interchangeable, so the branch that survives the
	// demotion should be the one OAS 2.0 can name rather than the first.
	composite := byName["composite"]
	require.NotNil(t, composite)
	assert.Equal(t, "integer", composite.Type)

	var messages string
	for _, issue := range result.Issues {
		messages += issue.Message + "\n"
	}
	assert.Contains(t, messages, "cannot name here", "the direct object type is a loss and has to be reported")
}

// TestInlineSchemaFromNestedComposite covers a type that only a nested
// composite names.
func TestInlineSchemaFromNestedComposite(t *testing.T) {
	nested := &parser.Schema{
		AnyOf: []*parser.Schema{
			{AllOf: []*parser.Schema{{Type: "integer"}}},
		},
	}
	declared := newConverter().inlineSchema(nested, "Parameter", &ConversionResult{}, "p")
	assert.Equal(t, "integer", declared.Type)
	assert.Nil(t, nested.Type, "the source is not written to")
}

// TestConvertFromOAS3_RefusesNonOAS3Source covers the guards that refuse a
// ParseResult whose document is not OAS 3. ConvertParsed routes by version, so
// only a direct call reaches them.
func TestConvertFromOAS3_RefusesNonOAS3Source(t *testing.T) {
	src := parser.ParseResult{Document: &parser.OAS2Document{Swagger: "2.0"}}

	tests := []struct {
		name    string
		convert func(c *Converter, result *ConversionResult) error
	}{
		{
			name: "to OAS 2.0",
			convert: func(c *Converter, result *ConversionResult) error {
				return c.convertOAS3ToOAS2(src, result)
			},
		},
		{
			name: "to OAS 3.x",
			convert: func(c *Converter, result *ConversionResult) error {
				return c.convertOAS3ToOAS3(src, parser.OASVersion310, result)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.convert(New(), &ConversionResult{})
			require.EqualError(t, err, "converter: source document is not an OAS3Document")
		})
	}
}

func TestOAS3OperationServersAreReportedWhenDropped(t *testing.T) {
	res := convertPathItems(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com"}]
paths:
  /a:
    get:
      servers: [{url: "https://other.example.com/v2"}]
      responses: {"200": {description: ok}}
    post:
      servers: []
      responses: {"200": {description: ok}}
  /b:
    get:
      responses: {"200": {description: ok}}
`, "2.0")
	doc, ok := res.Document.(*parser.OAS2Document)
	require.True(t, ok)
	assert.Equal(t, "api.example.com", doc.Host)
	assert.Empty(t, doc.Paths["/a"].Get.Servers)
	requireIssue(t, res, "paths./a.get.servers", SeverityWarning, "Operation servers are dropped")
	assert.Empty(t, issuesAt(res, "paths./a.post.servers"))
	assert.Empty(t, issuesAt(res, "paths./b.get.servers"))
}
