package fixer

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// sharedOperation builds an operation that documents below hold at several
// places.
func sharedOperation(id string) *parser.Operation {
	return &parser.Operation{
		OperationID: id,
		Tags:        []string{"pets"},
		Responses:   &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "ok"}}},
	}
}

// sharedDocument wraps paths and webhooks into an OAS 3 document. With loop
// the document also holds itself, so a run on a copy copies it as it is
// shaped and the copy shares what the document shares.
func sharedDocument(version parser.OASVersion, text string, loop bool, paths parser.Paths, webhooks map[string]*parser.PathItem) *parser.OAS3Document {
	doc := &parser.OAS3Document{
		OpenAPI:    text,
		OASVersion: version,
		Info:       &parser.Info{Title: "shares", Version: "1"},
		Paths:      paths,
		Webhooks:   webhooks,
	}
	if loop {
		self := map[string]any{}
		self["x-self"] = self
		doc.Extra = self
	}
	return doc
}

// operationIDs lists the operationId at every place of a document, keyed by
// the place.
func operationIDs(doc *parser.OAS3Document) map[string]string {
	ids := map[string]string{}
	for kind, items := range map[string]map[string]*parser.PathItem{"paths": doc.Paths, "webhooks": doc.Webhooks} {
		for key, item := range items {
			for method, op := range parser.GetOperations(item, doc.OASVersion) {
				if op != nil {
					ids[kind+" "+key+" "+method] = op.OperationID
				}
			}
		}
	}
	return ids
}

