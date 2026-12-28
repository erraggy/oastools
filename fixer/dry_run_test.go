package fixer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// dryRunDocuments need a fix of every type, and need what one pass writes to be
// read by a later one. Of the renamed schemas one is unused, so the prune names
// it, and one holds a CSV enum, so the expansion is reported under its name.
// The path item with no operation is recorded by the prune as it was removed,
// with its parameter fixed.
var dryRunDocuments = map[string]string{
	"OAS 2.0": `swagger: '2.0'
info: {title: t, version: '1'}
paths:
  /empty/{e}:
    parameters:
      - {name: e, in: path, type: integer, enum: ['1,2']}
  /a/{x}:
    get:
      operationId: same
      parameters:
        - {name: status, in: query, type: integer, enum: ['1,2,3']}
      responses:
        '200': {description: d, schema: {$ref: '#/definitions/Page[Pet]'}}
        '404': {description: d, schema: {$ref: '#/definitions/Gone'}}
  /b/{y}:
    put:
      operationId: same
      parameters:
        - {name: y, in: path, type: string}
      responses:
        '200': {description: d}
definitions:
  Page[Pet]: {type: object, properties: {size: {type: integer, enum: ['4,5']}}}
  Unused[Pet]: {type: object}
  Unused: {type: object}
`,
	"OAS 3.0": `openapi: 3.0.3
info: {title: t, version: '1'}
paths:
  /empty/{e}:
    parameters:
      - {name: e, in: path, schema: {type: integer, enum: ['1,2']}}
  /a/{x}:
    get:
      operationId: same
      parameters:
        - {name: status, in: query, schema: {type: integer, enum: ['1,2,3']}}
      responses:
        '200': {description: d, content: {application/json: {schema: {$ref: '#/components/schemas/Page[Pet]'}}}}
        '404': {description: d, content: {application/json: {schema: {$ref: '#/components/schemas/Gone'}}}}
  /b/{y}:
    put:
      operationId: same
      parameters:
        - {name: y, in: path, schema: {type: string}}
      responses:
        '200': {description: d}
components:
  schemas:
    Page[Pet]: {type: object, properties: {size: {type: integer, enum: ['4,5']}}}
    Unused[Pet]: {type: object}
    Unused: {type: object}
`,
	"OAS 3.2": `openapi: 3.2.0
info: {title: t, version: '1'}
paths:
  /empty/{e}:
    parameters:
      - {name: e, in: path, schema: {type: integer, enum: ['1,2']}}
  /a/{x}:
    additionalOperations:
      PURGE:
        operationId: same
        parameters:
          - {name: status, in: query, schema: {type: integer, enum: ['1,2,3']}}
        responses:
          '200': {description: d, content: {application/json: {schema: {$ref: '#/components/schemas/Page[Pet]'}}}}
          '404': {description: d, content: {application/json: {schema: {$ref: '#/components/schemas/Gone'}}}}
  /b/{y}:
    query:
      operationId: same
      parameters:
        - {name: y, in: path, schema: {type: string}}
      responses:
        '200': {description: d}
webhooks:
  hook:
    post:
      operationId: same
      responses:
        '200': {description: d, content: {application/json: {schema: {$ref: '#/components/schemas/Page[Pet]'}}}}
components:
  schemas:
    Page[Pet]: {type: object, properties: {size: {type: integer, enum: ['4,5']}}}
    Unused[Pet]: {type: object}
    Unused: {type: object}
`,
}

var everyFix = []FixType{
	FixTypeStubMissingRef,
	FixTypeMissingPathParameter,
	FixTypePathParameterNotRequired,
	FixTypeDuplicateOperationId,
	FixTypeRenamedGenericSchema,
	FixTypeEnumCSVExpanded,
	FixTypePrunedUnusedSchema,
	FixTypePrunedEmptyPath,
}

// written is the document as JSON, which is how two documents are compared here.
func written(t testing.TB, doc any) string {
	t.Helper()
	text, err := json.Marshal(doc)
	require.NoError(t, err)
	return string(text)
}

