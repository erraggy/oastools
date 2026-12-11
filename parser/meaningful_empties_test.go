package parser

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// meaningfulEmptyCase is one field whose empty value means something its absence
// does not (#725, #519, #700). spec holds the document in YAML; the JSON input is derived
// from it, so the two decoders read the same document.
type meaningfulEmptyCase struct {
	name string
	spec string
	// path is where the field sits in the written document.
	path []string
	// present is true when spec carries the field as an empty value, and false
	// when spec leaves it out and the output must not gain it.
	present bool
	get     func(t *testing.T, pr *ParseResult) any
}

func meaningfulEmptyOAS3Op(t *testing.T, pr *ParseResult) *Operation {
	t.Helper()
	doc, ok := pr.Document.(*OAS3Document)
	require.True(t, ok, "document is %T", pr.Document)
	require.NotNil(t, doc.Paths["/a"])
	require.NotNil(t, doc.Paths["/a"].Get)
	return doc.Paths["/a"].Get
}

func meaningfulEmptyOAS2Op(t *testing.T, pr *ParseResult) *Operation {
	t.Helper()
	doc, ok := pr.Document.(*OAS2Document)
	require.True(t, ok, "document is %T", pr.Document)
	require.NotNil(t, doc.Paths["/a"])
	require.NotNil(t, doc.Paths["/a"].Get)
	return doc.Paths["/a"].Get
}

func meaningfulEmptyCases() []meaningfulEmptyCase {
	return []meaningfulEmptyCase{
		{
			name: "OAS 3.0 operation security empty",
			spec: `openapi: 3.0.3
info:
  title: T
  version: "1"
security:
  - key: []
paths:
  /a:
    get:
      security: []
      responses:
        "200":
          description: ok
components:
  securitySchemes:
    key:
      type: apiKey
      name: k
      in: header
`,
			path:    []string{"paths", "/a", "get", "security"},
			present: true,
			get: func(t *testing.T, pr *ParseResult) any {
				return meaningfulEmptyOAS3Op(t, pr).Security
			},
		},
		{
			name: "OAS 3.0 operation security absent",
			spec: `openapi: 3.0.3
info:
  title: T
  version: "1"
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
`,
			path: []string{"paths", "/a", "get", "security"},
			get: func(t *testing.T, pr *ParseResult) any {
				return meaningfulEmptyOAS3Op(t, pr).Security
			},
		},
		{
			name: "OAS 2.0 operation security empty",
			spec: `swagger: "2.0"
info:
  title: T
  version: "1"
security:
  - key: []
securityDefinitions:
  key:
    type: apiKey
    name: k
    in: header
paths:
  /a:
    get:
      security: []
      responses:
        "200":
          description: ok
`,
			path:    []string{"paths", "/a", "get", "security"},
			present: true,
			get: func(t *testing.T, pr *ParseResult) any {
				return meaningfulEmptyOAS2Op(t, pr).Security
			},
		},
		{
			name: "OAS 2.0 operation consumes empty",
			spec: `swagger: "2.0"
info:
  title: T
  version: "1"
consumes:
  - application/json
paths:
  /a:
    get:
      consumes: []
      responses:
        "200":
          description: ok
`,
			path:    []string{"paths", "/a", "get", "consumes"},
			present: true,
			get: func(t *testing.T, pr *ParseResult) any {
				return meaningfulEmptyOAS2Op(t, pr).Consumes
			},
		},
		{
			name: "OAS 2.0 operation produces empty",
			spec: `swagger: "2.0"
info:
  title: T
  version: "1"
produces:
  - application/json
paths:
  /a:
    get:
      produces: []
      responses:
        "200":
          description: ok
`,
			path:    []string{"paths", "/a", "get", "produces"},
			present: true,
			get: func(t *testing.T, pr *ParseResult) any {
				return meaningfulEmptyOAS2Op(t, pr).Produces
			},
		},
		{
			name: "OAS 2.0 operation security consumes and produces absent",
			spec: `swagger: "2.0"
info:
  title: T
  version: "1"
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
`,
			path: []string{"paths", "/a", "get", "consumes"},
			get: func(t *testing.T, pr *ParseResult) any {
				op := meaningfulEmptyOAS2Op(t, pr)
				assert.Nil(t, op.Security, "security")
				assert.Nil(t, op.Produces, "produces")
				return op.Consumes
			},
		},
		{
			name: "OAS 3.0 paths empty",
			spec: `openapi: 3.0.3
info:
  title: T
  version: "1"
paths: {}
`,
			path:    []string{"paths"},
			present: true,
			get: func(t *testing.T, pr *ParseResult) any {
				doc, ok := pr.Document.(*OAS3Document)
				require.True(t, ok)
				return doc.Paths
			},
		},
		{
			name: "OAS 3.1 paths absent",
			spec: `openapi: 3.1.0
info:
  title: T
  version: "1"
components:
  schemas:
    Pet:
      type: object
`,
			path: []string{"paths"},
			get: func(t *testing.T, pr *ParseResult) any {
				doc, ok := pr.Document.(*OAS3Document)
				require.True(t, ok)
				return doc.Paths
			},
		},
		{
			name: "OAS 2.0 oauth2 scopes empty",
			spec: `swagger: "2.0"
info:
  title: T
  version: "1"
paths: {}
securityDefinitions:
  oauth:
    type: oauth2
    flow: implicit
    authorizationUrl: https://example.com/auth
    scopes: {}
`,
			path:    []string{"securityDefinitions", "oauth", "scopes"},
			present: true,
			get: func(t *testing.T, pr *ParseResult) any {
				doc, ok := pr.Document.(*OAS2Document)
				require.True(t, ok)
				require.NotNil(t, doc.SecurityDefinitions["oauth"])
				return doc.SecurityDefinitions["oauth"].Scopes
			},
		},
		{
			name: "OAS 2.0 scopes absent",
			spec: `swagger: "2.0"
info:
  title: T
  version: "1"
paths: {}
securityDefinitions:
  key:
    type: apiKey
    name: k
    in: header
`,
			path: []string{"securityDefinitions", "key", "scopes"},
			get: func(t *testing.T, pr *ParseResult) any {
				doc, ok := pr.Document.(*OAS2Document)
				require.True(t, ok)
				require.NotNil(t, doc.SecurityDefinitions["key"])
				return doc.SecurityDefinitions["key"].Scopes
			},
		},
		{
			name: "OAS 3.1 operation responses absent",
			spec: `openapi: 3.1.0
info:
  title: T
  version: "1"
paths:
  /a:
    get:
      summary: no responses
`,
			path: []string{"paths", "/a", "get", "responses"},
			get: func(t *testing.T, pr *ParseResult) any {
				return meaningfulEmptyOAS3Op(t, pr).Responses
			},
		},
	}
}