// One operation or path item that a document built in Go holds at several
// places is renamed at one of them only: the place renamed gets an operation
// of its own, and the first place keeps the one it had. It used to be renamed
// in place, so every place got the new name, the fix was listed and the
// duplicate was still there.
func TestADuplicateOperationIdOfASharedOperationIsRenamedAtOnePlace(t *testing.T) {
	cases := map[string]struct {
		build func(loop bool) *parser.OAS3Document
		want  map[string]string
	}{
		"one operation under two paths": {
			build: func(loop bool) *parser.OAS3Document {
				op := sharedOperation("same")
				return sharedDocument(parser.OASVersion303, "3.0.3", loop, parser.Paths{"/a": {Get: op}, "/b": {Get: op}}, nil)
			},
			want: map[string]string{"paths /a get": "same", "paths /b get": "same2"},
		},
		"one operation under three paths": {
			build: func(loop bool) *parser.OAS3Document {
				op := sharedOperation("same")
				return sharedDocument(parser.OASVersion303, "3.0.3", loop, parser.Paths{"/a": {Get: op}, "/b": {Get: op}, "/c": {Get: op}}, nil)
			},
			want: map[string]string{"paths /a get": "same", "paths /b get": "same2", "paths /c get": "same3"},
		},
		"two paths share the operation that repeats another": {
			build: func(loop bool) *parser.OAS3Document {
				op := sharedOperation("same")
				return sharedDocument(parser.OASVersion303, "3.0.3", loop,
					parser.Paths{"/a": {Get: sharedOperation("same")}, "/b": {Get: op}, "/c": {Get: op}}, nil)
			},
			want: map[string]string{"paths /a get": "same", "paths /b get": "same2", "paths /c get": "same3"},
		},
		"one operation under two methods": {
			build: func(loop bool) *parser.OAS3Document {
				op := sharedOperation("same")
				return sharedDocument(parser.OASVersion303, "3.0.3", loop, parser.Paths{"/a": {Get: op, Post: op, Put: sharedOperation("other")}}, nil)
			},
			want: map[string]string{"paths /a get": "same", "paths /a post": "same2", "paths /a put": "other"},
		},
		"one path item under two paths": {
			build: func(loop bool) *parser.OAS3Document {
				item := &parser.PathItem{Get: sharedOperation("read"), Post: sharedOperation("write")}
				return sharedDocument(parser.OASVersion303, "3.0.3", loop, parser.Paths{"/a": item, "/b": item}, nil)
			},
			want: map[string]string{"paths /a get": "read", "paths /a post": "write", "paths /b get": "read2", "paths /b post": "write2"},
		},
		"one path item with a custom method under two paths": {
			build: func(loop bool) *parser.OAS3Document {
				item := &parser.PathItem{AdditionalOperations: map[string]*parser.Operation{"PURGE": sharedOperation("purge")}}
				return sharedDocument(parser.OASVersion320, "3.2.0", loop, parser.Paths{"/a": item, "/b": item}, nil)
			},
			want: map[string]string{"paths /a PURGE": "purge", "paths /b PURGE": "purge2"},
		},
		"one operation as a custom method and a fixed one": {
			build: func(loop bool) *parser.OAS3Document {
				op := sharedOperation("same")
				return sharedDocument(parser.OASVersion320, "3.2.0", loop,
					parser.Paths{"/a": {Get: op, AdditionalOperations: map[string]*parser.Operation{"PURGE": op}}}, nil)
			},
			want: map[string]string{"paths /a get": "same", "paths /a PURGE": "same2"},
		},
		"one operation under every method": {
			build: func(loop bool) *parser.OAS3Document {
				op := sharedOperation("same")
				return sharedDocument(parser.OASVersion320, "3.2.0", loop, parser.Paths{"/a": {
					Get: op, Put: op, Post: op, Delete: op, Options: op, Head: op, Patch: op, Trace: op, Query: op,
					AdditionalOperations: map[string]*parser.Operation{"PURGE": op},
				}}, nil)
			},
			want: map[string]string{
				"paths /a get": "same", "paths /a put": "same2", "paths /a post": "same3", "paths /a delete": "same4",
				"paths /a options": "same5", "paths /a head": "same6", "paths /a patch": "same7", "paths /a trace": "same8",
				"paths /a query": "same9", "paths /a PURGE": "same10",
			},
		},
		"one list of custom methods in two path items": {
			build: func(loop bool) *parser.OAS3Document {
				custom := map[string]*parser.Operation{"PURGE": sharedOperation("purge")}
				return sharedDocument(parser.OASVersion320, "3.2.0", loop,
					parser.Paths{"/a": {AdditionalOperations: custom}, "/b": {AdditionalOperations: custom}}, nil)
			},
			want: map[string]string{"paths /a PURGE": "purge", "paths /b PURGE": "purge2"},
		},
		"one map as the paths and the webhooks": {
			build: func(loop bool) *parser.OAS3Document {
				both := map[string]*parser.PathItem{"x": {Post: sharedOperation("notify")}}
				return sharedDocument(parser.OASVersion310, "3.1.0", loop, both, both)
			},
			want: map[string]string{"paths x post": "notify", "webhooks x post": "notify2"},
		},
		"one path item as a path and a webhook": {
			build: func(loop bool) *parser.OAS3Document {
				item := &parser.PathItem{Post: sharedOperation("notify")}
				return sharedDocument(parser.OASVersion310, "3.1.0", loop, parser.Paths{"/a": item}, map[string]*parser.PathItem{"event": item})
			},
			want: map[string]string{"paths /a post": "notify", "webhooks event post": "notify2"},
		},
	}
	for name, tc := range cases {
		for _, loop := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				var first []Fix
				for _, mode := range []struct{ dry, mutable bool }{{false, true}, {false, false}, {true, true}, {true, false}} {
					doc := tc.build(loop)
					before := operationIDs(doc)
					parsed := parser.ParseResult{Document: doc, Version: doc.OpenAPI, OASVersion: doc.OASVersion, SourceFormat: parser.SourceFormatYAML}

					result, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(FixTypeDuplicateOperationId),
						WithDryRun(mode.dry), WithMutableInput(mode.mutable))
					require.NoError(t, err, "loop %t, dry run %t, mutable input %t", loop, mode.dry, mode.mutable)

					if first == nil {
						first = result.Fixes
						require.Len(t, first, len(tc.want)-len(distinct(before)))
					}
					assert.Equal(t, first, result.Fixes, "loop %t, dry run %t, mutable input %t", loop, mode.dry, mode.mutable)
					if mode.dry {
						assert.Equal(t, before, operationIDs(doc), "a dry run leaves the document as it was")
						continue
					}
					fixed, ok := result.Document.(*parser.OAS3Document)
					require.True(t, ok)
					assert.Equal(t, tc.want, operationIDs(fixed), "loop %t, mutable input %t", loop, mode.mutable)
					if !mode.mutable {
						assert.Equal(t, before, operationIDs(doc), "the caller's document")
					}
				}
			})
		}
	}
}

// distinct returns the set of the values of ids.
func distinct(ids map[string]string) map[string]bool {
	set := map[string]bool{}
	for _, id := range ids {
		set[id] = true
	}
	return set
}

