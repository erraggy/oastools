package validator

import (
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// =============================================================================
// validateOAS3Servers Tests
// =============================================================================

func TestValidateOAS3Servers_MissingURL(t *testing.T) {
	// Test: server without URL should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Servers: []*parser.Server{
			{
				// URL intentionally missing
				Description: "Test server",
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about server missing URL
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "servers[0]") &&
			strings.Contains(e.Message, "Server must have a url") {
			foundError = true
			assert.Equal(t, "url", e.Field)
			break
		}
	}
	assert.True(t, foundError, "Should have error about server missing URL")
}

func TestValidateOAS3Servers_VariableMissingDefault(t *testing.T) {
	// Test: server variable without default should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Servers: []*parser.Server{
			{
				URL: "https://{host}.example.com",
				Variables: map[string]parser.ServerVariable{
					"host": {
						DefaultAbsent: true, // Default intentionally missing
						Description:   "Host name",
					},
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about server variable missing default
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "servers[0].variables.host") &&
			strings.Contains(e.Message, "Server variable must have a default value") {
			foundError = true
			assert.Equal(t, "default", e.Field)
			break
		}
	}
	assert.True(t, foundError, "Should have error about server variable missing default")
}

func TestValidateOAS3Servers_VariableDefaultNotInEnum(t *testing.T) {
	// Test: server variable with default not in enum should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Servers: []*parser.Server{
			{
				URL: "https://{env}.example.com",
				Variables: map[string]parser.ServerVariable{
					"env": {
						Default: "staging", // Not in enum
						Enum:    []string{"dev", "prod"},
					},
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about default not in enum
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "servers[0].variables.env") &&
			strings.Contains(e.Message, "must be one of the enum values") {
			foundError = true
			assert.Equal(t, "default", e.Field)
			assert.Equal(t, "staging", e.Value)
			break
		}
	}
	assert.True(t, foundError, "Should have error about default value not in enum")
}

func TestValidateOAS3Servers_ValidServer(t *testing.T) {
	// Test: valid server should not error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Servers: []*parser.Server{
			{
				URL: "https://{env}.example.com",
				Variables: map[string]parser.ServerVariable{
					"env": {
						Default: "prod",
						Enum:    []string{"dev", "staging", "prod"},
					},
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Should not have errors about servers
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "servers[") {
			t.Errorf("Unexpected server error: %s at %s", e.Message, e.Path)
		}
	}
}

func TestValidateOAS3Servers_MultipleServers(t *testing.T) {
	// Test: multiple servers with various issues
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Servers: []*parser.Server{
			{URL: "https://api.example.com"}, // Valid
			{Description: "Missing URL"},     // Invalid - missing URL
			{
				URL: "https://{port}.example.com",
				Variables: map[string]parser.ServerVariable{
					"port": {DefaultAbsent: true}, // Invalid - missing default
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Should have error about servers[1] missing URL
	var foundURLError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "servers[1]") &&
			strings.Contains(e.Message, "Server must have a url") {
			foundURLError = true
			break
		}
	}
	assert.True(t, foundURLError, "Should have error about servers[1] missing URL")

	// Should have error about servers[2].variables.port missing default
	var foundDefaultError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "servers[2].variables.port") &&
			strings.Contains(e.Message, "Server variable must have a default value") {
			foundDefaultError = true
			break
		}
	}
	assert.True(t, foundDefaultError, "Should have error about servers[2].variables.port missing default")
}

// =============================================================================
// validateOAS3SecurityScheme Tests
// =============================================================================

func TestValidateOAS3SecurityScheme_MissingType(t *testing.T) {
	// Test: security scheme without type should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			SecuritySchemes: map[string]*parser.SecurityScheme{
				"noType": {
					// Type intentionally missing
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about missing type
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "components.securitySchemes.noType") &&
			strings.Contains(e.Message, "Security scheme must have a type") {
			foundError = true
			assert.Equal(t, "type", e.Field)
			break
		}
	}
	assert.True(t, foundError, "Should have error about security scheme missing type")
}

