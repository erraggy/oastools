package builder

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// duplicateOperationIDs builds b and returns the duplicate operationId errors
// of the build, as "location: message" lines.
func duplicateOperationIDs(t *testing.T, b *Builder) []string {
	t.Helper()
	var err error
	if b.version == parser.OASVersion20 {
		_, err = b.BuildOAS2()
	} else {
		_, err = b.BuildOAS3()
	}
	if err == nil {
		return nil
	}
	var all BuilderErrors
	require.ErrorAs(t, err, &all)
	var found []string
	for _, e := range all {
		require.NotNil(t, e.FirstOccurrence, e.Error())
		found = append(found, e.Method+" "+e.Path+": "+e.OperationID+" first at "+e.FirstOccurrence.String())
	}
	return found
}

func TestBuilder_OperationIDsAreCheckedOnTheDocumentBuilt(t *testing.T) {
	ok := WithResponse(http.StatusOK, struct{}{})
	tests := []struct {
		name  string
		build func(b *Builder)
		want  []string
	}{
		{
			name: "the replaced id can be used again",
			build: func(b *Builder) {
				b.AddOperation(http.MethodGet, "/x", WithOperationID("a"), ok)
				b.AddOperation(http.MethodGet, "/x", WithOperationID("b"), ok)
				b.AddOperation(http.MethodPost, "/x", WithOperationID("a"), ok)
			},
		},
		{
			name: "an operation replaced under its own id",
			build: func(b *Builder) {
				b.AddOperation(http.MethodGet, "/x", WithOperationID("a"), ok)
				b.AddOperation(http.MethodGet, "/x", WithOperationID("a"), ok)
			},
		},
		{
			name: "the other spelling of the method replaces too",
			build: func(b *Builder) {
				b.AddOperation("get", "/x", WithOperationID("a"), ok)
				b.AddOperation("GET", "/x", WithOperationID("b"), ok)
				b.AddOperation(http.MethodPost, "/x", WithOperationID("a"), ok)
			},
		},
		{
			name: "a replaced custom method",
			build: func(b *Builder) {
				b.AddOperation("PURGE", "/x", WithOperationID("a"), ok)
				b.AddOperation("PURGE", "/x", WithOperationID("b"), ok)
				b.AddOperation(http.MethodPost, "/x", WithOperationID("a"), ok)
			},
		},
		{
			name: "a replaced webhook operation",
			build: func(b *Builder) {
				b.AddWebhook("created", http.MethodPost, WithOperationID("a"), ok)
				b.AddWebhook("created", http.MethodPost, WithOperationID("b"), ok)
				b.AddOperation(http.MethodPost, "/x", WithOperationID("a"), ok)
			},
		},
		{
			name: "a duplicate that a later call replaced away",
			build: func(b *Builder) {
				b.AddOperation(http.MethodGet, "/a", WithOperationID("x"), ok)
				b.AddOperation(http.MethodGet, "/b", WithOperationID("x"), ok)
				b.AddOperation(http.MethodGet, "/b", WithOperationID("y"), ok)
			},
		},
		{
			name: "two operations that swap ids",
			build: func(b *Builder) {
				b.AddOperation(http.MethodGet, "/a", WithOperationID("x"), ok)
				b.AddOperation(http.MethodGet, "/b", WithOperationID("y"), ok)
				b.AddOperation(http.MethodGet, "/a", WithOperationID("y"), ok)
				b.AddOperation(http.MethodGet, "/b", WithOperationID("x"), ok)
			},
		},
		{
			name: "two operations of the document built",
			build: func(b *Builder) {
				b.AddOperation(http.MethodGet, "/users", WithOperationID("x"), ok)
				b.AddOperation(http.MethodGet, "/posts", WithOperationID("x"), ok)
			},
			want: []string{"GET /users: x first at GET /posts"},
		},
		{
			name: "each operation after the first in path and method order",
			build: func(b *Builder) {
				b.AddOperation(http.MethodPost, "/b", WithOperationID("x"), ok)
				b.AddOperation("QUERY", "/b", WithOperationID("x"), ok)
				b.AddOperation("PURGE", "/b", WithOperationID("x"), ok)
				b.AddOperation(http.MethodGet, "/a", WithOperationID("x"), ok)
			},
			want: []string{
				"PURGE /b: x first at GET /a",
				"POST /b: x first at GET /a",
				"QUERY /b: x first at GET /a",
			},
		},
		{
			name: "two methods only OAS 3.2 has",
			build: func(b *Builder) {
				b.AddOperation("QUERY", "/b", WithOperationID("x"), ok)
				b.AddOperation("PURGE", "/a", WithOperationID("x"), ok)
			},
			want: []string{"QUERY /b: x first at PURGE /a"},
		},
		{
			name: "a duplicate left after another was replaced",
			build: func(b *Builder) {
				b.AddOperation(http.MethodGet, "/a", WithOperationID("x"), ok)
				b.AddOperation(http.MethodGet, "/b", WithOperationID("x"), ok)
				b.AddOperation(http.MethodGet, "/a", WithOperationID("z"), ok)
				b.AddOperation(http.MethodGet, "/c", WithOperationID("x"), ok)
			},
			want: []string{"GET /c: x first at GET /b"},
		},
		{
			name: "a webhook sharing a path operation's id",
			build: func(b *Builder) {
				b.AddWebhook("created", http.MethodPost, WithOperationID("x"), ok)
				b.AddOperation(http.MethodGet, "/a", WithOperationID("x"), ok)
			},
			want: []string{"POST created: x first at GET /a"},
		},
		{
			name: "two webhooks",
			build: func(b *Builder) {
				b.AddWebhook("b", http.MethodPost, WithOperationID("x"), ok)
				b.AddWebhook("a", http.MethodPost, WithOperationID("x"), ok)
			},
			want: []string{"POST b: x first at webhook a (POST)"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := New(parser.OASVersion320).SetTitle("t").SetVersion("1")
			tt.build(b)
			assert.Equal(t, tt.want, duplicateOperationIDs(t, b))
			assert.Equal(t, tt.want, duplicateOperationIDs(t, b), "a second build reports the same")
		})
	}
}

