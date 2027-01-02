package generator

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// unionSpec has a union of each kind a generated type has to write and read.
const unionSpec = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths: {}
components:
  schemas:
    Cat: {type: object, required: [kind], properties: {kind: {type: string}, meow: {type: boolean}, size: {type: integer}}}
    Dog: {type: object, required: [kind], properties: {kind: {type: string}, bark: {type: boolean}}}
    # Has no discriminating property of its own.
    Eel: {type: object, properties: {volts: {type: integer}}}
    Implicit:
      oneOf: [{$ref: '#/components/schemas/Cat'}, {$ref: '#/components/schemas/Dog'}, {$ref: '#/components/schemas/Eel'}]
      discriminator: {propertyName: kind}
    Partial:
      anyOf: [{$ref: '#/components/schemas/Cat'}, {$ref: '#/components/schemas/Dog'}]
      discriminator: {propertyName: kind, mapping: {c: '#/components/schemas/Cat'}}
    # The mapping gives the name of one variant to the other, and two to one.
    Swapped:
      oneOf: [{$ref: '#/components/schemas/Cat'}, {$ref: '#/components/schemas/Dog'}]
      discriminator: {propertyName: kind, mapping: {Cat: Dog, d: '#/components/schemas/Dog', c: '#/components/schemas/Cat'}}
    # Kept although OAS 3.0 has no defaultMapping, and so without effect.
    Early:
      oneOf: [{$ref: '#/components/schemas/Cat'}, {$ref: '#/components/schemas/Dog'}]
      discriminator: {propertyName: kind, defaultMapping: Dog}
    Inline:
      oneOf: [{$ref: '#/components/schemas/Cat'}, {type: object, properties: {kind: {type: string}}}]
      discriminator: {propertyName: kind}
    Plain:
      oneOf: [{$ref: '#/components/schemas/Cat'}, {$ref: '#/components/schemas/Dog'}, {type: string}]
    # No mapping names a schema that is a variant under the name of another.
    Elsewhere:
      oneOf: [{$ref: '#/components/schemas/Cat'}, {$ref: '#/components/schemas/Dog'}]
      discriminator: {propertyName: kind, mapping: {Cat: Extra}}
    SameInline:
      oneOf: [{type: object, properties: {kind: {type: string, enum: [x]}}}, {type: object, properties: {kind: {type: string, enum: [x]}}}]
      discriminator: {propertyName: kind}
    Kitten: {$ref: '#/components/schemas/Implicit'}
    Nest:
      type: object
      required: [one, many]
      properties:
        one: {$ref: '#/components/schemas/Implicit'}
        many: {type: array, items: {$ref: '#/components/schemas/Implicit'}}
        maybe: {$ref: '#/components/schemas/Implicit'}
    # allOf embeds a union, straight, by an alias and by another allOf.
    Tagged: {allOf: [{$ref: '#/components/schemas/Implicit'}, {type: object, properties: {tag: {type: string}}}]}
    Aliased: {allOf: [{$ref: '#/components/schemas/Kitten'}, {type: object, properties: {tag: {type: string}}}]}
    Twice: {allOf: [{$ref: '#/components/schemas/Tagged'}, {$ref: '#/components/schemas/Extra'}, {type: object, properties: {last: {type: integer}}}]}
    Holder: {type: object, properties: {extra: {$ref: '#/components/schemas/Extra'}, tagged: {$ref: '#/components/schemas/Tagged'}}}
    # Another part has the discriminating property too.
    WithBase: {allOf: [{$ref: '#/components/schemas/Implicit'}, {$ref: '#/components/schemas/Dog'}]}
    WithOwn: {allOf: [{$ref: '#/components/schemas/Implicit'}, {type: object, required: [kind], properties: {kind: {type: string}}}]}
    # Each part can hold the whole again under one name.
    Leaf: {type: object, properties: {kind: {type: string}}}
    Branch: {type: object, properties: {kind: {type: string}, children: {type: array, items: {$ref: '#/components/schemas/Node'}}, named: {type: object, additionalProperties: {$ref: '#/components/schemas/Node'}}}}
    Body:
      oneOf: [{$ref: '#/components/schemas/Leaf'}, {$ref: '#/components/schemas/Branch'}]
      discriminator: {propertyName: kind}
    Node: {allOf: [{$ref: '#/components/schemas/Body'}, {type: object, properties: {id: {type: string}, children: {type: array, items: {$ref: '#/components/schemas/Node'}}, named: {type: object, additionalProperties: {$ref: '#/components/schemas/Node'}}}}]}
    Linked: {type: object, properties: {next: {type: array, items: {$ref: '#/components/schemas/Both'}}}}
    Chain: {type: object, required: [next], properties: {kind: {type: string}, next: {type: array, items: {$ref: '#/components/schemas/Both'}}}}
    Chains: {oneOf: [{$ref: '#/components/schemas/Chain'}], discriminator: {propertyName: kind}}
    Both: {allOf: [{$ref: '#/components/schemas/Linked'}, {$ref: '#/components/schemas/Chains'}]}
    # The variant spells the property another way, and has items beside the values.
    Fork: {type: object, properties: {kind: {type: string}, Down: {type: object, items: {$ref: '#/components/schemas/Leaf'}, additionalProperties: {$ref: '#/components/schemas/Knot'}}}}
    Forks: {oneOf: [{$ref: '#/components/schemas/Fork'}], discriminator: {propertyName: kind}}
    Knot: {allOf: [{$ref: '#/components/schemas/Forks'}, {type: object, properties: {down: {type: object, additionalProperties: {$ref: '#/components/schemas/Knot'}}}}]}
    # The list of them has a name.
    Coils: {type: array, items: {$ref: '#/components/schemas/Coil'}}
    Ring: {type: object, properties: {kind: {type: string}, next: {$ref: '#/components/schemas/Coils'}}}
    Rings: {oneOf: [{$ref: '#/components/schemas/Ring'}], discriminator: {propertyName: kind}}
    Coil: {allOf: [{$ref: '#/components/schemas/Rings'}, {type: object, properties: {next: {$ref: '#/components/schemas/Coils'}}}]}
    # Only one variant of the first part has what the second always has.
    Stem: {type: object, properties: {kind: {type: string}, children: {type: array, items: {$ref: '#/components/schemas/Root'}}}}
    Stems: {oneOf: [{$ref: '#/components/schemas/Leaf'}, {$ref: '#/components/schemas/Stem'}], discriminator: {propertyName: kind}}
    Link: {type: object, properties: {children: {type: array, items: {$ref: '#/components/schemas/Root'}}}}
    Root: {allOf: [{$ref: '#/components/schemas/Stems'}, {$ref: '#/components/schemas/Link'}]}
    # The first part has it in variants that are never read.
    Untold: {oneOf: [{$ref: '#/components/schemas/Stem3'}, {$ref: '#/components/schemas/Leaf'}]}
    Told: {allOf: [{$ref: '#/components/schemas/Untold'}, {$ref: '#/components/schemas/Circular'}, {$ref: '#/components/schemas/Stems3'}]}
    Circular: {oneOf: [{$ref: '#/components/schemas/Leaf'}, {$ref: '#/components/schemas/Stem2'}, {$ref: '#/components/schemas/Circle2'}], discriminator: {propertyName: kind, mapping: {Stem3: Stem2}}}
    Circle2: {oneOf: [{$ref: '#/components/schemas/Circular'}, {$ref: '#/components/schemas/Link2'}], discriminator: {propertyName: kind}}
    Stem2: {type: object, properties: {kind: {type: string}}}
    Link2: {type: object, properties: {kind: {type: string}, children: {type: array, items: {$ref: '#/components/schemas/Told'}}}}
    Stem3: {type: object, properties: {kind: {type: string}, children: {type: array, items: {$ref: '#/components/schemas/Told'}}}}
    Stems3: {oneOf: [{$ref: '#/components/schemas/Leaf'}, {$ref: '#/components/schemas/Stem3'}], discriminator: {propertyName: kind}}
    # Properties that the generated types have no field for.
    Ref: {allOf: [{$ref: '#/components/schemas/RefStems', properties: {children: {type: array, items: {$ref: '#/components/schemas/Ref'}}}}]}
    RefStem: {type: object, properties: {kind: {type: string}, children: {type: array, items: {$ref: '#/components/schemas/Ref'}}}}
    RefStems: {oneOf: [{$ref: '#/components/schemas/Leaf'}, {$ref: '#/components/schemas/RefStem'}], discriminator: {propertyName: kind}}
    Mix: {allOf: [{$ref: '#/components/schemas/MixStems'}, {$ref: '#/components/schemas/MixLink'}]}
    MixStem: {type: object, properties: {kind: {type: string}, children: {type: array, items: {$ref: '#/components/schemas/Mix'}}}}
    MixStems: {oneOf: [{$ref: '#/components/schemas/Leaf'}, {$ref: '#/components/schemas/MixStem'}], discriminator: {propertyName: kind}}
    MixLink: {type: object, properties: {x: {type: array, items: {$ref: '#/components/schemas/Mix'}}}, allOf: [{properties: {children: {type: array, items: {$ref: '#/components/schemas/Mix'}}}}]}
    # Named as the methods of the types are.
    Odd: {oneOf: [{$ref: '#/components/schemas/Extra'}], discriminator: {propertyName: marshalJSON}}
    Odder: {allOf: [{$ref: '#/components/schemas/Odd'}, {type: object, properties: {unmarshalJSON: {type: string}}}]}
    PlainTagged: {allOf: [{$ref: '#/components/schemas/Plain'}, {type: object, properties: {tag: {type: string}}}]}
    ExtraPlain: {allOf: [{$ref: '#/components/schemas/Extra'}, {$ref: '#/components/schemas/Plain'}]}
    Extra: {type: object, properties: {more: {type: string}}}
    # Each variant extends the union that lists it.
    Shape:
      oneOf: [{$ref: '#/components/schemas/Circle'}, {$ref: '#/components/schemas/Square'}, {$ref: '#/components/schemas/Dot'}]
      discriminator: {propertyName: form}
    Form: {$ref: '#/components/schemas/Shape'}
    Dot: {allOf: [{$ref: '#/components/schemas/Form'}, {type: object, properties: {at: {type: integer}}}]}
    Circle: {allOf: [{type: object, properties: {radius: {type: integer}}}, {$ref: '#/components/schemas/Shape'}]}
    Square: {allOf: [{$ref: '#/components/schemas/Sided'}, {type: object, properties: {side: {type: integer}}}]}
    Sided: {allOf: [{$ref: '#/components/schemas/Shape'}, {type: object, properties: {sides: {type: integer}}}]}
    # A variant that extends its union holds more of them.
    Art: {oneOf: [{$ref: '#/components/schemas/Line'}, {$ref: '#/components/schemas/Group'}], discriminator: {propertyName: form}}
    Line: {allOf: [{$ref: '#/components/schemas/Art'}, {type: object, properties: {to: {type: integer}}}]}
    Group: {allOf: [{$ref: '#/components/schemas/Art'}, {type: object, properties: {children: {type: array, items: {$ref: '#/components/schemas/Art'}}}}]}
    # The variants allow values of their own, and the document has no mapping.
    Note: {type: object, properties: {type: {type: string, enum: [note, memo, memo]}, text: {type: string}}}
    Base: {type: object, properties: {type: {type: string, enum: [note, call, shared]}}}
    Call: {allOf: [{$ref: '#/components/schemas/Base'}, {properties: {type: {$ref: '#/components/schemas/CallType'}, to: {type: string}}}]}
    CallType: {type: string, enum: [call]}
    Left: {type: object, properties: {type: {type: string, enum: [shared]}, side: {type: string, enum: [l]}, l: {type: integer}}}
    Right: {type: object, properties: {type: {type: string, enum: [shared, right]}, r: {type: integer}}}
    Calls: {oneOf: [{$ref: '#/components/schemas/Call'}], discriminator: {propertyName: type}}
    Allowed:
      oneOf:
        - $ref: '#/components/schemas/Note'
        - $ref: '#/components/schemas/Calls'
        - $ref: '#/components/schemas/Left'
        - $ref: '#/components/schemas/Right'
        - {type: object, properties: {type: {type: string, enum: [inline]}}}
      discriminator: {propertyName: type}
    # The variants extend their union and list their own value.
    Fig: {oneOf: [{$ref: '#/components/schemas/Arc'}, {$ref: '#/components/schemas/Bow'}], discriminator: {propertyName: form}}
    Arc: {allOf: [{$ref: '#/components/schemas/Fig'}, {type: object, properties: {form: {type: string, enum: [arc]}}}]}
    Bow: {allOf: [{$ref: '#/components/schemas/Fig'}, {type: object, properties: {form: {type: string, enum: [bow]}}}]}
    Figs: {oneOf: [{$ref: '#/components/schemas/Fig'}, {$ref: '#/components/schemas/Extra'}], discriminator: {propertyName: form}}
    # Mixed allows any value, since Extra does, and the mapping settles what two list.
    Mixed: {anyOf: [{$ref: '#/components/schemas/Left'}, {$ref: '#/components/schemas/Extra'}]}
    Settled:
      oneOf: [{$ref: '#/components/schemas/Mixed'}, {$ref: '#/components/schemas/Left'}, {$ref: '#/components/schemas/Right'}]
      discriminator: {propertyName: type, mapping: {shared: Right}}
    Unsettled:
      oneOf: [{$ref: '#/components/schemas/Mixed'}, {$ref: '#/components/schemas/Left'}]
      discriminator: {propertyName: type}
    Either: {anyOf: [{$ref: '#/components/schemas/Left'}, {$ref: '#/components/schemas/Note'}]}
    Eithers: {oneOf: [{$ref: '#/components/schemas/Either'}, {$ref: '#/components/schemas/Extra'}], discriminator: {propertyName: type}}
    LeftToo: {type: object, properties: {type: {type: string, enum: [shared]}}}
    Lefts: {oneOf: [{$ref: '#/components/schemas/Left'}, {$ref: '#/components/schemas/LeftToo'}]}
    SomeLeft: {oneOf: [{$ref: '#/components/schemas/Lefts'}, {$ref: '#/components/schemas/Extra'}], discriminator: {propertyName: type}}
    BySide: {oneOf: [{$ref: '#/components/schemas/Left'}, {$ref: '#/components/schemas/Right'}], discriminator: {propertyName: side}}
    # Both have size, and one always writes it.
    Sized: {type: object, properties: {size: {type: integer}}}
    MaybeSized: {type: object, required: [size], properties: {size: {type: integer, nullable: true}}}
    AllSized: {allOf: [{$ref: '#/components/schemas/Implicit'}, {$ref: '#/components/schemas/Sized'}, {$ref: '#/components/schemas/MaybeSized'}]}
    # An allOf is generated from allOf alone.
    AllAndOne: {allOf: [{$ref: '#/components/schemas/Extra'}], oneOf: [{$ref: '#/components/schemas/Cat'}]}
    # A variant that leads back, and lists a value.
    Around: {oneOf: [{$ref: '#/components/schemas/Cat'}, {$ref: '#/components/schemas/Back'}], discriminator: {propertyName: kind}}
    Back: {oneOf: [{$ref: '#/components/schemas/Around'}], anyOf: [{properties: {kind: {type: string, enum: [back]}}}], discriminator: {propertyName: kind}}
    # A union that writes no object, and an allOf of it alone.
    Scalar: {oneOf: [{type: string}, {type: integer}]}
    Wrapped: {allOf: [{$ref: '#/components/schemas/Scalar'}]}
    OnlyPet: {allOf: [{$ref: '#/components/schemas/Implicit'}]}
    Over: {oneOf: [{$ref: '#/components/schemas/Wrapped'}], discriminator: {propertyName: kind}}
    # The empty value names a variant.
    Blank:
      oneOf: [{$ref: '#/components/schemas/Eel'}, {$ref: '#/components/schemas/Dog'}]
      discriminator: {propertyName: kind, mapping: {"": '#/components/schemas/Eel'}}
    SameBlank:
      oneOf: [{type: object, properties: {kind: {type: string, enum: [""]}}}, {type: object, properties: {kind: {type: string, enum: [""]}}}]
      discriminator: {propertyName: kind}
    # An allOf of nothing but its own union.
    Band: {oneOf: [{$ref: '#/components/schemas/Hoop'}], discriminator: {propertyName: form}}
    Hoop: {allOf: [{$ref: '#/components/schemas/Band'}]}
    # The discriminator is empty or null in the schema before the union.
    MaybeKind: {type: object, required: [kind], properties: {kind: {type: string, nullable: true}}}
    AfterEmpty: {allOf: [{$ref: '#/components/schemas/Dog'}, {$ref: '#/components/schemas/Implicit'}]}
    AfterNull: {allOf: [{$ref: '#/components/schemas/MaybeKind'}, {$ref: '#/components/schemas/Implicit'}]}
    # A union that is its own variant.
    Loop:
      oneOf: [{$ref: '#/components/schemas/Cat'}, {$ref: '#/components/schemas/Loop'}]
      discriminator: {propertyName: kind, mapping: {me: Loop}}
