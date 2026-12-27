package validator

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// These documents are built in Go, where two places can hold one object. A parsed
// document has an object of its own at each.

// issueLines returns the path and message of each issue.
func issueLines(issues []ValidationError) []string {
	lines := make([]string, 0, len(issues))
	for _, issue := range issues {
		lines = append(lines, issue.Path+": "+issue.Message)
	}
	return lines
}

// oas2WithDefinition returns an OAS 2.0 parse result with one definition, D.
func oas2WithDefinition(schema *parser.Schema) parser.ParseResult {
	return parser.ParseResult{
		Version: "2.0", OASVersion: parser.OASVersion20,
		Document: &parser.OAS2Document{
			Swagger: "2.0", OASVersion: parser.OASVersion20,
			Info: &parser.Info{Title: "t", Version: "1"}, Paths: parser.Paths{},
			Definitions: map[string]*parser.Schema{"D": schema},
		},
	}
}

// oas31WithSchema returns an OAS 3.1.0 parse result with the schemas D and Z.
func oas31WithSchema(schema *parser.Schema) parser.ParseResult {
	parsed := oas30WithSchema(schema)
	parsed.Version, parsed.OASVersion = "3.1.0", parser.OASVersion310
	doc := parsed.Document.(*parser.OAS3Document)
	doc.OpenAPI, doc.OASVersion = parsed.Version, parsed.OASVersion
	return parsed
}

// oas30WithSchema returns an OAS 3.0.3 parse result with the schemas D and Z.
func oas30WithSchema(schema *parser.Schema) parser.ParseResult {
	return parser.ParseResult{
		Version: "3.0.3", OASVersion: parser.OASVersion303,
		Document: &parser.OAS3Document{
			OpenAPI: "3.0.3", OASVersion: parser.OASVersion303,
			Info: &parser.Info{Title: "t", Version: "1"}, Paths: parser.Paths{},
			Components: &parser.Components{Schemas: map[string]*parser.Schema{"D": schema, "Z": {Type: "object"}}},
		},
	}
}

// A schema that stands both where it is ignored and where it counts is held to the
// rule for type, whichever of the two the walk reaches first.
func TestSharedSchemaIsCheckedWhereItCounts(t *testing.T) {
	refZ := "#/components/schemas/Z"
	bad := func() *parser.Schema { return &parser.Schema{Type: "strang"} }

	for _, tt := range []struct {
		name   string
		build  func() parser.ParseResult
		errors []string
	}{
		{
			name: "ignored first, in properties",
			build: func() parser.ParseResult {
				shared := bad()
				return oas2WithDefinition(&parser.Schema{Properties: map[string]*parser.Schema{"a": {Not: shared}, "b": shared}})
			},
			errors: []string{"definitions.D.properties.b.type: " + notJSONType},
		},
		{
			name: "ignored last, in properties",
			build: func() parser.ParseResult {
				shared := bad()
				return oas2WithDefinition(&parser.Schema{Properties: map[string]*parser.Schema{"a": shared, "b": {Not: shared}}})
			},
			errors: []string{"definitions.D.properties.a.type: " + notJSONType},
		},
		{
			name: "beside a $ref, then on its own",
			build: func() parser.ParseResult {
				shared := bad()
				return oas30WithSchema(&parser.Schema{AllOf: []*parser.Schema{{Ref: refZ, Items: shared}, shared}})
			},
			errors: []string{"components.schemas.D.allOf[1].type: " + notOAS30},
		},
		{
			name: "the fault below the shared schema",
			build: func() parser.ParseResult {
				shared := &parser.Schema{Properties: map[string]*parser.Schema{"p": {Items: bad()}}}
				return oas30WithSchema(&parser.Schema{AllOf: []*parser.Schema{{Ref: refZ, Items: shared}, shared}})
			},
			errors: []string{"components.schemas.D.allOf[1].properties.p.items.type: " + notOAS30},
		},
		{
			name: "two places that count",
			build: func() parser.ParseResult {
				shared := bad()
				return oas2WithDefinition(&parser.Schema{Properties: map[string]*parser.Schema{"c": shared, "b": shared, "d": shared}})
			},
			errors: []string{"definitions.D.properties.b.type: " + notJSONType},
		},
		{
			name: "two names under $defs",
			build: func() parser.ParseResult {
				return oas31WithSchema(&parser.Schema{Defs: sharedUnderNames(bad())})
			},
			errors: []string{"components.schemas.D.$defs.a.type: " + notJSONType},
		},
		{
			name: "two names under patternProperties",
			build: func() parser.ParseResult {
				return oas31WithSchema(&parser.Schema{PatternProperties: sharedUnderNames(bad())})
			},
			errors: []string{"components.schemas.D.patternProperties.a.type: " + notJSONType},
		},
		{
			name: "two names under dependentSchemas",
			build: func() parser.ParseResult {
				return oas31WithSchema(&parser.Schema{DependentSchemas: sharedUnderNames(bad())})
			},
			errors: []string{"components.schemas.D.dependentSchemas.a.type: " + notJSONType},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for range 50 {
				result, err := New().ValidateParsed(tt.build())
				require.NoError(t, err)
				require.Equal(t, tt.errors, issueLines(result.Errors))
				require.Empty(t, result.Warnings)
			}
		})
	}
}

