package validator

import (
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRefLookupMatchesIssuePath pins the invariant the reference tracker depends
// on: the key it stores, derived from a $ref, must be findable from the issue
// path the validator reports for that same component.
//
// The two come from different inputs — a $ref carries RFC 6901 escaping and the
// issue path carries the component's real name, which may itself contain dots —
// so nothing but a test holds them together. When they disagreed,
// getComponentOperationContext found no operations for a component that is in
// fact referenced and annotated it "unused component".
//
// Covers issues #380 (escaping, mostly OAS 2.0 where such names are legitimate)
// and #383 (dots, legal and common in OAS 3.x).
func TestRefLookupMatchesIssuePath(t *testing.T) {
	tests := []struct {
		name string
		// ref is what a document carries; issuePath is where the validator
		// reports a problem with the component that ref names.
		ref       string
		issuePath string
	}{
		{
			name:      "OAS 2.0 definition",
			ref:       "#/definitions/User",
			issuePath: "definitions.User",
		},
		{
			name:      "OAS 2.0 definition with escaped slash",
			ref:       "#/definitions/pet~1summary",
			issuePath: "definitions.pet/summary",
		},
		{
			name:      "OAS 2.0 definition with escaped tilde",
			ref:       "#/definitions/pet~0summary",
			issuePath: "definitions.pet~summary",
		},
		{
			name:      "OAS 2.0 parameter with escaped slash",
			ref:       "#/parameters/pet~1id",
			issuePath: "parameters.pet/id",
		},
		{
			name:      "OAS 2.0 response with escaped slash",
			ref:       "#/responses/not~1found",
			issuePath: "responses.not/found",
		},
		{
			name:      "OAS 3.x schema",
			ref:       "#/components/schemas/User",
			issuePath: "components.schemas.User",
		},
		{
			name:      "OAS 3.x schema with escaped slash",
			ref:       "#/components/schemas/pet~1summary",
			issuePath: "components.schemas.pet/summary",
		},
		{
			name:      "OAS 3.x schema with dots in the name",
			ref:       "#/components/schemas/microsoft.graph.user",
			issuePath: "components.schemas.microsoft.graph.user",
		},
		{
			// The two defects together: a name that both contains dots and needs
			// escaping must survive the round trip through either mechanism.
			name:      "OAS 3.x schema with dots and an escaped slash",
			ref:       "#/components/schemas/microsoft.graph~1user",
			issuePath: "components.schemas.microsoft.graph/user",
		},
		{
			name:      "OAS 3.x schema with a percent-encoded name",
			ref:       "#/components/schemas/P%65t",
			issuePath: "components.schemas.Pet",
		},
		{
			name:      "OAS 3.x schema with encoded separators",
			ref:       "#%2Fcomponents%2Fschemas%2FPet",
			issuePath: "components.schemas.Pet",
		},
		{
			name:      "OAS 2.0 definition with encoded separators and an escaped slash",
			ref:       "#%2Fdefinitions%2Fpet~1summary",
			issuePath: "definitions.pet/summary",
		},
		{
			// A name that really holds a percent sequence keeps matching itself.
			name:      "OAS 3.x schema named with a literal percent sequence",
			ref:       "#/components/schemas/Foo%20Bar",
			issuePath: "components.schemas.Foo%20Bar",
		},
		{
			// The issue is nested inside the component rather than on the
			// component itself, which is the case getComponentRoot existed for.
			name:      "issue nested inside a dotted component",
			ref:       "#/components/schemas/microsoft.graph.user",
			issuePath: "components.schemas.microsoft.graph.user.properties.id",
		},
	}

	op := operationRef{Method: "GET", Path: "/pets", OperationID: "listPets"}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rt := newRefTracker()
			rt.addRef(tt.ref, op)

			assert.Equal(t, []operationRef{op}, rt.getOperationsForComponent(tt.issuePath),
				"a component referenced by %q must be found from issue path %q", tt.ref, tt.issuePath)
		})
	}
}