`

// unionTest runs in the generated package.
const unionTest = `package api

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func ptr[T any](v T) *T { return &v }

func TestRead(t *testing.T) {
	meow := Cat{Kind: "Cat", Meow: ptr(true)}
	for _, tc := range []struct {
		name, data string
		into, want any
	}{
		{"schema name", ` + "`" + `{"kind":"Cat","meow":true}` + "`" + `, &Implicit{Dog: &Dog{}}, &Implicit{Kind: "Cat", Cat: &meow}},
		{"no property of its own", ` + "`" + `{"kind":"Eel","volts":3}` + "`" + `, &Implicit{}, &Implicit{Kind: "Eel", Eel: &Eel{Volts: ptr(int64(3))}}},
		{"mapped", ` + "`" + `{"kind":"c","meow":true}` + "`" + `, &Partial{}, &Partial{Kind: "c", Cat: &Cat{Kind: "c", Meow: ptr(true)}}},
		{"name of a mapped one", ` + "`" + `{"kind":"Cat","meow":true}` + "`" + `, &Partial{}, &Partial{Kind: "Cat", Cat: &meow}},
		{"not in the mapping", ` + "`" + `{"kind":"Dog"}` + "`" + `, &Partial{}, &Partial{Kind: "Dog", Dog: &Dog{Kind: "Dog"}}},
		{"mapping before name", ` + "`" + `{"kind":"Cat"}` + "`" + `, &Swapped{}, &Swapped{Kind: "Cat", Dog: &Dog{Kind: "Cat"}}},
		{"allowed by one", ` + "`" + `{"type":"memo","text":"t"}` + "`" + `, &Allowed{}, &Allowed{Type_: "memo", Note: &Note{Type_: ptr("memo"), Text: ptr("t")}}},
		{"allowed by one of two", ` + "`" + `{"type":"right","r":1}` + "`" + `, &Allowed{}, &Allowed{Type_: "right", Right: &Right{Type_: ptr("right"), R: ptr(int64(1))}}},
		{"schema name still", ` + "`" + `{"type":"Note"}` + "`" + `, &Allowed{}, &Allowed{Type_: "Note", Note: &Note{Type_: ptr("Note")}}},
		{"allowed by a union", ` + "`" + `{"type":"call","to":"x"}` + "`" + `, &Allowed{}, &Allowed{Type_: "call", Calls: &Calls{Type_: "call", Call: &Call{Type_: ptr(CallType("call")), To: ptr("x")}}}},
		{"allowed inline", ` + "`" + `{"type":"inline","a":"b"}` + "`" + `, &Allowed{}, &Allowed{Type_: "inline", Variant4: map[string]any{"type": "inline", "a": "b"}}},
		{"extends its union by an alias", ` + "`" + `{"form":"Dot","at":1}` + "`" + `, &Shape{}, &Shape{Form: "Dot", Dot: &Dot{Form: Form{Form: "Dot"}, At: ptr(int64(1))}}},
		{"listed by two, mapped to one", ` + "`" + `{"type":"shared"}` + "`" + `, &Settled{}, &Settled{Type_: "shared", Right: &Right{Type_: ptr("shared")}}},
		{"listed by the only one that lists any", ` + "`" + `{"type":"shared"}` + "`" + `, &Unsettled{}, &Unsettled{Type_: "shared", Left: &Left{Type_: ptr("shared")}}},
		{"listed by the variants of a variant", ` + "`" + `{"form":"bow"}` + "`" + `, &Figs{}, &Figs{Form: "bow", Fig: &Fig{Form: "bow", Bow: &Bow{Fig: Fig{Form: "bow"}, Form: ptr("bow")}}}},
		{"listed by an anyOf", ` + "`" + `{"type":"memo"}` + "`" + `, &Eithers{}, &Eithers{Type_: "memo", Either: &Either{}}},
		{"by another property", ` + "`" + `{"side":"l"}` + "`" + `, &BySide{}, &BySide{Side: "l", Left: &Left{Side: ptr("l")}}},
		{"mapped elsewhere, the other one", ` + "`" + `{"kind":"Dog"}` + "`" + `, &Elsewhere{}, &Elsewhere{Kind: "Dog", Dog: &Dog{Kind: "Dog"}}},
		{"variants inside variants", ` + "`" + `{"form":"Group","children":[{"form":"Line","to":1}]}` + "`" + `, &Art{}, &Art{Form: "Group", Group: &Group{Art: Art{Form: "Group"}, Children: []Art{{Form: "Line", Line: &Line{Art: Art{Form: "Line"}, To: ptr(int64(1))}}}}}},
		{"allOf keeps what the JSON leaves out", ` + "`" + `{"kind":"Cat"}` + "`" + `, &Tagged{Tag: ptr("x")}, &Tagged{Implicit: Implicit{Kind: "Cat", Cat: &Cat{Kind: "Cat"}}, Tag: ptr("x")}},
		{"null", "null", &Implicit{}, &Implicit{}},
		{"allOf", ` + "`" + `{"kind":"Cat","meow":true,"tag":"x"}` + "`" + `, &Tagged{}, &Tagged{Implicit: Implicit{Kind: "Cat", Cat: &meow}, Tag: ptr("x")}},
		{"allOf null", "null", &Tagged{}, &Tagged{}},
		{"extends its union", ` + "`" + `{"form":"Circle","radius":2}` + "`" + `, &Shape{}, &Shape{Form: "Circle", Circle: &Circle{Shape: Shape{Form: "Circle"}, Radius: ptr(int64(2))}}},
	} {
		if err := json.Unmarshal([]byte(tc.data), tc.into); err != nil {
			t.Errorf("%s: %v", tc.name, err)
		} else if !reflect.DeepEqual(tc.into, tc.want) {
			t.Errorf("%s: got %+v, want %+v", tc.name, tc.into, tc.want)
		}
	}
}

