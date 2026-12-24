package converter

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
)

// addedResponseIssues returns the issues that report an added response.
func addedResponseIssues(res *ConversionResult) []ConversionIssue {
	var out []ConversionIssue
	for _, issue := range res.Issues {
		if strings.Contains(issue.Message, "a default response is added") {
			out = append(out, issue)
		}
	}
	return out
}

// assertValueAt writes doc as YAML and as JSON and asserts the value at path,
// read back as generic data, in each.
func assertValueAt(t *testing.T, doc any, want any, path ...string) {
	t.Helper()
	yamlOut, err := yaml.Marshal(doc)
	require.NoError(t, err)
	jsonOut, err := json.Marshal(doc)
	require.NoError(t, err)

	for format, written := range map[string][]byte{"yaml": yamlOut, "json": jsonOut} {
		var node any
		require.NoError(t, yaml.Unmarshal(written, &node))
		for _, key := range path {
			m, ok := node.(map[string]any)
			require.True(t, ok, "%s: no mapping above %q:\n%s", format, key, written)
			node = m[key]
		}
		assert.Equal(t, want, node, "%s:\n%s", format, written)
	}
}

func validateConverted(t *testing.T, res *ConversionResult) *validator.ValidationResult {
	t.Helper()
	out, err := yaml.Marshal(res.Document)
	require.NoError(t, err)
	parsed, err := parser.ParseWithOptions(parser.WithBytes(out))
	require.NoError(t, err)
	checked, err := validator.ValidateWithOptions(validator.WithParsed(*parsed))
	require.NoError(t, err)
	return checked
}

var addedResponses = map[string]any{
	"default": map[string]any{"description": "No response is documented"},
}

func addedResponseIssue(path, problem, target string) ConversionIssue {
	context := `The added response is described as "No response is documented". A default response covers every status code, where the source documents none. Document the operation's responses in the source to replace it`
	if target == "2.0" {
		context = `The added response is described as "No response is documented". A default response covers every status code, where the source documents none. It has no schema, which in OAS 2.0 says that no content is returned, where the source does not say. Document the operation's responses in the source to replace it`
	}
	return ConversionIssue{
		Path:     path,
		Message:  problem + ", and OAS " + target + " requires at least one response; a default response is added",
		Severity: SeverityWarning,
		Context:  context,
	}
}