// TestRefLookupPrefersLongestMatch guards the one way prefix matching can go
// wrong: a component whose name is a prefix of another's must not claim the
// other's issue paths.
func TestRefLookupPrefersLongestMatch(t *testing.T) {
	user := operationRef{Method: "GET", Path: "/users", OperationID: "getUser"}
	profile := operationRef{Method: "GET", Path: "/profiles", OperationID: "getProfile"}

	rt := newRefTracker()
	rt.addRef("#/components/schemas/User", user)
	rt.addRef("#/components/schemas/User.Profile", profile)

	assert.Equal(t, []operationRef{user}, rt.getOperationsForComponent("components.schemas.User"))
	assert.Equal(t, []operationRef{user}, rt.getOperationsForComponent("components.schemas.User.properties.id"))
	assert.Equal(t, []operationRef{profile}, rt.getOperationsForComponent("components.schemas.User.Profile"))
	assert.Equal(t, []operationRef{profile}, rt.getOperationsForComponent("components.schemas.User.Profile.properties.id"))
}

// TestRefLookupUnreferencedComponent keeps "nothing matched" meaning what it
// should. componentToOps holds exactly the components something references, so
// finding no match is the correct answer for an orphan rather than a lookup
// failure — the distinction the annotation depends on.
func TestRefLookupUnreferencedComponent(t *testing.T) {
	rt := newRefTracker()
	rt.addRef("#/components/schemas/User", operationRef{Method: "GET", Path: "/users"})

	assert.Empty(t, rt.getOperationsForComponent("components.schemas.Orphan"))
	assert.Empty(t, rt.getOperationsForComponent("components.schemas.Orphan.properties.id"))
	assert.Empty(t, rt.getOperationsForComponent(""))
}

// TestNormalizeRefUnescapesPerToken guards the ordering the fix depends on.
//
// Unescaping the whole ref before joining tokens with "." would turn the "/"
// recovered from "~1" into a ".", silently renaming the component. Only a name
// containing an escape sequence can catch this, which is why it is asserted
// directly rather than left to the pairing test above.
func TestNormalizeRefUnescapesPerToken(t *testing.T) {
	assert.Equal(t, "definitions.pet/summary", normalizeRef("#/definitions/pet~1summary"))
	assert.NotEqual(t, "definitions.pet.summary", normalizeRef("#/definitions/pet~1summary"),
		"the recovered slash must not be rewritten as a path separator")

	// "~01" is an escaped tilde followed by a literal "1", so it must decode to
	// the literal text "~1" rather than to a slash. Unescaping "~0" before "~1"
	// would produce a "~" that then combines with the "1" into a slash, which
	// the join would in turn rewrite as ".".
	assert.Equal(t, "definitions.pet~1summary", normalizeRef("#/definitions/pet~01summary"))
}

// TestNormalizeRefIgnoresUntrackableRefs keeps the early return intact: a ref
// that names nothing inside this document's component tree is deliberately
// untracked, whether it points at another file or at the document root.
func TestNormalizeRefIgnoresUntrackableRefs(t *testing.T) {
	assert.Empty(t, normalizeRef("other.yaml#/definitions/User"))
	assert.Empty(t, normalizeRef("https://example.com/spec.yaml#/definitions/User"))
	assert.Empty(t, normalizeRef("#"))
	assert.Empty(t, normalizeRef("#anchor"))
	assert.Empty(t, normalizeRef("%23/definitions/User"), "an escaped hash is not a fragment")
}

