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
