package converter

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
)

// issueList writes out every field of res's issues the converter sets, in the
// order returned.
func issueList(res *ConversionResult) string {
	var b strings.Builder
	for _, issue := range res.Issues {
		fmt.Fprintf(&b, "%s|%s|%s|%s\n", issue.Path, issue.Severity, issue.Message, issue.Context)
	}
	return b.String()
}

// The same document converts to the same issues in the same order on every
// run, in every direction, sorted by path with list positions in index order
// (#703).
func TestConversionIssuesComeInOneOrder(t *testing.T) {
	tests := []struct {
		name, target, spec string
		// atLeast is the fewest issues the conversion reports.
		atLeast int
		// reports is a path the conversion must report, when set.
		reports string
	}{
		{
			name:    "OAS 3.0 to 2.0",
			target:  "2.0",
			atLeast: 5,
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: https://a.example.com/v1
  - url: https://b.example.com/v2
paths:
  /a:
    get:
      parameters:
        - {name: s, in: cookie, schema: {type: string}}
      callbacks:
        cb: {"{$url}": {post: {responses: {"200": {description: ok}}}}}
      responses:
        "200":
          description: ok
          links: {l: {operationId: x}}
          content:
            application/json: {schema: {type: string, nullable: true}}
            application/xml: {schema: {type: integer}}
    post:
      parameters:
        - {name: c, in: cookie, schema: {type: string}}
      requestBody:
        content:
          application/json: {schema: {oneOf: [{type: string}, {type: integer}]}}
          text/plain: {schema: {type: string}}
      responses:
        "201": {description: ok, links: {k: {operationId: y}}}
        "400":
          description: bad
          content:
            application/json: {schema: {type: string, nullable: true}}
            text/csv: {schema: {type: string}}
  /b:
    put:
      parameters:
        - {name: d, in: cookie, schema: {type: string}}
      callbacks:
        cb2: {"{$url}": {post: {responses: {"200": {description: ok}}}}}
      responses:
        "200":
          description: ok
          links: {m: {operationId: z}}
          content:
            application/json: {schema: {type: string, nullable: true}}
            application/yaml: {schema: {type: string}}
    delete:
      parameters:
        - {name: e, in: cookie, schema: {type: string}}
      responses:
        "204": {description: gone, links: {n: {operationId: w}}}
components:
  schemas:
    A: {type: object, nullable: true, properties: {x: {type: string, nullable: true}}}
    B: {type: string, nullable: true}
`,
		},
		{
			name:    "OAS 2.0 to 3.0",
			target:  "3.0.3",
			atLeast: 5,
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
consumes: [application/json]
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, type: array, items: {type: string}, collectionFormat: tsv}
      responses:
        "200":
          description: ok
          headers: {X-A: {type: array, items: {type: string}, collectionFormat: tsv}}
    post:
      consumes: [multipart/form-data]
      parameters:
        - {name: g, in: formData, type: array, items: {type: string}, collectionFormat: tsv}
      responses:
        "201": {description: ok}
  /b:
    put:
      parameters:
        - {name: t, in: header, type: array, items: {type: string}, collectionFormat: tsv}
      responses:
        "200":
          description: ok
          headers: {X-B: {type: array, items: {type: string}, collectionFormat: pipes}}
definitions:
  C: {type: array, items: [{type: string}, {type: integer}]}
  D: {type: array, items: [{type: integer}, {type: string}]}
`,
		},
		{
			name:    "OAS 2.0 to 3.1",
			target:  "3.1.0",
			atLeast: 5,
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
consumes: [application/json]
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, type: array, items: {type: string}, collectionFormat: tsv}
      responses:
        "200":
          description: ok
          headers: {X-A: {type: array, items: {type: string}, collectionFormat: tsv}}
  /b:
    put:
      parameters:
        - {name: t, in: header, type: array, items: {type: string}, collectionFormat: tsv}
      responses:
        "200":
          description: ok
          headers: {X-B: {type: array, items: {type: string}, collectionFormat: pipes}}
definitions:
  E: {type: number, exclusiveMaximum: true}
  F: {type: number, exclusiveMinimum: true}
`,
		},
		{
			name:    "OAS 3.2 to 3.1",
			target:  "3.1.0",
			atLeast: 5,
			spec: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: q, in: querystring, content: {application/json: {schema: {type: object}}}}
      responses:
        "200":
          summary: fine
          description: ok
          content:
            application/json: {itemSchema: {type: string}}
    query:
      responses:
        "200": {description: ok, summary: also fine}
components:
  schemas:
    G: {type: string, xml: {nodeType: element}}
    H: {type: string, xml: {nodeType: text}}
`,
		},
		{
			// The issues about two tuples may share a path, and then their
			// messages order them.
			name:    "OAS 3.1 to 3.0",
			target:  "3.0.3",
			atLeast: 3,
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S:
      type: object
      properties:
        a: {type: array, prefixItems: [{type: integer}], items: {type: string}}
        b: {type: array, prefixItems: [{type: integer}, {type: string}]}
`,
		},
		{
			// The $ref into a tuple the conversion drops is reported after the
			// passes have run, and still takes its place in the order.
			name:    "OAS 3.2 to 3.0 with a $ref into a dropped tuple",
			target:  "3.0.3",
			atLeast: 3,
			reports: "components.schemas.Pet.discriminator.mapping.a",
			spec: `openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Pair: {type: array, prefixItems: [{type: object}, {type: string}]}
    Pet:
      type: object
      properties: {k: {type: string}}
      discriminator:
        propertyName: k
        mapping: {a: "#/components/schemas/Pair/prefixItems/0"}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)
			lists := make(map[string]int)
			for range 50 {
				res, err := New().ConvertParsed(*parsed, tt.target)
				require.NoError(t, err)
				require.GreaterOrEqual(t, len(res.Issues), tt.atLeast)
				assert.True(t, slices.IsSortedFunc(issuePaths(res), docpath.Compare),
					"issues out of order: %v", issuePaths(res))
				if tt.reports != "" {
					require.Contains(t, issuePaths(res), tt.reports)
				}
				lists[issueList(res)]++
			}
			assert.Len(t, lists, 1, "the issues came in %d orders", len(lists))
		})
	}
}