// TestNormalizeRefFastPathMatchesGeneralPath pins the equivalence the fast path
// assumes.
//
// normalizeRef skips unescapeRefBody for a ref containing no "~", on the grounds
// that no token of such a ref can carry an escape sequence. That is a claim about
// RFC 6901 rather than about this code, so each case is checked twice: against a
// written expectation, which proves the output is right, and against
// unescapeRefBody, which proves the shortcut did not change what normalization
// means.
//
// The second assertion calls the real general path rather than a copy of it. A
// copy would freeze at the moment it was written and quietly stop describing the
// function it is meant to check — and the natural way to fix the resulting
// failure is to re-copy the implementation, which turns the assertion into a
// comparison of the code against itself.
func TestNormalizeRefFastPathMatchesGeneralPath(t *testing.T) {
	tests := []struct {
		name string
		ref  string
		want string
	}{
		// No "~" anywhere: these take the fast path.
		{"plain component", "#/components/schemas/User", "components.schemas.User"},
		{"oas2 definition", "#/definitions/Pet", "definitions.Pet"},
		{"dotted name", "#/definitions/microsoft.graph.user", "definitions.microsoft.graph.user"},
		{"nested path", "#/components/schemas/User/properties/id", "components.schemas.User.properties.id"},
		{"single token", "#/Pet", "Pet"},

		// Contains "~": these take the round trip.
		{"escaped slash", "#/definitions/pet~1summary", "definitions.pet/summary"},
		{"escaped tilde", "#/definitions/pet~0summary", "definitions.pet~summary"},
		{"escaped tilde then literal one", "#/definitions/pet~01summary", "definitions.pet~1summary"},
		{"escaped and plain tokens", "#/components/schemas/a~1b/properties/c", "components.schemas.a/b.properties.c"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := normalizeRef(tt.ref)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, unescapeRefBody(strings.TrimPrefix(tt.ref, "#/")), got,
				"the fast path must agree with the general path")
		})
	}
}

// A chain written with percent-encoded references is followed as far as the same
// chain written plainly, so every schema along it is known to be in use.
func TestRefTrackerFollowsEncodedRefs(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.0.3",
		Paths: parser.Paths{
			"/test": &parser.PathItem{
				Get: &parser.Operation{
					OperationID: "testOp",
					Responses: &parser.Responses{
						Codes: map[string]*parser.Response{
							"200": {Content: map[string]*parser.MediaType{
								"application/json": {Schema: &parser.Schema{Ref: "#/components/schemas/%41"}},
							}},
						},
					},
				},
			},
		},
		Components: &parser.Components{
			Schemas: map[string]*parser.Schema{
				"A": {Properties: map[string]*parser.Schema{"b": {Ref: "#%2Fcomponents%2Fschemas%2FB"}}},
				"B": {Type: "object"},
			},
		},
	}

	tracker := buildRefTrackerOAS3(doc)
	for _, name := range []string{"A", "B"} {
		ops := tracker.getOperationsForComponent("components.schemas." + name)
		require.Len(t, ops, 1, name)
		assert.Equal(t, "testOp", ops[0].OperationID)
	}
}

// The OAS 2.0 walk reads a definition's name the way the 3.x walk reads a
// schema's: escapes reversed, and percent-encoding decoded when the name as
// written names nothing.
func TestRefTrackerFollowsEncodedRefsOAS2(t *testing.T) {
	for _, ref := range []string{"#/definitions/%41", "#/definitions/pet~1a", "#%2Fdefinitions%2Fpet~1a"} {
		t.Run(ref, func(t *testing.T) {
			doc := &parser.OAS2Document{
				Swagger: "2.0",
				Paths: parser.Paths{"/test": &parser.PathItem{Get: &parser.Operation{
					OperationID: "testOp",
					Responses: &parser.Responses{Codes: map[string]*parser.Response{
						"200": {Schema: &parser.Schema{Ref: ref}},
					}},
				}}},
				Definitions: map[string]*parser.Schema{
					"A":     {Properties: map[string]*parser.Schema{"b": {Ref: "#/definitions/B"}}},
					"pet/a": {Properties: map[string]*parser.Schema{"b": {Ref: "#/definitions/B"}}},
					"B":     {Type: "object"},
				},
			}
			ops := buildRefTrackerOAS2(doc).getOperationsForComponent("definitions.B")
			require.Len(t, ops, 1)
			assert.Equal(t, "testOp", ops[0].OperationID)
		})
	}
}