func TestReadRefuses(t *testing.T) {
	for _, tc := range []struct {
		name, data, want string
		into             any
	}{
		{"unknown", ` + "`" + `{"kind":"Cow"}` + "`" + `, ` + "`" + `Implicit: "kind" is "Cow", which names no variant` + "`" + `, &Implicit{}},
		{"missing", ` + "`" + `{"meow":true}` + "`" + `, ` + "`" + `Implicit: "kind" is "", which names no variant` + "`" + `, &Implicit{}},
		{"default before 3.2", ` + "`" + `{"kind":"Cow"}` + "`" + `, "names no variant", &Early{}},
		{"its own variant", ` + "`" + `{"kind":"Loop"}` + "`" + `, "names no variant", &Loop{}},
		{"leads back, by its value", ` + "`" + `{"kind":"back"}` + "`" + `, "Around: ", &Around{}},
		{"its own variant, mapped", ` + "`" + `{"kind":"me"}` + "`" + `, "names no variant", &Loop{}},
		{"mapped elsewhere", ` + "`" + `{"kind":"Cat"}` + "`" + `, "names no variant", &Elsewhere{}},
		{"inside an allOf", ` + "`" + `{"kind":"Cow","tag":"x"}` + "`" + `, "names no variant", &Tagged{}},
		{"allowed by two", ` + "`" + `{"type":"shared"}` + "`" + `, ` + "`" + `"type" is "shared", which names no variant` + "`" + `, &Allowed{}},
		{"wrong type", ` + "`" + `{"kind":1}` + "`" + `, "cannot unmarshal", &Implicit{}},
	} {
		err := json.Unmarshal([]byte(tc.data), tc.into)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestWrite(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value any
		want  string
	}{
		{"both say it", Implicit{Kind: "Cat", Cat: &Cat{Kind: "Cat", Size: ptr(int64(9007199254740993))}}, ` + "`" + `{"kind":"Cat","size":9007199254740993}` + "`" + `},
		{"the union says it", Partial{Kind: "c", Cat: &Cat{Meow: ptr(true)}}, ` + "`" + `{"kind":"c","meow":true}` + "`" + `},
		{"the variant says it", &Partial{Cat: &Cat{Kind: "Cat"}}, ` + "`" + `{"kind":"Cat"}` + "`" + `},
		{"neither, by name", Implicit{Eel: &Eel{Volts: ptr(int64(3))}}, ` + "`" + `{"kind":"Eel","volts":3}` + "`" + `},
		{"neither, by mapping", Partial{Cat: &Cat{}}, ` + "`" + `{"kind":"c"}` + "`" + `},
		{"discriminator alone", Implicit{Kind: "Cat"}, ` + "`" + `{"kind":"Cat"}` + "`" + `},
		{"nothing", Implicit{}, "null"},
		{"inline variant", Inline{Kind: "other", Variant1: map[string]any{"a": 1}}, ` + "`" + `{"a":1,"kind":"other"}` + "`" + `},
		{"inline variant alone", Inline{Variant1: map[string]any{"a": 1}}, ` + "`" + `{"a":1}` + "`" + `},
		{"no discriminator", Plain{Dog: &Dog{Kind: "x"}}, ` + "`" + `{"kind":"x"}` + "`" + `},
		{"no discriminator, text", Plain{Variant2: "x"}, ` + "`" + `"x"` + "`" + `},
		{"no discriminator, nothing", Plain{}, "null"},
		{"the value it allows", Allowed{Left: &Left{L: ptr(int64(1))}}, ` + "`" + `{"l":1,"type":"shared"}` + "`" + `},
		{"a value two allow", Allowed{Type_: "shared", Right: &Right{}}, ` + "`" + `{"type":"shared"}` + "`" + `},
		{"the value a union allows", Allowed{Calls: &Calls{Call: &Call{To: ptr("x")}}}, ` + "`" + `{"to":"x","type":"call"}` + "`" + `},
		{"the value an inline one allows", Allowed{Variant4: map[string]any{"a": 1}}, ` + "`" + `{"a":1,"type":"inline"}` + "`" + `},
		{"allOf", Tagged{Implicit: Implicit{Cat: &Cat{}}, Tag: ptr("x")}, ` + "`" + `{"kind":"Cat","tag":"x"}` + "`" + `},
		{"allOf, the union says it", WithBase{Implicit: Implicit{Kind: "Cat", Cat: &Cat{}}}, ` + "`" + `{"kind":"Cat"}` + "`" + `},
		{"allOf, its variant says it", WithOwn{Implicit: Implicit{Cat: &Cat{}}}, ` + "`" + `{"kind":"Cat"}` + "`" + `},
		{"allOf, nothing says it", WithOwn{}, ` + "`" + `{"kind":""}` + "`" + `},
		{"allOf of no variant, last", ExtraPlain{Extra: Extra{More: ptr("x")}}, ` + "`" + `{"more":"x"}` + "`" + `},
		{"extends its union by an alias", Shape{Dot: &Dot{At: ptr(int64(1))}}, ` + "`" + `{"at":1,"form":"Dot"}` + "`" + `},
		{"listed by two, mapped to one", Settled{Right: &Right{}}, ` + "`" + `{"type":"shared"}` + "`" + `},
		{"listed by the only one that lists any", Unsettled{Left: &Left{}}, ` + "`" + `{"type":"shared"}` + "`" + `},
		{"allOf, its own says it", WithOwn{Kind: "Dog"}, ` + "`" + `{"kind":"Dog"}` + "`" + `},
		{"allOf by alias", Aliased{Kitten: Kitten{Cat: &Cat{}}, Tag: ptr("x")}, ` + "`" + `{"kind":"Cat","tag":"x"}` + "`" + `},
		{"allOf of no variant", PlainTagged{Tag: ptr("x")}, ` + "`" + `{"tag":"x"}` + "`" + `},
		{"allOf, no discriminator", PlainTagged{Plain: Plain{Dog: &Dog{Kind: "x"}}, Tag: ptr("x")}, ` + "`" + `{"kind":"x","tag":"x"}` + "`" + `},
		{"extends its union", Shape{Circle: &Circle{Radius: ptr(int64(2))}}, ` + "`" + `{"form":"Circle","radius":2}` + "`" + `},
		{"variants inside variants", Art{Group: &Group{Children: []Art{{Line: &Line{To: ptr(int64(1))}}}}}, ` + "`" + `{"children":[{"form":"Line","to":1}],"form":"Group"}` + "`" + `},
		{"an inline one of two that list a value", SameInline{Variant0: map[string]any{"a": 1}}, ` + "`" + `{"a":1,"kind":"x"}` + "`" + `},
		{"its name is mapped elsewhere", Elsewhere{Cat: &Cat{}}, ` + "`" + `{"kind":""}` + "`" + `},
		{"one value two variants of it list", SomeLeft{Lefts: &Lefts{Left: &Left{}}}, ` + "`" + `{"type":"shared"}` + "`" + `},
		{"allOf, null after a value", AllSized{Implicit: Implicit{Dog: &Dog{}}, Sized: Sized{Size: ptr(int64(3))}}, ` + "`" + `{"kind":"Dog","size":3}` + "`" + `},
		{"extends its union, alone", Circle{Shape: Shape{Form: "Circle"}}, ` + "`" + `{"form":"Circle"}` + "`" + `},
		{"allOf of one union, text", Wrapped{Scalar: Scalar{Variant0: "x"}}, ` + "`" + `"x"` + "`" + `},
		{"allOf of one union, nothing", Wrapped{}, "{}"},
		{"allOf of one union with nothing set, in a union", Over{Wrapped: &Wrapped{}}, ` + "`" + `{"kind":"Wrapped"}` + "`" + `},
		{"allOf of one union", OnlyPet{Implicit: Implicit{Cat: &Cat{}}}, ` + "`" + `{"kind":"Cat"}` + "`" + `},
		{"the empty value names it", Blank{Eel: &Eel{Volts: ptr(int64(3))}}, ` + "`" + `{"kind":"","volts":3}` + "`" + `},
		{"the empty value names two", SameBlank{Variant0: map[string]any{"a": 1}}, ` + "`" + `{"a":1,"kind":""}` + "`" + `},
		{"allOf of its own union alone", Band{Hoop: &Hoop{}}, ` + "`" + `{"form":"Hoop"}` + "`" + `},
		{"allOf, a value after an empty one", AfterEmpty{Implicit: Implicit{Cat: &Cat{}}}, ` + "`" + `{"kind":"Cat"}` + "`" + `},
		{"allOf, a value after null", AfterNull{Implicit: Implicit{Cat: &Cat{}}}, ` + "`" + `{"kind":"Cat"}` + "`" + `},
		{"the empty value names it, and is set", Blank{Dog: &Dog{Kind: "Dog"}}, ` + "`" + `{"kind":"Dog"}` + "`" + `},
	} {
		got, err := json.Marshal(tc.value)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
		} else if string(got) != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestWriteRefuses(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value any
		want  string
	}{
		{"two variants", Implicit{Cat: &Cat{}, Dog: &Dog{}}, "Implicit: 2 variants are set"},
		{"two variants, no discriminator", Plain{Cat: &Cat{}, Variant2: "x"}, "Plain: 2 variants are set"},
		{"another variant", Implicit{Kind: "Dog", Cat: &Cat{}}, ` + "`" + `"kind" is "Dog", which does not name the variant that is set` + "`" + `},
		{"unknown", Implicit{Kind: "Cow", Cat: &Cat{}}, ` + "`" + `"kind" is "Cow", which does not name the variant that is set` + "`" + `},
		{"two values", Partial{Kind: "c", Cat: &Cat{Kind: "Cat"}}, ` + "`" + `"kind" is "c" in the union and "Cat" in its variant` + "`" + `},
		{"two names", Swapped{Dog: &Dog{}}, ` + "`" + `"kind" is ""` + "`" + `},
		{"two it allows", Allowed{Note: &Note{}}, ` + "`" + `"type" is ""` + "`" + `},
		{"another value than the one two list", SameInline{Kind: "y", Variant0: map[string]any{}}, ` + "`" + `"kind" is "y"` + "`" + `},
		{"no object", Inline{Kind: "x", Variant1: json.RawMessage("null")}, "holds no JSON object"},
		{"allOf of no object", PlainTagged{Plain: Plain{Variant2: "x"}}, "PlainTagged: "},
	} {
		got, err := json.Marshal(tc.value)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %s, %v, want %q", tc.name, got, err, tc.want)
		}
	}
}

