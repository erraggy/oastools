package validator

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// The Path Item Object says additionalOperations "MUST NOT contain any entry for
// the methods that can be defined by other fixed fields with Operation Object
// values". Every one of the nine fixed fields is refused, in any capitalization,
// wherever a path item can appear.
func TestAdditionalOperationsRefuseFixedFieldMethods(t *testing.T) {
	tests := []struct {
		name     string
		spec     string
		wantPath string
		wantKey  string
	}{
		{
			name: "upper case get under paths",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /pets:
    additionalOperations:
      GET:
        responses: {"200": {description: OK}}
`,
			wantPath: "paths./pets.additionalOperations.GET",
			wantKey:  `"GET"`,
		},
		{
			name: "lower case get under paths",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /pets:
    additionalOperations:
      get:
        responses: {"200": {description: OK}}
`,
			wantPath: "paths./pets.additionalOperations.get",
			wantKey:  `"get"`,
		},
		{
			name: "mixed case post",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /pets:
    additionalOperations:
      Post:
        responses: {"200": {description: OK}}
`,
			wantPath: "paths./pets.additionalOperations.Post",
			wantKey:  `"Post"`,
		},
		{
			name: "query is a fixed field at 3.2",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /pets:
    additionalOperations:
      QUERY:
        responses: {"200": {description: OK}}
`,
			wantPath: "paths./pets.additionalOperations.QUERY",
			wantKey:  `"QUERY"`,
		},
		{
			name: "trace is a fixed field at 3.2",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /pets:
    additionalOperations:
      trace:
        responses: {"200": {description: OK}}
`,
			wantPath: "paths./pets.additionalOperations.trace",
			wantKey:  `"trace"`,
		},
		{
			name: "webhook",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1"}
paths: {}
webhooks:
  hook:
    additionalOperations:
      DELETE:
        responses: {"200": {description: OK}}
`,
			wantPath: "webhooks.hook.additionalOperations.DELETE",
			wantKey:  `"DELETE"`,
		},
		{
			name: "component path item",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1"}
paths: {}
components:
  pathItems:
    Shared:
      additionalOperations:
        Put:
          responses: {"200": {description: OK}}
`,
			wantPath: "components.pathItems.Shared.additionalOperations.Put",
			wantKey:  `"Put"`,
		},
		{
			name: "callback path item",
			spec: `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /pets:
    post:
      responses: {"200": {description: OK}}
      callbacks:
        onEvent:
          "{$request.body#/url}":
            additionalOperations:
              OPTIONS:
                responses: {"200": {description: OK}}
`,
			wantPath: "paths./pets.post.callbacks.onEvent.{$request.body#/url}.additionalOperations.OPTIONS",
			wantKey:  `"OPTIONS"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs := validationErrors(t, tt.spec)
			var matched []string
			for _, e := range errs {
				if strings.HasPrefix(e, tt.wantPath+":") {
					matched = append(matched, e)
				}
			}
			if assert.Len(t, matched, 1, "want one error at %s; got: %v", tt.wantPath, errs) {
				assert.Contains(t, matched[0], tt.wantKey)
				assert.Contains(t, matched[0], "ignoring case")
			}
		})
	}
}

// A method the specification has no field for is what additionalOperations is
// for, so it stays valid. HEAD-like names that merely start the same are not
// fixed-field methods.
func TestAdditionalOperationsAcceptCustomMethods(t *testing.T) {
	spec := `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /pets:
    additionalOperations:
      PURGE:
        responses: {"200": {description: OK}}
      GETX:
        responses: {"200": {description: OK}}
      connect:
        responses: {"200": {description: OK}}
`
	assert.Empty(t, validationErrors(t, spec))
}

// A custom entry named like a standard method used to replace the standard
// operation in parser.GetOperations, so the standard one was never validated.
func TestAdditionalOperationsDoNotShadowStandardOperation(t *testing.T) {
	spec := `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /pets:
    get:
      operationId: stdGet
      security: [{missingStd: []}]
      responses: {"200": {description: OK}}
    additionalOperations:
      get:
        operationId: lowerGet
        responses: {"200": {description: OK}}
`
	errs := validationErrors(t, spec)
	var sawStandard, sawKey bool
	for _, e := range errs {
		if strings.HasPrefix(e, "paths./pets.get.security[0].missingStd:") {
			sawStandard = true
		}
		if strings.HasPrefix(e, "paths./pets.additionalOperations.get:") {
			sawKey = true
		}
	}
	assert.True(t, sawStandard, "the standard get operation must still be validated; got: %v", errs)
	assert.True(t, sawKey, "the shadowing key must be reported; got: %v", errs)

	var sawWarning bool
	for _, w := range validationWarnings(t, spec) {
		if strings.HasPrefix(w, "paths./pets.get:") && strings.Contains(w, "description or summary") {
			sawWarning = true
		}
	}
	assert.True(t, sawWarning, "the standard get operation should get the missing description warning")
}

// The offending entry's own defects are still reported, since the passes that
// read additionalOperations directly walk it.
func TestAdditionalOperationsFixedMethodEntryIsStillWalked(t *testing.T) {
	spec := `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /pets:
    additionalOperations:
      GET:
        security: [{missingUpper: []}]
        responses: {"200": {description: OK}}
`
	errs := validationErrors(t, spec)
	var sawSecurity bool
	for _, e := range errs {
		if strings.HasPrefix(e, "paths./pets.additionalOperations.GET.security[0].missingUpper:") {
			sawSecurity = true
		}
	}
	assert.True(t, sawSecurity, "got: %v", errs)
}
