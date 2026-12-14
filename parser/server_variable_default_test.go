// server_variable_default_test.go pins a parse to one reading of a Server
// Variable Object's `default`, whether the document is YAML or JSON and whether
// references are resolved. Every parse builds the document with decodeFromMap,
// so the cases here vary the format and the reference resolution that reach it.
//
// `default` is REQUIRED and is a string, so "" is a valid value and only a
// missing key, or a value that is not a string, is an error. A string field
// cannot tell those apart from "", so a decoder records DefaultAbsent when no
// string default was written, and every decoder reads a number, a boolean or a
// null the same way: as no default.
package parser

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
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
		{name: "YAML with refs resolved", opts: []Option{WithResolveRefs(true)}},
		{name: "JSON with refs resolved", opts: []Option{WithResolveRefs(true)}},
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

// TestServerVariableYAMLReportsAFieldOfTheWrongType covers a field the struct
// cannot hold: it is reported at its path, as it is for every other object.
func TestServerVariableYAMLReportsAFieldOfTheWrongType(t *testing.T) {
	result, err := ParseWithOptions(WithBytes([]byte(`openapi: 3.0.3
info: {title: T, version: "1.0.0"}
servers:
  - url: https://{v}.example.com
    variables:
      v: {default: eu, enum: not-a-list}
paths: {}
`)))
	require.NoError(t, err)
	require.Len(t, result.Errors, 1)
	assert.Contains(t, result.Errors[0].Error(), "servers[0].variables.v.enum")
}

// TestServerVariableSerializationKeepsWhatTheDocumentWrote covers writing a
// variable back out. A variable with no default must not gain `default: ""`, which
// would make it a different, valid document the next time it is read, and a variable
// must keep its extensions in either format whether it is held in a map or not.
func TestServerVariableSerializationKeepsWhatTheDocumentWrote(t *testing.T) {
	const source = `openapi: 3.0.3
info: {title: T, version: "1.0.0"}
servers:
  - url: https://{a}{b}{c}{d}
    variables:
      a: {description: no default}
      b: {default: ""}
      c: {default: eu, x-note: kept}
      d: {x-note: absent with extension}
paths: {}
`
	result, err := ParseWithOptions(WithBytes([]byte(source)))
	require.NoError(t, err)
	variables := result.Document.(*OAS3Document).Servers[0].Variables

	// What each variable wrote, which every serialization has to keep.
	wantDefault := map[string]bool{"a": false, "b": true, "c": true, "d": false}
	wantNote := map[string]any{"c": "kept", "d": "absent with extension"}

	check := func(t *testing.T, got map[string]map[string]any) {
		t.Helper()
		for name, hasDefault := range wantDefault {
			_, written := got[name]["default"]
			assert.Equal(t, hasDefault, written, "variable %s: default written", name)
			note, hasNote := wantNote[name]
			if hasNote {
				assert.Equal(t, note, got[name]["x-note"], "variable %s: extension kept", name)
			} else {
				assert.NotContains(t, got[name], "x-note", "variable %s", name)
			}
		}
		assert.Equal(t, "", got["b"]["default"], "an empty default is written as one")
	}

	t.Run("JSON of the map", func(t *testing.T) {
		data, err := json.Marshal(variables)
		require.NoError(t, err)
		var got map[string]map[string]any
		require.NoError(t, json.Unmarshal(data, &got))
		check(t, got)
	})

	t.Run("JSON of the document, read back", func(t *testing.T) {
		data, err := json.Marshal(result.Document)
		require.NoError(t, err)
		again, err := ParseWithOptions(WithBytes(data))
		require.NoError(t, err)
		for name, v := range again.Document.(*OAS3Document).Servers[0].Variables {
			assert.Equal(t, wantDefault[name], v.HasDefault(), "variable %s after a JSON round trip", name)
			assert.Equal(t, wantNote[name], v.Extra["x-note"], "variable %s extension after a JSON round trip", name)
		}
	})

	t.Run("YAML of the map", func(t *testing.T) {
		data, err := yaml.Marshal(variables)
		require.NoError(t, err)
		var got map[string]map[string]any
		require.NoError(t, yaml.Unmarshal(data, &got))
		check(t, got)
	})

	t.Run("YAML of the document, read back", func(t *testing.T) {
		data, err := yaml.Marshal(result.Document)
		require.NoError(t, err)
		again, err := ParseWithOptions(WithBytes(data))
		require.NoError(t, err)
		for name, v := range again.Document.(*OAS3Document).Servers[0].Variables {
			assert.Equal(t, wantDefault[name], v.HasDefault(), "variable %s after a YAML round trip", name)
			assert.Equal(t, wantNote[name], v.Extra["x-note"], "variable %s extension after a YAML round trip", name)
		}
	})

	t.Run("a variable built in Go writes the default it holds", func(t *testing.T) {
		built := map[string]ServerVariable{"v": {Default: ""}, "w": {Default: "eu", Enum: []string{"eu", "us"}, Description: "d"}}
		data, err := json.Marshal(built)
		require.NoError(t, err)
		assert.JSONEq(t, `{"v":{"default":""},"w":{"default":"eu","enum":["eu","us"],"description":"d"}}`, string(data))
		data, err = yaml.Marshal(built)
		require.NoError(t, err)
		assert.Equal(t, "v:\n    default: \"\"\nw:\n    enum:\n        - eu\n        - us\n    default: eu\n    description: d\n", string(data))
	})
}