// Reading each level twice takes 2 to the power of depth steps.
func TestNestedValuesAreReadOnce(t *testing.T) {
	const depth = 40
	for _, tc := range []struct {
		open, last, shut string
		into             any
	}{
		{` + "`" + `{"kind":"Branch","children":[` + "`" + `, ` + "`" + `{"kind":"Leaf","id":"x"}` + "`" + `, "]}", &Node{}},
		{` + "`" + `{"kind":"Branch","CHILDREN":[` + "`" + `, ` + "`" + `{"kind":"Leaf","id":"x"}` + "`" + `, "]}", &Node{}},
		{` + "`" + `{"kind":"Branch","named":{"a":` + "`" + `, ` + "`" + `{"kind":"Leaf"}` + "`" + `, "}}", &Node{}},
		{` + "`" + `{"kind":"Stem","children":[` + "`" + `, ` + "`" + `{"kind":"Leaf"}` + "`" + `, "]}", &Root{}},
		{` + "`" + `{"kind":"Ring","next":[` + "`" + `, ` + "`" + `{"kind":"Ring"}` + "`" + `, "]}", &Coil{}},
		{` + "`" + `{"kind":"Fork","down":{"a":` + "`" + `, ` + "`" + `{"kind":"Fork"}` + "`" + `, "}}", &Knot{}},
		{` + "`" + `{"kind":"Chain","next":[` + "`" + `, ` + "`" + `{"kind":"Chain","next":[{"kind":"Chain"}]}` + "`" + `, "]}", &Both{}},
	} {
		data := strings.Repeat(tc.open, depth) + tc.last + strings.Repeat(tc.shut, depth)
		if err := json.Unmarshal([]byte(data), tc.into); err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(tc.into)
		if err != nil {
			t.Fatal(err)
		}
		var a, b any
		if json.Unmarshal(got, &a) != nil || json.Unmarshal([]byte(strings.ReplaceAll(data, "CHILDREN", "children")), &b) != nil || !reflect.DeepEqual(a, b) {
			t.Errorf("got %s, want %s", got, data)
		}
	}
}

func TestRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		data string
		into any
	}{
		{` + "`" + `{"one":{"kind":"Cat","meow":true},"many":[{"kind":"Dog","bark":false},{"kind":"Eel","volts":1}]}` + "`" + `, &Nest{}},
		{` + "`" + `{"kind":"Cat","last":1,"meow":true,"more":"m","tag":"t"}` + "`" + `, &Twice{}},
		{` + "`" + `{"kind":"Leaf","children":[{"kind":"Stem","children":[{"kind":"Leaf"}]}]}` + "`" + `, &Root{}},
		{` + "`" + `{"kind":"Stem3","children":[{"kind":"Leaf"}]}` + "`" + `, &Told{}},
		{` + "`" + `{"kind":"RefStem","children":[{"kind":"Leaf"}]}` + "`" + `, &Ref{}},
		{` + "`" + `{"kind":"MixStem","children":[{"kind":"Leaf"}]}` + "`" + `, &Mix{}},
		{` + "`" + `{"marshalJSON":"Extra","more":"m","unmarshalJSON":"u"}` + "`" + `, &Odder{}},
		{` + "`" + `{"form":"Square","side":2,"sides":4}` + "`" + `, &Shape{}},
		{` + "`" + `{"form":"Square","side":2,"sides":4}` + "`" + `, &Square{}},
	} {
		if err := json.Unmarshal([]byte(tc.data), tc.into); err != nil {
			t.Errorf("%T: %v", tc.into, err)
			continue
		}
		got, err := json.Marshal(tc.into)
		if err != nil {
			t.Errorf("%T: %v", tc.into, err)
			continue
		}
		var a, b any
		if json.Unmarshal(got, &a) != nil || json.Unmarshal([]byte(tc.data), &b) != nil || !reflect.DeepEqual(a, b) {
			t.Errorf("%T: got %s, want %s", tc.into, got, tc.data)
		}
	}
}
`

// unionValueTest is for the types generated without pointers, where an optional
// union that is not set is left out.
const unionValueTest = `package api

import (
	"encoding/json"
	"testing"
)

func TestOptionalUnion(t *testing.T) {
	const want = ` + "`" + `{"many":null,"one":{"kind":"Cat"}}` + "`" + `
	got, err := json.Marshal(Nest{One: Implicit{Cat: &Cat{}}})
	if err != nil || string(got) != want {
		t.Fatalf("got %s, %v, want %s", got, err, want)
	}
	var back Nest
	if err := json.Unmarshal(got, &back); err != nil || back.One.Cat == nil || back.Maybe.Cat != nil {
		t.Fatalf("got %+v, %v", back, err)
	}
	got, err = json.Marshal(Holder{})
	if err != nil || string(got) != ` + "`" + `{"extra":{}}` + "`" + ` {
		t.Fatalf("got %s, %v", got, err)
	}
}
`

// unionDefaultSpec and unionDefaultTest are for the defaultMapping of OAS 3.2.
const unionDefaultSpec = `
openapi: 3.2.0
info: {title: T, version: "1"}
paths: {}
components:
  schemas:
    Cat: {type: object, properties: {kind: {type: string}, meow: {type: boolean}}}
    Dog: {type: object, properties: {kind: {type: string}, bark: {type: boolean}}}
    Elk: {type: object, properties: {kind: {const: moose}}}
    Pet:
      oneOf: [{$ref: '#/components/schemas/Cat'}, {$ref: '#/components/schemas/Dog'}, {$ref: '#/components/schemas/Elk'}, {properties: {kind: {const: ox}}}]
      discriminator: {propertyName: kind, defaultMapping: DEFAULT}
`

const unionDefaultTest = `package api

import (
	"encoding/json"
	"testing"
)

