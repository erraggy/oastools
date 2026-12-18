package docpath

import (
	"math"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// step is one call a test makes on a Path.
type step func(*Path)

func field(name string) step    { return func(p *Path) { p.Field(name) } }
func key(k string) step         { return func(p *Path) { p.Key(k) } }
func child(f, k string) step    { return func(p *Path) { p.Child(f, k) } }
func at(f string, i int) step   { return func(p *Path) { p.At(f, i) } }
func pop() step                 { return func(p *Path) { p.Pop() } }
func build(steps ...step) *Path { p := &Path{}; run(p, steps); return p }
func run(p *Path, steps []step) {
	for _, s := range steps {
		s(p)
	}
}
func list(steps ...step) []step { return steps }

func TestPathNotation(t *testing.T) {
	tests := []struct {
		name  string
		steps []step
		str   string
		base  string
		under string
	}{
		{
			name:  "empty",
			str:   "",
			base:  "components.schemas.Pet",
			under: "components.schemas.Pet",
		},
		{
			name:  "fields and keys join with dots",
			steps: list(field("paths"), key("/v1.0/pets"), field("get")),
			str:   "paths./v1.0/pets.get",
			base:  "doc",
			under: "doc.paths./v1.0/pets.get",
		},
		{
			name:  "child writes the field then the key",
			steps: list(child("properties", "name"), child("$defs", "Inner")),
			str:   "properties.name.$defs.Inner",
			base:  "components.schemas.Pet",
			under: "components.schemas.Pet.properties.name.$defs.Inner",
		},
		{
			name:  "child with an empty key keeps its dot",
			steps: list(child("properties", "")),
			str:   "properties.",
			base:  "b",
			under: "b.properties.",
		},
		{
			name:  "child with an empty field keeps its dot",
			steps: list(field("a"), child("", "k"), key("k")),
			str:   "a..k.k",
			base:  "b",
			under: "b.a..k.k",
		},
		{
			name:  "an index follows its field with no dot",
			steps: list(at("allOf", 3), at("items", 0), at("prefixItems", 12)),
			str:   "allOf[3].items[0].prefixItems[12]",
			base:  "b",
			under: "b.allOf[3].items[0].prefixItems[12]",
		},
		{
			name:  "a negative index writes nothing",
			steps: list(at("items", -1), at("not", -7)),
			str:   "items.not",
			base:  "b",
			under: "b.items.not",
		},
		{
			name:  "an index with no field is a segment of its own",
			steps: list(field("allOf"), at("", 0), field("oneOf"), at("", 10)),
			str:   "allOf.[0].oneOf.[10]",
			base:  "b",
			under: "b.allOf.[0].oneOf.[10]",
		},
		{
			name:  "an index alone",
			steps: list(at("", 2)),
			str:   "[2]",
			base:  "b",
			under: "b.[2]",
		},
		{
			name:  "keys are written exactly as given",
			steps: list(field("components"), key("a.b~c/d"), key(""), field("x")),
			str:   "components.a.b~c/d..x",
			base:  "",
			under: ".components.a.b~c/d..x",
		},
		{
			name:  "pop removes the last segment",
			steps: list(field("tags"), at("servers", 1), field("name"), pop(), pop(), field("summary")),
			str:   "tags.summary",
			base:  "b",
			under: "b.tags.summary",
		},
		{
			name:  "pop on an empty path does nothing",
			steps: list(pop(), field("type"), pop(), pop()),
			str:   "",
			base:  "b",
			under: "b",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := build(tt.steps...)
			assert.Equal(t, tt.str, p.String())
			assert.Equal(t, tt.under, p.Under(tt.base))
		})
	}
}

func TestZeroValueAndNil(t *testing.T) {
	var zero Path
	assert.Empty(t, zero.String())
	assert.Equal(t, "base", zero.Under("base"))

	var nilPath *Path
	assert.NotPanics(t, func() {
		nilPath.Grow(4)
		nilPath.Field("a")
		nilPath.Key("b")
		nilPath.Child("c", "d")
		nilPath.At("e", 1)
		nilPath.Pop()
	})
	assert.Empty(t, nilPath.String())
	assert.Equal(t, "base", nilPath.Under("base"))
}

