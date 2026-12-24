package generator

import (
	"bytes"
	"errors"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestClientMethodIssueNamesACustomMethodWhereTheDocumentHoldsIt covers the split
// file client generation, which reaches every operation GetOperations returns,
// custom OAS 3.2 methods included. A failure is reported at the location of the
// operation in the document, which for a custom method is under
// additionalOperations (#573).
func TestClientMethodIssueNamesACustomMethodWhereTheDocumentHoldsIt(t *testing.T) {
	const spec = `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /items:
    get:
      operationId: listItems
      responses: {"200": {description: ok}}
    additionalOperations:
      PURGE:
        operationId: purgeItems
        responses: {"200": {description: ok}}
`
	parsed, err := parser.New().ParseBytes([]byte(spec))
	require.NoError(t, err)
	doc, ok := parsed.Document.(*parser.OAS3Document)
	require.True(t, ok)

	mapping := buildOperationMap(documentOperations(doc.Paths, doc.OASVersion, nil))
	require.Len(t, mapping, 2)

	group := FileGroup{}
	for opID := range mapping {
		group.Operations = append(group.Operations, opID)
	}

	var locations []string
	addIssue := func(location, _ string, _ Severity) { locations = append(locations, location) }
	fail := func(_, _, _ string, _ *parser.Operation) (string, error) { return "", errors.New("boom") }

	result := &GenerateResult{}
	failed := generateGroupClientMethods(&bytes.Buffer{}, group, mapping, result, addIssue, fail)

	assert.Equal(t, 2, failed)
	assert.Zero(t, result.GeneratedOperations)
	assert.ElementsMatch(t, []string{
		"paths./items.get",
		"paths./items.additionalOperations.PURGE",
	}, locations)
}