func TestDefault(t *testing.T) {
	for data, dog := range map[string]bool{
		` + "`" + `{"kind":"Cat","meow":true}` + "`" + `:  false,
		` + "`" + `{"bark":true,"kind":"wolf"}` + "`" + `: true,
		` + "`" + `{"kind":"moose"}` + "`" + `:            true,
		` + "`" + `{"bark":true}` + "`" + `:              true,
	} {
		var p Pet
		if err := json.Unmarshal([]byte(data), &p); err != nil {
			t.Fatal(err)
		}
		if (p.Dog != nil) != dog || (p.Cat != nil) == dog {
			t.Errorf("%s: got %+v", data, p)
		}
		got, err := json.Marshal(p)
		if err != nil || string(got) != data {
			t.Errorf("got %s, %v, want %s", got, err, data)
		}
	}
	if got, err := json.Marshal(Pet{Variant3: map[string]any{"a": 1}}); err != nil || string(got) != ` + "`" + `{"a":1,"kind":"ox"}` + "`" + ` {
		t.Errorf("got %s, %v", got, err)
	}
	for _, p := range []Pet{{Kind: "wolf", Cat: &Cat{}}, {Elk: &Elk{}}} {
		if got, err := json.Marshal(p); err == nil {
			t.Errorf("got %s", got)
		}
	}
}
`

func TestGeneratedUnionsKeepTheirData(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping compile check in short mode")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(testModuleGoMod), 0o600))
	byRef := strings.Replace(unionDefaultSpec, "DEFAULT", "'#/components/schemas/Dog'", 1)
	byName := strings.Replace(unionDefaultSpec, "DEFAULT", "Dog", 1)
	for pkg, tc := range map[string]struct {
		spec, test string
		opts       []Option
	}{
		"single":  {unionSpec, unionTest, nil},
		"split":   {unionSpec, unionTest, []Option{WithMaxTypesPerFile(2)}},
		"byref":   {byRef, unionDefaultTest, nil},
		"byname":  {byName, unionDefaultTest, nil},
		"values":  {unionSpec, unionValueTest, []Option{WithPointers(false)}},
		"later31": {strings.Replace(unionSpec, "3.0.3", "3.1.0", 1), unionTest, nil},
	} {
		result := generateFromSpec(t, tc.spec, append([]Option{WithTypes(true)}, tc.opts...)...)
		require.NoError(t, result.WriteFiles(filepath.Join(dir, pkg)))
		require.NoError(t, os.WriteFile(filepath.Join(dir, pkg, "union_test.go"), []byte(tc.test), 0o600))
	}
	goInModule(t, dir, "test", "./...")
}

// The default variant is written with a value only where the document gives one.
func TestValueOfTheDefaultVariant(t *testing.T) {
	for name, tc := range map[string]struct{ dog, mapping, want string }{
		"none":    {"{}", "", `""`},
		"mapping": {"{}", ", mapping: {d: Dog}", `"d"`},
		"enum":    {"{properties: {kind: {enum: [dog]}}}", "", `"dog"`},
	} {
		t.Run(name, func(t *testing.T) {
			result := generateFromSpec(t, "openapi: 3.2.0\ninfo: {title: T, version: '1'}\npaths: {}\ncomponents:\n  schemas:\n"+
				"    Dog: "+tc.dog+"\n    Pet: {oneOf: [{$ref: '#/components/schemas/Dog'}], discriminator: {propertyName: kind, defaultMapping: Dog"+tc.mapping+"}}\n", WithTypes(true))
			assert.Contains(t, string(result.GetFile("types.go").Content), "value = "+tc.want+"\n")
		})
	}
}

// What the generated type and its issues say of a defaultMapping is what it does.
func TestWhatIsSaidOfADefaultMapping(t *testing.T) {
	const missing = `discriminator has the defaultMapping Cow, which is not one of the variants`
	for name, tc := range map[string]struct {
		version, mapping, want string
		reported               bool
	}{
		"a variant":   {"3.2.0", "Dog", "Any other\n// value, or none, is read as Dog", false},
		"no variant":  {"3.2.0", "Cow", "A value that\n// names none is an error", true},
		"before 3.2":  {"3.1.0", "Cow", "A value that\n// names none is an error", false},
		"none at all": {"3.2.0", "''", "A value that\n// names none is an error", false},
	} {
		t.Run(name, func(t *testing.T) {
			result := generateFromSpec(t, "openapi: "+tc.version+"\ninfo: {title: T, version: '1'}\npaths: {}\ncomponents:\n  schemas:\n"+
				"    Dog: {type: object}\n    Pet: {oneOf: [{$ref: '#/components/schemas/Dog'}], discriminator: {propertyName: kind, defaultMapping: "+tc.mapping+"}}\n", WithTypes(true))
			assert.Contains(t, string(result.GetFile("types.go").Content), tc.want)
			var said []string
			for _, issue := range result.Issues {
				said = append(said, issue.Message)
			}
			if tc.reported {
				assert.Contains(t, said, missing)
			} else {
				assert.NotContains(t, said, missing)
			}
		})
	}
}

// Only the name of a component names a variant without a mapping.
func TestImplicitDiscriminatorValue(t *testing.T) {
	for ref, want := range map[string]string{
		"#/components/schemas/Cat":              "Cat",
		"pets.yaml#/components/schemas/Cat":     "Cat",
		"#/components/schemas/Cat/properties/a": "",
		"cat.yaml":                              "",
	} {
		assert.Equal(t, want, implicitDiscriminatorValue(ref), ref)
	}
}

func TestFoldedNameIsAsEncodingJSONCompares(t *testing.T) {
	names := []string{"next", "Next", "NEXT", "nexT", "s", "S", "\u017f", "k", "K", "\u212a", "next1", "é", "É"}
	for _, a := range names {
		for _, b := range names {
			assert.Equal(t, strings.EqualFold(a, b), foldedName(a) == foldedName(b), "%q and %q", a, b)
		}
	}
}

// Many variants of two enums that overlap are given one list of what both have.
func TestOverlappingEnumsAreComparedOnce(t *testing.T) {
	allocated := func(variants int) uint64 {
		const values = 12000
		var doc strings.Builder
		doc.WriteString("openapi: 3.0.3\ninfo: {title: T, version: '1'}\npaths: {}\ncomponents:\n  schemas:\n")
		for _, name := range []string{"first", "second"} {
			fmt.Fprintf(&doc, "    %s: {type: object, properties: {kind: {type: string, enum: [%s", name, name)
			for i := range values {
				fmt.Fprintf(&doc, ", v%d", i)
			}
			doc.WriteString("]}}}\n")
		}
		refs := make([]string, variants)
		for i := range refs {
			fmt.Fprintf(&doc, "    V%d: {allOf: [{$ref: '#/components/schemas/first'}, {$ref: '#/components/schemas/second'}]}\n", i)
			refs[i] = fmt.Sprintf("{$ref: '#/components/schemas/V%d'}", i)
		}
		fmt.Fprintf(&doc, "    U: {oneOf: [%s], discriminator: {propertyName: kind}}\n", strings.Join(refs, ", "))
		options := []Option{WithParsed(parseLenient(t, doc.String())), WithTypes(true), WithReadme(false)}
		return allocatedBy(func() {
			_, err := GenerateWithOptions(options...)
			require.NoError(t, err)
		})
	}
	few, many := allocated(2), allocated(200)
	// A list for each variant is 200 * 12000 * 16 bytes, near 38 MB, without what growing it takes.
	// The variants themselves take about 5 MB, and 11 MB with the race detector.
	t.Log(few, many)
	assert.Less(t, many, few+24<<20, "%d bytes for 2 variants, %d for 200", few, many)
}

// A property one schema has in two spellings is named in one of them.
func TestPropertyInTwoSpellingsIsNamedOneWay(t *testing.T) {
	assert.Len(t, outcomesOf(t, `openapi: 3.0.3
info: {title: T, version: "1"}
paths: {}
components:
  schemas:
    A: {type: object, properties: {next: {$ref: '#/components/schemas/C'}, Next: {$ref: '#/components/schemas/C'}}}
    U: {oneOf: [{$ref: '#/components/schemas/A'}], discriminator: {propertyName: kind}}
    C: {allOf: [{$ref: '#/components/schemas/A'}, {$ref: '#/components/schemas/U'}]}
