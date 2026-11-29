package validator

import (
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRefTrackerOAS3(t *testing.T) {
	// Create a simple OAS3 document with refs
	doc := &parser.OAS3Document{
		OpenAPI: "3.0.3",
		Paths: parser.Paths{
			"/users": &parser.PathItem{
				Get: &parser.Operation{
					OperationID: "listUsers",
					Responses: &parser.Responses{
						Codes: map[string]*parser.Response{
							"200": {
								Content: map[string]*parser.MediaType{
									"application/json": {
										Schema: &parser.Schema{
											Ref: "#/components/schemas/UserList",
										},
									},
								},
							},
						},
					},
				},
				Post: &parser.Operation{
					OperationID: "createUser",
					RequestBody: &parser.RequestBody{
						Content: map[string]*parser.MediaType{
							"application/json": {
								Schema: &parser.Schema{
									Ref: "#/components/schemas/User",
								},
							},
						},
					},
				},
			},
			"/users/{id}": &parser.PathItem{
				Parameters: []*parser.Parameter{
					{Name: "id", In: "path", Required: true},
				},
				Get: &parser.Operation{
					OperationID: "getUser",
					Responses: &parser.Responses{
						Codes: map[string]*parser.Response{
							"200": {
								Content: map[string]*parser.MediaType{
									"application/json": {
										Schema: &parser.Schema{
											Ref: "#/components/schemas/User",
										},
									},
								},
							},
						},
					},
				},
			},
		},
		Components: &parser.Components{
			Schemas: map[string]*parser.Schema{
				"User": {
					Type: "object",
					Properties: map[string]*parser.Schema{
						"id":   {Type: "integer"},
						"name": {Type: "string"},
					},
				},
				"UserList": {
					Type: "array",
					Items: &parser.Schema{
						Ref: "#/components/schemas/User",
					},
				},
				"OrphanedSchema": {
					Type: "object",
				},
			},
		},
	}

	tracker := buildRefTrackerOAS3(doc)

	t.Run("User schema referenced by multiple operations", func(t *testing.T) {
		ops := tracker.getOperationsForComponent("components.schemas.User")
		require.NotEmpty(t, ops)
		// Should include createUser, getUser, and listUsers (via UserList)
		assert.GreaterOrEqual(t, len(ops), 2)

		// Check one of the operations has correct data
		var foundGetUser bool
		for _, op := range ops {
			if op.OperationID == "getUser" {
				foundGetUser = true
				assert.Equal(t, "GET", op.Method)
				assert.Equal(t, "/users/{id}", op.Path)
			}
		}
		assert.True(t, foundGetUser, "should find getUser operation")
	})

	t.Run("UserList schema referenced by listUsers", func(t *testing.T) {
		ops := tracker.getOperationsForComponent("components.schemas.UserList")
		require.Len(t, ops, 1)
		assert.Equal(t, "listUsers", ops[0].OperationID)
		assert.Equal(t, "GET", ops[0].Method)
		assert.Equal(t, "/users", ops[0].Path)
	})

	t.Run("OrphanedSchema has no references", func(t *testing.T) {
		ops := tracker.getOperationsForComponent("components.schemas.OrphanedSchema")
		assert.Empty(t, ops)
	})

	t.Run("non-existent component returns empty", func(t *testing.T) {
		ops := tracker.getOperationsForComponent("components.schemas.DoesNotExist")
		assert.Empty(t, ops)
	})
}

func TestRefTrackerOAS2(t *testing.T) {
	doc := &parser.OAS2Document{
		Swagger: "2.0",
		Paths: parser.Paths{
			"/pets": &parser.PathItem{
				Get: &parser.Operation{
					OperationID: "listPets",
					Responses: &parser.Responses{
						Codes: map[string]*parser.Response{
							"200": {
								Schema: &parser.Schema{
									Type: "array",
									Items: &parser.Schema{
										Ref: "#/definitions/Pet",
									},
								},
							},
						},
					},
				},
			},
		},
		Definitions: map[string]*parser.Schema{
			"Pet": {
				Type: "object",
			},
		},
	}

	tracker := buildRefTrackerOAS2(doc)

	t.Run("Pet definition referenced by listPets", func(t *testing.T) {
		ops := tracker.getOperationsForComponent("definitions.Pet")
		require.Len(t, ops, 1)
		assert.Equal(t, "listPets", ops[0].OperationID)
	})
}

func TestRefTrackerTransitiveRefs(t *testing.T) {
	// A -> B -> C: operation references A, which refs B, which refs C
	// All three should be tracked as used by the operation
	doc := &parser.OAS3Document{
		OpenAPI: "3.0.3",
		Paths: parser.Paths{
			"/test": &parser.PathItem{
				Get: &parser.Operation{
					OperationID: "testOp",
					Responses: &parser.Responses{
						Codes: map[string]*parser.Response{
							"200": {
								Content: map[string]*parser.MediaType{
									"application/json": {
										Schema: &parser.Schema{
											Ref: "#/components/schemas/A",
										},
									},
								},
							},
						},
					},
				},
			},
		},
		Components: &parser.Components{
			Schemas: map[string]*parser.Schema{
				"A": {
					Type: "object",
					Properties: map[string]*parser.Schema{
						"b": {Ref: "#/components/schemas/B"},
					},
				},
				"B": {
					Type: "object",
					Properties: map[string]*parser.Schema{
						"c": {Ref: "#/components/schemas/C"},
					},
				},
				"C": {
					Type: "object",
				},
			},
		},
	}

	tracker := buildRefTrackerOAS3(doc)

	// All three schemas should be tracked
	for _, schema := range []string{"A", "B", "C"} {
		t.Run("schema "+schema+" is tracked", func(t *testing.T) {
			ops := tracker.getOperationsForComponent("components.schemas." + schema)
			require.Len(t, ops, 1, "schema %s should have 1 operation", schema)
			assert.Equal(t, "testOp", ops[0].OperationID)
		})
	}
}

func TestRefTrackerCircularRefs(t *testing.T) {
	// A -> B -> A (circular)
	doc := &parser.OAS3Document{
		OpenAPI: "3.0.3",
		Paths: parser.Paths{
			"/test": &parser.PathItem{
				Get: &parser.Operation{
					OperationID: "testOp",
					Responses: &parser.Responses{
						Codes: map[string]*parser.Response{
							"200": {
								Content: map[string]*parser.MediaType{
									"application/json": {
										Schema: &parser.Schema{
											Ref: "#/components/schemas/A",
										},
									},
								},
							},
						},
					},
				},
			},
		},
		Components: &parser.Components{
			Schemas: map[string]*parser.Schema{
				"A": {
					Type: "object",
					Properties: map[string]*parser.Schema{
						"b": {Ref: "#/components/schemas/B"},
					},
				},
				"B": {
					Type: "object",
					Properties: map[string]*parser.Schema{
						"a": {Ref: "#/components/schemas/A"}, // circular
					},
				},
			},
		},
	}

	// Should not hang or panic
	tracker := buildRefTrackerOAS3(doc)

	// Both schemas should be tracked
	opsA := tracker.getOperationsForComponent("components.schemas.A")
	opsB := tracker.getOperationsForComponent("components.schemas.B")
	assert.Len(t, opsA, 1)
	assert.Len(t, opsB, 1)
}

func TestRefTrackerWebhooks(t *testing.T) {
	// Create an OAS 3.1 document with webhooks
	doc := &parser.OAS3Document{
		OpenAPI: "3.1.0",
		Webhooks: parser.Paths{
			"orderCreated": &parser.PathItem{
				Post: &parser.Operation{
					OperationID: "handleOrderCreated",
					RequestBody: &parser.RequestBody{
						Content: map[string]*parser.MediaType{
							"application/json": {
								Schema: &parser.Schema{
									Ref: "#/components/schemas/Order",
								},
							},
						},
					},
				},
			},
		},
		Components: &parser.Components{
			Schemas: map[string]*parser.Schema{
				"Order": {
					Type: "object",
					Properties: map[string]*parser.Schema{
						"id": {Type: "string"},
					},
				},
			},
		},
	}

	tracker := buildRefTrackerOAS3(doc)

	t.Run("webhook schema is tracked", func(t *testing.T) {
		ops := tracker.getOperationsForComponent("components.schemas.Order")
		require.Len(t, ops, 1)
		assert.Equal(t, "POST", ops[0].Method)
		assert.Equal(t, "orderCreated", ops[0].Path)
		assert.Equal(t, "handleOrderCreated", ops[0].OperationID)
		assert.True(t, ops[0].IsWebhook)
	})

	t.Run("webhook operation context from issue path", func(t *testing.T) {
		ctx := tracker.getOperationContext("webhooks.orderCreated.post.requestBody", doc)
		require.NotNil(t, ctx)
		assert.Equal(t, "POST", ctx.Method)
		assert.Equal(t, "orderCreated", ctx.Path)
		assert.Equal(t, "handleOrderCreated", ctx.OperationID)
		assert.True(t, ctx.IsWebhook)
	})

	t.Run("webhook path-level context", func(t *testing.T) {
		ctx := tracker.getOperationContext("webhooks.orderCreated.parameters", doc)
		require.NotNil(t, ctx)
		assert.Equal(t, "orderCreated", ctx.Path)
		assert.Empty(t, ctx.Method)
		assert.True(t, ctx.IsWebhook)
	})

	t.Run("component context shows webhook reference", func(t *testing.T) {
		ctx := tracker.getOperationContext("components.schemas.Order.properties.id", doc)
		require.NotNil(t, ctx)
		assert.True(t, ctx.IsReusableComponent)
		assert.True(t, ctx.IsWebhook)
		assert.Equal(t, "handleOrderCreated", ctx.OperationID)
	})
}

// TestRefTrackerComponentContextIsDeterministic pins which operation names a
// shared component. The tracker records operations in the order it ranges the
// document's maps, which Go randomizes, so taking the first one recorded gave
// a different operation, and so a different message, from one run to the next.
//
// The operation named is the lowest by: paths before webhooks, then path, then
// method. The webhook's name sorts below every path here, so only the
// paths-first rule keeps it from being named.
func TestRefTrackerComponentContextIsDeterministic(t *testing.T) {
	useShared := func(operationID string) *parser.Operation {
		return &parser.Operation{
			OperationID: operationID,
			RequestBody: &parser.RequestBody{
				Content: map[string]*parser.MediaType{
					"application/json": {Schema: &parser.Schema{Ref: "#/components/schemas/Shared"}},
				},
			},
		}
	}

	doc := &parser.OAS3Document{
		OpenAPI: "3.1.0",
		Paths: parser.Paths{
			"/b": &parser.PathItem{Get: useShared("bGet"), Put: useShared("bPut")},
			"/a": &parser.PathItem{Post: useShared("aPost"), Get: useShared("aGet"), Delete: useShared("aDelete")},
			"/c": &parser.PathItem{Get: useShared("cGet")},
		},
		Webhooks: map[string]*parser.PathItem{
			"!first": {Get: useShared("hookGet")},
		},
		Components: &parser.Components{
			Schemas: map[string]*parser.Schema{"Shared": {Type: "object"}},
		},
	}

	for range 200 {
		ctx := buildRefTrackerOAS3(doc).getComponentOperationContext("components.schemas.Shared")
		require.NotNil(t, ctx)
		require.Equal(t, "aDelete", ctx.OperationID, "the lowest path, then the lowest method, in every run")
		assert.Equal(t, "/a", ctx.Path)
		assert.False(t, ctx.IsWebhook)
		assert.Equal(t, 6, ctx.AdditionalRefs, "seven operations reference it and one is named")
	}
}

// TestRefTrackerCustomMethods covers the OAS 3.2 custom methods held under
// `additionalOperations`. The tracker has to record their operations, or a
// component only they use is called unused, and read a path that names them, or
// an error inside one loses its operation and is reported against the path alone.
func TestRefTrackerCustomMethods(t *testing.T) {
	useSchema := func(operationID, schema string) *parser.Operation {
		return &parser.Operation{
			OperationID: operationID,
			RequestBody: &parser.RequestBody{
				Content: map[string]*parser.MediaType{
					"application/json": {Schema: &parser.Schema{Ref: "#/components/schemas/" + schema}},
				},
			},
		}
	}

	doc := &parser.OAS3Document{
		OpenAPI: "3.2.0",
		Paths: parser.Paths{
			"/pets": &parser.PathItem{
				Get: useSchema("listPets", "Both"),
				AdditionalOperations: map[string]*parser.Operation{
					"PURGE": useSchema("purgePets", "Both"),
					"M":     useSchema("short", "Short"),
					"M.X":   useSchema("dotted", "Dotted"),
				},
			},
		},
		Webhooks: map[string]*parser.PathItem{
			"hook": {AdditionalOperations: map[string]*parser.Operation{"PURGE": useSchema("purgeHook", "Hooked")}},
		},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{
			"Both": {Type: "object"}, "Dotted": {Type: "object"}, "Hooked": {Type: "object"}, "Nothing": {Type: "object"}, "Short": {Type: "object"},
		}},
	}
	tracker := buildRefTrackerOAS3(doc)

	t.Run("an error inside a custom method keeps its operation", func(t *testing.T) {
		ctx := tracker.getOperationContext("paths./pets.additionalOperations.PURGE.parameters[0]", doc)
		require.NotNil(t, ctx)
		assert.Equal(t, "PURGE", ctx.Method)
		assert.Equal(t, "/pets", ctx.Path)
		assert.Equal(t, "purgePets", ctx.OperationID)
		assert.Equal(t, "(operationId: purgePets)", ctx.String())
	})

	t.Run("a method name that holds a dot is read whole, even beside its own prefix", func(t *testing.T) {
		// The item holds both "M" and "M.X", so "M.X.requestBody" begins with either.
		// The lookup ranges a map, so it is repeated to make a wrong choice show.
		for range 50 {
			ctx := tracker.getOperationContext("paths./pets.additionalOperations.M.X.requestBody", doc)
			require.NotNil(t, ctx)
			require.Equal(t, "M.X", ctx.Method)
			require.Equal(t, "dotted", ctx.OperationID)
		}

		short := tracker.getOperationContext("paths./pets.additionalOperations.M.requestBody", doc)
		require.NotNil(t, short)
		assert.Equal(t, "M", short.Method)
		assert.Equal(t, "short", short.OperationID)
	})

	t.Run("a custom method on a webhook", func(t *testing.T) {
		ctx := tracker.getOperationContext("webhooks.hook.additionalOperations.PURGE.requestBody", doc)
		require.NotNil(t, ctx)
		assert.True(t, ctx.IsWebhook)
		assert.Equal(t, "PURGE", ctx.Method)
		assert.Equal(t, "purgeHook", ctx.OperationID)
	})

	t.Run("additionalOperations with no method named is the path item", func(t *testing.T) {
		ctx := tracker.getOperationContext("paths./pets.additionalOperations", doc)
		require.NotNil(t, ctx)
		assert.Empty(t, ctx.Method)
		assert.Equal(t, "/pets", ctx.Path)
	})

	t.Run("a method the item does not hold is the path item", func(t *testing.T) {
		ctx := tracker.getOperationContext("paths./pets.additionalOperations.NOPE.requestBody", doc)
		require.NotNil(t, ctx)
		assert.Empty(t, ctx.Method)
	})

	t.Run("a component used only by a custom method is not unused", func(t *testing.T) {
		ctx := tracker.getOperationContext("components.schemas.Dotted", doc)
		require.NotNil(t, ctx)
		assert.NotEqual(t, -1, ctx.AdditionalRefs, "it is referenced by the M.X operation")
		assert.Equal(t, "dotted", ctx.OperationID)
		assert.Equal(t, "M.X", ctx.Method)
	})

	t.Run("a component used by a standard and a custom method counts both", func(t *testing.T) {
		ctx := tracker.getOperationContext("components.schemas.Both", doc)
		require.NotNil(t, ctx)
		assert.Equal(t, 1, ctx.AdditionalRefs, "two operations reference it, and one is named")
		assert.Equal(t, "listPets", ctx.OperationID, "the lowest by path then method, which is get before PURGE")
	})

	t.Run("a component nothing references is still unused", func(t *testing.T) {
		ctx := tracker.getOperationContext("components.schemas.Nothing", doc)
		require.NotNil(t, ctx)
		assert.Equal(t, -1, ctx.AdditionalRefs)
	})
}