// meaningfulEmptyJSON returns the JSON form of a YAML fixture.
func meaningfulEmptyJSON(t *testing.T, spec string) []byte {
	t.Helper()
	var generic any
	require.NoError(t, yaml.Unmarshal([]byte(spec), &generic))
	data, err := json.Marshal(generic)
	require.NoError(t, err)
	return data
}

// genericAt decodes a written document as generic data and returns the value at
// path, reporting whether every key along it is present.
func genericAt(t *testing.T, written []byte, path []string) (any, bool) {
	t.Helper()
	var node any
	require.NoError(t, yaml.Unmarshal(written, &node), "written output must decode:\n%s", written)
	for _, key := range path {
		m, ok := node.(map[string]any)
		if !ok {
			return nil, false
		}
		node, ok = m[key]
		if !ok {
			return nil, false
		}
	}
	return node, true
}

func TestWriterKeepsMeaningfulEmpties(t *testing.T) {
	inputs := []struct {
		name string
		data func(t *testing.T, spec string) []byte
	}{
		{"yaml", func(_ *testing.T, spec string) []byte { return []byte(spec) }},
		{"json", meaningfulEmptyJSON},
	}
	outputs := []struct {
		name  string
		write func(doc any) ([]byte, error)
	}{
		{"yaml", yaml.Marshal},
		{"json", json.Marshal},
	}

	for _, tc := range meaningfulEmptyCases() {
		for _, in := range inputs {
			for _, resolve := range []bool{false, true} {
				for _, out := range outputs {
					name := tc.name + "/" + in.name + "_to_" + out.name
					if resolve {
						name += "/resolved"
					}
					t.Run(name, func(t *testing.T) {
						pr, err := ParseWithOptions(WithBytes(in.data(t, tc.spec)), WithResolveRefs(resolve))
						require.NoError(t, err)
						require.Empty(t, pr.Errors)
						assertMeaningfulEmpty(t, tc, tc.get(t, pr), "parsed")

						written, err := out.write(pr.Document)
						require.NoError(t, err)
						value, ok := genericAt(t, written, tc.path)
						if tc.present {
							require.True(t, ok, "%s missing from output:\n%s", strings.Join(tc.path, "."), written)
							assert.NotNil(t, value, "%s written as null:\n%s", strings.Join(tc.path, "."), written)
							assert.Empty(t, value, "%s written non-empty:\n%s", strings.Join(tc.path, "."), written)
						} else {
							assert.False(t, ok, "%s gained in output:\n%s", strings.Join(tc.path, "."), written)
						}

						again, err := ParseWithOptions(WithBytes(written), WithResolveRefs(resolve))
						require.NoError(t, err)
						assertMeaningfulEmpty(t, tc, tc.get(t, again), "reparsed")
					})
				}
			}
		}
	}
}

