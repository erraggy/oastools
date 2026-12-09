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
// encoding header, directly or through another. The walk has to end, having
// seen everything once on the way round.
func TestWalkEndsOnAMediaTypeLoop(t *testing.T) {
	a := &parser.MediaType{}
	b := &parser.MediaType{Schema: &parser.Schema{Title: "B"}}
	a.ItemEncoding = &parser.Encoding{Headers: map[string]*parser.Header{
		"X-A": {Content: map[string]*parser.MediaType{"text/plain": b}},
	}}
	b.ItemEncoding = &parser.Encoding{Headers: map[string]*parser.Header{
		"X-B": {Content: map[string]*parser.MediaType{"text/plain": a}},
	}}
	result := &parser.ParseResult{Document: &parser.OAS3Document{
		OpenAPI:    "3.2.0",
		Components: &parser.Components{MediaTypes: map[string]*parser.MediaType{"M": a}},
	}}

	var headers, schemas []string
	require.NoError(t, Walk(result,
		WithHeaderHandler(func(wc *WalkContext, _ *parser.Header) Action {
			headers = append(headers, wc.Name)
			return Continue
		}),
		WithSchemaHandler(func(_ *WalkContext, s *parser.Schema) Action {
			schemas = append(schemas, s.Title)
			return Continue
		}),
	))

	assert.Equal(t, []string{"X-A", "X-B"}, headers)
	assert.Equal(t, []string{"B"}, schemas)
}

func TestWalkSurvivesNilEntries(t *testing.T) {
	doc := refpositiontest.NilEntries()
	opts := stoppingHandlers(func(string) Action { return Continue }, func() {})

	assert.NoError(t, Walk(&parser.ParseResult{Document: doc, OASVersion: doc.OASVersion}, opts...))
}
