package fixer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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

// holdsItself builds OAS 3.0 documents that no file can give: each reaches
// itself, by the kind of value its name says. Each needs the path parameter
// fix. The second result is the fixes run on it: the CSV enum pass follows a
// schema without remembering it, and the passes that collect references do so
// for a path item, so those are left to the documents they return for.
var holdsItself = map[string]func() (*parser.OAS3Document, []FixType){
	"a schema that is its own items": func() (*parser.OAS3Document, []FixType) {
		doc, node := selfHoldingBase()
		node.Type = "array"
		node.Items = node
		return doc, fixesBut(FixTypeEnumCSVExpanded)
	},
	"a schema among its own properties": func() (*parser.OAS3Document, []FixType) {
		doc, node := selfHoldingBase()
		node.Properties = map[string]*parser.Schema{"self": node}
		return doc, fixesBut(FixTypeEnumCSVExpanded)
	},
	"an inline schema in its own allOf": func() (*parser.OAS3Document, []FixType) {
		doc, _ := selfHoldingBase()
		inline := &parser.Schema{}
		inline.AllOf = []*parser.Schema{inline}
		doc.Paths["/pets/{id}"].Get.Responses.Codes["200"].Content["application/json"].Schema = inline
		return doc, fixesBut(FixTypeEnumCSVExpanded)
	},
	"an extension that holds itself": func() (*parser.OAS3Document, []FixType) {
		doc, node := selfHoldingBase()
		loop := map[string]any{}
		loop["loop"] = loop
		node.Extra = map[string]any{"x-loop": loop}
		return doc, everyFix
	},
	"a default that holds itself": func() (*parser.OAS3Document, []FixType) {
		doc, node := selfHoldingBase()
		list := []any{nil}
		list[0] = list
		node.Default = list
		return doc, everyFix
	},
	"a path item reached again through a callback": func() (*parser.OAS3Document, []FixType) {
		doc, _ := selfHoldingBase()
		item := doc.Paths["/pets/{id}"]
		item.Get.Callbacks = map[string]*parser.Callback{"again": {"{$request.body#/url}": item}}
		return doc, fixesBut(FixTypeEnumCSVExpanded, FixTypeStubMissingRef, FixTypePrunedUnusedSchema)
	},
}

func fixesBut(left ...FixType) []FixType {
	var fixes []FixType
	for _, fix := range everyFix {
		if !slices.Contains(left, fix) {
			fixes = append(fixes, fix)
		}
	}
	return fixes
}

// selfHoldingBase returns a document whose one operation lacks its path
// parameter, and the component schema its response names.
func selfHoldingBase() (*parser.OAS3Document, *parser.Schema) {
	node := &parser.Schema{Type: "object"}
	return &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "holds itself", Version: "1"},
		Paths: parser.Paths{"/pets/{id}": &parser.PathItem{Get: &parser.Operation{
			OperationID: "getPet",
			Responses: &parser.Responses{Codes: map[string]*parser.Response{"200": {
				Description: "ok",
				Content:     map[string]*parser.MediaType{"application/json": {Schema: &parser.Schema{Ref: "#/components/schemas/Node"}}},
			}}},
		}}},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{"Node": node}},
	}, node
}

// A fix that copies the document used to end the process with a stack
// overflow for a document that holds itself, and a dry run copies whatever
// MutableInput says (#546), so each case here runs in every mode.
func TestAFixOfADocumentThatHoldsItselfReturns(t *testing.T) {
	for name, build := range holdsItself {
		t.Run(name, func(t *testing.T) {
			var first []Fix
			for _, mode := range []struct{ dry, mutable bool }{{true, true}, {true, false}, {false, false}, {false, true}} {
				doc, fixes := build()
				parsed := parser.ParseResult{Document: doc, Version: doc.OpenAPI, OASVersion: doc.OASVersion, SourceFormat: parser.SourceFormatYAML}
				get := doc.Paths["/pets/{id}"].Get

				result, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(fixes...),
					WithInferTypes(true), WithDryRun(mode.dry), WithMutableInput(mode.mutable))
				require.NoError(t, err, "dry run %t, mutable input %t", mode.dry, mode.mutable)

				require.Positive(t, result.FixCount, "the document needs a fix")
				if first == nil {
					first = result.Fixes
				}
				assert.Equal(t, first, result.Fixes, "dry run %t, mutable input %t", mode.dry, mode.mutable)

				written := mode.mutable && !mode.dry
				if written {
					assert.Len(t, get.Parameters, 1, "the document handed over holds the fix")
				} else {
					assert.Empty(t, get.Parameters, "the caller's document")
				}
				if mode.dry || mode.mutable {
					assert.Same(t, doc, result.Document)
					continue
				}
				fixed, ok := result.Document.(*parser.OAS3Document)
				require.True(t, ok)
				assert.NotSame(t, doc, fixed)
				assert.Len(t, fixed.Paths["/pets/{id}"].Get.Parameters, 1)
				assert.NotSame(t, get, fixed.Paths["/pets/{id}"].Get)
			}
		})
	}
}

