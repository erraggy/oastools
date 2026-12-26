package generator

import (
	"strconv"
	"testing"

	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
)

func TestSchemaShape(t *testing.T) {
	binary := &parser.Schema{Type: "string", Format: "binary"}
	either := &parser.Schema{Type: []any{"integer", "string"}}
	ref := func(name string) *parser.Schema { return &parser.Schema{Ref: "#/components/schemas/" + name} }
	schemas := map[string]*parser.Schema{
		"Blob":      binary,
		"Either":    either,
		"Self":      {Type: "array", Items: ref("Self")},
		"Loop":      ref("Pool"),
		"Pool":      ref("Loop"),
		"Foo%20Bar": binary,
		"A B":       either,
		// A cycle beside the value it also holds.
		"Node": {Type: "object", AdditionalProperties: ref("Node"), Items: ref("Blob")},
	}
	// A chain of aliases is legal however long it is.
	const length = 40
	for i := range length {
		schemas["A"+strconv.Itoa(i)] = ref("A" + strconv.Itoa(i+1))
	}
	schemas["A"+strconv.Itoa(length)] = binary
	lookup := func(r string) *parser.Schema { return namedSchema(schemas, pathutil.RefPrefixSchemas, r) }

	tests := []struct {
		name         string
		schema       *parser.Schema
		binary, wide bool
	}{
		{"nil", nil, false, false},
		{"a long chain of aliases", ref("A0"), true, false},
		{"items", &parser.Schema{Type: "array", Items: ref("Blob")}, true, false},
		{"map values", &parser.Schema{Type: "object", AdditionalProperties: ref("Either")}, false, true},
		{"null beside one type", &parser.Schema{Type: []any{"integer", "null"}}, false, false},
		{"a list of itself", ref("Self"), false, false},
		{"references in a circle", ref("Loop"), false, false},
		{"a cycle beside a value", ref("Node"), true, false},
		{"a name holding a percent sequence", ref("Foo%20Bar"), true, false},
		{"a percent encoded name", ref("A%20B"), false, true},
		{"a missing schema", ref("Gone"), false, false},
		{"a reference elsewhere", &parser.Schema{Ref: "other.yaml#/Blob"}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotBinary, gotWide := schemaShape(tt.schema, lookup, nil)
			assert.Equal(t, tt.binary, gotBinary, "binary")
			assert.Equal(t, tt.wide, gotWide, "wide")
		})
	}
}

// A document without components has nothing to follow a reference into.
func TestShapeParamWithoutComponents(t *testing.T) {
	cg := newOAS3CodeGenerator(New(), &parser.OAS3Document{}, nil, &GenerateResult{})
	var data ParamBindData
	cg.shapeParam(&data, &parser.Parameter{Schema: &parser.Schema{Ref: "#/components/schemas/Gone"}})
	assert.Equal(t, ParamBindData{}, data)
}

// OAS 2.0 declares a parameter's items inline, to any depth.
func TestShapeParamOAS2DeepItems(t *testing.T) {
	items := &parser.Items{Type: "string", Format: "binary"}
	for range 20 {
		items = &parser.Items{Type: "array", Items: items}
	}
	cg := newOAS2CodeGenerator(New(), &parser.OAS2Document{}, nil, &GenerateResult{})
	var data ParamBindData
	cg.shapeParam(&data, &parser.Parameter{Type: "array", Items: items})
	assert.True(t, data.Binary)
	assert.True(t, data.Lenient)

	// A document built in Go may make the chain a circle.
	circle := &parser.Items{Type: "array"}
	circle.Items = circle
	var round ParamBindData
	cg.shapeParam(&round, &parser.Parameter{Type: "array", Items: circle})
	assert.True(t, round.Lenient)
}

func TestParamBindDataFunctions(t *testing.T) {
	tests := []struct {
		data       ParamBindData
		bind, path string
	}{
		{ParamBindData{}, "bindValue", "bindPathValue"},
		{ParamBindData{Binary: true}, "bindRaw", "bindRawPathValue"},
		{ParamBindData{AllowEmpty: true}, "bindEmptyAllowed", "bindPathValue"},
		{ParamBindData{Binary: true, AllowEmpty: true}, "bindRawEmptyAllowed", "bindRawPathValue"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.bind, tt.data.BindFunc(), "%+v", tt.data)
		assert.Equal(t, tt.path, tt.data.PathBindFunc(), "%+v", tt.data)
	}
}