// TestValidateOAS3SecurityScheme_RefFormNeedsNoType covers the $ref form, which
// `components.securitySchemes` accepts at every 3.x version. A Reference Object
// carries no `type`, so demanding one rejects a valid document. The alias here
// deliberately sits beside a scheme that is missing `type` for real, so the test
// fails if the guard stops distinguishing them.
func TestValidateOAS3SecurityScheme_RefFormNeedsNoType(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.0.3",
		// validateOAS3 reads doc.OASVersion, not the ParseResult's, so leaving it
		// zero would validate this under an unclassifiable version rather than
		// the 3.0.3 the fixture is written for.
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "T", Version: "1.0.0"},
		Components: &parser.Components{
			SecuritySchemes: map[string]*parser.SecurityScheme{
				"alias": {Ref: "#/components/securitySchemes/real"},
				// apiKey rather than mutualTLS: 3.0 does not define the latter,
				// and the target of the alias has to be valid at the version
				// under test for the alias case to mean anything.
				"real":   {Type: securitySchemeTypeAPIKey, Name: "X-Key", In: parser.ParamInHeader},
				"noType": {},
			},
		},
	}

	v := New()
	result, err := v.ValidateParsed(parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	})
	require.NoError(t, err)

	var aliasReported, noTypeReported bool
	for _, e := range result.Errors {
		if !strings.Contains(e.Message, "Security scheme must have a type") {
			continue
		}
		if strings.Contains(e.Path, "components.securitySchemes.alias") {
			aliasReported = true
		}
		if strings.Contains(e.Path, "components.securitySchemes.noType") {
			noTypeReported = true
		}
	}
	assert.False(t, aliasReported, "a $ref-form security scheme must not be required to have a type")
	assert.True(t, noTypeReported, "a scheme genuinely missing type must still be reported")
}

func TestValidateOAS3SecurityScheme_ApiKeyMissingName(t *testing.T) {
	// Test: apiKey security scheme without name should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			SecuritySchemes: map[string]*parser.SecurityScheme{
				"apiKey": {
					Type: "apiKey",
					In:   "header",
					// Name intentionally missing
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about missing name
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "components.securitySchemes.apiKey") &&
			strings.Contains(e.Message, "API key security scheme must have a name") {
			foundError = true
			assert.Equal(t, "name", e.Field)
			break
		}
	}
	assert.True(t, foundError, "Should have error about apiKey missing name")
}

func TestValidateOAS3SecurityScheme_ApiKeyMissingIn(t *testing.T) {
	// Test: apiKey security scheme without 'in' should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			SecuritySchemes: map[string]*parser.SecurityScheme{
				"apiKey": {
					Type: "apiKey",
					Name: "X-API-Key",
					// In intentionally missing
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about missing 'in'
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "components.securitySchemes.apiKey") &&
			strings.Contains(e.Message, "API key security scheme must specify 'in'") {
			foundError = true
			assert.Equal(t, "in", e.Field)
			break
		}
	}
	assert.True(t, foundError, "Should have error about apiKey missing 'in'")
}

func TestValidateOAS3SecurityScheme_HttpMissingScheme(t *testing.T) {
	// Test: http security scheme without scheme should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			SecuritySchemes: map[string]*parser.SecurityScheme{
				"httpAuth": {
					Type: "http",
					// Scheme intentionally missing
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about missing scheme
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "components.securitySchemes.httpAuth") &&
			strings.Contains(e.Message, "HTTP security scheme must have a scheme") {
			foundError = true
			assert.Equal(t, "scheme", e.Field)
			break
		}
	}
	assert.True(t, foundError, "Should have error about http missing scheme")
}

func TestValidateOAS3SecurityScheme_OAuth2MissingFlows(t *testing.T) {
	// Test: oauth2 security scheme without flows should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			SecuritySchemes: map[string]*parser.SecurityScheme{
				"oauth2": {
					Type: "oauth2",
					// Flows intentionally missing
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about missing flows
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "components.securitySchemes.oauth2") &&
			strings.Contains(e.Message, "OAuth2 security scheme must have flows") {
			foundError = true
			assert.Equal(t, "flows", e.Field)
			break
		}
	}
	assert.True(t, foundError, "Should have error about oauth2 missing flows")
}

func TestValidateOAS3SecurityScheme_OpenIdConnectMissingUrl(t *testing.T) {
	// Test: openIdConnect security scheme without openIdConnectUrl should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			SecuritySchemes: map[string]*parser.SecurityScheme{
				"oidc": {
					Type: "openIdConnect",
					// OpenIDConnectURL intentionally missing
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about missing openIdConnectUrl
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "components.securitySchemes.oidc") &&
			strings.Contains(e.Message, "OpenID Connect security scheme must have openIdConnectUrl") {
			foundError = true
			assert.Equal(t, "openIdConnectUrl", e.Field)
			break
		}
	}
	assert.True(t, foundError, "Should have error about openIdConnect missing url")
}