func TestBuilder_OperationIDsOfAGivenDocumentCount(t *testing.T) {
	ok := WithResponse(http.StatusOK, struct{}{})

	t.Run("OAS 3", func(t *testing.T) {
		b := FromDocument(&parser.OAS3Document{
			OpenAPI: "3.2.0",
			Info:    &parser.Info{Title: "t", Version: "1"},
			Paths:   parser.Paths{"/a": &parser.PathItem{Get: &parser.Operation{OperationID: "x"}}},
		})
		b.AddOperation(http.MethodGet, "/b", WithOperationID("x"), ok)
		assert.Equal(t, []string{"GET /b: x first at GET /a"}, duplicateOperationIDs(t, b))
	})

	t.Run("OAS 2", func(t *testing.T) {
		b := FromOAS2Document(&parser.OAS2Document{
			Swagger: "2.0",
			Info:    &parser.Info{Title: "t", Version: "1"},
			Paths:   parser.Paths{"/a": &parser.PathItem{Get: &parser.Operation{OperationID: "x"}}},
		})
		b.AddOperation(http.MethodGet, "/b", WithOperationID("x"), ok)
		assert.Equal(t, []string{"GET /b: x first at GET /a"}, duplicateOperationIDs(t, b))
	})
}

func TestFromDocumentLeavesTheDocumentAsGiven(t *testing.T) {
	ok := WithResponse(http.StatusOK, struct{}{})

	t.Run("OAS 3", func(t *testing.T) {
		doc := &parser.OAS3Document{
			OpenAPI: "3.2.0",
			Info:    &parser.Info{Title: "given", Version: "1"},
			Paths:   parser.Paths{"/a": &parser.PathItem{Get: &parser.Operation{OperationID: "x"}}},
			Components: &parser.Components{
				Schemas: map[string]*parser.Schema{"Pet": {Type: "object"}},
			},
		}
		b := FromDocument(doc)
		b.SetTitle("changed")
		b.AddOperation(http.MethodPost, "/a", WithOperationID("y"), ok)
		b.schemas["Pet"].Description = "changed"
		built, err := b.BuildOAS3()
		require.NoError(t, err)

		assert.Equal(t, "changed", built.Info.Title)
		assert.NotNil(t, built.Paths["/a"].Post)
		assert.Equal(t, "given", doc.Info.Title)
		assert.Nil(t, doc.Paths["/a"].Post)
		assert.Empty(t, doc.Components.Schemas["Pet"].Description)
	})

	t.Run("OAS 2", func(t *testing.T) {
		doc := &parser.OAS2Document{
			Swagger:     "2.0",
			Info:        &parser.Info{Title: "given", Version: "1"},
			Paths:       parser.Paths{"/a": &parser.PathItem{Get: &parser.Operation{OperationID: "x"}}},
			Definitions: map[string]*parser.Schema{"Pet": {Type: "object"}},
		}
		b := FromOAS2Document(doc)
		b.SetTitle("changed")
		b.AddOperation(http.MethodPost, "/a", WithOperationID("y"), ok)
		b.schemas["Pet"].Description = "changed"
		built, err := b.BuildOAS2()
		require.NoError(t, err)

		assert.Equal(t, "changed", built.Info.Title)
		assert.NotNil(t, built.Paths["/a"].Post)
		assert.Equal(t, "given", doc.Info.Title)
		assert.Nil(t, doc.Paths["/a"].Post)
		assert.Empty(t, doc.Definitions["Pet"].Description)
	})
}