// Issues at list positions come in index order, so the issue at position 2
// comes before the one at position 10.
func TestIssuesAtListPositionsComeInIndexOrder(t *testing.T) {
	tests := []struct {
		name, target, spec string
		// before and after are paths the conversion reports, in that order.
		before, after string
	}{
		{
			name:   "parameters to OAS 3.0",
			target: "3.0.3",
			before: "paths./a.get.parameters[2].schema",
			after:  "paths./a.get.parameters[10].schema",
			spec:   twelveParameters,
		},
		{
			name:   "parameters to OAS 2.0",
			target: "2.0",
			before: "paths./a.get.parameters[2]",
			after:  "paths./a.get.parameters[10]",
			spec:   twelveParameters,
		},
		{
			name:   "allOf entries to OAS 3.1",
			target: "3.1.0",
			before: "components.schemas.S.allOf[2]",
			after:  "components.schemas.S.allOf[10]",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S:
      allOf:
        - {type: string, nullable: true}
        - {type: string, nullable: true}
        - {type: string, nullable: true}
        - {type: string, nullable: true}
        - {type: string, nullable: true}
        - {type: string, nullable: true}
        - {type: string, nullable: true}
        - {type: string, nullable: true}
        - {type: string, nullable: true}
        - {type: string, nullable: true}
        - {type: string, nullable: true}
        - {type: string, nullable: true}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)
			res, err := New().ConvertParsed(*parsed, tt.target)
			require.NoError(t, err)
			paths := issuePaths(res)
			before, after := slices.Index(paths, tt.before), slices.Index(paths, tt.after)
			require.NotEqual(t, -1, before, "no issue at %s in %v", tt.before, paths)
			require.NotEqual(t, -1, after, "no issue at %s in %v", tt.after, paths)
			assert.Less(t, before, after, "issues out of index order: %v", paths)
			assert.True(t, slices.IsSortedFunc(paths, docpath.Compare), "issues out of order: %v", paths)
		})
	}
}