func TestValidateOAS3SecurityScheme_ValidSecuritySchemes(t *testing.T) {
	// Test: valid security schemes should not error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			SecuritySchemes: map[string]*parser.SecurityScheme{
				"apiKeyAuth": {
					Type: "apiKey",
					Name: "X-API-Key",
					In:   "header",
				},
				"bearerAuth": {
					Type:   "http",
					Scheme: "bearer",
				},
				"basicAuth": {
					Type:   "http",
					Scheme: "basic",
				},
				"oidc": {
					Type:             "openIdConnect",
					OpenIDConnectURL: "https://example.com/.well-known/openid-configuration",
				},
				"oauth2": {
					Type: "oauth2",
					Flows: &parser.OAuthFlows{
						AuthorizationCode: &parser.OAuthFlow{
							AuthorizationURL: "https://example.com/oauth/authorize",
							TokenURL:         "https://example.com/oauth/token",
							Scopes:           map[string]string{"read": "Read access"},
						},
					},
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Should not have errors about security schemes
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "components.securitySchemes.") {
			t.Errorf("Unexpected security scheme error: %s at %s", e.Message, e.Path)
		}
	}
}

func TestValidateOAS3SecurityScheme_NilScheme(t *testing.T) {
	// Test: nil security scheme should be skipped
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			SecuritySchemes: map[string]*parser.SecurityScheme{
				"nilScheme": nil,
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Should not panic and should not error on nil scheme
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "components.securitySchemes.nilScheme") {
			t.Errorf("Unexpected error for nil security scheme: %s", e.Message)
		}
	}
}

// =============================================================================
// validateOAuth2Flows Tests
// =============================================================================

func TestValidateOAuth2Flows_ImplicitMissingAuthorizationUrl(t *testing.T) {
	// Test: implicit flow without authorizationUrl should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			SecuritySchemes: map[string]*parser.SecurityScheme{
				"oauth2": {
					Type: "oauth2",
					Flows: &parser.OAuthFlows{
						Implicit: &parser.OAuthFlow{
							// AuthorizationURL intentionally missing
							Scopes: map[string]string{},
						},
					},
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about missing authorizationUrl
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "flows.implicit") &&
			strings.Contains(e.Message, "Implicit flow must have authorizationUrl") {
			foundError = true
			assert.Equal(t, "authorizationUrl", e.Field)
			break
		}
	}
	assert.True(t, foundError, "Should have error about implicit flow missing authorizationUrl")
}

func TestValidateOAuth2Flows_ImplicitInvalidAuthorizationUrl(t *testing.T) {
	// Test: implicit flow with invalid authorizationUrl should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			SecuritySchemes: map[string]*parser.SecurityScheme{
				"oauth2": {
					Type: "oauth2",
					Flows: &parser.OAuthFlows{
						Implicit: &parser.OAuthFlow{
							AuthorizationURL: "not a valid url",
							Scopes:           map[string]string{},
						},
					},
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about invalid authorizationUrl
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "flows.implicit") &&
			strings.Contains(e.Message, "Invalid URL format for authorizationUrl") {
			foundError = true
			break
		}
	}
	assert.True(t, foundError, "Should have error about invalid authorizationUrl in implicit flow")
}

func TestValidateOAuth2Flows_PasswordMissingTokenUrl(t *testing.T) {
	// Test: password flow without tokenUrl should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			SecuritySchemes: map[string]*parser.SecurityScheme{
				"oauth2": {
					Type: "oauth2",
					Flows: &parser.OAuthFlows{
						Password: &parser.OAuthFlow{
							// TokenURL intentionally missing
							Scopes: map[string]string{},
						},
					},
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about missing tokenUrl
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "flows.password") &&
			strings.Contains(e.Message, "Password flow must have tokenUrl") {
			foundError = true
			assert.Equal(t, "tokenUrl", e.Field)
			break
		}
	}
	assert.True(t, foundError, "Should have error about password flow missing tokenUrl")
}

func TestValidateOAuth2Flows_PasswordInvalidTokenUrl(t *testing.T) {
	// Test: password flow with invalid tokenUrl should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			SecuritySchemes: map[string]*parser.SecurityScheme{
				"oauth2": {
					Type: "oauth2",
					Flows: &parser.OAuthFlows{
						Password: &parser.OAuthFlow{
							TokenURL: "not a valid url",
							Scopes:   map[string]string{},
						},
					},
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about invalid tokenUrl
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "flows.password") &&
			strings.Contains(e.Message, "Invalid URL format for tokenUrl") {
			foundError = true
			break
		}
	}
	assert.True(t, foundError, "Should have error about invalid tokenUrl in password flow")
}

func TestValidateOAuth2Flows_ClientCredentialsMissingTokenUrl(t *testing.T) {
	// Test: clientCredentials flow without tokenUrl should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			SecuritySchemes: map[string]*parser.SecurityScheme{
				"oauth2": {
					Type: "oauth2",
					Flows: &parser.OAuthFlows{
						ClientCredentials: &parser.OAuthFlow{
							// TokenURL intentionally missing
							Scopes: map[string]string{},
						},
					},
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about missing tokenUrl
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "flows.clientCredentials") &&
			strings.Contains(e.Message, "Client credentials flow must have tokenUrl") {
			foundError = true
			assert.Equal(t, "tokenUrl", e.Field)
			break
		}
	}
	assert.True(t, foundError, "Should have error about clientCredentials flow missing tokenUrl")
}

