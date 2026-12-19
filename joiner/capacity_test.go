package joiner

import (
	"fmt"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
)

// filled returns a map holding n entries, each keyed by prefix and its index.
func filled[T any](prefix string, n int, value func() T) map[string]T {
	m := make(map[string]T, n)
	for i := range n {
		m[fmt.Sprintf("%s%d", prefix, i)] = value()
	}
	return m
}

func capacityOAS2Doc(paths, definitions, parameters, responses, schemes, extra int) *parser.OAS2Document {
	return &parser.OAS2Document{
		Paths:               filled("/p", paths, func() *parser.PathItem { return &parser.PathItem{} }),
		Definitions:         filled("D", definitions, func() *parser.Schema { return &parser.Schema{} }),
		Parameters:          filled("P", parameters, func() *parser.Parameter { return &parser.Parameter{} }),
		Responses:           filled("R", responses, func() *parser.Response { return &parser.Response{} }),
		SecurityDefinitions: filled("S", schemes, func() *parser.SecurityScheme { return &parser.SecurityScheme{} }),
		Extra:               filled("x-", extra, func() any { return true }),
	}
}

func TestOAS2JoinCapacity(t *testing.T) {
	big := capacityOAS2Doc(100, 40, 3, 2, 1, 1)
	tests := []struct {
		name    string
		sources []*parser.OAS2Document
		want    joinCapacity
	}{
		{
			name:    "one document",
			sources: []*parser.OAS2Document{big},
			want:    joinCapacity{paths: 100, schemas: 40, origins: 147},
		},
		{
			name: "documents of distinct sizes",
			sources: []*parser.OAS2Document{
				big,
				capacityOAS2Doc(10, 5, 0, 1, 2, 0),
				capacityOAS2Doc(1, 0, 0, 0, 0, 3),
			},
			want: joinCapacity{paths: 111, schemas: 45, origins: 147 + 18 + 4},
		},
		{
			name: "an empty first document",
			sources: []*parser.OAS2Document{
				{},
				capacityOAS2Doc(7, 3, 1, 0, 0, 0),
			},
			want: joinCapacity{paths: 7, schemas: 3, origins: 11},
		},
		{
			name:    "identical documents",
			sources: []*parser.OAS2Document{big, big, big},
			want:    joinCapacity{paths: 300, schemas: 120, origins: 441},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, oas2JoinCapacity(tt.sources))
		})
	}
}

func capacityOAS3Doc(paths, webhooks, extra int, components *parser.Components) *parser.OAS3Document {
	return &parser.OAS3Document{
		Paths:      filled("/p", paths, func() *parser.PathItem { return &parser.PathItem{} }),
		Webhooks:   filled("w", webhooks, func() *parser.PathItem { return &parser.PathItem{} }),
		Extra:      filled("x-", extra, func() any { return true }),
		Components: components,
	}
}

// everyComponent returns Components holding schemas schemas and one entry in
// each other section, thirteen sections in all.
func everyComponent(schemas int) *parser.Components {
	return &parser.Components{
		Schemas:         filled("S", schemas, func() *parser.Schema { return &parser.Schema{} }),
		Responses:       filled("R", 1, func() *parser.Response { return &parser.Response{} }),
		Parameters:      filled("P", 1, func() *parser.Parameter { return &parser.Parameter{} }),
		Examples:        filled("E", 1, func() *parser.Example { return &parser.Example{} }),
		RequestBodies:   filled("B", 1, func() *parser.RequestBody { return &parser.RequestBody{} }),
		Headers:         filled("H", 1, func() *parser.Header { return &parser.Header{} }),
		SecuritySchemes: filled("K", 1, func() *parser.SecurityScheme { return &parser.SecurityScheme{} }),
		Links:           filled("L", 1, func() *parser.Link { return &parser.Link{} }),
		Callbacks:       filled("C", 1, func() *parser.Callback { return &parser.Callback{} }),
		CallbackRefs:    filled("F", 1, func() *parser.Reference { return &parser.Reference{} }),
		PathItems:       filled("I", 1, func() *parser.PathItem { return &parser.PathItem{} }),
		MediaTypes:      filled("M", 1, func() *parser.MediaType { return &parser.MediaType{} }),
		Extra:           filled("x-", 1, func() any { return true }),
	}
}

func TestOAS3JoinCapacity(t *testing.T) {
	big := capacityOAS3Doc(100, 2, 1, everyComponent(40))
	tests := []struct {
		name    string
		sources []*parser.OAS3Document
		want    joinCapacity
	}{
		{
			name:    "one document",
			sources: []*parser.OAS3Document{big},
			want:    joinCapacity{paths: 100, schemas: 40, origins: 103 + 52},
		},
		{
			name: "documents of distinct sizes",
			sources: []*parser.OAS3Document{
				big,
				capacityOAS3Doc(10, 0, 0, everyComponent(5)),
				capacityOAS3Doc(1, 1, 0, nil),
			},
			want: joinCapacity{paths: 111, schemas: 45, origins: 155 + 27 + 2},
		},
		{
			name: "an empty first document",
			sources: []*parser.OAS3Document{
				{},
				capacityOAS3Doc(7, 0, 0, everyComponent(3)),
			},
			want: joinCapacity{paths: 7, schemas: 3, origins: 22},
		},
		{
			name:    "identical documents",
			sources: []*parser.OAS3Document{big, big, big},
			want:    joinCapacity{paths: 300, schemas: 120, origins: 465},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, oas3JoinCapacity(tt.sources))
		})
	}
}