// twelveParameters is an OAS 3.1 document with twelve parameters, each
// drawing an issue: a cookie parameter converting to OAS 2.0, and a
// prefixItems schema converting to OAS 3.0.
const twelveParameters = `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: p0, in: cookie, schema: {type: array, prefixItems: [{type: integer}]}}
        - {name: p1, in: cookie, schema: {type: array, prefixItems: [{type: integer}]}}
        - {name: p2, in: cookie, schema: {type: array, prefixItems: [{type: integer}]}}
        - {name: p3, in: cookie, schema: {type: array, prefixItems: [{type: integer}]}}
        - {name: p4, in: cookie, schema: {type: array, prefixItems: [{type: integer}]}}
        - {name: p5, in: cookie, schema: {type: array, prefixItems: [{type: integer}]}}
        - {name: p6, in: cookie, schema: {type: array, prefixItems: [{type: integer}]}}
        - {name: p7, in: cookie, schema: {type: array, prefixItems: [{type: integer}]}}
        - {name: p8, in: cookie, schema: {type: array, prefixItems: [{type: integer}]}}
        - {name: p9, in: cookie, schema: {type: array, prefixItems: [{type: integer}]}}
        - {name: p10, in: cookie, schema: {type: array, prefixItems: [{type: integer}]}}
        - {name: p11, in: cookie, schema: {type: array, prefixItems: [{type: integer}]}}
      responses:
        "200": {description: ok}
`

func issuePaths(res *ConversionResult) []string {
	paths := make([]string, len(res.Issues))
	for i, issue := range res.Issues {
		paths[i] = issue.Path
	}
	return paths
}

// A schema reached at several positions, as one built in Go may be, is
// reported at each of them by each check below, whichever position the walk
// reaches first.
func TestSharedSchemaIsReportedAtEveryPosition(t *testing.T) {
	oas3 := func(version string, shared *parser.Schema) parser.ParseResult {
		v, ok := parser.ParseVersion(version)
		require.True(t, ok)
		doc := &parser.OAS3Document{
			OpenAPI: version, OASVersion: v,
			Info:  &parser.Info{Title: "t", Version: "1"},
			Paths: parser.Paths{},
			Components: &parser.Components{Schemas: map[string]*parser.Schema{
				"B": {Type: "object", Properties: map[string]*parser.Schema{"x": shared, "y": shared, "z": shared}},
			}},
		}
		return parser.ParseResult{Document: doc, Version: version, OASVersion: v}
	}
	tests := []struct {
		name, source, target, suffix string
		// keyword is what the message of each issue wanted begins with.
		keyword string
		shared  func() *parser.Schema
	}{
		{
			name: "nullable to 2.0", source: "3.0.3", target: "2.0", keyword: "'nullable: true' written as 'x-nullable: true'",
			shared: func() *parser.Schema { return &parser.Schema{Type: "string", Nullable: true} },
		},
		{
			name: "contains to 2.0", source: "3.1.0", target: "2.0", keyword: "Schema uses 'contains'",
			shared: func() *parser.Schema {
				return &parser.Schema{Type: "array", Contains: &parser.Schema{Type: "string"}}
			},
		},
		{
			name: "xml nodeType to 2.0", source: "3.2.0", target: "2.0", keyword: "'nodeType' is OAS 3.2+", suffix: ".xml",
			shared: func() *parser.Schema {
				return &parser.Schema{Type: "string", XML: &parser.XML{NodeType: "element"}}
			},
		},
		{
			name: "discriminator defaultMapping to 2.0", source: "3.2.0", target: "2.0", keyword: "'defaultMapping' is OAS 3.2+", suffix: ".discriminator",
			shared: func() *parser.Schema {
				return &parser.Schema{Type: "object", Discriminator: &parser.Discriminator{PropertyName: "k", DefaultMapping: "B"}}
			},
		},
		{
			name: "xml nodeType to 3.1", source: "3.2.0", target: "3.1.0", keyword: "'nodeType' is OAS 3.2+", suffix: ".xml",
			shared: func() *parser.Schema {
				return &parser.Schema{Type: "string", XML: &parser.XML{NodeType: "element"}}
			},
		},
		{
			name: "nullable to 3.1", source: "3.0.3", target: "3.1.0", keyword: "'nullable: true' replaced",
			shared: func() *parser.Schema { return &parser.Schema{Type: "string", Nullable: true} },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := []string{
				"components.schemas.B.properties.x" + tt.suffix,
				"components.schemas.B.properties.y" + tt.suffix,
				"components.schemas.B.properties.z" + tt.suffix,
			}
			for range 50 {
				res, err := New().ConvertParsed(oas3(tt.source, tt.shared()), tt.target)
				require.NoError(t, err)
				var got []string
				for _, issue := range res.Issues {
					if strings.HasPrefix(issue.Message, tt.keyword) {
						got = append(got, issue.Path)
					}
				}
				require.Equal(t, want, got)
			}
		})
	}
}

