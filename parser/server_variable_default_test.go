// server_variable_default_test.go pins the three decode paths to the same reading
// of a Server Variable Object's `default`: YAML through UnmarshalYAML, JSON
// through UnmarshalJSON, and the map decode that ResolveRefs uses.
//
// `default` is REQUIRED and is a string, so "" is a valid value and only a
// missing key, or a value that is not a string, is an error. A string field
// cannot tell those apart from "", so a decoder records DefaultAbsent when no
// string default was written, and every path reads a number, a boolean or a null
// the same way: as no default.
package parser

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const serverVariableYAML = `openapi: 3.0.3
info:
  title: T
  version: "1.0.0"
servers:
  - url: https://{v}.example.com
    variables:
      v: %s
paths: {}
`

const serverVariableJSON = `{
  "openapi": "3.0.3",
  "info": {"title": "T", "version": "1.0.0"},
  "servers": [{"url": "https://{v}.example.com", "variables": {"v": %s}}],
  "paths": {}
}`

func TestServerVariableDefaultPresenceAcrossPaths(t *testing.T) {
	cases := []struct {
		name       string
		yaml, json string
		want       string // the decoded Default
		wantAbsent bool
	}{
		{
			name: "an empty string is a default",
			yaml: `{default: "", description: Empty for the global endpoint}`,
			json: `{"default": "", "description": "Empty for the global endpoint"}`,
		},
		{
			name: "an empty string is a default beside an enum that lists it",
			yaml: `{default: "", enum: ["", /v2]}`,
			json: `{"default": "", "enum": ["", "/v2"]}`,
		},
		{
			name: "a non-empty default",
			yaml: `{default: eu}`,
			json: `{"default": "eu"}`,
			want: "eu",
		},
		{
			name:       "no default key",
			yaml:       `{description: No default}`,
			json:       `{"description": "No default"}`,
			wantAbsent: true,
		},
		{
			name:       "a null default is not a string",
			yaml:       `{default: null}`,
			json:       `{"default": null}`,
			wantAbsent: true,
		},
		{
			name:       "a number is not a string, however it is written",
			yaml:       `{default: 8443}`,
			json:       `{"default": 8443}`,
			wantAbsent: true,
		},
		{
			name:       "a boolean is not a string",
			yaml:       `{default: true}`,
			json:       `{"default": true}`,
			wantAbsent: true,
		},
		{
			name: "a quoted number is a string",
			yaml: `{default: "8443"}`,
			json: `{"default": "8443"}`,
			want: "8443",
		},
	}

	// Even indexes are YAML documents and odd ones are JSON.
	paths := []struct {
		name string
		opts []Option
	}{
		{name: "YAML"},
		{name: "JSON"},
		{name: "YAML with ResolveRefs, the map decode", opts: []Option{WithResolveRefs(true)}},
		{name: "JSON with ResolveRefs, the map decode", opts: []Option{WithResolveRefs(true)}},
	}

	for _, tc := range cases {
		for i, path := range paths {
			t.Run(tc.name+"/"+path.name, func(t *testing.T) {
				var src string
				if i%2 == 0 {
					src = fmt.Sprintf(serverVariableYAML, tc.yaml)
				} else {
					src = fmt.Sprintf(serverVariableJSON, tc.json)
				}

				opts := append([]Option{WithBytes([]byte(src))}, path.opts...)
				result, err := ParseWithOptions(opts...)
				require.NoError(t, err)

				doc, ok := result.Document.(*OAS3Document)
				require.True(t, ok, "expected an OAS 3 document, got %T", result.Document)
				variable := doc.Servers[0].Variables["v"]

				assert.Equal(t, tc.want, variable.Default)
				assert.Equal(t, tc.wantAbsent, variable.DefaultAbsent)
				assert.Equal(t, !tc.wantAbsent, variable.HasDefault())

				// A copy keeps what the decoder recorded.
				copied := doc.DeepCopy().Servers[0].Variables["v"]
				assert.Equal(t, tc.wantAbsent, copied.DefaultAbsent, "DeepCopy")
			})
		}
	}
}

// TestServerVariableDefaultThroughYAMLMerge covers a default that arrives by a
// merge key, which the decoder has to see as written.
func TestServerVariableDefaultThroughYAMLMerge(t *testing.T) {
	const withDefault = `openapi: 3.0.3
info: {title: T, version: "1.0.0"}
x-base: &base
  default: ""
  description: shared
servers:
  - url: https://{v}.example.com
    variables:
      v:
        <<: *base
paths: {}
`
	const withoutDefault = `openapi: 3.0.3
info: {title: T, version: "1.0.0"}
x-base: &base
  description: shared
servers:
  - url: https://{v}.example.com
    variables:
      v:
        <<: *base
paths: {}
`
	for _, opts := range [][]Option{nil, {WithResolveRefs(true)}} {
		for src, wantAbsent := range map[string]bool{withDefault: false, withoutDefault: true} {
			result, err := ParseWithOptions(append([]Option{WithBytes([]byte(src))}, opts...)...)
			require.NoError(t, err)

			variable := result.Document.(*OAS3Document).Servers[0].Variables["v"]
			assert.Equal(t, wantAbsent, variable.DefaultAbsent)
		}
	}
}

// TestServerVariableEqualityDistinguishesAbsentFromEmpty pins that the two are
// different documents: one is valid and the other is not.
func TestServerVariableEqualityDistinguishesAbsentFromEmpty(t *testing.T) {
	empty := ServerVariable{Default: ""}
	absent := ServerVariable{Default: "", DefaultAbsent: true}

	assert.False(t, equalServerVariable(empty, absent))
	assert.False(t, equalServerVariable(absent, empty))
	assert.True(t, equalServerVariable(absent, ServerVariable{DefaultAbsent: true}))
}

// TestServerVariableYAMLRefusesAFieldOfTheWrongType covers the decoder's error
// return: a field the struct cannot hold stops the parse, as it does for every
// other object.
func TestServerVariableYAMLRefusesAFieldOfTheWrongType(t *testing.T) {
	_, err := ParseWithOptions(WithBytes([]byte(`openapi: 3.0.3
info: {title: T, version: "1.0.0"}
servers:
  - url: https://{v}.example.com
    variables:
      v: {default: eu, enum: not-a-list}
paths: {}
`)))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "into []string", "the enum could not be read as a list of strings")
}