// The place that keeps its name keeps its operation and its path item, and
// the place renamed shares with it everything but the name.
func TestARenamedSharedOperationKeepsWhatItShared(t *testing.T) {
	op := sharedOperation("same")
	first := &parser.PathItem{Get: op}
	item := &parser.PathItem{Summary: "both", Post: sharedOperation("write"), AdditionalOperations: map[string]*parser.Operation{"PURGE": op}}
	doc := sharedDocument(parser.OASVersion320, "3.2.0", false, parser.Paths{"/a": first, "/b": item, "/c": item}, nil)
	parsed := parser.ParseResult{Document: doc, Version: doc.OpenAPI, OASVersion: doc.OASVersion, SourceFormat: parser.SourceFormatYAML}

	_, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(FixTypeDuplicateOperationId), WithMutableInput(true))
	require.NoError(t, err)

	assert.Same(t, first, doc.Paths["/a"])
	assert.Same(t, op, first.Get)
	assert.Equal(t, "same", op.OperationID)

	assert.Same(t, item, doc.Paths["/b"], "the first place of a shared path item keeps it")
	renamed := item.AdditionalOperations["PURGE"]
	assert.NotSame(t, op, renamed)
	assert.Equal(t, "same2", renamed.OperationID)
	assert.Equal(t, op.Tags, renamed.Tags)
	assert.Same(t, op.Responses, renamed.Responses, "nothing below the operation is copied")
	assert.Equal(t, "write", item.Post.OperationID)

	other := doc.Paths["/c"]
	require.NotSame(t, item, other)
	assert.Equal(t, "both", other.Summary)
	assert.Equal(t, "same3", other.AdditionalOperations["PURGE"].OperationID)
	assert.Equal(t, "write2", other.Post.OperationID)
	assert.Len(t, item.AdditionalOperations, 1)
}

// The OAS 2.0 entry point renames at one place as the OAS 3 one does.
func TestADuplicateOperationIdOfASharedOperationInOAS2(t *testing.T) {
	op := sharedOperation("same")
	item := &parser.PathItem{Post: sharedOperation("write")}
	// An operation that repeats another one's name and is held twice, and a
	// path item held twice whose operation an earlier place holds.
	twice, held := sharedOperation("dup"), sharedOperation("del")
	holder := &parser.PathItem{Delete: held}
	doc := &parser.OAS2Document{
		Swagger:    "2.0",
		OASVersion: parser.OASVersion20,
		Info:       &parser.Info{Title: "shares", Version: "1"},
		Paths: parser.Paths{"/a": {Get: op}, "/b": {Get: op}, "/c": item, "/d": item, "/e": {Put: op, Post: item.Post}, "/f": item,
			"/p": {Delete: held}, "/q": holder, "/r": holder,
			"/x": {Get: sharedOperation("dup")}, "/y": {Get: twice}, "/z": {Get: twice},
		},
	}
	parsed := parser.ParseResult{Document: doc, Version: "2.0", OASVersion: parser.OASVersion20, SourceFormat: parser.SourceFormatYAML}

	result, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(FixTypeDuplicateOperationId), WithMutableInput(true))
	require.NoError(t, err)

	require.Len(t, result.Fixes, 9)
	assert.Equal(t, "same", doc.Paths["/a"].Get.OperationID)
	assert.Equal(t, "same2", doc.Paths["/b"].Get.OperationID)
	assert.Same(t, item, doc.Paths["/c"])
	assert.Equal(t, "write", doc.Paths["/c"].Post.OperationID)
	assert.Equal(t, "write2", doc.Paths["/d"].Post.OperationID)
	assert.Equal(t, "write3", doc.Paths["/e"].Post.OperationID)
	assert.Equal(t, "same3", doc.Paths["/e"].Put.OperationID)
	assert.Equal(t, "write4", doc.Paths["/f"].Post.OperationID)
	assert.NotSame(t, doc.Paths["/d"], doc.Paths["/f"])
	assert.Equal(t, "del", doc.Paths["/p"].Delete.OperationID)
	assert.Equal(t, "del2", doc.Paths["/q"].Delete.OperationID)
	assert.Equal(t, "del3", doc.Paths["/r"].Delete.OperationID)
	assert.Equal(t, "dup", doc.Paths["/x"].Get.OperationID)
	assert.Equal(t, "dup2", doc.Paths["/y"].Get.OperationID)
	assert.Equal(t, "dup3", doc.Paths["/z"].Get.OperationID)
}