// A nested encoding reached at several positions is reported the same way on
// every run, at the first of them in key order.
func TestSharedNestedEncodingIsReportedTheSameWay(t *testing.T) {
	build := func() parser.ParseResult {
		shared := &parser.Encoding{Encoding: map[string]*parser.Encoding{"n": {}}}
		doc := &parser.OAS3Document{
			OpenAPI: "3.2.0", OASVersion: parser.OASVersion320,
			Info: &parser.Info{Title: "t", Version: "1"},
			Paths: parser.Paths{"/p": &parser.PathItem{Get: &parser.Operation{
				Responses: &parser.Responses{Codes: map[string]*parser.Response{
					"200": {Description: "ok", Content: map[string]*parser.MediaType{"multipart/mixed": {
						Encoding: map[string]*parser.Encoding{"e": {Encoding: map[string]*parser.Encoding{
							"a": shared, "b": shared, "c": shared,
						}}},
					}}},
				}},
			}}},
		}
		return parser.ParseResult{Document: doc, Version: "3.2.0", OASVersion: parser.OASVersion320}
	}
	const outer = "paths./p.get.responses.200.content.multipart/mixed.encoding.e"
	for _, target := range []string{"2.0", "3.1.0"} {
		t.Run(target, func(t *testing.T) {
			lists := make(map[string]int)
			for range 50 {
				res, err := New().ConvertParsed(build(), target)
				require.NoError(t, err)
				lists[issueList(res)]++
				if target == "2.0" {
					assert.Contains(t, issuePaths(res), outer+".encoding.a")
				}
			}
			assert.Len(t, lists, 1, "the issues came in %d forms", len(lists))
		})
	}
}

// A media type reached at several sites, as one built in Go may be, has its
// itemSchema reported at each of them, whichever the conversion reaches first.
func TestSharedMediaTypeIsReportedAtEverySite(t *testing.T) {
	build := func() parser.ParseResult {
		shared := &parser.MediaType{ItemSchema: &parser.Schema{Type: "string"}}
		doc := &parser.OAS3Document{
			OpenAPI: "3.2.0", OASVersion: parser.OASVersion320,
			Info: &parser.Info{Title: "t", Version: "1"},
			Paths: parser.Paths{"/p": &parser.PathItem{Post: &parser.Operation{
				RequestBody: &parser.RequestBody{Content: map[string]*parser.MediaType{"multipart/mixed": shared}},
				Responses: &parser.Responses{Codes: map[string]*parser.Response{
					"200": {Description: "ok", Content: map[string]*parser.MediaType{"multipart/mixed": shared}},
				}},
			}}},
		}
		return parser.ParseResult{Document: doc, Version: "3.2.0", OASVersion: parser.OASVersion320}
	}
	const (
		request  = "paths./p.post.requestBody.content.multipart/mixed"
		response = "paths./p.post.responses.200.content.multipart/mixed"
	)
	tests := []struct {
		target string
		want   []string
	}{
		{target: "2.0", want: []string{request + ".itemSchema|RequestBody itemSchema is dropped", response + "|'itemSchema' is OAS 3.2+ only and has no equivalent in OAS 2.0"}},
		{target: "3.1.0", want: []string{request + "|'itemSchema' is OAS 3.2+ only and has no equivalent in OAS 3.1.0", response + "|'itemSchema' is OAS 3.2+ only and has no equivalent in OAS 3.1.0"}},
		{target: "3.0.3", want: []string{request + "|'itemSchema' is OAS 3.2+ only and has no equivalent in OAS 3.0.3", response + "|'itemSchema' is OAS 3.2+ only and has no equivalent in OAS 3.0.3"}},
	}
	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			for range 50 {
				res, err := New().ConvertParsed(build(), tt.target)
				require.NoError(t, err)
				var got []string
				for _, issue := range res.Issues {
					if strings.Contains(issue.Message, "itemSchema") {
						got = append(got, issue.Path+"|"+issue.Message)
					}
				}
				require.Equal(t, tt.want, got)
			}
		})
	}
}