func assertMeaningfulEmpty(t *testing.T, tc meaningfulEmptyCase, value any, stage string) {
	t.Helper()
	if tc.present {
		assert.NotNil(t, value, "%s: %s should be non-nil", stage, strings.Join(tc.path, "."))
		assert.Empty(t, value, "%s: %s should be empty", stage, strings.Join(tc.path, "."))
		return
	}
	assert.Nil(t, value, "%s: %s should be absent", stage, strings.Join(tc.path, "."))
}

// TestMeaningfulEmptiesYAMLJSONParity writes documents carrying every meaningful
// empty value through both writers, on both the fast path and the path taken for
// a value with extensions, and requires the two outputs to hold the same data.
func TestMeaningfulEmptiesYAMLJSONParity(t *testing.T) {
	tests := []struct {
		name string
		spec string
	}{
		{
			name: "OAS 3.0 without extensions",
			spec: `openapi: 3.0.3
info:
  title: T
  version: "1"
paths: {}
components:
  schemas:
    Pet:
      type: object
`,
		},
		{
			name: "OAS 3.0 with extensions",
			spec: `openapi: 3.0.3
info:
  title: T
  version: "1"
x-root: true
paths:
  /a:
    get:
      security: []
      x-op: true
      responses:
        "200":
          description: ok
    put:
      security: []
      responses:
        "200":
          description: ok
`,
		},
		{
			name: "OAS 3.0 empty paths with root extension",
			spec: `openapi: 3.0.3
info:
  title: T
  version: "1"
x-root: true
paths: {}
`,
		},
		{
			name: "OAS 3.1 operation without responses",
			spec: `openapi: 3.1.0
info:
  title: T
  version: "1"
paths:
  /a:
    get:
      summary: fast
    put:
      summary: slow
      x-op: true
`,
		},
		{
			name: "OAS 2.0 with and without extensions",
			spec: `swagger: "2.0"
info:
  title: T
  version: "1"
x-root: true
consumes:
  - application/json
produces:
  - application/json
paths:
  /a:
    get:
      security: []
      consumes: []
      produces: []
      responses:
        "200":
          description: ok
    put:
      security: []
      consumes: []
      produces: []
      x-op: true
      responses:
        "200":
          description: ok
securityDefinitions:
  plain:
    type: oauth2
    flow: implicit
    authorizationUrl: https://example.com/auth
    scopes: {}
  extended:
    type: oauth2
    flow: implicit
    authorizationUrl: https://example.com/auth
    scopes: {}
    x-scheme: true
`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pr, err := ParseWithOptions(WithBytes([]byte(tt.spec)))
			require.NoError(t, err)
			require.Empty(t, pr.Errors)

			yamlOut, err := yaml.Marshal(pr.Document)
			require.NoError(t, err)
			jsonOut, err := json.Marshal(pr.Document)
			require.NoError(t, err)

			var fromYAML, fromJSON, source any
			require.NoError(t, yaml.Unmarshal(yamlOut, &fromYAML))
			require.NoError(t, json.Unmarshal(jsonOut, &fromJSON))
			require.NoError(t, yaml.Unmarshal([]byte(tt.spec), &source))
			assert.Equal(t, normalizeGeneric(t, source), normalizeGeneric(t, fromYAML), "YAML output:\n%s", yamlOut)
			assert.Equal(t, normalizeGeneric(t, source), normalizeGeneric(t, fromJSON), "JSON output:\n%s", jsonOut)
		})
	}
}