func TestBuilder_DuplicateOperationIDIsABuilderError(t *testing.T) {
	b := New(parser.OASVersion320).SetTitle("t").SetVersion("1")
	b.AddOperation(http.MethodGet, "/a", WithOperationID("x"), WithResponse(http.StatusOK, struct{}{}))
	b.AddWebhook("created", http.MethodPost, WithOperationID("x"), WithResponse(http.StatusOK, struct{}{}))
	_, err := b.BuildOAS3()
	require.Error(t, err)

	var be *BuilderError
	require.ErrorAs(t, err, &be)
	assert.Equal(t, ComponentWebhook, be.Component)
	assert.Equal(t, `builder: webhook POST created [operationId: x]: duplicate operationId "x" (first defined at GET /a)`, err.Error())
}

// TestBuilder_OperationIDCheckReadsEveryOperationField holds the check to the
// fields parser.PathItem has: an operationId repeated in any of them is found.
func TestBuilder_OperationIDCheckReadsEveryOperationField(t *testing.T) {
	itemType := reflect.TypeFor[parser.PathItem]()
	checked := 0
	for i := range itemType.NumField() {
		field := itemType.Field(i)
		holds := func() *parser.PathItem {
			item := &parser.PathItem{}
			op := &parser.Operation{OperationID: "x"}
			switch field.Type {
			case reflect.TypeFor[*parser.Operation]():
				reflect.ValueOf(item).Elem().Field(i).Set(reflect.ValueOf(op))
			case reflect.TypeFor[map[string]*parser.Operation]():
				reflect.ValueOf(item).Elem().Field(i).Set(reflect.ValueOf(map[string]*parser.Operation{"PURGE": op}))
			default:
				return nil
			}
			return item
		}
		if holds() == nil {
			continue
		}
		checked++
		b := FromDocument(&parser.OAS3Document{
			OpenAPI: "3.2.0",
			Info:    &parser.Info{Title: "t", Version: "1"},
			Paths:   parser.Paths{"/a": holds(), "/b": holds(), "/nil": nil},
		})
		assert.Len(t, duplicateOperationIDs(t, b), 1, field.Name)
	}
	assert.Equal(t, 10, checked, "operation fields of parser.PathItem")
}

func TestBuilder_DeduplicationKeepsTheOperationIDCheck(t *testing.T) {
	b := New(parser.OASVersion320, WithSemanticDeduplication(true)).SetTitle("t").SetVersion("1")
	b.AddOperation(http.MethodGet, "/a", WithOperationID("x"), WithResponse(http.StatusOK, struct{}{}))
	b.AddOperation(http.MethodGet, "/b", WithOperationID("x"), WithResponse(http.StatusOK, struct{}{}))
	assert.Equal(t, []string{"GET /b: x first at GET /a"}, duplicateOperationIDs(t, b))
}