// Two media types whose paths are written the same, one in a request body and
// one in a response, each have their itemSchema reported: the request body's
// report does not stand for the response's.
func TestMediaTypesAtOneWrittenPathAreReportedApart(t *testing.T) {
	const spec = `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /x.get.responses.200.content.a:
    post:
      requestBody:
        content:
          b: {itemSchema: {type: string}}
      responses:
        "200": {description: ok}
  /x:
    get:
      responses:
        "200":
          description: ok
          content:
            a.post.requestBody.content.b: {itemSchema: {type: string}}
`
	const written = "paths./x.get.responses.200.content.a.post.requestBody.content.b"
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	for range 50 {
		res, err := New().ConvertParsed(*parsed, "2.0")
		require.NoError(t, err)
		var got []string
		for _, issue := range res.Issues {
			if strings.Contains(issue.Message, "itemSchema") {
				got = append(got, issue.Path+"|"+issue.Message)
			}
		}
		assert.Equal(t, []string{
			written + "|'itemSchema' is OAS 3.2+ only and has no equivalent in OAS 2.0",
			written + ".itemSchema|RequestBody itemSchema is dropped",
		}, got)
	}
}

// Issues at one path with one message are ordered by severity, then context,
// file, line and column. Each issue differs from the next in one of these, and
// the fields after it would order the two the other way.
func TestIssueOrderBreaksTiesOnEveryField(t *testing.T) {
	want := []ConversionIssue{
		{Path: "p", Message: "m", Severity: SeverityWarning, Context: "z", File: "z", Line: 9, Column: 9},
		{Path: "p", Message: "m", Severity: SeverityInfo, Context: "a", File: "z", Line: 9, Column: 9},
		{Path: "p", Message: "m", Severity: SeverityInfo, Context: "b", File: "a", Line: 9, Column: 9},
		{Path: "p", Message: "m", Severity: SeverityInfo, Context: "b", File: "b", Line: 1, Column: 9},
		{Path: "p", Message: "m", Severity: SeverityInfo, Context: "b", File: "b", Line: 2, Column: 1},
		{Path: "p", Message: "m", Severity: SeverityInfo, Context: "b", File: "b", Line: 2, Column: 2},
	}
	// fields writes out the fields compareIssues compares, one issue a line.
	fields := func(list []ConversionIssue) string {
		var b strings.Builder
		for _, issue := range list {
			fmt.Fprintf(&b, "%s|%s|%s|%s|%s|%d|%d\n",
				issue.Path, issue.Message, issue.Severity, issue.Context, issue.File, issue.Line, issue.Column)
		}
		return b.String()
	}
	seen := make(map[string]int)
	for seed := range uint64(50) {
		got := slices.Clone(want)
		rand.New(rand.NewPCG(seed, 0)).Shuffle(len(got), func(i, j int) {
			got[i], got[j] = got[j], got[i]
		})
		slices.SortFunc(got, compareIssues)
		seen[fields(got)]++
	}
	assert.Equal(t, map[string]int{fields(want): 50}, seen)
}