`, WithTypes(true)), 1)
}

// Types that embed each other do not build, and are still written one way.
func TestTypesThatEmbedEachOtherAreGeneratedOneWay(t *testing.T) {
	assert.Len(t, outcomesOf(t, `openapi: 3.0.3
info: {title: T, version: "1"}
paths: {}
components:
  schemas:
    A: {allOf: [{$ref: '#/components/schemas/B'}, {$ref: '#/components/schemas/U'}]}
    B: {allOf: [{$ref: '#/components/schemas/A'}, {$ref: '#/components/schemas/X'}]}
    U: {oneOf: [{$ref: '#/components/schemas/X'}], discriminator: {propertyName: kind}}
    X: {type: object, properties: {x: {type: string}}}
`, WithTypes(true)), 1)
}

// A variant that cannot be read, and a mapping to a schema that is no variant,
// are reported and do not stop the package from building.
func TestUnionVariantsThatCannotBeReadAreReported(t *testing.T) {
	result := generateFromSpec(t, `
openapi: 3.0.3
info: {title: T, version: "1"}
paths: {}
components:
  schemas:
    Cat: {type: object, properties: {kind: {type: string}}}
    Cow: {type: object, properties: {kind: {type: string}}}
    Pet:
      oneOf: [{$ref: '#/components/schemas/Cat'}, {$ref: '#/components/schemas/Cat'}, {$ref: '#/components/schemas/Loop'}]
      discriminator: {propertyName: kind, mapping: {cow: '#/components/schemas/Cow', cat: Cat}}
    Loop:
      oneOf: [{$ref: '#/components/schemas/Pet'}]
      discriminator: {propertyName: kind}
`, WithTypes(true))
	var got []string
	for _, issue := range result.Issues {
		if issue.Severity == SeverityWarning {
			got = append(got, issue.Path+": "+issue.Message)
		}
	}
	assert.Equal(t, []string{
		`components.schemas.Loop: variant Pet is never read: it leads back to this union with the same value`,
		`components.schemas.Pet: discriminator value "cow" is mapped to Cow, which is not one of the variants`,
		`components.schemas.Pet: variant Loop is never read: it leads back to this union with the same value`,
	}, got)

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(testModuleGoMod), 0o600))
	require.NoError(t, result.WriteFiles(filepath.Join(dir, "api")))
	goInModule(t, dir, "build", "./...")
}

// The value is refused when read, so the document's author is told.
func TestDiscriminatorValueOfTwoVariantsIsReported(t *testing.T) {
	result := generateFromSpec(t, unionSpec, WithTypes(true))
	assert.Contains(t, result.Issues, GenerateIssue{
		Path:     "components.schemas.Allowed",
		Message:  `discriminator value "shared" is listed by Left and by Right, and no mapping says which one is meant: reading is refused`,
		Severity: SeverityWarning,
	})
}

// Only the types that need JSON methods or the omitzero option get them.
func TestOtherTypesAreAsTheyWere(t *testing.T) {
	result := generateFromSpec(t, unionSpec, WithTypes(true), WithPointers(false))
	types := string(result.GetFile("types.go").Content)
	assert.NotContains(t, types, "func (a AllAndOne)")
	assert.NotContains(t, types, "func (a *AllAndOne)")
	assert.Regexp(t, `Extra +Extra +.json:"extra,omitempty"`, types)
	assert.Regexp(t, `Tagged +Tagged +.json:"tagged,omitempty,omitzero"`, types)
}

// A property of a union's variants that no part of the allOf reads for them.
func TestPropertyReadByAnotherPartIsReported(t *testing.T) {
	result := generateFromSpec(t, unionSpec, WithTypes(true))
	var got []string
	for _, issue := range result.Issues {
		if strings.Contains(issue.Message, "another schema of this allOf") {
			got = append(got, issue.Path+": "+issue.Message)
		}
	}
	const why = " is not read: another schema of this allOf has it too, and it can hold this type again"
	assert.Equal(t, []string{
		`components.schemas.Both: property "next" of Chains` + why,
		`components.schemas.Root: property "children" of Stems` + why,
	}, got)
}

// Unions of unions have the values of those below them, and not once for each way
// to them. The empty value has no size that the output limit could count.
func TestValuesOfNestedUnionsAreListedOnce(t *testing.T) {
	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: T, version: '1'}\npaths: {}\ncomponents:\n  schemas:\n" +
		"    D0: {type: object, properties: {kind: {type: string, enum: ['', a]}}}\n")
	for i := range 40 {
		fmt.Fprintf(&b, "    D%d: {oneOf: [{$ref: '#/components/schemas/D%d'}, {allOf: [{$ref: '#/components/schemas/D%d'}]}], discriminator: {propertyName: kind}}\n", i+1, i, i)
	}
	result := generateFromSpec(t, b.String(), WithTypes(true))
	assert.Less(t, len(result.GetFile("types.go").Content), 200_000)
}

// Variants that share a base with a long enum are told apart by none of its values.
func TestValuesAllVariantsListAreWrittenOnce(t *testing.T) {
	const size = 200
	var values, members, schemas strings.Builder
	for i := range size {
		fmt.Fprintf(&values, "v%d, ", i)
		fmt.Fprintf(&members, "{$ref: '#/components/schemas/M%d'}, ", i)
		fmt.Fprintf(&schemas, "    M%d: {allOf: [{$ref: '#/components/schemas/Base'}]}\n", i)
	}
	result := generateFromSpec(t, "openapi: 3.0.3\ninfo: {title: T, version: '1'}\npaths: {}\ncomponents:\n  schemas:\n"+
		"    Base: {type: object, properties: {kind: {type: string, enum: ["+values.String()+"]}}}\n"+schemas.String()+
		"    U: {oneOf: ["+members.String()+"], discriminator: {propertyName: kind}}\n", WithTypes(true))
	assert.Less(t, len(result.GetFile("types.go").Content), 100_000)
	assert.Equal(t, 1, result.WarningCount)
	assert.Contains(t, result.Issues, GenerateIssue{
		Path:     "components.schemas.U",
		Message:  `discriminator value "v0" and 199 more are listed by M0 and by M1, and no mapping says which one is meant: reading is refused`,
		Severity: SeverityWarning,
	})
}

// A union that reading leaves empty says so.
func TestUnionWithoutADiscriminatorIsReported(t *testing.T) {
	result := generateFromSpec(t, unionSpec, WithTypes(true))
	var got []string
	for _, issue := range result.Issues {
		if strings.Contains(issue.Message, "reading JSON sets none of them") {
			got = append(got, issue.Path)
		}
	}
	assert.Equal(t, []string{"components.schemas.Either", "components.schemas.Lefts", "components.schemas.Mixed", "components.schemas.Plain", "components.schemas.Scalar", "components.schemas.Untold"}, got)
}

func TestUnionsAreGeneratedInOneOrder(t *testing.T) {
	assert.Len(t, outcomesOf(t, unionSpec, WithTypes(true)), 1)
}

const methodNameUnionSpec = `
openapi: 3.2.0
info: {title: T, version: "1"}
paths: {}
components:
  schemas:
    MarshalJSON: {type: object, properties: {a: {type: string}, kind: {type: string, enum: [a, shared]}}}
    UnmarshalJSON: {type: object, properties: {b: {type: string}, kind: {type: string, enum: [b, shared]}}}
    Other: {type: object, properties: {c: {type: string}}}
    Plain: {oneOf: [{$ref: '#/components/schemas/MarshalJSON'}, {$ref: '#/components/schemas/UnmarshalJSON'}]}
    Chosen: {anyOf: [{$ref: '#/components/schemas/MarshalJSON'}, {$ref: '#/components/schemas/UnmarshalJSON'}], discriminator: {propertyName: kind, mapping: {mapped: MarshalJSON}}}
    Fallback: {oneOf: [{$ref: '#/components/schemas/MarshalJSON'}, {$ref: '#/components/schemas/UnmarshalJSON'}], discriminator: {propertyName: kind, defaultMapping: UnmarshalJSON}}
    FieldCollision: {oneOf: [{$ref: '#/components/schemas/MarshalJSON'}, {$ref: '#/components/schemas/Other'}], discriminator: {propertyName: marshalJSON}}
    Ordinary: {allOf: [{$ref: '#/components/schemas/MarshalJSON'}, {$ref: '#/components/schemas/UnmarshalJSON'}]}
    OtherUnion: {oneOf: [{$ref: '#/components/schemas/Other'}], discriminator: {propertyName: kind}}
    Combined:
      allOf:
        - $ref: '#/components/schemas/OtherUnion'
        - $ref: '#/components/schemas/MarshalJSON'
        - $ref: '#/components/schemas/UnmarshalJSON'
        - properties: {unmarshalJSON: {type: string}}
