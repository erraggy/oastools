package carrier

import (
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	oas "github.com/erraggy/oastools/parser"
)

// notCarried lists the OAS 3.2 fields no extension carries: a conversion below
// 3.2 leaves them where they are.
var notCarried = []string{"Components.mediaTypes", "PathItem.additionalOperations", "PathItem.query"}

// objects holds one of each object a field is carried on.
func objects() []any {
	return []any{
		&oas.OAS3Document{}, &oas.Server{}, &oas.Tag{}, &oas.Response{}, &oas.MediaType{}, &oas.Encoding{}, &oas.Example{},
		&oas.SecurityScheme{}, &oas.OAuthFlows{}, &oas.OAuthFlow{}, &oas.Discriminator{}, &oas.XML{},
	}
}

// The parser marks each field OAS 3.2 added with a comment, so a new one fails
// here until it is carried or listed as one that is not.
func TestEveryOAS32FieldIsListed(t *testing.T) {
	files, err := filepath.Glob("../../parser/*.go")
	require.NoError(t, err)
	var marked []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ParseComments)
		require.NoError(t, err)
		ast.Inspect(parsed, func(n ast.Node) bool {
			spec, ok := n.(*ast.TypeSpec)
			if !ok {
				return true
			}
			object, ok := spec.Type.(*ast.StructType)
			if !ok {
				return true
			}
			for _, field := range object.Fields.List {
				if field.Comment == nil || !strings.HasPrefix(field.Comment.Text(), "OAS 3.2+") {
					continue
				}
				require.NotNil(t, field.Tag)
				tag := reflect.StructTag(strings.Trim(field.Tag.Value, "`"))
				name, _, _ := strings.Cut(tag.Get("json"), ",")
				marked = append(marked, spec.Name.Name+"."+name)
			}
			return true
		})
	}

	listed := slices.Clone(notCarried)
	for _, object := range objects() {
		require.NotEmpty(t, FieldsOf(object), "%T", object)
		for _, f := range FieldsOf(object) {
			listed = append(listed, reflect.TypeOf(object).Elem().Name()+"."+f.Name)
		}
	}
	assert.ElementsMatch(t, marked, listed)
	assert.Len(t, Fields(), len(listed)-len(notCarried))
}

// samples holds a value of each field as a parsed extension holds it, with a
// schema reference where the field holds one.
var samples = map[string]any{
	"OpenAPI Object $self":                     "https://example.com/api.yaml",
	"Server Object name":                       "prod",
	"Tag Object summary":                       "Pets",
	"Tag Object parent":                        "root",
	"Tag Object kind":                          "nav",
	"Response Object summary":                  "ok",
	"Media Type Object itemSchema":             map[string]any{"$ref": petRef, "x-own": 1},
	"Media Type Object itemEncoding":           encodingWithRef,
	"Media Type Object prefixEncoding":         []any{encodingWithRef, nil, encodingWithRef},
	"Encoding Object encoding":                 map[string]any{"a": encodingWithRef},
	"Encoding Object itemEncoding":             encodingWithRef,
	"Encoding Object prefixEncoding":           []any{encodingWithRef},
	"Example Object dataValue":                 map[string]any{"a": []any{1, 2.5, "3", nil}},
	"Example Object serializedValue":           "a,b",
	"Security Scheme Object deprecated":        true,
	"Security Scheme Object oauth2MetadataUrl": "https://example.com/m",
	"OAuth Flows Object deviceAuthorization": map[string]any{
		"deviceAuthorizationUrl": "https://example.com/d", "tokenUrl": "https://example.com/t", "scopes": map[string]any{},
	},
	"OAuth Flow Object deviceAuthorizationUrl": "https://example.com/d",
	"Discriminator Object defaultMapping":      petRef,
	"XML Object nodeType":                      "text",
}

const petRef = "#/components/schemas/Pet"

var encodingWithRef = map[string]any{
	"contentType": "text/plain",
	"headers":     map[string]any{"X-H": map[string]any{"schema": map[string]any{"$ref": petRef}}},
}

func key(f Field) string { return f.Object + " " + f.Name }

func carry(f Field, object any) error {
	f.Move(object)
	return f.Flatten(object)
}

func TestLiftAndCarryAreInverse(t *testing.T) {
	for _, object := range objects() {
		for _, f := range FieldsOf(object) {
			t.Run(key(f), func(t *testing.T) {
				value, ok := samples[key(f)]
				require.True(t, ok, "samples has no value of this field")
				object := reflect.New(reflect.TypeOf(object).Elem()).Interface()
				_, extra := of(object)
				*extra = map[string]any{f.Extension: value}

				lifted, err := f.Lift(object)
				require.NoError(t, err)
				require.True(t, lifted)
				assert.True(t, f.IsSet(object))
				assert.Nil(t, *extra)

				require.NoError(t, carry(f, object))
				assert.False(t, f.IsSet(object))
				assert.Equal(t, map[string]any{f.Extension: value}, *extra)
			})
		}
	}
}