func TestValidateOAuth2Flows_ClientCredentialsInvalidTokenUrl(t *testing.T) {
	// Test: clientCredentials flow with invalid tokenUrl should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			SecuritySchemes: map[string]*parser.SecurityScheme{
				"oauth2": {
					Type: "oauth2",
					Flows: &parser.OAuthFlows{
						ClientCredentials: &parser.OAuthFlow{
							TokenURL: "not a valid url",
							Scopes:   map[string]string{},
						},
					},
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about invalid tokenUrl
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "flows.clientCredentials") &&
			strings.Contains(e.Message, "Invalid URL format for tokenUrl") {
			foundError = true
			break
		}
	}
	assert.True(t, foundError, "Should have error about invalid tokenUrl in clientCredentials flow")
}

func TestValidateOAuth2Flows_AuthorizationCodeMissingAuthorizationUrl(t *testing.T) {
	// Test: authorizationCode flow without authorizationUrl should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			SecuritySchemes: map[string]*parser.SecurityScheme{
				"oauth2": {
					Type: "oauth2",
					Flows: &parser.OAuthFlows{
						AuthorizationCode: &parser.OAuthFlow{
							TokenURL: "https://example.com/oauth/token",
							// AuthorizationURL intentionally missing
							Scopes: map[string]string{},
						},
					},
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about missing authorizationUrl
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "flows.authorizationCode") &&
			strings.Contains(e.Message, "Authorization code flow must have authorizationUrl") {
			foundError = true
			assert.Equal(t, "authorizationUrl", e.Field)
			break
		}
	}
	assert.True(t, foundError, "Should have error about authorizationCode flow missing authorizationUrl")
}

func TestValidateOAuth2Flows_AuthorizationCodeInvalidAuthorizationUrl(t *testing.T) {
	// Test: authorizationCode flow with invalid authorizationUrl should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			SecuritySchemes: map[string]*parser.SecurityScheme{
				"oauth2": {
					Type: "oauth2",
					Flows: &parser.OAuthFlows{
						AuthorizationCode: &parser.OAuthFlow{
							AuthorizationURL: "not a valid url",
							TokenURL:         "https://example.com/oauth/token",
							Scopes:           map[string]string{},
						},
					},
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about invalid authorizationUrl
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "flows.authorizationCode") &&
			strings.Contains(e.Message, "Invalid URL format for authorizationUrl") {
			foundError = true
			break
		}
	}
	assert.True(t, foundError, "Should have error about invalid authorizationUrl in authorizationCode flow")
}

func TestValidateOAuth2Flows_AuthorizationCodeMissingTokenUrl(t *testing.T) {
	// Test: authorizationCode flow without tokenUrl should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			SecuritySchemes: map[string]*parser.SecurityScheme{
				"oauth2": {
					Type: "oauth2",
					Flows: &parser.OAuthFlows{
						AuthorizationCode: &parser.OAuthFlow{
							AuthorizationURL: "https://example.com/oauth/authorize",
							// TokenURL intentionally missing
							Scopes: map[string]string{},
						},
					},
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about missing tokenUrl
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "flows.authorizationCode") &&
			strings.Contains(e.Message, "Authorization code flow must have tokenUrl") {
			foundError = true
			assert.Equal(t, "tokenUrl", e.Field)
			break
		}
	}
	assert.True(t, foundError, "Should have error about authorizationCode flow missing tokenUrl")
}

func TestValidateOAuth2Flows_AuthorizationCodeInvalidTokenUrl(t *testing.T) {
	// Test: authorizationCode flow with invalid tokenUrl should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			SecuritySchemes: map[string]*parser.SecurityScheme{
				"oauth2": {
					Type: "oauth2",
					Flows: &parser.OAuthFlows{
						AuthorizationCode: &parser.OAuthFlow{
							AuthorizationURL: "https://example.com/oauth/authorize",
							TokenURL:         "not a valid url",
							Scopes:           map[string]string{},
						},
					},
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about invalid tokenUrl
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "flows.authorizationCode") &&
			strings.Contains(e.Message, "Invalid URL format for tokenUrl") {
			foundError = true
			break
		}
	}
	assert.True(t, foundError, "Should have error about invalid tokenUrl in authorizationCode flow")
}