`

const methodNameUnionTest = `package api

import (
	"encoding/json"
	"testing"
)

func ptr[T any](v T) *T { return &v }

func checkJSON(t *testing.T, value any, key, want string) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err = json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if fields[key] != want {
		t.Fatalf("got %s; want %s=%q", data, key, want)
	}
}
func readJSON(t *testing.T, data string, into any) {
	t.Helper()
	if err := json.Unmarshal([]byte(data), into); err != nil {
		t.Fatal(err)
	}
}
func TestMethodNameFields(t *testing.T) {
	checkJSON(t, Plain{MarshalJSON_: &MarshalJSON{A: ptr("a")}}, "a", "a")
	// Without a discriminator there is no UnmarshalJSON method. Keep its field name.
	checkJSON(t, Plain{UnmarshalJSON: &UnmarshalJSON{B: ptr("b")}}, "b", "b")
	// An allOf without a union has no generated JSON methods either; its
	// anonymous fields keep their names and the ordinary JSON flattening.
	ordinary := Ordinary{MarshalJSON: MarshalJSON{A: ptr("a")}, UnmarshalJSON: UnmarshalJSON{B: ptr("b")}}
	checkJSON(t, ordinary, "a", "a")
	checkJSON(t, ordinary, "b", "b")
	var chosen Chosen
	readJSON(t, "{\"kind\":\"mapped\",\"a\":\"a\"}", &chosen)
	if chosen.MarshalJSON_ == nil || chosen.MarshalJSON_.A == nil || *chosen.MarshalJSON_.A != "a" {
		t.Fatal(chosen)
	}
	checkJSON(t, chosen, "kind", "mapped")
	readJSON(t, "{\"kind\":\"UnmarshalJSON\",\"b\":\"b\"}", &chosen)
	if chosen.UnmarshalJSON_ == nil || chosen.UnmarshalJSON_.B == nil || *chosen.UnmarshalJSON_.B != "b" {
		t.Fatal(chosen)
	}
	checkJSON(t, chosen, "kind", "UnmarshalJSON")
	checkJSON(t, Chosen{Kind: "shared", MarshalJSON_: &MarshalJSON{A: ptr("a")}}, "kind", "shared")
	checkJSON(t, Chosen{Kind: "shared", UnmarshalJSON_: &UnmarshalJSON{B: ptr("b")}}, "kind", "shared")
	if err := json.Unmarshal([]byte("{\"kind\":\"shared\"}"), &chosen); err == nil {
		t.Fatal("shared value has no unique target")
	}
	var fallback Fallback
	readJSON(t, "{\"kind\":\"unlisted\",\"b\":\"b\"}", &fallback)
	if fallback.UnmarshalJSON_ == nil || fallback.UnmarshalJSON_.B == nil || *fallback.UnmarshalJSON_.B != "b" {
		t.Fatal(fallback)
	}
	checkJSON(t, fallback, "kind", "unlisted")
	var collision FieldCollision
	readJSON(t, "{\"marshalJSON\":\"MarshalJSON\",\"a\":\"a\"}", &collision)
	if collision.MarshalJSON_ != "MarshalJSON" || collision.MarshalJSON__ == nil {
		t.Fatal(collision)
	}
	checkJSON(t, collision, "marshalJSON", "MarshalJSON")
	var combined Combined
	readJSON(t, "{\"kind\":\"Other\",\"a\":\"a\",\"b\":\"b\",\"c\":\"c\",\"unmarshalJSON\":\"own\"}", &combined)
	if combined.MarshalJSON_.A == nil || combined.UnmarshalJSON__.B == nil || combined.OtherUnion.Other == nil || combined.UnmarshalJSON_ == nil {
		t.Fatal(combined)
	}
	for key, want := range map[string]string{"a": "a", "b": "b", "c": "c", "unmarshalJSON": "own", "kind": "Other"} {
		checkJSON(t, combined, key, want)
	}
}
`

const recursiveMethodNameSpec = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths: {}
components:
  schemas:
    MarshalJSON: {oneOf: [{$ref: '#/components/schemas/Child'}], discriminator: {propertyName: kind}}
    Child: {allOf: [{$ref: '#/components/schemas/MarshalJSON'}, {properties: {value: {type: string}}}]}
    Wrapper: {allOf: [{$ref: '#/components/schemas/MarshalJSON'}]}
    Link: {type: object, properties: {children: {type: array, items: {$ref: '#/components/schemas/Node'}}}}
    UnmarshalJSON: {type: object, properties: {children: {type: array, items: {$ref: '#/components/schemas/Node'}}, note: {type: string}}}
    Node: {allOf: [{$ref: '#/components/schemas/Link'}, {$ref: '#/components/schemas/UnmarshalJSON'}, {$ref: '#/components/schemas/MarshalJSON'}]}
`

const recursiveMethodNameTest = `package api

import (
	"encoding/json"
	"testing"
)

func TestNamedEmbeddedUnion(t *testing.T) {
	var wrapper Wrapper
	if err := json.Unmarshal([]byte("{\"kind\":\"Child\",\"value\":\"v\"}"), &wrapper); err != nil {
		t.Fatal(err)
	}
	child := wrapper.MarshalJSON_.Child
	if child == nil || child.MarshalJSON_.Kind != "Child" || child.Value == nil || *child.Value != "v" {
		t.Fatal(wrapper)
	}
	data, err := json.Marshal(wrapper)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["kind"] != "Child" || fields["value"] != "v" {
		t.Fatalf("got %s", data)
	}
}
func TestNamedFieldWithoutRecursiveProperties(t *testing.T) {
	var node Node
	if err := json.Unmarshal([]byte("{\"kind\":\"Child\",\"note\":\"n\",\"children\":[{\"kind\":\"Child\",\"note\":\"m\"}]}"), &node); err != nil {
		t.Fatal(err)
	}
	if node.UnmarshalJSON_.Note == nil || *node.UnmarshalJSON_.Note != "n" || node.MarshalJSON_.Child == nil {
		t.Fatal(node)
	}
	data, err := json.Marshal(node)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	children, ok := fields["children"].([]any)
	if !ok || len(children) != 1 || fields["note"] != "n" {
		t.Fatalf("got %s", data)
	}
}
`

func TestGeneratedUnionFieldsBesideJSONMethods(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping compile check in short mode")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(testModuleGoMod), 0o600))
	for pkg, tc := range map[string]struct {
		spec, test string
		opts       []Option
	}{
		"ordinary":    {methodNameUnionSpec, methodNameUnionTest, nil},
		"split":       {methodNameUnionSpec, methodNameUnionTest, []Option{WithMaxTypesPerFile(2)}},
		"recursive":   {recursiveMethodNameSpec, recursiveMethodNameTest, nil},
		"recursive31": {strings.Replace(recursiveMethodNameSpec, "3.0.3", "3.1.0", 1), recursiveMethodNameTest, nil},
	} {
		result := generateFromSpec(t, tc.spec, append([]Option{WithTypes(true)}, tc.opts...)...)
		require.NoError(t, result.WriteFiles(filepath.Join(dir, pkg)))
		require.NoError(t, os.WriteFile(filepath.Join(dir, pkg, "collision_test.go"), []byte(tc.test), 0o600))
	}
	goInModule(t, dir, "test", "./...")
}