// A reference with nothing to decode, or an invalid percent sequence, has no
// decoded spelling.
func TestNormalizeDecodedRef(t *testing.T) {
	assert.Equal(t, "components.schemas.Pet", normalizeDecodedRef("#/components/schemas/P%65t"))
	assert.Equal(t, "components.schemas.Pet", normalizeDecodedRef("#%2Fcomponents%2Fschemas%2FPet"))
	assert.Empty(t, normalizeDecodedRef("#/components/schemas/Pet"), "nothing to decode")
	assert.Empty(t, normalizeDecodedRef("#/components/schemas/Pet%zz"), "invalid percent sequence")
	assert.Empty(t, normalizeDecodedRef("%23/components/schemas/Pet"), "an escaped hash is not a fragment")
	assert.Empty(t, normalizeDecodedRef("#anchor%41"), "not a pointer")
}

// A reference selects the same target as the shared reader. The spelling as
// written wins when it names a definition, and the whole-fragment decoding is
// the fallback, so an encoded prefix reads "P%65t" as "Pet".
func TestRefTrackerSelectsWhatTheReaderSelects(t *testing.T) {
	build := func(ref string) *refTracker {
		return buildRefTrackerOAS2(&parser.OAS2Document{
			Swagger: "2.0",
			Paths: parser.Paths{"/test": &parser.PathItem{Get: &parser.Operation{
				OperationID: "testOp",
				Responses: &parser.Responses{Codes: map[string]*parser.Response{
					"200": {Schema: &parser.Schema{Ref: ref}},
				}},
			}}},
			Definitions: map[string]*parser.Schema{
				"Pet":     {Properties: map[string]*parser.Schema{"b": {Ref: "#/definitions/Decoded"}}},
				"P%65t":   {Properties: map[string]*parser.Schema{"b": {Ref: "#/definitions/Literal"}}},
				"Decoded": {Type: "object"},
				"Literal": {Type: "object"},
			},
		})
	}

	rt := build("#/definitions/P%65t")
	assert.Len(t, rt.getOperationsForComponent("definitions.Literal"), 1, "the name as written")
	assert.Empty(t, rt.getOperationsForComponent("definitions.Decoded"))

	rt = build("#%2Fdefinitions%2FP%65t")
	assert.Len(t, rt.getOperationsForComponent("definitions.Decoded"), 1, "the whole fragment decoded")
	assert.Empty(t, rt.getOperationsForComponent("definitions.Literal"))
}

// A reference is attributed to the decoded name only when the name as written is
// not itself a component.
func TestRefTrackerDecodedAttributionYieldsToLiteralName(t *testing.T) {
	op := operationRef{Method: "GET", Path: "/pets", OperationID: "listPets"}

	rt := newRefTracker()
	rt.exact = map[string]bool{"#/definitions/P%65t": true}
	rt.addRef("#/definitions/P%65t", op)
	assert.Equal(t, []operationRef{op}, rt.getOperationsForComponent("definitions.P%65t"))
	assert.Empty(t, rt.getOperationsForComponent("definitions.Pet"))

	rt = newRefTracker()
	rt.exact = map[string]bool{"#/definitions/Pet": true}
	rt.addRef("#/definitions/P%65t", op)
	assert.Equal(t, []operationRef{op}, rt.getOperationsForComponent("definitions.Pet"))
}

// A run hands the tracker the document's components, so a reference naming one
// as written is not also attributed to the component it decodes to.
func TestValidateParsedGivesTrackerTheComponents(t *testing.T) {
	for name, spec := range map[string]string{
		"3.x": "openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths: {}\ncomponents:\n  schemas:\n    A: {type: string}\n",
		"2.0": "swagger: \"2.0\"\ninfo: {title: t, version: \"1\"}\npaths: {}\ndefinitions:\n  A: {type: string}\n",
	} {
		t.Run(name, func(t *testing.T) {
			p := parser.New()
			p.ValidateStructure = false
			res, err := p.ParseBytes([]byte(spec))
			require.NoError(t, err)

			v := New()
			_, err = v.ValidateParsed(*res)
			require.NoError(t, err)
			assert.NotEmpty(t, v.refTracker.exact)
		})
	}
}