func TestValidateOAuth2Flows_AllFlowsValid(t *testing.T) {
	// Test: all valid flows should not error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			SecuritySchemes: map[string]*parser.SecurityScheme{
				"oauth2": {
					Type: "oauth2",
					Flows: &parser.OAuthFlows{
						Implicit: &parser.OAuthFlow{
							AuthorizationURL: "https://example.com/oauth/authorize",
							Scopes:           map[string]string{"read": "Read access"},
						},
						Password: &parser.OAuthFlow{
							TokenURL: "https://example.com/oauth/token",
							Scopes:   map[string]string{"read": "Read access"},
						},
						ClientCredentials: &parser.OAuthFlow{
							TokenURL: "https://example.com/oauth/token",
							Scopes:   map[string]string{"read": "Read access"},
						},
						AuthorizationCode: &parser.OAuthFlow{
							AuthorizationURL: "https://example.com/oauth/authorize",
							TokenURL:         "https://example.com/oauth/token",
							Scopes:           map[string]string{"read": "Read access"},
						},
					},
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Should not have errors about oauth2 flows
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "flows.") {
			t.Errorf("Unexpected OAuth2 flow error: %s at %s", e.Message, e.Path)
		}
	}
}

// =============================================================================
// Additional OAS3 Components Tests
// =============================================================================

func TestValidateOAS3Components_ResponseMissingDescription(t *testing.T) {
	// Test: component response without description should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			Responses: map[string]*parser.Response{
				"NotFound": {
					// Description intentionally missing
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about response missing description
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "components.responses.NotFound") &&
			strings.Contains(e.Message, "Response must have a description") {
			foundError = true
			assert.Equal(t, "description", e.Field)
			break
		}
	}
	assert.True(t, foundError, "Should have error about response missing description")
}

func TestValidateOAS3Components_ParameterMissingSchemaAndContent(t *testing.T) {
	// Test: component parameter without schema or content should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			Parameters: map[string]*parser.Parameter{
				"QueryParam": {
					Name: "filter",
					In:   "query",
					// Schema and Content intentionally missing
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about parameter missing schema or content
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "components.parameters.QueryParam") &&
			strings.Contains(e.Message, "Parameter must have either a schema or content") {
			foundError = true
			break
		}
	}
	assert.True(t, foundError, "Should have error about parameter missing schema or content")
}

func TestValidateOAS3Components_ParameterBothSchemaAndContent(t *testing.T) {
	// Test: component parameter with both schema and content should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			Parameters: map[string]*parser.Parameter{
				"QueryParam": {
					Name:   "filter",
					In:     "query",
					Schema: &parser.Schema{Type: "string"},
					Content: map[string]*parser.MediaType{
						"application/json": {},
					},
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about parameter having both schema and content
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "components.parameters.QueryParam") &&
			strings.Contains(e.Message, "Parameter must not have both schema and content") {
			foundError = true
			break
		}
	}
	assert.True(t, foundError, "Should have error about parameter having both schema and content")
}

func TestValidateOAS3Components_PathParameterNotRequired(t *testing.T) {
	// Test: component path parameter without required: true should error
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
		Components: &parser.Components{
			Parameters: map[string]*parser.Parameter{
				"PathId": {
					Name:     "id",
					In:       "path",
					Schema:   &parser.Schema{Type: "string"},
					Required: false, // Should be true for path params
				},
			},
		},
	}

	parseResult := parser.ParseResult{
		Version:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Document:   doc,
	}

	v := New()
	result, err := v.ValidateParsed(parseResult)
	require.NoError(t, err)

	// Find error about path parameter not having required: true
	var foundError bool
	for _, e := range result.Errors {
		if strings.Contains(e.Path, "components.parameters.PathId") &&
			strings.Contains(e.Message, "Path parameters must have required: true") {
			foundError = true
			assert.Equal(t, "required", e.Field)
			break
		}
	}
	assert.True(t, foundError, "Should have error about path parameter not having required: true")
}

// =============================================================================
// RequestBody Media Type Validation Tests
// =============================================================================

