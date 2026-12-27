package walker

import (
	"fmt"
	"strings"
	"testing"

	"github.com/erraggy/oastools/oaserrors"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A collector keeps the text of the path of every item, so a short document
// with one long name above many items would make it keep the length of the
// name for each. It refuses once the paths pass 64 MiB, and has by then
// written little more than that.
func TestCollectSchemasRefusesPathsPastTheDefaultLimit(t *testing.T) {
	const length, nodes = 100_000, 2_000
	doc := `openapi: 3.0.3
info: {title: t, version: '1'}
paths: {}
components:
  schemas:
    ? ` + strings.Repeat("a", length) + `
    : {anyOf: [` + strings.TrimSuffix(strings.Repeat("{},", nodes), ",") + `]}
`
	require.Less(t, len(doc), 110_000)
	result := parseText(t, doc)

	var collector *SchemaCollector
	var err error
	written := allocated(func() { collector, err = CollectSchemas(result) })

	require.Error(t, err)
	assert.Nil(t, collector)
	assert.ErrorIs(t, err, oaserrors.ErrResourceLimit)
	assert.Less(t, written, uint64(DefaultMaxPathBytes+DefaultMaxPathBytes/8), "the walk stops at the limit")
}

const collectedDocument = `openapi: 3.0.3
info: {title: t, version: '1'}
security: [{key: []}]
paths:
  /pets/{id}:
    parameters:
      - {name: id, in: path, required: true, schema: {type: string}}
    get:
      parameters:
        - {name: limit, in: query, schema: {type: integer}}
      responses:
        '200': {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/Pet'}}}}
        default: {description: no}
    delete:
      responses:
        '204': {description: gone}
components:
  schemas:
    Pet: {type: object, properties: {name: {type: string}, tags: {type: array, items: {type: string}}}}
  securitySchemes:
    key: {type: apiKey, name: k, in: header}
    basic: {type: http, scheme: basic}
`

// collectors runs each collector and lists the paths of what it returned.
var collectors = map[string]func(*parser.ParseResult, ...CollectOption) ([]string, error){
	"schemas": func(result *parser.ParseResult, opts ...CollectOption) ([]string, error) {
		c, err := CollectSchemas(result, opts...)
		if c == nil {
			return nil, err
		}
		paths := make([]string, 0, len(c.All))
		for _, info := range c.All {
			paths = append(paths, info.JSONPath)
		}
		return paths, err
	},
	"operations": func(result *parser.ParseResult, opts ...CollectOption) ([]string, error) {
		c, err := CollectOperations(result, opts...)
		if c == nil {
			return nil, err
		}
		paths := make([]string, 0, len(c.All))
		for _, info := range c.All {
			paths = append(paths, info.JSONPath)
		}
		return paths, err
	},
	"parameters": func(result *parser.ParseResult, opts ...CollectOption) ([]string, error) {
		c, err := CollectParameters(result, opts...)
		if c == nil {
			return nil, err
		}
		paths := make([]string, 0, len(c.All))
		for _, info := range c.All {
			paths = append(paths, info.JSONPath)
		}
		return paths, err
	},
	"responses": func(result *parser.ParseResult, opts ...CollectOption) ([]string, error) {
		c, err := CollectResponses(result, opts...)
		if c == nil {
			return nil, err
		}
		paths := make([]string, 0, len(c.All))
		for _, info := range c.All {
			paths = append(paths, info.JSONPath)
		}
		return paths, err
	},
	"security schemes": func(result *parser.ParseResult, opts ...CollectOption) ([]string, error) {
		c, err := CollectSecuritySchemes(result, opts...)
		if c == nil {
			return nil, err
		}
		paths := make([]string, 0, len(c.All))
		for _, info := range c.All {
			paths = append(paths, info.JSONPath)
		}
		return paths, err
	},
}

func TestEveryCollectorHoldsItsPathsToTheLimit(t *testing.T) {
	result := parseText(t, collectedDocument)

	// What a walk that writes every path gives each kind of handler.
	written := map[string][]string{}
	note := func(items string, wc *WalkContext) Action {
		written[items] = append(written[items], wc.JSONPath)
		return Continue
	}
	require.NoError(t, Walk(result,
		WithSchemaHandler(func(wc *WalkContext, _ *parser.Schema) Action { return note("schemas", wc) }),
		WithOperationHandler(func(wc *WalkContext, _ *parser.Operation) Action { return note("operations", wc) }),
		WithParameterHandler(func(wc *WalkContext, _ *parser.Parameter) Action { return note("parameters", wc) }),
		WithResponseHandler(func(wc *WalkContext, _ *parser.Response) Action { return note("responses", wc) }),
		WithSecuritySchemeHandler(func(wc *WalkContext, _ *parser.SecurityScheme) Action { return note("security schemes", wc) }),
	))

	for items, collect := range collectors {
		t.Run(items, func(t *testing.T) {
			all, err := collect(result)
			require.NoError(t, err)
			require.Greater(t, len(all), 1)
			assert.Equal(t, written[items], all, "the paths are the ones a walk writes")
			total := 0
			for _, path := range all {
				require.NotEmpty(t, path)
				total += len(path)
			}

			// Paths that come to the limit are kept, and one byte less refuses.
			kept, err := collect(result, WithMaxPathBytes(total))
			require.NoError(t, err)
			assert.Equal(t, all, kept)

			kept, err = collect(result, WithMaxPathBytes(total-1))
			assert.Nil(t, kept, "a refusal returns no items")
			var limit *oaserrors.ResourceLimitError
			require.ErrorAs(t, err, &limit)
			assert.Equal(t, "collected_path_bytes", limit.ResourceType)
			assert.Equal(t, int64(total-1), limit.Limit)
			assert.Equal(t, int64(total), limit.Actual, "the last item is the one that passes the limit")
			assert.ErrorIs(t, err, oaserrors.ErrResourceLimit)
			assert.Contains(t, err.Error(), "walker: collecting "+items+": ")
			assert.Contains(t, err.Error(), fmt.Sprintf("the paths of the first %d %s hold", len(all), items))
			assert.Contains(t, err.Error(), "WithMaxPathBytes")
			assert.Contains(t, err.Error(), "WithLazyPaths")

			// The walk stops at the first item that passes the limit.
			_, err = collect(result, WithMaxPathBytes(len(all[0])))
			require.ErrorAs(t, err, &limit)
			assert.Equal(t, int64(len(all[0])+len(all[1])), limit.Actual)
			assert.Contains(t, err.Error(), fmt.Sprintf("the paths of the first 2 %s hold", items))

			// A negative number is no limit, zero is the default, and a nil
			// option is passed over.
			for _, opts := range [][]CollectOption{{WithMaxPathBytes(-1)}, {WithMaxPathBytes(0)}, {nil}, {WithMaxPathBytes(1), WithMaxPathBytes(-1)}} {
				kept, err = collect(result, opts...)
				require.NoError(t, err)
				assert.Equal(t, all, kept)
			}

			// The same refusal every time.
			seen := map[string]bool{}
			for range 50 {
				_, err = collect(result, WithMaxPathBytes(total/2))
				require.Error(t, err)
				seen[err.Error()] = true
			}
			assert.Len(t, seen, 1)
		})
	}
}

// Zero is the default and not "no limit": the paths below pass 64 MiB and are
// kept only when the limit is lifted.
func TestNoLimitKeepsPathsPastTheDefault(t *testing.T) {
	const length, nodes = 100_000, 700
	doc := `openapi: 3.0.3
info: {title: t, version: '1'}
paths: {}
components:
  schemas:
    ? ` + strings.Repeat("a", length) + `
    : {anyOf: [` + strings.TrimSuffix(strings.Repeat("{},", nodes), ",") + `]}
`
	result := parseText(t, doc)

	_, err := CollectSchemas(result, WithMaxPathBytes(0))
	var limit *oaserrors.ResourceLimitError
	require.ErrorAs(t, err, &limit)
	assert.Equal(t, int64(DefaultMaxPathBytes), limit.Limit)
	assert.Equal(t, int64(64<<20), limit.Limit)

	collector, err := CollectSchemas(result, WithMaxPathBytes(-1))
	require.NoError(t, err)
	assert.Len(t, collector.All, nodes+1)
	assert.Len(t, collector.ByPath, nodes+1)
}

// A walk that fails for another reason reports that reason.
func TestCollectorReportsTheWalksOwnError(t *testing.T) {
	_, err := CollectSchemas(&parser.ParseResult{}, WithMaxPathBytes(1))
	require.Error(t, err)
	assert.NotErrorIs(t, err, oaserrors.ErrResourceLimit)
}

// A path longer than the limit is measured and never written: the name below
// is on the way to the one schema 200 times, with nothing collected between.
func TestAPathPastTheLimitIsNotWritten(t *testing.T) {
	const length, depth = 100_000, 200
	long := strings.Repeat("a", length)
	header := &parser.Header{Schema: &parser.Schema{}}
	for range depth {
		header = &parser.Header{Content: map[string]*parser.MediaType{long: {
			Encoding: map[string]*parser.Encoding{"e": {Headers: map[string]*parser.Header{"h": header}}},
		}}}
	}
	result := &parser.ParseResult{Document: &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		Components: &parser.Components{Headers: map[string]*parser.Header{"H": header}},
	}}

	var err error
	written := allocated(func() { _, err = CollectSchemas(result, WithMaxPathBytes(1<<20)) })

	var limit *oaserrors.ResourceLimitError
	require.ErrorAs(t, err, &limit)
	assert.Greater(t, limit.Actual, int64(length*depth))
	assert.Contains(t, err.Error(), "the paths of the first 1 schemas hold")
	assert.Less(t, written, uint64(1<<20), "the text of the path, 20 MB, is not written to be measured")

	// With no limit it is the path the walk writes.
	collector, err := CollectSchemas(result, WithMaxPathBytes(-1))
	require.NoError(t, err)
	require.Len(t, collector.All, 1)
	var want string
	require.NoError(t, Walk(result, WithSchemaHandler(func(wc *WalkContext, _ *parser.Schema) Action {
		want = wc.JSONPath
		return Continue
	})))
	assert.True(t, want == collector.All[0].JSONPath)
	assert.Equal(t, limit.Actual, int64(len(want)))
}
