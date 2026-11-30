package validator

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

func warningRef(t *testing.T, spec, pathPrefix string) string {
	t.Helper()
	p := parser.New()
	p.ValidateStructure = false
	parseResult, err := p.ParseBytes([]byte(spec))
	require.NoError(t, err)
	v := New()
	v.IncludeWarnings = true
	result, err := v.ValidateParsed(*parseResult)
	require.NoError(t, err)
	for _, w := range result.Warnings {
		if strings.HasPrefix(w.Path, pathPrefix) && strings.Contains(w.Message, "SHALL be ignored") {
			return w.SpecRef
		}
	}
	return ""
}

func warningAt(warnings []string, path, contains string) bool {
	for _, w := range warnings {
		if strings.HasPrefix(w, path+":") && strings.Contains(w, contains) {
			return true
		}
	}
	return false
}

// The specification says a header parameter named Accept, Content-Type or
// Authorization SHALL be ignored, and header names are case-insensitive, so every
// spelling is one the author should hear about.
func TestIgnoredHeaderParametersAreReported(t *testing.T) {
	for _, name := range []string{"Accept", "accept", "Content-Type", "CONTENT-TYPE", "authorization"} {
		t.Run(name, func(t *testing.T) {
			spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets:
    get:
      description: d
      parameters:
        - {name: ` + name + `, in: header, schema: {type: string}}
      responses: {"200": {description: OK}}
`
			assert.True(t, warningAt(validationWarnings(t, spec), "paths./pets.get.parameters[0]", "SHALL be ignored"),
				"got: %v", validationWarnings(t, spec))
		})
	}
}

func TestIgnoredHeaderParameterRuleAppliesOnlyToTheNamedHeaders(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets:
    get:
      description: d
      parameters:
        - {name: Accept-Language, in: header, schema: {type: string}}
        - {name: Accept, in: query, schema: {type: string}}
        - {name: Authorization, in: cookie, schema: {type: string}}
      responses: {"200": {description: OK}}
`
	for _, w := range validationWarnings(t, spec) {
		assert.NotContains(t, w, "SHALL be ignored")
	}
}

func TestIgnoredHeaderParameterInComponents(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths: {}
components:
  parameters:
    Auth: {name: Authorization, in: header, schema: {type: string}}
`
	assert.True(t, warningAt(validationWarnings(t, spec), "components.parameters.Auth", "SHALL be ignored"))
}

// A response or encoding header is ignored only when it is Content-Type; an
// Authorization or Accept response header is an ordinary one.
func TestIgnoredResponseAndEncodingHeadersAreReported(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets:
    post:
      description: d
      requestBody:
        content:
          multipart/form-data:
            schema: {type: object, properties: {file: {type: string}}}
            encoding:
              file:
                headers:
                  content-type: {schema: {type: string}}
                  X-Part: {schema: {type: string}}
      responses:
        "200":
          description: OK
          headers:
            Content-Type: {schema: {type: string}}
            Authorization: {schema: {type: string}}
            Accept: {schema: {type: string}}
`
	warnings := validationWarnings(t, spec)
	assert.True(t, warningAt(warnings, "paths./pets.post.responses.200.headers.Content-Type", "SHALL be ignored"), "got: %v", warnings)
	assert.True(t, warningAt(warnings, "paths./pets.post.requestBody.content.multipart/form-data.encoding.file.headers.content-type", "SHALL be ignored"), "got: %v", warnings)
	assert.False(t, warningAt(warnings, "paths./pets.post.responses.200.headers.Authorization", "SHALL be ignored"))
	assert.False(t, warningAt(warnings, "paths./pets.post.responses.200.headers.Accept", "SHALL be ignored"))
}

// Header names are case-insensitive, so two keys of one headers map that differ
// only in case name one header.
func TestHeaderMapKeysDifferingOnlyInCaseAreReported(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets:
    get:
      description: d
      responses:
        "200":
          description: OK
          headers:
            X-Rate: {schema: {type: integer}}
            x-rate: {schema: {type: integer}}
            X-Other: {schema: {type: integer}}
`
	warnings := validationWarnings(t, spec)
	assert.True(t, warningAt(warnings, "paths./pets.get.responses.200.headers.x-rate", `same header as "X-Rate"`), "got: %v", warnings)
	for _, w := range warnings {
		assert.NotContains(t, w, "X-Other: ")
	}
}

// The warning points at the object that states the rule: the Response Object for
// a response header and the Encoding Object for an encoding header.
func TestIgnoredHeaderWarningsCiteTheirOwnObject(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets:
    post:
      description: d
      requestBody:
        content:
          multipart/form-data:
            schema: {type: object, properties: {file: {type: string}}}
            encoding:
              file:
                headers:
                  Content-Type: {schema: {type: string}}
      responses:
        "200":
          description: OK
          headers:
            Content-Type: {schema: {type: string}}
`
	assert.True(t, strings.HasSuffix(warningRef(t, spec, "paths./pets.post.responses.200.headers"), "#response-object"))
	assert.True(t, strings.HasSuffix(warningRef(t, spec, "paths./pets.post.requestBody"), "#encoding-object"))
}

// A header rule cites the specification of the document it fires on, not 3.2's.
func TestHeaderRuleSpecRefsFollowTheDocumentVersion(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets:
    get:
      description: d
      parameters:
        - {name: Accept, in: header, schema: {type: string}}
      responses:
        "200":
          description: OK
          headers:
            Content-Type: {schema: {type: string}}
`
	for _, prefix := range []string{"paths./pets.get.parameters[0]", "paths./pets.get.responses.200.headers"} {
		ref := warningRef(t, spec, prefix)
		assert.True(t, strings.HasPrefix(ref, "https://spec.openapis.org/oas/v3.0"), "%s cites %q", prefix, ref)
	}
}