// OAS 3.1 made an operation's responses optional, so an operation the target
// would refuse without them is given one wherever it is written (#795).
func TestMissingResponsesAreAddedAtEveryPosition(t *testing.T) {
	const absent = "Operation has no responses object"
	const empty = "Operation has a responses object with no response in it"

	tests := []struct {
		name    string
		spec    string
		target  string
		problem string
		// at holds the keys of each operation of the output that gains a response.
		at [][]string
		// invalid says the output keeps a field its version does not define.
		invalid bool
	}{
		{
			name:    "path to 3.0",
			target:  "3.0.3",
			problem: absent,
			at:      [][]string{{"paths", "/a", "get"}, {"paths", "/a", "trace"}},
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get: {summary: s}
    trace: {summary: s}
`,
		},
		{
			name:    "path to 2.0",
			target:  "2.0",
			problem: absent,
			at:      [][]string{{"paths", "/a", "get"}, {"paths", "/b.c", "post"}},
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get: {summary: s}
  /b.c:
    post: {summary: s}
`,
		},
		{
			name:    "3.2 methods, kept in a 3.0 output",
			target:  "3.0.3",
			problem: absent,
			at:      [][]string{{"paths", "/a", "additionalOperations", "PURGE"}, {"paths", "/a", "query"}},
			invalid: true,
			spec: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    query: {summary: s}
    additionalOperations:
      PURGE: {summary: s}
`,
		},
		{
			name:    "webhook, kept in a 3.0 output",
			target:  "3.0.3",
			problem: absent,
			at:      [][]string{{"webhooks", "x-hook", "post"}},
			invalid: true,
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
webhooks:
  x-hook:
    post: {summary: s}
`,
		},
		{
			name:    "component path item to 3.0",
			target:  "3.0.3",
			problem: absent,
			at:      [][]string{{"components", "pathItems", "I", "get"}},
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a: {$ref: "#/components/pathItems/I"}
components:
  pathItems:
    I:
      get: {summary: s}
`,
		},
		{
			name:    "component path item written into each path going to 2.0",
			target:  "2.0",
			problem: absent,
			at:      [][]string{{"paths", "/a", "get"}, {"paths", "/b", "get"}},
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a: {$ref: "#/components/pathItems/I"}
  /b: {$ref: "#/components/pathItems/I"}
components:
  pathItems:
    I:
      get: {summary: s}
`,
		},
		{
			name:    "callbacks at any depth",
			target:  "3.0.3",
			problem: absent,
			at: [][]string{
				{"paths", "/a", "post", "callbacks", "outer", "https://h/o", "post"},
				{"paths", "/a", "post", "callbacks", "outer", "https://h/o", "post", "callbacks", "inner", "https://h/i", "put"},
			},
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    post:
      responses: {"200": {description: ok}}
      callbacks:
        outer:
          https://h/o:
            post:
              callbacks:
                inner:
                  https://h/i:
                    put: {summary: s}
`,
		},
		{
			name:    "component callback",
			target:  "3.0.3",
			problem: absent,
			at:      [][]string{{"components", "callbacks", "x-C", "https://h/c", "post"}},
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  callbacks:
    x-C:
      https://h/c:
        post: {summary: s}
`,
		},
		// An empty Responses Object under paths or webhooks is a parse error, which
		// stops the conversion, so these cases hold one where the parser does not
		// look for it.
		{
			name:    "responses object with no response in a callback",
			target:  "3.0.3",
			problem: empty,
			at:      [][]string{{"paths", "/a", "post", "callbacks", "cb", "https://h/cb", "post"}},
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    post:
      responses: {"200": {description: ok}}
      callbacks:
        cb:
          https://h/cb:
            post: {responses: {}}
`,
		},
		{
			name:    "responses object with no response to 3.0",
			target:  "3.0.3",
			problem: empty,
			at:      [][]string{{"components", "pathItems", "I", "get"}},
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  pathItems:
    I:
      get: {responses: {}}
`,
		},
		{
			name:    "responses object with no response to 2.0",
			target:  "2.0",
			problem: empty,
			at:      [][]string{{"paths", "/a", "get"}},
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a: {$ref: "#/components/pathItems/I"}
components:
  pathItems:
    I:
      get: {responses: {}}
`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := convertSpecText(t, tt.spec, tt.target)

			var want []ConversionIssue
			for _, at := range tt.at {
				want = append(want, addedResponseIssue(strings.Join(at, "."), tt.problem, tt.target))
				assertValueAt(t, res.Document, addedResponses, append(at, "responses")...)
			}
			assert.Equal(t, want, addedResponseIssues(res))

			checked := validateConverted(t, res)
			if !tt.invalid {
				assert.Empty(t, checked.Errors)
			}
			for _, e := range checked.Errors {
				assert.NotContains(t, e.String(), "esponses")
			}
		})
	}
}

// An extension of a Responses Object is not a response, and is kept beside the
// one added.
func TestAddedResponseKeepsResponsesExtensions(t *testing.T) {
	const spec = `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a: {$ref: "#/components/pathItems/I"}
components:
  pathItems:
    I:
      get: {responses: {x-note: n}}
`
	want := map[string]any{
		"default": map[string]any{"description": "No response is documented"},
		"x-note":  "n",
	}
	assertValueAt(t, convertSpecText(t, spec, "3.0.3").Document, want, "components", "pathItems", "I", "get", "responses")
	assertValueAt(t, convertSpecText(t, spec, "2.0").Document, want, "paths", "/a", "get", "responses")
}

// A key of a Callback Object that begins with x- holds an extension, so an
// operation there gains no response.
func TestNoResponseIsAddedInsideACallbackExtension(t *testing.T) {
	res := convertSpecText(t, `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    post:
      responses: {"200": {description: ok}}
      callbacks:
        cb:
          x-note:
            get: {summary: s}
`, "3.0.3")

	assert.Empty(t, addedResponseIssues(res))
	assertValueAt(t, res.Document, map[string]any{"summary": "s"},
		"paths", "/a", "post", "callbacks", "cb", "x-note", "get")
}

// A response is added only where the source may leave it out and the target may
// not, and never to an operation that documents one.
func TestNoResponseIsAdded(t *testing.T) {
	tests := []struct {
		name   string
		spec   string
		target string
	}{
		{
			name:   "3.1 to 3.2",
			target: "3.2.0",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get: {summary: s}
`,
		},
		{
			name:   "3.2 to 3.1",
			target: "3.1.0",
			spec: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    get: {summary: s}
`,
		},
		{
			name:   "documented by a code, to 3.0",
			target: "3.0.3",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get: {responses: {"404": {description: gone}}}
`,
		},
		{
			name:   "documented by default, to 2.0",
			target: "2.0",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get: {responses: {default: {description: any}}}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)
			source := parsed.Document.(*parser.OAS3Document).Paths["/a"].Get

			res := convertSpecText(t, tt.spec, tt.target)
			assert.Empty(t, addedResponseIssues(res))

			var converted *parser.Operation
			switch doc := res.Document.(type) {
			case *parser.OAS2Document:
				converted = doc.Paths["/a"].Get
			case *parser.OAS3Document:
				converted = doc.Paths["/a"].Get
			}
			require.NotNil(t, converted)
			if source.Responses == nil {
				assert.Nil(t, converted.Responses)
				return
			}
			assert.Equal(t, source.Responses.Default == nil, converted.Responses.Default == nil)
			assert.Len(t, converted.Responses.Codes, len(source.Responses.Codes))
			assert.Empty(t, validateConverted(t, res).Errors)
		})
	}
}