// TestConversionIsTheSameOnEveryRun checks that converting one document gives
// the same issues in the same order, and the same document, every time, though
// it holds its components, paths, response codes, headers and properties in
// maps. The document is compared as well because the issues are sorted at the
// end, which hides the order a list in the output was filled in.
func TestConversionIsTheSameOnEveryRun(t *testing.T) {
	tests := []struct {
		name    string
		spec    string
		targets []string
	}{
		{
			name: "from OAS 2.0",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, type: string, x-deprecated: true, x-example: one}
      responses:
        "200": {description: ok, headers: {X-A: {type: string, x-example: a}, X-B: {type: string, x-example: b}}}
        "201": {description: ok, schema: {type: string, x-nullable: true}}
        "202": {description: ok, schema: {type: integer, x-nullable: true}}
  /b:
    get:
      responses:
        "200": {description: ok, schema: {$ref: '#/definitions/A', minLength: 1}}
  /c:
    get:
      responses:
        "200": {description: ok, schema: {$ref: '#/definitions/B', maxLength: 1}}
definitions:
  A:
    type: object
    properties:
      a: {type: string, x-nullable: true}
      b: {type: string, x-write-only: true}
      c: {type: string, x-deprecated: true}
      d: {type: string, x-nullable: "yes"}
      e: {$ref: '#/definitions/B', pattern: x}
  B:
    type: object
    properties:
      a: {type: integer, x-nullable: true}
      b: {type: integer, x-nullable: true}
  C: {type: string, x-nullable: true}
  D: {type: string, x-nullable: true}
responses:
  R1: {description: r, schema: {type: string, x-nullable: true}}
  R3:
    description: r
    headers:
      X-A: {type: string, x-example: a}
      X-B: {type: string, x-example: b}
      X-C: {type: string, x-example: c}
      X-D: {type: string, x-example: d}
  R2: {description: r, schema: {type: string, x-nullable: true}}
securityDefinitions:
  k1: {type: apiKey, name: a, in: header, x-a: 1}
  k2: {type: apiKey, name: b, in: header, x-a: 1}
`,
			targets: []string{"3.0.3", "3.1.0"},
		},
		{
			name: "from OAS 3.2",
			spec: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          headers:
            X-A: {$ref: '#/components/headers/A'}
            X-B: {$ref: '#/components/headers/B'}
          content:
            text/plain: {}
            text/html: {}
        "201":
          description: ok
          content:
            text/plain: {}
            text/html: {}
    additionalOperations:
      PURGE: {responses: {"200": {description: ok}}}
      LINK: {responses: {"200": {description: ok}}}
  /e: {$ref: '#/components/pathItems/Shared'}
  /f: {$ref: '#/components/pathItems/Shared'}
  /g:
    post:
      security: [{'#/components/securitySchemes/oa': [write], '#/components/securitySchemes/o%61': [read]}]
      requestBody: {content: {application/xml: {schema: {type: string}}, text/csv: {schema: {type: string}}}}
      responses: {"200": {description: ok}}
  /b:
    get:
      responses:
        "200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/A'}}}}
components:
  pathItems:
    Shared: {get: {operationId: shared, responses: {"200": {description: ok}}}}
  headers:
    A: {schema: {type: string}, deprecated: true}
    B: {schema: {type: string}, deprecated: true}
  schemas:
    A:
      type: object
      properties:
        a: {type: [string, "null"]}
        b: {type: string, writeOnly: true}
        c: {type: string, deprecated: true}
        d: {type: [string, "null"], oneOf: [{minLength: 1}, {maxLength: 0}]}
    B: {type: [integer, "null"]}
    C: {type: [integer, "null"]}
  responses:
    R1: {description: r, content: {application/json: {schema: {type: [string, "null"]}}}}
    R2: {description: r, content: {text/plain: {schema: {type: [string, "null"]}}}}
  securitySchemes:
    s1: {type: http, scheme: bearer}
    s2: {type: http, scheme: digest}
    oa: {type: oauth2, flows: {implicit: {authorizationUrl: 'https://example.com/a', scopes: {read: r, write: w}}}}
`,
			targets: []string{"2.0", "3.0.3"},
		},
	}
	for _, tt := range tests {
		for _, target := range tt.targets {
			t.Run(tt.name+" to "+target, func(t *testing.T) {
				outcomes := make(map[string]int)
				for range 50 {
					parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
					require.NoError(t, err)
					res, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(target))
					require.NoError(t, err)
					require.Greater(t, len(res.Issues), 1)
					outcomes[documentText(t, res.Issues)+documentText(t, res.Document)]++
				}
				assert.Len(t, outcomes, 1)
			})
		}
	}
}