// refsIn collects the schema references of a part, as a reader of the package
// does.
func refsIn(part Part) []string {
	var refs []string
	if part.Schema != nil {
		refs = append(refs, part.Schema.Ref)
	}
	for _, header := range part.Headers {
		refs = append(refs, header.Schema.Ref)
	}
	return refs
}

// Each carrier says it holds a reference exactly when its value can, and the
// reader for that sort of value finds the one in the sample.
func TestEveryReferenceInACarrierIsFound(t *testing.T) {
	refs := map[string]int{
		"Media Type Object itemSchema": 1, "Media Type Object itemEncoding": 1, "Media Type Object prefixEncoding": 2,
		"Encoding Object encoding": 1, "Encoding Object itemEncoding": 1, "Encoding Object prefixEncoding": 1,
		"Discriminator Object defaultMapping": 1,
	}
	for _, f := range Fields() {
		t.Run(key(f), func(t *testing.T) {
			extension := map[string]any{f.Extension: samples[key(f)]}
			found := 0
			switch f.Holds {
			case Nothing:
			case SchemaName:
				d := &oas.Discriminator{Extra: extension}
				if DefaultMapping(d) == petRef {
					found++
				}
				SetDefaultMapping(d, "Other")
				assert.Equal(t, "Other", d.Extra[f.Extension])
			default:
				mt := &oas.MediaType{Extra: extension}
				if f.Object == objectEncoding {
					mt = &oas.MediaType{Encoding: map[string]*oas.Encoding{"p": {Extra: extension}}}
				}
				Walk(mt, "m", func(_ string, part Part) bool {
					for _, ref := range refsIn(part) {
						assert.Equal(t, petRef, ref)
						found++
					}
					return false
				})
			}
			assert.Equal(t, refs[key(f)], found)
		})
	}
}

func TestWalkSpellsThePathOfEachPart(t *testing.T) {
	nested := map[string]any{
		"headers":           encodingWithRef["headers"],
		"x-prefix-encoding": []any{encodingWithRef},
	}
	mt := &oas.MediaType{
		Encoding: map[string]*oas.Encoding{
			"plain": {Headers: map[string]*oas.Header{"X-Own": {}}},
			"a":     {Extra: map[string]any{"x-encoding": map[string]any{"b": nested}}},
			"c":     {ItemEncoding: &oas.Encoding{Extra: map[string]any{"x-item-encoding": encodingWithRef}}},
		},
		ItemEncoding:   &oas.Encoding{Extra: map[string]any{"x-item-encoding": encodingWithRef}},
		PrefixEncoding: []*oas.Encoding{nil, {Extra: map[string]any{"x-item-encoding": encodingWithRef}}},
		Extra: map[string]any{
			"x-item-schema":     map[string]any{"$ref": petRef},
			"x-prefix-encoding": []any{nil, nested},
		},
	}
	var paths []string
	Walk(mt, "m", func(path string, _ Part) bool {
		paths = append(paths, path)
		return false
	})
	assert.Equal(t, []string{
		"m.x-item-schema",
		"m.x-prefix-encoding[1].headers",
		"m.x-prefix-encoding[1].x-prefix-encoding[0].headers",
		"m.encoding.a.x-encoding.b.headers",
		"m.encoding.a.x-encoding.b.x-prefix-encoding[0].headers",
		"m.encoding.c.itemEncoding.x-item-encoding.headers",
		"m.itemEncoding.x-item-encoding.headers",
		"m.prefixEncoding[1].x-item-encoding.headers",
	}, paths)
}