// A schema that stands both where it is ignored and where it counts gets one issue
// from each rule it breaks, however often the walk visits it.
func TestSharedSchemaIsReportedOnce(t *testing.T) {
	for _, tt := range []struct {
		name, message string
		build         func() *parser.Schema
	}{
		{"enum", "Enum value must be an integer (found string)", func() *parser.Schema {
			return &parser.Schema{Type: "integer", Enum: []any{"x"}}
		}},
		{"boolean schema", "Boolean schemas (true) require OpenAPI 3.1 or later; in this version a schema must be an object", func() *parser.Schema {
			return parser.NewBoolSchema(true)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			outcomes := map[string]bool{}
			for range 50 {
				shared := tt.build()
				result, err := New().ValidateParsed(oas2WithDefinition(&parser.Schema{Properties: map[string]*parser.Schema{"a": {Not: shared}, "b": shared}}))
				require.NoError(t, err)
				issues := append(slices.Clone(result.Errors), result.Warnings...)
				require.Len(t, issues, 1)
				require.Equal(t, tt.message, issues[0].Message)
				outcomes[issues[0].Path] = true
			}
			assert.Len(t, outcomes, 1, "every run reports it at the same place")
		})
	}
}

// sharedUnderNames returns a map holding schema under several names, "a" the first.
func sharedUnderNames(schema *parser.Schema) map[string]*parser.Schema {
	return map[string]*parser.Schema{"c": schema, "a": schema, "d": schema, "b": schema, "e": schema}
}

const sharedSchemaCycleEnv = "OASTOOLS_TEST_SHARED_SCHEMA_CYCLE"