// normalizeGeneric passes generic data through JSON so values decoded from YAML
// and from JSON compare by content rather than by Go type.
func normalizeGeneric(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	require.NoError(t, err)
	var out any
	require.NoError(t, json.Unmarshal(data, &out))
	return out
}

func TestEmptySecurityYAMLKeyPosition(t *testing.T) {
	tests := []struct {
		name  string
		op    *Operation
		order []string
	}{
		{
			name: "before servers and extensions",
			op: &Operation{
				Summary:   "s",
				Responses: &Responses{Codes: map[string]*Response{"200": {Description: "ok"}}},
				Security:  []SecurityRequirement{},
				Servers:   []*Server{{URL: "https://example.com"}},
				Extra:     map[string]any{"x-a": true},
			},
			order: []string{"summary:", "responses:", "security: []", "servers:", "x-a:"},
		},
		{
			name: "consumes and produces before schemes and extensions",
			op: &Operation{
				Responses: &Responses{Codes: map[string]*Response{"200": {Description: "ok"}}},
				Security:  []SecurityRequirement{},
				Consumes:  []string{},
				Produces:  []string{},
				Schemes:   []string{"https"},
				Extra:     map[string]any{"x-a": true},
			},
			order: []string{"responses:", "security: []", "consumes: []", "produces: []", "schemes:", "x-a:"},
		},
		{
			name: "first field",
			op: &Operation{
				Security: []SecurityRequirement{},
				Extra:    map[string]any{"x-a": true},
			},
			order: []string{"security: []", "x-a:"},
		},
		{
			name: "last key",
			op: &Operation{
				Responses: &Responses{Codes: map[string]*Response{"200": {Description: "ok"}}},
				Security:  []SecurityRequirement{},
			},
			order: []string{"responses:", "security: []"},
		},
		{
			name: "with callback references",
			op: &Operation{
				Responses:    &Responses{Codes: map[string]*Response{"200": {Description: "ok"}}},
				CallbackRefs: map[string]*Reference{"onEvent": {Ref: "#/components/callbacks/Ev"}},
				Security:     []SecurityRequirement{},
				Servers:      []*Server{{URL: "https://example.com"}},
			},
			order: []string{"responses:", "callbacks:", "security: []", "servers:"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := yaml.Marshal(tt.op)
			require.NoError(t, err)
			text := string(out)
			last := -1
			for _, key := range tt.order {
				idx := strings.Index(text, key)
				require.GreaterOrEqual(t, idx, 0, "%q missing:\n%s", key, text)
				assert.Greater(t, idx, last, "%q out of order:\n%s", key, text)
				last = idx
			}

			var back Operation
			require.NoError(t, yaml.Unmarshal(out, &back))
			assert.NotNil(t, back.Security)
			assert.Empty(t, back.Security)
			assert.Equal(t, tt.op.CallbackRefs, back.CallbackRefs)
		})
	}
}

func TestEmptyScopesYAMLKeyPosition(t *testing.T) {
	scheme := &SecurityScheme{
		Type:             "oauth2",
		Flow:             "implicit",
		AuthorizationURL: "https://example.com/auth",
		Scopes:           map[string]string{},
		Deprecated:       true,
		Extra:            map[string]any{"x-a": true},
	}
	out, err := yaml.Marshal(scheme)
	require.NoError(t, err)
	text := string(out)
	last := -1
	for _, key := range []string{"type:", "flow:", "authorizationUrl:", "scopes: {}", "deprecated:", "x-a:"} {
		idx := strings.Index(text, key)
		require.GreaterOrEqual(t, idx, 0, "%q missing:\n%s", key, text)
		assert.Greater(t, idx, last, "%q out of order:\n%s", key, text)
		last = idx
	}
}

