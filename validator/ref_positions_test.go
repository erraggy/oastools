package validator

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/refpositiontest"
	"github.com/erraggy/oastools/parser"
)

func TestDanglingSchemaRefReportedAtEveryPosition(t *testing.T) {
	doc, names := refpositiontest.Document(func(position string) string { return position })
	doc.Components.Schemas = nil

	result, err := ValidateWithOptions(WithParsed(parser.ParseResult{
		Document: doc, OASVersion: doc.OASVersion, Version: doc.OpenAPI, Data: map[string]any{},
	}))
	require.NoError(t, err)

	reported := make(map[string]bool)
	for _, e := range result.Errors {
		for _, name := range names {
			// The quote or end of message keeps one name from matching a longer one.
			ref := "#/components/schemas/" + name
			if strings.HasSuffix(e.Message, ref) || strings.Contains(e.Message, ref+" ") || strings.Contains(e.Message, ref+"'") || strings.Contains(e.Message, ref+`"`) {
				reported[name] = true
			}
		}
	}

	var missed []string
	for _, name := range names {
		if !reported[name] {
			missed = append(missed, name)
		}
	}
	assert.Empty(t, missed)
}

func TestValidateSurvivesNilEntries(t *testing.T) {
	doc := refpositiontest.NilEntries()

	assert.NotPanics(t, func() {
		validateDocument(t, doc)
		newRefTrackerOAS3(doc).build()
	})
}