func TestValidateOAS3RequestBody_InvalidMediaType(t *testing.T) {
	tests := []struct {
		name      string
		mediaType string
		wantError bool
	}{
		{
			name:      "invalid media type with leading question mark",
			mediaType: "?invalid",
			wantError: true,
		},
		{
			name:      "invalid media type with leading slash",
			mediaType: "/json",
			wantError: true,
		},
		{
			name:      "valid media type application/json",
			mediaType: "application/json",
			wantError: false,
		},
		{
			name:      "valid media type with vendor prefix",
			mediaType: "application/vnd.api+json",
			wantError: false,
		},
		{
			name:      "valid wildcard media type",
			mediaType: "*/*",
			wantError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := &parser.OAS3Document{
				OpenAPI:    "3.0.3",
				OASVersion: parser.OASVersion303,
				Info:       &parser.Info{Title: "Test API", Version: "1.0.0"},
				Paths: map[string]*parser.PathItem{
					"/test": {
						Post: &parser.Operation{
							OperationID: "testOp",
							RequestBody: &parser.RequestBody{
								Content: map[string]*parser.MediaType{
									tt.mediaType: {
										Schema: &parser.Schema{Type: "object"},
									},
								},
							},
							Responses: &parser.Responses{
								Codes: map[string]*parser.Response{
									"200": {Description: "OK"},
								},
							},
						},
					},
				},
			}

			parseResult := parser.ParseResult{
				Version:    "3.0.3",
				OASVersion: parser.OASVersion303,
				Document:   doc,
			}

			v := New()
			result, err := v.ValidateParsed(parseResult)
			require.NoError(t, err)

			// Look for "Invalid media type" error on the requestBody content path
			var foundMediaTypeError bool
			for _, e := range result.Errors {
				if strings.Contains(e.Path, "requestBody.content.") &&
					strings.Contains(e.Message, "Invalid media type") {
					foundMediaTypeError = true
					break
				}
			}

			if tt.wantError {
				assert.True(t, foundMediaTypeError,
					"Expected 'Invalid media type' error for media type %q", tt.mediaType)
			} else {
				assert.False(t, foundMediaTypeError,
					"Did not expect 'Invalid media type' error for media type %q", tt.mediaType)
			}
		})
	}
}