func TestOperationEqualsMeaningfulEmpties(t *testing.T) {
	fields := []struct {
		name string
		set  func(op *Operation, empty bool)
	}{
		{
			name: "security",
			set: func(op *Operation, empty bool) {
				if empty {
					op.Security = []SecurityRequirement{}
				}
			},
		},
		{
			name: "consumes",
			set: func(op *Operation, empty bool) {
				if empty {
					op.Consumes = []string{}
				}
			},
		},
		{
			name: "produces",
			set: func(op *Operation, empty bool) {
				if empty {
					op.Produces = []string{}
				}
			},
		},
	}
	pairs := []struct {
		name        string
		left, right bool
		want        bool
	}{
		{"nil against nil", false, false, true},
		{"empty against empty", true, true, true},
		{"nil against empty", false, true, false},
		{"empty against nil", true, false, false},
	}

	for _, f := range fields {
		for _, p := range pairs {
			t.Run(f.name+"/"+p.name, func(t *testing.T) {
				a, b := &Operation{Summary: "s"}, &Operation{Summary: "s"}
				f.set(a, p.left)
				f.set(b, p.right)
				assert.Equal(t, p.want, equalOperation(a, b))
			})
		}
	}
}

func TestEmptyScopesYAMLIsLastKey(t *testing.T) {
	out, err := yaml.Marshal(&SecurityScheme{Type: "oauth2", Flow: "implicit", Scopes: map[string]string{}})
	require.NoError(t, err)
	assert.Equal(t, `type: oauth2
flow: implicit
scopes: {}
`, string(out))
}

func TestComponentsCallbackRefsYAMLKeyPosition(t *testing.T) {
	components := &Components{
		Schemas:         map[string]*Schema{"Pet": {Type: "object"}},
		SecuritySchemes: map[string]*SecurityScheme{"key": {Type: "apiKey", Name: "k", In: "header"}},
		CallbackRefs:    map[string]*Reference{"onEvent": {Ref: "#/components/callbacks/Ev"}},
		PathItems:       map[string]*PathItem{"Shared": {Summary: "s"}},
		Extra:           map[string]any{"x-a": true},
	}

	out, err := yaml.Marshal(components)
	require.NoError(t, err)
	text := string(out)
	last := -1
	for _, key := range []string{"schemas:", "securitySchemes:", "callbacks:", "pathItems:", "x-a:"} {
		idx := strings.Index(text, key)
		require.GreaterOrEqual(t, idx, 0, "%q missing:\n%s", key, text)
		assert.Greater(t, idx, last, "%q out of order:\n%s", key, text)
		last = idx
	}
}

// With nothing to add, MarshalYAML hands the encoder the value itself and
// builds no node, so a document without these empty values costs nothing more
// to write.
func TestMarshalYAMLBuildsNoNodeWithoutEmptyValues(t *testing.T) {
	op := &Operation{
		Responses: &Responses{Codes: map[string]*Response{"200": {Description: "ok"}}},
		Security:  []SecurityRequirement{{"key": {}}},
		Consumes:  []string{"application/json"},
	}
	out, err := op.MarshalYAML()
	require.NoError(t, err)
	_, isNode := out.(*yaml.Node)
	assert.False(t, isNode)

	for _, scheme := range []*SecurityScheme{
		{Type: "apiKey", Name: "k", In: "header"},
		{Type: "oauth2", Flow: "implicit", Scopes: map[string]string{"read": "r"}},
	} {
		out, err := scheme.MarshalYAML()
		require.NoError(t, err)
		_, isNode := out.(*yaml.Node)
		assert.False(t, isNode)
	}
}

func TestEmptyValueAloneIsWrittenInBlockStyle(t *testing.T) {
	out, err := yaml.Marshal(map[string]*Operation{"get": {Security: []SecurityRequirement{}}})
	require.NoError(t, err)
	assert.Equal(t, `get:
    security: []
`, string(out))

	refs := map[string]*Reference{"onEvent": {Ref: "#/components/callbacks/Ev"}}
	want := `callbacks:
    onEvent:
        $ref: '#/components/callbacks/Ev'
`
	out, err = yaml.Marshal(&Operation{CallbackRefs: refs})
	require.NoError(t, err)
	assert.Equal(t, want, string(out))
	out, err = yaml.Marshal(&Components{CallbackRefs: refs})
	require.NoError(t, err)
	assert.Equal(t, want, string(out))
}

