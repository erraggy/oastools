package walker

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/refpositiontest"
	"github.com/erraggy/oastools/parser"
)

func TestSchemaHandlerReachesEveryPosition(t *testing.T) {
	doc, names := refpositiontest.Document(func(position string) string { return position })

	seen := make(map[string]bool)
	require.NoError(t, Walk(&parser.ParseResult{Document: doc, OASVersion: doc.OASVersion},
		WithSchemaHandler(func(_ *WalkContext, s *parser.Schema) Action {
			seen[s.Ref] = true
			return Continue
		}),
	))

	var missed []string
	for _, name := range names {
		if !seen["#/components/schemas/"+name] {
			missed = append(missed, name)
		}
	}
	assert.Empty(t, missed)
}

// A document built in Go can put a media type inside the content of its own
// encoding header. The walk has to end.
func TestWalkEndsOnAMediaTypeLoop(t *testing.T) {
	mt := &parser.MediaType{}
	mt.ItemEncoding = &parser.Encoding{Headers: map[string]*parser.Header{
		"X-Loop": {Content: map[string]*parser.MediaType{"text/plain": mt}},
		"X-Leaf": {},
	}}
	result := &parser.ParseResult{Document: &parser.OAS3Document{
		OpenAPI:    "3.2.0",
		Components: &parser.Components{MediaTypes: map[string]*parser.MediaType{"M": mt}},
	}}

	var headers []string
	require.NoError(t, Walk(result, WithHeaderHandler(func(wc *WalkContext, _ *parser.Header) Action {
		headers = append(headers, wc.Name)
		return Continue
	})))

	assert.Equal(t, []string{"X-Leaf"}, headers)
}