// Where the source version requires responses too, leaving them out is a fault of
// the source, and the conversion adds none.
func TestNoResponseIsAddedWhereTheSourceRequiresOne(t *testing.T) {
	for _, target := range []string{"2.0", "3.0.4"} {
		t.Run(target, func(t *testing.T) {
			res, err := New().ConvertParsed(parser.ParseResult{
				Version:    "3.0.3",
				OASVersion: parser.OASVersion303,
				Document: &parser.OAS3Document{
					OpenAPI: "3.0.3",
					Info:    &parser.Info{Title: "T", Version: "1"},
					Paths:   parser.Paths{"/a": {Get: &parser.Operation{Summary: "s"}}},
				},
			}, target)
			require.NoError(t, err)
			assert.Empty(t, addedResponseIssues(res))
			assertValueAt(t, res.Document, map[string]any{"summary": "s"}, "paths", "/a", "get")
		})
	}
}

// A document built in Go may hold a response in Extra, where no parse puts it.
// The writer writes every key of Extra, so the operation documents a response.
func TestNoResponseIsAddedBesideAResponseHeldInExtra(t *testing.T) {
	written := map[string]any{"description": "mine"}
	for _, key := range []string{"default", "200"} {
		for _, target := range []string{"2.0", "3.0.3"} {
			t.Run(key+" to "+target, func(t *testing.T) {
				res, err := New().ConvertParsed(parser.ParseResult{
					Version:    "3.1.0",
					OASVersion: parser.OASVersion310,
					Document: &parser.OAS3Document{
						OpenAPI: "3.1.0",
						Info:    &parser.Info{Title: "T", Version: "1"},
						Paths: parser.Paths{"/a": {Get: &parser.Operation{
							Responses: &parser.Responses{Extra: map[string]any{key: written, "x-note": "n"}},
						}}},
					},
				}, target)
				require.NoError(t, err)
				assert.Empty(t, addedResponseIssues(res))
				assertValueAt(t, res.Document, map[string]any{key: written, "x-note": "n"}, "paths", "/a", "get", "responses")
			})
		}
	}
}

// An entry written with no value holds no operation, so nothing is added to it.
func TestBlankEntriesGainNoResponse(t *testing.T) {
	res := convertSpecText(t, `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
  /b:
    additionalOperations:
      PURGE:
components:
  pathItems:
    I:
  callbacks:
    C:
    D:
      https://h/d:
`, "3.0.3")
	assert.Empty(t, addedResponseIssues(res))
}

