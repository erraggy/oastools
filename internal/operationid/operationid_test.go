package operationid

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSeenReportsEachOperationOnce(t *testing.T) {
	var seen Seen[string]
	steps := []struct {
		pathItem, resolvedFrom, method, id string
		first                              string
		duplicate                          bool
	}{
		{pathItem: "#/a", method: "get", id: "x"},
		{pathItem: "#/a", method: "get", id: ""},
		{pathItem: "#/a", method: "put", id: ""},
		{pathItem: "#/b", resolvedFrom: "#/a", method: "get", id: "x"},
		{pathItem: "#/b", method: "get", id: "x", first: "#/a get", duplicate: true},
		{pathItem: "#/c", resolvedFrom: "#/b", method: "get", id: "x"},
		{pathItem: "#/c", resolvedFrom: "#/b", method: "put", id: "x", first: "#/a get", duplicate: true},
		{pathItem: "#/c", resolvedFrom: "#/b", method: "get", id: "y"},
		{pathItem: "#/a", method: "get", id: "y", first: "#/c get", duplicate: true},
	}
	for i, s := range steps {
		first, duplicate := seen.Add(Of(s.pathItem, s.resolvedFrom, s.method, s.id), s.pathItem+" "+s.method)
		assert.Equal(t, s.duplicate, duplicate, "step %d", i)
		assert.Equal(t, s.first, first, "step %d", i)
	}
}