// Two spellings of one normalized name can select different definitions, so each
// is followed. Here the literal "P%65t" and the "Pet" it decodes to are both
// referenced from one response, and only "Pet" refers to "Decoded".
func TestRefTrackerFollowsEachSpellingOfAReference(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.0.3",
		Paths: parser.Paths{"/test": &parser.PathItem{Get: &parser.Operation{
			OperationID: "testOp",
			Responses: &parser.Responses{Codes: map[string]*parser.Response{
				"200": {Content: map[string]*parser.MediaType{"application/json": {Schema: &parser.Schema{AllOf: []*parser.Schema{
					{Ref: "#/components/schemas/P%65t"},
					{Ref: "#%2Fcomponents/schemas/P%65t"},
				}}}}},
			}},
		}}},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{
			"P%65t":   {Type: "object"},
			"Pet":     {Properties: map[string]*parser.Schema{"d": {Ref: "#/components/schemas/Decoded"}}},
			"Decoded": {Type: "object"},
		}},
	}
	ops := buildRefTrackerOAS3(doc).getOperationsForComponent("components.schemas.Decoded")
	require.Len(t, ops, 1)
	assert.Equal(t, "testOp", ops[0].OperationID)

	doc2 := &parser.OAS2Document{
		Swagger: "2.0",
		Paths: parser.Paths{"/test": &parser.PathItem{Get: &parser.Operation{
			OperationID: "testOp",
			Responses: &parser.Responses{Codes: map[string]*parser.Response{
				"200": {Schema: &parser.Schema{AllOf: []*parser.Schema{
					{Ref: "#/definitions/P%65t"},
					{Ref: "#%2Fdefinitions/P%65t"},
				}}},
			}},
		}}},
		Definitions: map[string]*parser.Schema{
			"P%65t":   {Type: "object"},
			"Pet":     {Properties: map[string]*parser.Schema{"d": {Ref: "#/definitions/Decoded"}}},
			"Decoded": {Type: "object"},
		},
	}
	ops = buildRefTrackerOAS2(doc2).getOperationsForComponent("definitions.Decoded")
	require.Len(t, ops, 1)
}

// A percent-encoded separator is a separator once the fragment is decoded, so a
// reference to "A%2Fproperties%2Fb" denotes the schema inside "A", and a
// definition that happens to be named "A/properties/b" is not what it selects.
func TestRefTrackerEncodedSeparatorIsNotAName(t *testing.T) {
	doc := &parser.OAS2Document{
		Swagger: "2.0",
		Paths: parser.Paths{"/test": &parser.PathItem{Get: &parser.Operation{
			OperationID: "testOp",
			Responses: &parser.Responses{Codes: map[string]*parser.Response{
				"200": {Schema: &parser.Schema{Ref: "#/definitions/A%2Fproperties%2Fb"}},
			}},
		}}},
		Definitions: map[string]*parser.Schema{
			"A":              {Properties: map[string]*parser.Schema{"b": {Type: "string"}}},
			"A/properties/b": {Properties: map[string]*parser.Schema{"x": {Ref: "#/definitions/Other"}}},
			"Other":          {Type: "object"},
		},
	}
	assert.Empty(t, buildRefTrackerOAS2(doc).getOperationsForComponent("definitions.Other"))

	// "~1" is the escape for a slash inside a name, so that spelling still names it.
	doc.Paths["/test"].Get.Responses.Codes["200"].Schema.Ref = "#/definitions/A~1properties~1b"
	assert.Len(t, buildRefTrackerOAS2(doc).getOperationsForComponent("definitions.Other"), 1)
}