// TestServerVariableDefaultMayBeEmpty covers the Server Variable Object's
// `default`, which is REQUIRED and a string. "" is a valid string, and the natural
// way to write an optional URL segment, so only a missing key is an error.
func TestServerVariableDefaultMayBeEmpty(t *testing.T) {
	const (
		missing = "Server variable must have a default value"
		notInEn = "must be one of the enum values"
	)

	tests := []struct {
		name string
		spec string
		want string // a message that must be reported, or empty for none
	}{
		{
			name: "3.1 an empty default",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
servers:
  - url: https://{region}example.com
    variables:
      region:
        default: ""
        description: Empty for the global endpoint, or a prefix such as "eu."
paths: {}
`,
		},
		{
			name: "3.0 an empty default that is a member of its enum",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: https://example.com{basePath}
    variables:
      basePath:
        default: ""
        enum: ["", /v2]
paths: {}
`,
		},
		{
			name: "3.0 an empty default in JSON",
			spec: `{"openapi": "3.0.3", "info": {"title": "t", "version": "1"}, "paths": {},
  "servers": [{"url": "https://example.com{p}", "variables": {"p": {"default": ""}}}]}`,
		},
		{
			name: "3.0 a missing default is still an error",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: https://{region}example.com
    variables:
      region:
        description: no default written
paths: {}
`,
			want: missing,
		},
		{
			name: "3.0 a missing default in JSON is still an error",
			spec: `{"openapi": "3.0.3", "info": {"title": "t", "version": "1"}, "paths": {},
  "servers": [{"url": "https://example.com{p}", "variables": {"p": {"description": "d"}}}]}`,
			want: missing,
		},
		{
			name: "3.0 a null default is not a string",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: https://{region}example.com
    variables:
      region:
        default: null
paths: {}
`,
			want: missing,
		},
		{
			name: "3.0 a number is not a string default in YAML",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: https://example.com:{port}
    variables:
      port:
        default: 8443
paths: {}
`,
			want: missing,
		},
		{
			name: "3.0 a number is not a string default in JSON",
			spec: `{"openapi": "3.0.3", "info": {"title": "t", "version": "1"}, "paths": {},
  "servers": [{"url": "https://example.com:{port}", "variables": {"port": {"default": 8443}}}]}`,
			want: missing,
		},
		{
			name: "3.0 a quoted number is a string default",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: https://example.com:{port}
    variables:
      port:
        default: "8443"
paths: {}
`,
		},
		{
			name: "3.0 an empty default outside its enum is still an error",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: https://{region}example.com
    variables:
      region:
        default: ""
        enum: [eu, us]
paths: {}
`,
			want: notInEn,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := validateSpec(t, tt.spec)

			assert.Equal(t, tt.want == missing, resultHasMessage(result, missing))
			assert.Equal(t, tt.want == notInEn, resultHasMessage(result, notInEn))
		})
	}

	t.Run("a variable built in Go with an empty default is valid", func(t *testing.T) {
		doc := &parser.OAS3Document{
			OpenAPI:    "3.0.3",
			OASVersion: parser.OASVersion303,
			Info:       &parser.Info{Title: "t", Version: "1"},
			Servers: []*parser.Server{{
				URL:       "https://{p}example.com",
				Variables: map[string]parser.ServerVariable{"p": {}},
			}},
		}
		result, err := New().ValidateParsed(parser.ParseResult{
			Version: "3.0.3", OASVersion: parser.OASVersion303, Document: doc,
		})
		require.NoError(t, err)
		assert.False(t, resultHasMessage(result, missing))
	})
}

// TestServerVariableNonStringDefaultSaysSo checks the wording a user reads for a
// default that was written but is not a string. "Must have a default value"
// alone would send them looking for a key they already wrote.
func TestServerVariableNonStringDefaultSaysSo(t *testing.T) {
	result := validateSpec(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: https://example.com:{port}
    variables:
      port:
        default: 8443
paths: {}
`)
	var found *ValidationError
	for i, e := range result.Errors {
		if strings.Contains(e.Message, "Server variable must have a default value") {
			found = &result.Errors[i]
			break
		}
	}
	require.NotNil(t, found)
	assert.Equal(t, "Server variable must have a default value, and it must be a string", found.Message)
	assert.Equal(t, "default", found.Field)
	assert.Equal(t, "servers[0].variables.port", found.Path)
}

// TestComponentResponseAliasNeedsNoDescription covers a `$ref` entry under
// components.responses. The parser keeps a reference verbatim, with every
// sibling field empty, and the target carries the description, as the entries
// of components.parameters and components.requestBodies already allow.
func TestComponentResponseAliasNeedsNoDescription(t *testing.T) {
	const missing = "Response must have a description"

	for _, version := range []string{"3.0.3", "3.1.0", "3.2.0"} {
		t.Run(version, func(t *testing.T) {
			alias := validateSpec(t, `
openapi: `+version+`
info: {title: t, version: "1"}
paths: {}
components:
  responses:
    Ok:
      description: ok
    Alias:
      $ref: '#/components/responses/Ok'
`)
			assert.False(t, resultHasMessage(alias, missing), "a $ref alias takes its description from the target")

			inline := validateSpec(t, `
openapi: `+version+`
info: {title: t, version: "1"}
paths: {}
components:
  responses:
    Bare: {}
`)
			assert.Equal(t, version != "3.2.0", resultHasMessage(inline, missing), "an inline response needs a description before 3.2")
		})
	}
}

// TestSecurityRequirementNamesAsURIs covers the 3.2 form of a Security
// Requirement name: "either correspond to a security scheme declared in the
// Security Schemes under the Components Object, or be the URI of a Security
// Scheme Object".
//
// A name is read as a URI only when it cannot be a component name and has a
// URI's shape, so a mistyped component name is still reported. A local pointer
// into the components is resolved. An external one cannot be, and is left alone.
func TestSecurityRequirementNamesAsURIs(t *testing.T) {
	const undefined = "references undefined security scheme"

	doc := func(version, rootSecurity, opSecurity string) string {
		return `
openapi: ` + version + `
info: {title: t, version: "1"}
security:
  - ` + rootSecurity + `: []
paths:
  /items:
    get:
      security:
        - ` + opSecurity + `: []
      responses:
        "200": {description: ok}
components:
  securitySchemes:
    bearer: {type: http, scheme: bearer}
`
	}

	tests := []struct {
		name     string
		spec     string
		wantName string // empty when nothing may be reported, unless wantEmptyName
		// wantEmptyName marks a name that is itself the empty string.
		wantEmptyName bool
	}{
		{
			name: "3.2 a declared name, as before",
			spec: doc("3.2.0", "bearer", "bearer"),
		},
		{
			name: "3.2 a local pointer to a declared scheme",
			spec: doc("3.2.0", `"#/components/securitySchemes/bearer"`, `"#/components/securitySchemes/bearer"`),
		},
		{
			name: "3.2 a relative external URI",
			spec: doc("3.2.0", `"shared.yaml#/components/securitySchemes/apiKey"`, `"shared.yaml#/components/securitySchemes/apiKey"`),
		},
		{
			name: "3.2 an absolute external URI",
			spec: doc("3.2.0", `"https://example.com/schemes.yaml#/components/securitySchemes/apiKey"`, `"https://example.com/schemes.yaml#/components/securitySchemes/apiKey"`),
		},
		{
			name: "3.2 a local pointer outside the components is left unchecked",
			spec: doc("3.2.0", `"#/x-schemes/shared"`, `"#/x-schemes/shared"`),
		},
		{
			name:     "3.2 a local pointer to a scheme that is not declared",
			spec:     doc("3.2.0", `"#/components/securitySchemes/missing"`, "bearer"),
			wantName: "#/components/securitySchemes/missing",
		},
		{
			name: "3.2 a query-only relative reference",
			spec: doc("3.2.0", `"?scheme=bearer"`, `"?scheme=bearer"`),
		},
		{
			name: "3.2 a relative reference with an escape and no delimiter",
			spec: doc("3.2.0", `auth%20scheme`, `auth%20scheme`),
		},
		{
			name: "3.2 an escaped hash is path data, not a fragment",
			spec: doc("3.2.0", `"%23/components/securitySchemes/missing"`, `"%23/components/securitySchemes/missing"`),
		},
		{
			name:     "3.2 a malformed escape in a query-only reference",
			spec:     doc("3.2.0", `"?scheme=%ZZ"`, "bearer"),
			wantName: "?scheme=%ZZ",
		},
		{
			name:          "3.2 an empty name",
			spec:          doc("3.2.0", `""`, "bearer"),
			wantEmptyName: true,
		},
		{
			name:     "3.2 a caret is not a URI character",
			spec:     doc("3.2.0", `"auth^x"`, "bearer"),
			wantName: "auth^x",
		},
		{
			name:     "3.2 a non-ASCII name must be percent-encoded",
			spec:     doc("3.2.0", `"Pét"`, "bearer"),
			wantName: "Pét",
		},
		{
			name:     "3.2 a second fragment delimiter",
			spec:     doc("3.2.0", `"a#b#c"`, "bearer"),
			wantName: "a#b#c",
		},
		{
			name:     "3.2 a scheme that does not start with a letter",
			spec:     doc("3.2.0", `"1a:b"`, "bearer"),
			wantName: "1a:b",
		},
		{
			name:     "3.2 a trailing percent sign",
			spec:     doc("3.2.0", `"auth%"`, "bearer"),
			wantName: "auth%",
		},
		{
			name:     "3.2 an undefined plain name is still reported",
			spec:     doc("3.2.0", "bearer", "nope"),
			wantName: "nope",
		},
		{
			name:     "3.2 a name that is neither a component name nor a URI",
			spec:     doc("3.2.0", `"my scheme"`, "bearer"),
			wantName: "my scheme",
		},
		{
			name:     "3.1 a URI is not a security requirement name before 3.2",
			spec:     doc("3.1.0", "bearer", `"#/components/securitySchemes/bearer"`),
			wantName: "#/components/securitySchemes/bearer",
		},
		{
			name:     "3.0 a URI is not a security requirement name before 3.2",
			spec:     doc("3.0.3", `"shared.yaml#/components/securitySchemes/apiKey"`, "bearer"),
			wantName: "shared.yaml#/components/securitySchemes/apiKey",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := validateSpec(t, tt.spec)

			var reported []string
			for _, e := range result.Errors {
				if strings.Contains(e.Message, undefined) {
					reported = append(reported, e.Message)
				}
			}
			if tt.wantName == "" && !tt.wantEmptyName {
				assert.Empty(t, reported)
				return
			}
			require.Len(t, reported, 1)
			assert.Contains(t, reported[0], ": "+tt.wantName)
		})
	}
}