func TestADryRunLeavesTheDocumentAsItWas(t *testing.T) {
	sets := map[string][]FixType{"every fix": nil}
	for _, fix := range everyFix {
		sets[string(fix)] = []FixType{fix}
	}
	for version, doc := range dryRunDocuments {
		for name, enabled := range sets {
			for _, mutable := range []bool{false, true} {
				t.Run(version+", "+name+map[bool]string{false: "", true: ", mutable input"}[mutable], func(t *testing.T) {
					parsed := parseText(t, doc)
					before := written(t, parsed.Document)

					result, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(enabled...),
						WithInferTypes(true), WithMutableInput(mutable), WithDryRun(true))
					require.NoError(t, err)

					assert.Positive(t, result.FixCount, "the document needs the fix")
					assert.Equal(t, before, written(t, parsed.Document), "the caller's document")
					assert.Same(t, parsed.Document, result.Document, "the result holds the document as given, not a copy")
				})
			}
		}
	}
}

func TestADryRunOfEveryFixListsWhatTheRealRunDoes(t *testing.T) {
	for version, doc := range dryRunDocuments {
		for _, mutable := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, mutable input %t", version, mutable), func(t *testing.T) {
				dry := fixWith(t, doc, WithEnabledFixes(everyFix...), WithInferTypes(true), WithMutableInput(mutable), WithDryRun(true))

				// The real run writes to the caller's document only when it was
				// handed over.
				parsed := parseText(t, doc)
				before := written(t, parsed.Document)
				wet, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(everyFix...), WithInferTypes(true), WithMutableInput(mutable))
				require.NoError(t, err)
				assert.NotEqual(t, before, written(t, wet.Document))
				if mutable {
					assert.Same(t, parsed.Document, wet.Document)
				} else {
					assert.Equal(t, before, written(t, parsed.Document))
				}

				made := map[FixType]bool{}
				for _, fix := range wet.Fixes {
					made[fix.Type] = true
				}
				for _, fix := range everyFix {
					assert.True(t, made[fix], "the document needs %s", fix)
				}
				assert.Equal(t, wet.Fixes, dry.Fixes)
				assert.Equal(t, wet.FixCount, dry.FixCount)
			})
		}
	}
}

func TestADryRunOfAFileReturnsTheDocumentAsRead(t *testing.T) {
	for version, doc := range dryRunDocuments {
		t.Run(version, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "api.yaml")
			require.NoError(t, os.WriteFile(path, []byte(doc), 0o600))

			f := New()
			f.EnabledFixes = everyFix
			f.DryRun = true
			result, err := f.Fix(path)
			require.NoError(t, err)

			assert.Positive(t, result.FixCount)
			assert.Equal(t, written(t, parseText(t, doc).Document), written(t, result.Document))
			assert.False(t, f.MutableInput, "the fixer is left as it was set")
		})
	}
}

// A document built in Go carries no version of its own, and a run adopts the
// parse result's so that every pass reads one. A dry run must not write that
// into the caller's document either.
func TestADryRunLeavesADocumentBuiltInGoWithoutItsVersion(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.2.0",
		Info:    &parser.Info{Title: "t", Version: "1"},
		Paths: parser.Paths{"/a/{x}": {AdditionalOperations: map[string]*parser.Operation{
			"PURGE": {Responses: &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "d"}}}},
		}}},
	}
	f := New()
	f.DryRun = true
	f.MutableInput = true
	result, err := f.FixParsed(parser.ParseResult{Document: doc, OASVersion: parser.OASVersion320, Version: "3.2.0"})
	require.NoError(t, err)

	require.Len(t, result.Fixes, 1, "the custom method is read at the parse result's version")
	assert.Equal(t, "paths./a/{x}.additionalOperations.PURGE.parameters", result.Fixes[0].Path)
	assert.Equal(t, parser.Unknown, doc.OASVersion)
	assert.Empty(t, doc.Paths["/a/{x}"].AdditionalOperations["PURGE"].Parameters)
	assert.Same(t, doc, result.Document)
}