// A reference into the middle of a schema counts as a reference to the component
// that holds it, the way the joiner reads one, so what that component refers to
// is in use by the operation too. Plain and encoded spellings agree.
func TestRefTrackerFollowsPointersIntoASchema(t *testing.T) {
	for _, ref := range []string{
		"#/definitions/A/properties/b",
		"#/definitions/A%2Fproperties%2Fb",
		"#%2Fdefinitions%2FA%2Fproperties%2Fb",
	} {
		t.Run(ref, func(t *testing.T) {
			doc := &parser.OAS2Document{
				Swagger: "2.0",
				Paths: parser.Paths{"/test": &parser.PathItem{Get: &parser.Operation{
					OperationID: "testOp",
					Responses: &parser.Responses{Codes: map[string]*parser.Response{
						"200": {Schema: &parser.Schema{Ref: ref}},
					}},
				}}},
				Definitions: map[string]*parser.Schema{
					"A":              {Properties: map[string]*parser.Schema{"b": {Ref: "#/definitions/Used"}}},
					"A/properties/b": {Properties: map[string]*parser.Schema{"x": {Ref: "#/definitions/Other"}}},
					"Used":           {Type: "object"},
					"Other":          {Type: "object"},
				},
			}
			rt := buildRefTrackerOAS2(doc)
			assert.Len(t, rt.getOperationsForComponent("definitions.Used"), 1)
			assert.Empty(t, rt.getOperationsForComponent("definitions.Other"), "the definition named like the path is not what the reference selects")
		})
	}

	t.Run("OAS 3.x", func(t *testing.T) {
		doc := &parser.OAS3Document{
			OpenAPI: "3.0.3",
			Paths: parser.Paths{"/test": &parser.PathItem{Get: &parser.Operation{
				OperationID: "testOp",
				Responses: &parser.Responses{Codes: map[string]*parser.Response{
					"200": {Content: map[string]*parser.MediaType{"application/json": {
						Schema: &parser.Schema{Ref: "#/components/schemas/A%2Fproperties%2Fb"},
					}}},
				}},
			}}},
			Components: &parser.Components{Schemas: map[string]*parser.Schema{
				"A":    {Properties: map[string]*parser.Schema{"b": {Ref: "#/components/schemas/Used"}}},
				"Used": {Type: "object"},
			}},
		}
		rt := buildRefTrackerOAS3(doc)
		assert.Len(t, rt.getOperationsForComponent("components.schemas.Used"), 1)
		assert.Len(t, rt.getOperationsForComponent("components.schemas.A"), 1, "the holding component")
	})
}

// A reference into a schema also records the component that holds it, so an
// issue on the component itself finds the operation.
func TestRefTrackerRecordsTheHoldingComponent(t *testing.T) {
	for _, ref := range []string{"#/definitions/A/properties/b", "#/definitions/A%2Fproperties%2Fb"} {
		t.Run(ref, func(t *testing.T) {
			doc := &parser.OAS2Document{
				Swagger: "2.0",
				Paths: parser.Paths{"/test": &parser.PathItem{Get: &parser.Operation{
					OperationID: "testOp",
					Responses: &parser.Responses{Codes: map[string]*parser.Response{
						"200": {Schema: &parser.Schema{Ref: ref}},
					}},
				}}},
				Definitions: map[string]*parser.Schema{"A": {Properties: map[string]*parser.Schema{"b": {Type: "string"}}}},
			}
			rt := buildRefTrackerOAS2(doc)
			assert.Len(t, rt.getOperationsForComponent("definitions.A"), 1, "an issue on the component itself")
			assert.Len(t, rt.getOperationsForComponent("definitions.A.properties.b"), 1)
		})
	}
}

// When a definition is literally named with an encoded separator, a pointer under
// it may resolve through the name as written or through the decoded one, and the
// tracker cannot tell which without walking the schema, so it follows both.
func TestRefTrackerFollowsBothReadingsOfAnAmbiguousPointer(t *testing.T) {
	doc := &parser.OAS2Document{
		Swagger: "2.0",
		Paths: parser.Paths{"/test": &parser.PathItem{Get: &parser.Operation{
			OperationID: "testOp",
			Responses: &parser.Responses{Codes: map[string]*parser.Response{
				"200": {Schema: &parser.Schema{Ref: "#/definitions/A%2Fproperties%2Fb/properties/c"}},
			}},
		}}},
		Definitions: map[string]*parser.Schema{
			"A":                  {Properties: map[string]*parser.Schema{"b": {Properties: map[string]*parser.Schema{"c": {Ref: "#/definitions/ViaDecoded"}}}}},
			"A%2Fproperties%2Fb": {Properties: map[string]*parser.Schema{"c": {Ref: "#/definitions/ViaLiteral"}}},
			"ViaDecoded":         {Type: "object"},
			"ViaLiteral":         {Type: "object"},
			"Unrelated":          {Type: "object"},
		},
	}
	rt := buildRefTrackerOAS2(doc)
	assert.Len(t, rt.getOperationsForComponent("definitions.ViaDecoded"), 1)
	assert.Len(t, rt.getOperationsForComponent("definitions.ViaLiteral"), 1)
	assert.Empty(t, rt.getOperationsForComponent("definitions.Unrelated"))
}