// TestSecurityRequirementsAreCheckedWhereverAnOperationAppears covers the Security
// Requirement names of an Operation Object, which can sit under paths, in a
// callback, under webhooks, and in a component path item. Each is checked against
// the declared schemes, and a name is reported once.
func TestSecurityRequirementsAreCheckedWhereverAnOperationAppears(t *testing.T) {
	result := validateSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
security:
  - rootUndefined: []
paths:
  /subscribe:
    post:
      description: d
      security:
        - inPaths: []
      responses:
        "201": {description: ok}
      callbacks:
        onEvent:
          '{$request.body#/callbackUrl}':
            post:
              description: d
              security:
                - inCallback: []
              responses:
                "200": {description: ok}
webhooks:
  hook:
    post:
      description: d
      security:
        - inWebhook: []
      responses:
        "200": {description: ok}
components:
  securitySchemes:
    declared: {type: http, scheme: bearer}
  pathItems:
    Shared:
      get:
        description: d
        security:
          - inComponent: []
            declared: []
        responses:
          "200": {description: ok}
`)

	var got []string
	for _, e := range result.Errors {
		if strings.Contains(e.Message, "references undefined security scheme") {
			got = append(got, e.Path)
		}
	}
	assert.ElementsMatch(t, []string{
		"security[0].rootUndefined",
		"paths./subscribe.post.security[0].inPaths",
		"paths./subscribe.post.callbacks.onEvent.{$request.body#/callbackUrl}.post.security[0].inCallback",
		"webhooks.hook.post.security[0].inWebhook",
		"components.pathItems.Shared.get.security[0].inComponent",
	}, got, "each undefined name once, and the declared one not at all")
}
