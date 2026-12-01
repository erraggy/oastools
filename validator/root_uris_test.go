package validator

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// jsonSchemaDialect and $self are strings the OpenAPI Object declares as
// `format: uri-reference`, and $self is a base URI, so it may not carry a fragment.
// Nothing checked either before, so a value no URI reference could spell passed.
func TestRootURIFields(t *testing.T) {
	const (
		dialectMsg  = "jsonSchemaDialect must be a URI reference"
		selfMsg     = "$self must be a URI reference"
		fragmentMsg = "$self must not contain a fragment"
	)

	doc := func(version, field, value string) string {
		return `
openapi: ` + version + `
info:
  title: API
  version: 1.0.0
` + field + `: "` + value + `"
paths: {}
`
	}

	tests := []struct {
		name    string
		version string
		field   string
		value   string
		want    string // message expected; empty means none of the three
	}{
		{"3.1 rejects a dialect with a space", "3.1.2", "jsonSchemaDialect", "not a uri", dialectMsg},
		{"3.2.1 rejects a dialect with a bad escape", "3.2.1", "jsonSchemaDialect", "https://example.com/a%zz", dialectMsg},
		{"3.2.1 accepts the default dialect", "3.2.1", "jsonSchemaDialect", "https://spec.openapis.org/oas/3.2/dialect/2026-02-26", ""},
		{"3.1 accepts a dialect with a fragment", "3.1.2", "jsonSchemaDialect", "https://example.com/dialect#meta", ""},
		{"3.1 accepts a rootless path under http", "3.1.2", "jsonSchemaDialect", "http:relative", ""},
		{"3.0 leaves the field to the version gate", "3.0.4", "jsonSchemaDialect", "not a uri", ""},

		{"3.2 rejects $self with a space", "3.2.1", "$self", "not a uri", selfMsg},
		{"3.2 rejects $self with a fragment", "3.2.0", "$self", "https://example.com/api#frag", fragmentMsg},
		{"3.2 accepts an absolute $self", "3.2.1", "$self", "https://example.com/api/openapi", ""},
		{"3.2 accepts a relative $self", "3.2.1", "$self", "/api/openapi", ""},
		{"3.2 accepts a rootless path under http", "3.2.1", "$self", "http:relative", ""},
		{"3.1 leaves $self to the version gate", "3.1.2", "$self", "not a uri", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := validateSpec(t, doc(tt.version, tt.field, tt.value))

			for _, msg := range []string{dialectMsg, selfMsg, fragmentMsg} {
				assert.Equal(t, msg == tt.want, resultHasMessage(result, msg),
					"%q present; errors: %v", msg, result.Errors)
			}
		})
	}
}

// A $self that cannot be read as a URI reference is not also reported as holding a
// fragment: one fault, one message.
func TestSelfReportsOneFault(t *testing.T) {
	result := validateSpec(t, `
openapi: 3.2.1
info:
  title: API
  version: 1.0.0
$self: "not a uri #frag"
paths: {}
`)
	assert.True(t, resultHasMessage(result, "$self must be a URI reference"), "errors: %v", result.Errors)
	assert.False(t, resultHasMessage(result, "$self must not contain a fragment"), "errors: %v", result.Errors)
}