// A cycle through a place that is ignored and one that counts ends, and the fault
// in it is found. It runs in its own process, since passing the stack limit ends
// the process.
func TestSharedSchemaCycleEnds(t *testing.T) {
	if os.Getenv(sharedSchemaCycleEnv) == "" {
		self, err := os.Executable()
		require.NoError(t, err)
		cmd := exec.Command(self, "-test.run=^TestSharedSchemaCycleEnds$", "-test.v")
		cmd.Env = append(os.Environ(), sharedSchemaCycleEnv+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%.2000s", out)
		assert.Contains(t, string(out), "--- PASS: TestSharedSchemaCycleEnds")
		return
	}
	debug.SetMaxStack(1 << 20)
	go func() {
		for range time.Tick(10 * time.Millisecond) {
			var mem runtime.MemStats
			if runtime.ReadMemStats(&mem); mem.HeapAlloc > 256<<20 {
				fmt.Println("the walk does not end: the heap passed 256 MB")
				os.Exit(1)
			}
		}
	}()

	for range 50 {
		loop := &parser.Schema{Type: "strang"}
		loop.Not = loop
		loop.AllOf = []*parser.Schema{{Not: loop, Items: loop}, loop}
		loop.Properties = map[string]*parser.Schema{"a": {AnyOf: []*parser.Schema{loop, loop}}, "b": loop}
		head := &parser.Schema{Properties: map[string]*parser.Schema{"a": {Not: loop}, "b": loop}}

		v, result := New(), &ValidationResult{}
		v.oasVersion = parser.OASVersion20
		runsWithin(t, 15*time.Second, "schema cycle", func() { v.validateSchema(head, "D", result) })
		require.Equal(t, []string{"D.properties.b.type: " + notJSONType}, issueLines(result.Errors))
	}
}

// Each walk that reaches a path item in several places reports it in the same one
// on every run.
func TestSharedPathItemIsReportedAtOneSite(t *testing.T) {
	// Every walk over path items has something to say about this operation.
	operation := func(callbacks map[string]*parser.Callback) *parser.Operation {
		return &parser.Operation{
			Summary:   "s",
			Callbacks: callbacks,
			Parameters: []*parser.Parameter{{
				Name: "p", In: "query", Schema: &parser.Schema{Type: "strang"},
				Example: 1, Examples: map[string]*parser.Example{"e": {SerializedValue: "v"}},
			}},
		}
	}
	callbacks := func() map[string]*parser.Callback {
		item := &parser.PathItem{Get: operation(nil)}
		return map[string]*parser.Callback{
			"c": {"https://a": item, "https://b": item},
			"b": {"https://b": item, "https://a": item},
			"d": {"https://a": item},
		}
	}

	// Before OAS 3.2 the rule for type does not read what is under
	// additionalOperations, and from 3.2 the gate for its fields does not run.
	additionalOperations := func(doc *parser.OAS3Document) {
		shared := callbacks()
		item := &parser.PathItem{AdditionalOperations: map[string]*parser.Operation{
			"C": operation(shared), "A": operation(shared), "B": operation(shared),
		}}
		doc.Paths = parser.Paths{"/a": {Get: operation(map[string]*parser.Callback{"x": {"https://x": item}})}}
	}

	for _, tt := range []struct {
		name, version string
		build         func(*parser.OAS3Document)
	}{
		{"callbacks of one operation", "3.1.0", func(doc *parser.OAS3Document) {
			doc.Paths = parser.Paths{"/a": {Get: operation(callbacks())}}
		}},
		{"components.callbacks", "3.1.0", func(doc *parser.OAS3Document) {
			doc.Components.Callbacks = callbacks()
		}},
		{"callbacks of two operations", "3.1.0", func(doc *parser.OAS3Document) {
			shared := callbacks()
			doc.Paths = parser.Paths{"/a": {Get: operation(shared), Put: operation(shared), Post: operation(shared)}}
		}},
		{"additional operations of a callback", "3.1.0", additionalOperations},
		{"additional operations of a callback", "3.2.0", additionalOperations},
		{"paths", "3.1.0", func(doc *parser.OAS3Document) {
			item := &parser.PathItem{Get: operation(nil)}
			doc.Paths = parser.Paths{"/c": item, "/a": item, "/b": item}
		}},
		{"webhooks", "3.1.0", func(doc *parser.OAS3Document) {
			item := &parser.PathItem{Get: operation(nil)}
			doc.Webhooks = parser.Paths{"c": item, "a": item, "b": item}
		}},
	} {
		t.Run(tt.version+"/"+tt.name, func(t *testing.T) {
			outcomes := map[string]bool{}
			for range 50 {
				parsed := oas30WithSchema(&parser.Schema{})
				doc := parsed.Document.(*parser.OAS3Document)
				version, ok := parser.ParseVersion(tt.version)
				require.True(t, ok)
				parsed.Version, parsed.OASVersion = tt.version, version
				doc.OpenAPI, doc.OASVersion = parsed.Version, parsed.OASVersion
				tt.build(doc)
				result, err := New().ValidateParsed(parsed)
				require.NoError(t, err)
				outcomes[strings.Join(issueLines(append(slices.Clone(result.Errors), result.Warnings...)), "\n")] = true
			}
			require.Len(t, outcomes, 1, "every run reports the same issues")
			for outcome := range outcomes {
				assert.Contains(t, outcome, "is not a type here")
				assert.Contains(t, outcome, "must not have both example and examples")
				if tt.version == "3.1.0" {
					assert.Contains(t, outcome, "was introduced in OpenAPI 3.2.0")
				}
			}
		})
	}
}

// An encoding that nests under two names is reported under the same one by each
// walk that goes through encodings. Nesting is an error before OAS 3.2, which one
// walk reports, and applies from there on, where the others go.
func TestSharedEncodingIsReportedAtOneSite(t *testing.T) {
	const first = "paths./a.post.requestBody.content.multipart/form-data.encoding.p.encoding.a"
	for _, tt := range []struct {
		version  string
		parsed   parser.OASVersion
		messages []string
	}{
		{"3.0.3", parser.OASVersion303, []string{"was introduced in OpenAPI 3.2.0"}},
		{"3.2.0", parser.OASVersion320, []string{"minLength (2) cannot be greater than maxLength (1)", "must not have both example and examples"}},
	} {
		t.Run(tt.version, func(t *testing.T) {
			outcomes := map[string]bool{}
			for range 50 {
				shared := &parser.Encoding{Headers: map[string]*parser.Header{"X": {
					Schema:  contradictoryLengths(),
					Example: 1, Examples: map[string]*parser.Example{},
				}}}
				shared.Encoding = map[string]*parser.Encoding{"d": {}}
				parsed := oas30WithSchema(&parser.Schema{})
				parsed.Version, parsed.OASVersion = tt.version, tt.parsed
				doc := parsed.Document.(*parser.OAS3Document)
				doc.OpenAPI, doc.OASVersion = tt.version, tt.parsed
				doc.Paths = parser.Paths{"/a": {Post: &parser.Operation{
					Summary: "s",
					RequestBody: &parser.RequestBody{Content: map[string]*parser.MediaType{"multipart/form-data": {
						Encoding: map[string]*parser.Encoding{"p": {
							ContentType: "multipart/mixed",
							Encoding:    map[string]*parser.Encoding{"c": shared, "a": shared, "b": shared},
						}},
					}}},
				}}}
				result, err := New().ValidateParsed(parsed)
				require.NoError(t, err)
				outcomes[strings.Join(issueLines(append(slices.Clone(result.Errors), result.Warnings...)), "\n")] = true
			}
			require.Len(t, outcomes, 1, "every run reports the same issues")
			for outcome := range outcomes {
				assert.NotContains(t, outcome, "encoding.p.encoding.b")
				assert.NotContains(t, outcome, "encoding.p.encoding.c")
				assert.Contains(t, outcome, first)
				for _, message := range tt.messages {
					assert.Contains(t, outcome, message)
				}
			}
		})
	}
}
