package commands

import (
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/walker"
)

// A path template is split once and a method lowercased once, however many
// items are under it, and also when the items of a callback come between them.
func TestFilteringReadsATemplateAndAMethodOnce(t *testing.T) {
	const segments, items = 50_000, 500
	templates := []string{"/" + strings.Repeat("a/", segments), "{$url}"}
	methods := []string{strings.Repeat("M", 2*segments), "get"}
	responses := make([]*walker.ResponseInfo, items)
	operations := make([]*walker.OperationInfo, items)
	for i := range items {
		responses[i] = &walker.ResponseInfo{Response: &parser.Response{}, PathTemplate: templates[i%2], Method: methods[i%2]}
		operations[i] = &walker.OperationInfo{Operation: &parser.Operation{}, PathTemplate: templates[i%2]}
	}
	for name, filter := range map[string]func() int{
		"responses by path":   func() int { return len(filterResponsesByPath(responses, "/x/*")) },
		"responses by method": func() int { return len(filterResponsesByMethod(responses, "post")) },
		"operations by path": func() int {
			matched, err := filterOperations(operations, "", "/x/*", "", false, "", "")
			assert.NoError(t, err)
			return len(matched)
		},
	} {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			matched := filter()
			runtime.ReadMemStats(&after)
			assert.Zero(t, matched)
			// The long template takes 0.8 MB each time, and the method 0.1 MB.
			assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(2_000_000))
		})
	}
}

// A method matches in any letter case, whichever of its operations come first.
func TestFilterResponsesByMethodIgnoresCase(t *testing.T) {
	responses := []*walker.ResponseInfo{{Method: "Purge"}, {Method: "get"}, {Method: "PURGE"}, {Method: "Purge"}, {Method: ""}}
	assert.Equal(t, []*walker.ResponseInfo{responses[0], responses[2], responses[3]}, filterResponsesByMethod(responses, "pURGE"))
}