// A pointer under a definition whose name holds a literal percent sequence is
// followed through that definition and through the one the sequence decodes to,
// because which of the two the pointer resolves through depends on what is
// below them.
func TestRefTrackerFollowsTheDecodedNameWhenTheLiteralLacksThePath(t *testing.T) {
	doc := &parser.OAS2Document{
		Swagger: "2.0",
		Paths: parser.Paths{"/test": &parser.PathItem{Get: &parser.Operation{
			OperationID: "testOp",
			Responses: &parser.Responses{Codes: map[string]*parser.Response{
				"200": {Schema: &parser.Schema{Ref: "#/definitions/A%20B/properties/x"}},
			}},
		}}},
		Definitions: map[string]*parser.Schema{
			"A%20B": {Type: "object"},
			"A B":   {Properties: map[string]*parser.Schema{"x": {Ref: "#/definitions/Used"}}},
			"Used":  {Type: "object"},
		},
	}
	assert.Len(t, buildRefTrackerOAS2(doc).getOperationsForComponent("definitions.Used"), 1)
}

// A reference whose fragment opens with an encoded separator is read decoded
// only: the fragment as written does not start with "/", so it names nothing as
// written and must not be recorded under the spelling "P%65t".
func TestRefTrackerEncodedLeadingSeparatorRecordsOnlyTheDecodedName(t *testing.T) {
	op := operationRef{Method: "GET", Path: "/pets", OperationID: "listPets"}

	rt := newRefTracker()
	rt.exact = map[string]bool{}
	rt.addRef("#%2Fdefinitions/P%65t", op)
	assert.Equal(t, []operationRef{op}, rt.getOperationsForComponent("definitions.Pet"))
	assert.Empty(t, rt.getOperationsForComponent("definitions.P%65t"))

	rt = newRefTracker()
	rt.addRef("#%2Fcomponents%2Fschemas/P%65t", op)
	assert.Equal(t, []operationRef{op}, rt.getOperationsForComponent("components.schemas.Pet"))
	assert.Empty(t, rt.getOperationsForComponent("components.schemas.P%65t"))

	// A fragment that opens with a literal slash is read as written first.
	rt = newRefTracker()
	rt.exact = map[string]bool{"#/definitions/P%65t": true}
	rt.addRef("#/definitions/P%65t", op)
	assert.Equal(t, []operationRef{op}, rt.getOperationsForComponent("definitions.P%65t"))
	assert.Empty(t, rt.getOperationsForComponent("definitions.Pet"))
}

// A reference whose fragment cannot be percent-decoded selects nothing through
// the decoded reading, the way the shared reader treats it, so a definition
// named like the broken sequence is not followed for an encoded spelling. The
// spelling as written is still read first for a literal "#/".
func TestRefTrackerInvalidPercentSequenceSelectsNothingDecoded(t *testing.T) {
	build := func(ref string) *refTracker {
		return buildRefTrackerOAS2(&parser.OAS2Document{
			Swagger: "2.0",
			Paths: parser.Paths{"/test": &parser.PathItem{Get: &parser.Operation{
				OperationID: "testOp",
				Responses: &parser.Responses{Codes: map[string]*parser.Response{
					"200": {Schema: &parser.Schema{Ref: ref}},
				}},
			}}},
			Definitions: map[string]*parser.Schema{
				"A%ZZ": {Properties: map[string]*parser.Schema{"x": {Ref: "#/definitions/Used"}}},
				"Used": {Type: "object"},
			},
		})
	}

	assert.Empty(t, build("#%2Fdefinitions/A%ZZ").getOperationsForComponent("definitions.Used"),
		"the shared reader rejects this reference")
	assert.Len(t, build("#/definitions/A%ZZ").getOperationsForComponent("definitions.Used"), 1,
		"a literal prefix names the definition as written")
}