func TestIndexSuffix(t *testing.T) {
	tests := []struct {
		i    int
		want string
	}{
		{-1, ""},
		{-2, ""},
		{0, "[0]"},
		{9, "[9]"},
		{10, "[10]"},
		{4096, "[4096]"},
		{math.MaxInt, "[" + strconv.Itoa(math.MaxInt) + "]"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, IndexSuffix(tt.i), "index %d", tt.i)
	}
}

// A dozen segments, including a multi-digit index, are written in one
// allocation, and pushing and popping within capacity allocate nothing.
func TestWritingAllocatesOnce(t *testing.T) {
	var p Path
	p.Grow(16)
	run(&p, list(
		field("paths"), key("/pets/{id}"), field("get"), field("responses"), key("200"),
		field("content"), key("application/json"), field("schema"), child("properties", "tags"),
		at("items", 1234), at("allOf", -1), field("additionalProperties"),
	))
	require.Equal(t,
		"paths./pets/{id}.get.responses.200.content.application/json.schema.properties.tags.items[1234].allOf.additionalProperties",
		p.String())

	assert.InDelta(t, 1, testing.AllocsPerRun(100, func() { _ = p.String() }), 0)
	assert.InDelta(t, 1, testing.AllocsPerRun(100, func() { _ = p.Under("components.schemas.Pet") }), 0)
	assert.InDelta(t, 0, testing.AllocsPerRun(100, func() {
		p.At("prefixItems", 77)
		p.Child("properties", "x")
		p.Pop()
		p.Pop()
	}), 0)
	assert.InDelta(t, 1, testing.AllocsPerRun(100, func() { _ = IndexSuffix(123456) }), 0)
}

// A path of one field or one key is written as that string, with no
// allocation.
func TestOneSegmentAllocatesNothing(t *testing.T) {
	tests := []struct {
		name  string
		steps []step
		want  string
	}{
		{name: "field", steps: list(field("type")), want: "type"},
		{name: "key", steps: list(key("/pets")), want: "/pets"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := build(tt.steps...)
			assert.Equal(t, tt.want, p.String())
			assert.InDelta(t, 0, testing.AllocsPerRun(100, func() { _ = p.String() }), 0)
		})
	}
}

// The length worked out before writing is the length written, so the buffer is
// neither grown nor left with room to spare.
func TestSizeIsTheLengthWritten(t *testing.T) {
	tests := []struct {
		name  string
		steps []step
	}{
		{name: "fields", steps: list(field("paths"), field("get"))},
		{name: "keys", steps: list(field("paths"), key("/v1.0/pets"), field("get"))},
		{name: "a field and a key", steps: list(field("a"), child("properties", "name"))},
		{name: "a field and an empty key", steps: list(field("a"), child("properties", ""))},
		{name: "one digit", steps: list(field("a"), at("allOf", 9))},
		{name: "two digits", steps: list(field("a"), at("allOf", 10))},
		{name: "the last of two digits", steps: list(field("a"), at("allOf", 99))},
		{name: "three digits", steps: list(field("a"), at("allOf", 100))},
		{name: "a position of its own", steps: list(field("allOf"), at("", 0))},
		{name: "no position", steps: list(field("a"), at("items", -1))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := build(tt.steps...)
			assert.Equal(t, len(p.String()), p.size())
			assert.Equal(t, len(p.Under("base")), p.sizeUnder("base"))
		})
	}
}

// Growing a path that holds segments keeps them.
func TestGrowKeepsWhatIsHeld(t *testing.T) {
	p := build(field("paths"), key("/pets"))
	p.Grow(64)
	p.Field("get")
	assert.Equal(t, "paths./pets.get", p.String())
	assert.GreaterOrEqual(t, cap(p.segs), 64)
}