// The copy a fix works on is shaped as the document is, so the run on a copy
// lists what the run on the document itself lists, and the document returned
// shares a schema where the caller's does.
func TestAFixKeepsWhatTheDocumentShares(t *testing.T) {
	build := func() (*parser.OAS3Document, *parser.Schema) {
		doc, node := selfHoldingBase()
		shared := &parser.Schema{Type: "integer", Enum: []any{"1,2"}}
		node.Properties = map[string]*parser.Schema{"one": shared, "two": shared}
		return doc, shared
	}
	run := func(mutable bool) (*parser.OAS3Document, *parser.Schema, *FixResult) {
		doc, shared := build()
		parsed := parser.ParseResult{Document: doc, Version: doc.OpenAPI, OASVersion: doc.OASVersion, SourceFormat: parser.SourceFormatYAML}
		result, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(everyFix...), WithInferTypes(true), WithMutableInput(mutable))
		require.NoError(t, err)
		return doc, shared, result
	}

	_, _, onTheDocument := run(true)
	doc, shared, onACopy := run(false)
	assert.Equal(t, onTheDocument.Fixes, onACopy.Fixes)
	assert.Equal(t, onTheDocument.Document, onACopy.Document)

	fixed, ok := onACopy.Document.(*parser.OAS3Document)
	require.True(t, ok)
	properties := fixed.Components.Schemas["Node"].Properties
	assert.NotSame(t, shared, properties["one"])
	assert.Same(t, properties["one"], properties["two"])
	assert.Equal(t, []any{int64(1), int64(2)}, properties["one"].Enum)
	assert.Equal(t, []any{"1,2"}, shared.Enum, "the caller's document")
	assert.Same(t, shared, doc.Components.Schemas["Node"].Properties["two"])
}

// The OAS 2.0 entry point copies as the OAS 3 one does.
func TestAFixOfAnOAS2DocumentThatHoldsItselfReturns(t *testing.T) {
	build := func() *parser.OAS2Document {
		node := &parser.Schema{Type: "object"}
		node.Properties = map[string]*parser.Schema{"self": node, "again": node}
		return &parser.OAS2Document{
			Swagger:    "2.0",
			OASVersion: parser.OASVersion20,
			Info:       &parser.Info{Title: "holds itself", Version: "1"},
			Paths: parser.Paths{"/pets/{id}": &parser.PathItem{Get: &parser.Operation{
				Responses: &parser.Responses{Codes: map[string]*parser.Response{"200": {
					Description: "ok",
					Schema:      &parser.Schema{Ref: "#/definitions/Node"},
				}}},
			}}},
			Definitions: map[string]*parser.Schema{"Node": node},
		}
	}
	for _, mode := range []struct{ dry, mutable bool }{{true, true}, {true, false}, {false, false}} {
		doc := build()
		parsed := parser.ParseResult{Document: doc, Version: doc.Swagger, OASVersion: doc.OASVersion, SourceFormat: parser.SourceFormatYAML}

		result, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(fixesBut(FixTypeEnumCSVExpanded)...),
			WithInferTypes(true), WithDryRun(mode.dry), WithMutableInput(mode.mutable))
		require.NoError(t, err, "dry run %t, mutable input %t", mode.dry, mode.mutable)

		assert.Positive(t, result.FixCount)
		assert.Empty(t, doc.Paths["/pets/{id}"].Get.Parameters, "the caller's document")
		if mode.dry {
			assert.Same(t, doc, result.Document)
			continue
		}
		fixed, ok := result.Document.(*parser.OAS2Document)
		require.True(t, ok)
		node := fixed.Definitions["Node"]
		assert.NotSame(t, doc.Definitions["Node"], node)
		assert.Same(t, node, node.Properties["self"])
		assert.Same(t, node, node.Properties["again"])
	}
}