func TestOperationCallbackRefsYAMLKeyPosition(t *testing.T) {
	op := &Operation{
		Tags:         []string{"a"},
		CallbackRefs: map[string]*Reference{"onEvent": {Ref: "#/components/callbacks/Ev"}},
		Deprecated:   true,
	}

	out, err := yaml.Marshal(op)
	require.NoError(t, err)
	text := string(out)
	last := -1
	for _, key := range []string{"tags:", "callbacks:", "deprecated:"} {
		idx := strings.Index(text, key)
		require.GreaterOrEqual(t, idx, 0, "%q missing:\n%s", key, text)
		assert.Greater(t, idx, last, "%q out of order:\n%s", key, text)
		last = idx
	}
}

func TestEmptySecurityBesideNonEmptyLists(t *testing.T) {
	op := &Operation{
		Security: []SecurityRequirement{},
		Consumes: []string{"application/json"},
		Produces: []string{"application/xml"},
	}

	out, err := yaml.Marshal(op)
	require.NoError(t, err)
	assert.Equal(t, `security: []
consumes:
    - application/json
produces:
    - application/xml
`, string(out))
}

func TestOperationMarshalYAMLReportsCallbackConflict(t *testing.T) {
	op := &Operation{
		Callbacks:    map[string]*Callback{"onEvent": {}},
		CallbackRefs: map[string]*Reference{"onEvent": {Ref: "#/components/callbacks/Ev"}},
		Security:     []SecurityRequirement{},
	}

	_, err := yaml.Marshal(op)
	require.ErrorContains(t, err, "onEvent")
}

func TestNilPathsIsLeftOutOfJSON(t *testing.T) {
	tests := []struct {
		name string
		doc  *OAS3Document
	}{
		{name: "struct tags", doc: &OAS3Document{OpenAPI: "3.1.0", Info: &Info{Title: "T", Version: "1"}}},
		{
			name: "with a root extension",
			doc: &OAS3Document{
				OpenAPI: "3.1.0",
				Info:    &Info{Title: "T", Version: "1"},
				Extra:   map[string]any{"x-a": true},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := json.Marshal(tt.doc)
			require.NoError(t, err)
			var root map[string]any
			require.NoError(t, json.Unmarshal(out, &root))
			assert.NotContains(t, root, "paths")
		})
	}
}

// An operation carrying security is written with its keys sorted, whether or
// not the list is empty.
func TestSecuredOperationJSONKeyOrder(t *testing.T) {
	op := &Operation{
		Summary:     "s",
		OperationID: "op",
		Responses:   &Responses{Codes: map[string]*Response{"200": {Description: "ok"}}},
		Security:    []SecurityRequirement{{"key": {}}},
	}

	out, err := json.Marshal(op)
	require.NoError(t, err)
	assert.Equal(t, `{"operationId":"op","responses":{"200":{"description":"ok"}},"security":[{"key":[]}],"summary":"s"}`, string(out))
}

// failingYAMLValue is an extension value that cannot be encoded.
type failingYAMLValue struct{}

var errFailingYAMLValue = errors.New("value cannot be encoded")

func (failingYAMLValue) MarshalYAML() (any, error) {
	return nil, errFailingYAMLValue
}

// A value that fails to encode is reported on the paths that build a node, not
// replaced by a partial object.
func TestEmptyValueYAMLReportsEncodeError(t *testing.T) {
	failing := map[string]any{"x-a": failingYAMLValue{}}
	tests := []struct {
		name  string
		value any
	}{
		{
			name:  "security scheme with empty scopes",
			value: &SecurityScheme{Type: "oauth2", Scopes: map[string]string{}, Extra: failing},
		},
		{
			name:  "operation with empty security",
			value: &Operation{Security: []SecurityRequirement{}, Extra: failing},
		},
		{
			name: "operation with callback references",
			value: &Operation{
				CallbackRefs: map[string]*Reference{"onEvent": {Ref: "#/components/callbacks/Ev"}},
				Extra:        failing,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := yaml.Marshal(tt.value)
			require.ErrorIs(t, err, errFailingYAMLValue)
			assert.Empty(t, out)
		})
	}
}