// A change to a part is written to the extension holding it, however deep, and
// an extension with no change is left as it was.
func TestWalkWritesWhatAVisitChanges(t *testing.T) {
	inner := map[string]any{"x-item-encoding": encodingWithRef}
	mt := &oas.MediaType{
		Encoding: map[string]*oas.Encoding{"a": {Extra: map[string]any{"x-encoding": map[string]any{"b": inner}}}},
		Extra:    map[string]any{"x-item-schema": map[string]any{"$ref": petRef, "enum": []any{1.0}}},
	}
	Walk(mt, "m", func(_ string, part Part) bool {
		for _, header := range part.Headers {
			header.Schema.Ref = "#/components/schemas/Cat"
			return true
		}
		return false
	})
	assert.Equal(t, map[string]any{"b": map[string]any{"x-item-encoding": map[string]any{
		"contentType": "text/plain",
		"headers":     map[string]any{"X-H": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Cat"}}},
	}}}, mt.Encoding["a"].Extra["x-encoding"])
	assert.Equal(t, map[string]any{"$ref": petRef, "enum": []any{1.0}}, mt.Extra["x-item-schema"])
	assert.Equal(t, petRef, encodingWithRef["headers"].(map[string]any)["X-H"].(map[string]any)["schema"].(map[string]any)["$ref"],
		"the value read is not written to")
}

func TestWalkEndsOnAnEncodingInsideItself(t *testing.T) {
	loop := &oas.Encoding{Extra: map[string]any{"x-item-encoding": encodingWithRef}}
	loop.Encoding = map[string]*oas.Encoding{"a": loop, "b": loop}
	visits := 0
	Walk(&oas.MediaType{ItemEncoding: loop}, "m", func(string, Part) bool { visits++; return false })
	assert.Equal(t, 1, visits)
}

func TestLiftLeavesWhatItCannotRead(t *testing.T) {
	itemSchema := mediaTypeFields[0]
	kind := tagFields[2]
	tests := []struct {
		name   string
		field  Field
		object any
		err    string
	}{
		{"of the wrong type", itemSchema, &oas.MediaType{Extra: map[string]any{"x-item-schema": "Pet"}},
			"parser: invalid type at 'itemSchema': expected object or boolean, got string"},
		{"with a fault inside", itemSchema, &oas.MediaType{Extra: map[string]any{"x-item-schema": map[string]any{"title": 5}}},
			"parser: invalid type at 'itemSchema.title': expected string, got number"},
		{"null", itemSchema, &oas.MediaType{Extra: map[string]any{"x-item-schema": nil}}, ""},
		{"an empty string", kind, &oas.Tag{Extra: map[string]any{"x-kind": ""}}, ""},
		{"beside the field", kind, &oas.Tag{Kind: "nav", Extra: map[string]any{"x-kind": "audience"}}, ""},
		{"false", securitySchemeFields[0], &oas.SecurityScheme{Extra: map[string]any{"x-deprecated": false}}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, extra := of(tt.object)
			before := oas.DeepCopyExtensions(*extra)
			lifted, err := tt.field.Lift(tt.object)
			assert.False(t, lifted)
			assert.Equal(t, before, *extra)
			if tt.err == "" {
				assert.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, oas.ErrInvalidType)
			assert.EqualError(t, err, tt.err)
		})
	}
	// What cannot be read is no reference either.
	Walk(&oas.MediaType{Extra: map[string]any{"x-item-schema": "Pet", "x-item-encoding": nil}}, "m",
		func(path string, _ Part) bool { assert.Fail(t, "visited", path); return false })
}

// A schema is written with the kinds of value a parse of it would hold.
func TestCarryKeepsTheKindOfEachValue(t *testing.T) {
	mt := &oas.MediaType{ItemSchema: &oas.Schema{Enum: []any{1, "1", 1.5, true, nil, uint64(math.MaxUint64), "2020-01-01", math.Inf(1)}}}
	require.NoError(t, carry(mediaTypeFields[0], mt))
	assert.Equal(t, map[string]any{"enum": []any{1, "1", 1.5, true, nil, uint64(math.MaxUint64), "2020-01-01", math.Inf(1)}},
		mt.Extra["x-item-schema"])

	empty := &oas.Encoding{Encoding: map[string]*oas.Encoding{}, PrefixEncoding: []*oas.Encoding{}}
	for _, f := range encodingFields {
		if f.IsSet(empty) {
			require.NoError(t, carry(f, empty))
		}
	}
	assert.Equal(t, map[string]any{"x-encoding": map[string]any{}, "x-prefix-encoding": []any{}}, empty.Extra)
}

// The YAML writer panics on such a schema, and a conversion reports it.
func TestCarryRefusesASchemaThatCannotBeWritten(t *testing.T) {
	mt := &oas.MediaType{ItemSchema: &oas.Schema{Extra: map[string]any{"type": "object"}}}
	err := carry(mediaTypeFields[0], mt)
	assert.EqualError(t, err, `carrier: cannot write itemSchema as x-item-schema: cannot have key "type" in inlined map: conflicts with struct field`)
}

// A changed value is written once however many others it is inside of, so twice
// the depth costs about twice the allocations.
func TestWalkWritesNestedValuesOnce(t *testing.T) {
	allocs := func(depth int) float64 {
		value := encodingWithRef
		for range depth {
			value = map[string]any{"x-item-encoding": value}
		}
		mt := &oas.MediaType{Extra: map[string]any{"x-item-encoding": value}}
		return testing.AllocsPerRun(2, func() { Walk(mt, "m", func(string, Part) bool { return true }) })
	}
	assert.Less(t, allocs(200), 2.5*allocs(100))
}

func TestWalkOfAPlainMediaTypeAllocatesNothing(t *testing.T) {
	mt := &oas.MediaType{Schema: &oas.Schema{}}
	assert.Zero(t, testing.AllocsPerRun(100, func() { Walk(mt, "m", func(string, Part) bool { return false }) }))
}