// TestRefTrackerCustomMethodNamedLikeAStandardOne covers an additionalOperations
// entry whose name is also a standard method's. The tracker keys an operation by
// method and path, so the two have to stay apart: a shared key made it record the
// standard operation and drop the custom one, and read the standard operation's ID
// for an error inside the custom one.
func TestRefTrackerCustomMethodNamedLikeAStandardOne(t *testing.T) {
	use := func(operationID string) *parser.Operation {
		return &parser.Operation{
			OperationID: operationID,
			RequestBody: &parser.RequestBody{
				Content: map[string]*parser.MediaType{
					"application/json": {Schema: &parser.Schema{Ref: "#/components/schemas/Twin"}},
				},
			},
		}
	}
	doc := &parser.OAS3Document{
		OpenAPI: "3.2.0",
		Paths: parser.Paths{
			"/pets": &parser.PathItem{
				Get:                  use("stdGet"),
				AdditionalOperations: map[string]*parser.Operation{"GET": use("customGet")},
			},
			"/bare": &parser.PathItem{
				AdditionalOperations: map[string]*parser.Operation{"GET": use("bareCustomGet")},
			},
			"shared": &parser.PathItem{Get: use("pathShared")},
		},
		Webhooks: map[string]*parser.PathItem{
			"shared": {Get: use("hookShared")},
		},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{"Twin": {Type: "object"}}},
	}
	tracker := buildRefTrackerOAS3(doc)

	t.Run("both operations are recorded", func(t *testing.T) {
		ctx := tracker.getOperationContext("components.schemas.Twin", doc)
		require.NotNil(t, ctx)
		assert.Equal(t, 4, ctx.AdditionalRefs, "five operations reference it and one is named")
	})

	t.Run("an error inside the custom method reads the custom operation's ID", func(t *testing.T) {
		ctx := tracker.getOperationContext("paths./pets.additionalOperations.GET.requestBody", doc)
		require.NotNil(t, ctx)
		assert.Equal(t, "customGet", ctx.OperationID)
	})

	t.Run("and not the standard operation's ID, or none, when there is no standard one", func(t *testing.T) {
		ctx := tracker.getOperationContext("paths./bare.additionalOperations.GET.requestBody", doc)
		require.NotNil(t, ctx)
		assert.Equal(t, "bareCustomGet", ctx.OperationID)
	})

	t.Run("the standard operation is the one a shared component names", func(t *testing.T) {
		// Only /pets holds both, and the key they share is the same method and path.
		pets := &parser.OAS3Document{
			OpenAPI: "3.2.0",
			Paths: parser.Paths{"/pets": &parser.PathItem{
				AdditionalOperations: map[string]*parser.Operation{"GET": use("customGet")},
				Get:                  use("stdGet"),
			}},
			Components: &parser.Components{Schemas: map[string]*parser.Schema{"Twin": {Type: "object"}}},
		}
		for range 50 {
			ctx := buildRefTrackerOAS3(pets).getOperationContext("components.schemas.Twin", pets)
			require.NotNil(t, ctx)
			require.Equal(t, "stdGet", ctx.OperationID)
			require.Equal(t, 1, ctx.AdditionalRefs)
		}
	})

	t.Run("the standard operation still reads its own ID", func(t *testing.T) {
		ctx := tracker.getOperationContext("paths./pets.get.requestBody", doc)
		require.NotNil(t, ctx)
		assert.Equal(t, "stdGet", ctx.OperationID)
	})
}
