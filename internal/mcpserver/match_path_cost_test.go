package mcpserver

import (
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/walker"
)

// A path template is split once, however many items are under it, and also when
// the items of a callback come between them.
func TestFilteringByPathSplitsATemplateOnce(t *testing.T) {
	const segments, items = 50_000, 500
	templates := []string{"/" + strings.Repeat("a/", segments), "{$url}"}
	input := walkParametersInput{Path: "/x/*"}
	params := make([]*walker.ParameterInfo, items)
	operations := make([]*walker.OperationInfo, items)
	responses := make([]*walker.ResponseInfo, items)
	headers := make([]*headerInfo, items)
	for i := range items {
		template := templates[i%2]
		params[i] = &walker.ParameterInfo{Parameter: &parser.Parameter{}, PathTemplate: template}
		operations[i] = &walker.OperationInfo{Operation: &parser.Operation{}, PathTemplate: template}
		responses[i] = &walker.ResponseInfo{Response: &parser.Response{}, PathTemplate: template}
		headers[i] = &headerInfo{Header: &parser.Header{}, Path: template}
	}
	for name, filter := range map[string]func() (int, error){
		"parameters": func() (int, error) { m, err := filterWalkParameters(params, input); return len(m), err },
		"operations": func() (int, error) {
			m, err := filterWalkOperations(operations, walkOperationsInput{Path: input.Path})
			return len(m), err
		},
		"responses": func() (int, error) {
			m, err := filterWalkResponses(responses, walkResponsesInput{Path: input.Path})
			return len(m), err
		},
		"headers": func() (int, error) {
			m, err := filterWalkHeaders(headers, walkHeadersInput{Path: input.Path})
			return len(m), err
		},
	} {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			matched, err := filter()
			runtime.ReadMemStats(&after)
			require.NoError(t, err)
			assert.Zero(t, matched)
			// The segments of the long template take 0.8 MB each time.
			assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(2_000_000))
		})
	}
}
