package fixer

import (
	"encoding/json"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/refpositiontest"
	"github.com/erraggy/oastools/parser"
)

func fixPositions(t *testing.T, doc *parser.OAS3Document, fix FixType) *parser.OAS3Document {
	t.Helper()
	result, err := FixWithOptions(
		WithParsed(parser.ParseResult{Document: doc, OASVersion: doc.OASVersion, Version: doc.OpenAPI, Data: map[string]any{}}),
		WithEnabledFixes(fix),
	)
	require.NoError(t, err)
	fixed, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)
	return fixed
}

func TestPruneKeepsSchemaReferencedFromEveryPosition(t *testing.T) {
	doc, names := refpositiontest.Document(func(position string) string { return position })

	// The control: a schema nothing references is still removed.
	doc.Components.Schemas["Unreferenced"] = &parser.Schema{Type: "string"}

	fixed := fixPositions(t, doc, FixTypePrunedUnusedSchema)

	require.NotNil(t, fixed.Components)
	assert.NotContains(t, fixed.Components.Schemas, "Unreferenced")
	var pruned []string
	for _, name := range names {
		if fixed.Components == nil || fixed.Components.Schemas[name] == nil {
			pruned = append(pruned, name)
		}
	}
	assert.Empty(t, pruned)
}

func TestRenameRewritesRefAtEveryPosition(t *testing.T) {
	// "+" is not allowed in a component name, so every schema is renamed.
	doc, _ := refpositiontest.Document(func(position string) string { return position + "+v1" })

	fixed := fixPositions(t, doc, FixTypeRenamedGenericSchema)

	data, err := json.Marshal(fixed)
	require.NoError(t, err)
	stale := regexp.MustCompile(`"\$ref":"#/components/schemas/([^"]*\+v1)"`).FindAllStringSubmatch(string(data), -1)
	left := make([]string, 0, len(stale))
	for _, match := range stale {
		left = append(left, match[1])
	}
	assert.Empty(t, left)
}

func TestPruneKeepsUnreferencedMediaTypeComponents(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI:    "3.2.0",
		OASVersion: parser.OASVersion320,
		Info:       &parser.Info{Title: "t", Version: "1"},
		Components: &parser.Components{
			Schemas:    map[string]*parser.Schema{"Unused": {Type: "string"}},
			MediaTypes: map[string]*parser.MediaType{"M": {Schema: &parser.Schema{Type: "string"}}},
		},
	}

	fixed := fixPositions(t, doc, FixTypePrunedUnusedSchema)

	require.NotNil(t, fixed.Components)
	assert.Contains(t, fixed.Components.MediaTypes, "M")
	assert.NotContains(t, fixed.Components.Schemas, "Unused")
}

// MutableInput hands the passes the document itself: the deep copy they get
// otherwise leaves out most nil map entries (those under paths and callbacks
// are kept).
func TestRefPassesSurviveNilEntries(t *testing.T) {
	fix := func(fixType FixType) *parser.OAS3Document {
		doc := refpositiontest.NilEntries()
		_, err := FixWithOptions(
			WithParsed(parser.ParseResult{Document: doc, OASVersion: doc.OASVersion, Version: doc.OpenAPI, Data: map[string]any{}}),
			WithEnabledFixes(fixType),
			WithMutableInput(true),
		)
		require.NoError(t, err)
		return doc
	}

	assert.NotPanics(t, func() { fix(FixTypePrunedUnusedSchema) })

	var renamed *parser.OAS3Document
	require.NotPanics(t, func() { renamed = fix(FixTypeRenamedGenericSchema) })
	assert.Equal(t, "#/components/schemas/Pet_v1", renamed.Components.Schemas["Holder"].Ref)
}