// Each added response is an object of its own, so a write to one reaches no other
// operation, in the same output or in that of another conversion.
func TestAddedResponsesAreNotShared(t *testing.T) {
	const spec = `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get: {summary: a}
  /b:
    get: {summary: b}
`
	responses := func(t *testing.T, res *ConversionResult, path string) *parser.Responses {
		t.Helper()
		var item *parser.PathItem
		switch doc := res.Document.(type) {
		case *parser.OAS2Document:
			item = doc.Paths[path]
		case *parser.OAS3Document:
			item = doc.Paths[path]
		}
		require.NotNil(t, item)
		require.NotNil(t, item.Get.Responses)
		require.NotNil(t, item.Get.Responses.Default)
		return item.Get.Responses
	}

	for _, target := range []string{"2.0", "3.0.3"} {
		t.Run(target, func(t *testing.T) {
			first := convertSpecText(t, spec, target)
			second := convertSpecText(t, spec, target)

			written := responses(t, first, "/a")
			written.Default.Description = "changed"
			written.Codes = map[string]*parser.Response{"200": {Description: "new"}}

			third := convertSpecText(t, spec, target)
			for name, other := range map[string]*parser.Responses{
				"another operation of the output": responses(t, first, "/b"),
				"an earlier conversion":           responses(t, second, "/a"),
				"a later conversion":              responses(t, third, "/a"),
			} {
				assert.Equal(t, "No response is documented", other.Default.Description, name)
				assert.Empty(t, other.Codes, name)
			}
		})
	}
}

// The pass visits every operation of a document, so one that documents a
// response costs nothing: its path is written out only for an issue. What is
// allocated is the room for the path, however many operations there are.
func TestDocumentedOperationsCostTheResponsePassNothing(t *testing.T) {
	operation := func() *parser.Operation {
		return &parser.Operation{Responses: &parser.Responses{Default: &parser.Response{Description: "d"}}}
	}
	items := func() map[string]*parser.PathItem {
		out := make(map[string]*parser.PathItem)
		for i := range 100 {
			inner := operation()
			inner.Callbacks = map[string]*parser.Callback{"cb": {"https://h/cb": {Post: operation()}}}
			out[fmt.Sprintf("/p%d", i)] = &parser.PathItem{
				Get:                  inner,
				AdditionalOperations: map[string]*parser.Operation{"PURGE": operation()},
			}
		}
		return out
	}
	callback := parser.Callback(items())
	doc := &parser.OAS3Document{
		Paths:    items(),
		Webhooks: items(),
		Components: &parser.Components{
			PathItems: items(),
			Callbacks: map[string]*parser.Callback{"C": &callback},
		},
	}
	result := &ConversionResult{TargetVersion: "3.0.3"}

	c := New()
	allocs := testing.AllocsPerRun(10, func() { c.addMissingResponses(doc, result) })
	assert.Empty(t, result.Issues)
	assert.Less(t, allocs, 10.0, "1200 documented operations")
}

func TestAddedResponseIssuesComeInOneOrder(t *testing.T) {
	const spec = `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    get: {summary: s}
    additionalOperations: {PURGE: {summary: s}, COPY: {summary: s}, LOCK: {summary: s}}
  /b: {$ref: "#/components/pathItems/I"}
  /c: {$ref: "#/components/pathItems/I"}
webhooks:
  h: {post: {summary: s}}
  i: {post: {summary: s}}
components:
  pathItems:
    I: {get: {summary: s}}
    J: {get: {summary: s}}
  callbacks:
    C: {https://h/a: {post: {summary: s}}, https://h/b: {post: {summary: s}}}
    D: {https://h/a: {post: {summary: s}}}
`
	for target, count := range map[string]int{"3.0.3": 11, "2.0": 3} {
		t.Run(target, func(t *testing.T) {
			outcomes := make(map[string]int)
			for range 50 {
				res := convertSpec(t, spec, target)
				require.Len(t, addedResponseIssues(res), count)
				outcomes[issueList(res)+documentText(t, res.Document)]++
			}
			assert.Len(t, outcomes, 1)
		})
	}
}
