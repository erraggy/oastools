package builder

import (
	"net/http"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// addSchema is a test helper to add a schema directly to the builder's internal map
func (b *Builder) addSchema(name string, schema *parser.Schema) {
	b.schemas[name] = schema
}

func TestBuilder_DeduplicateSchemas_Empty(t *testing.T) {
	b := New(parser.OASVersion320)
	b.DeduplicateSchemas()

	assert.Len(t, b.schemaAliases, 0)
}

func TestBuilder_DeduplicateSchemas_Single(t *testing.T) {
	b := New(parser.OASVersion320)
	b.addSchema("User", &parser.Schema{Type: "object"})
	b.DeduplicateSchemas()

	assert.Len(t, b.schemas, 1)
	assert.Len(t, b.schemaAliases, 0)
}

func TestBuilder_DeduplicateSchemas_Duplicates(t *testing.T) {
	b := New(parser.OASVersion320)

	// Add identical schemas with different names
	b.addSchema("Address", &parser.Schema{
		Type: "object",
		Properties: map[string]*parser.Schema{
			"street": {Type: "string"},
			"city":   {Type: "string"},
		},
		Required: []string{"street", "city"},
	})
	b.addSchema("Location", &parser.Schema{
		Type: "object",
		Properties: map[string]*parser.Schema{
			"street": {Type: "string"},
			"city":   {Type: "string"},
		},
		Required: []string{"street", "city"},
	})

	b.DeduplicateSchemas()

	// Should have 1 canonical schema (Address, alphabetically first)
	assert.Len(t, b.schemas, 1)
	assert.Contains(t, b.schemas, "Address", "Expected Address to be canonical (alphabetically first)")

	// Should have 1 alias
	assert.Len(t, b.schemaAliases, 1)
	assert.Equal(t, "Address", b.schemaAliases["Location"])
}

func TestBuilder_DeduplicateSchemas_NoDuplicates(t *testing.T) {
	b := New(parser.OASVersion320)

	b.addSchema("User", &parser.Schema{Type: "object"})
	b.addSchema("Address", &parser.Schema{Type: "string"})
	b.addSchema("Age", &parser.Schema{Type: "integer"})

	b.DeduplicateSchemas()

	assert.Len(t, b.schemas, 3)
	assert.Len(t, b.schemaAliases, 0)
}

func TestBuilder_WithSemanticDeduplication_OAS3(t *testing.T) {
	b := New(parser.OASVersion320, WithSemanticDeduplication(true)).SetTitle("Test API").SetVersion("1.0.0")

	// Add identical schemas
	b.addSchema("Address", &parser.Schema{
		Type: "object",
		Properties: map[string]*parser.Schema{
			"name": {Type: "string"},
		},
	})
	b.addSchema("Location", &parser.Schema{
		Type: "object",
		Properties: map[string]*parser.Schema{
			"name": {Type: "string"},
		},
	})

	// Add a reference to Location
	b.addSchema("Order", &parser.Schema{
		Type: "object",
		Properties: map[string]*parser.Schema{
			"shipTo": {Ref: "#/components/schemas/Location"},
		},
	})

	doc, err := b.BuildOAS3()
	require.NoError(t, err)

	// Should have 2 schemas (Address canonical, Order)
	assert.Len(t, doc.Components.Schemas, 2)

	// Check that Order's reference was rewritten to Address
	orderSchema := doc.Components.Schemas["Order"]
	shipToRef := orderSchema.Properties["shipTo"].Ref
	expectedRef := "#/components/schemas/Address"
	assert.Equal(t, expectedRef, shipToRef)
}

func TestBuilder_WithSemanticDeduplication_OAS2(t *testing.T) {
	b := New(parser.OASVersion20, WithSemanticDeduplication(true)).SetTitle("Test API").SetVersion("1.0.0")

	// Add identical schemas
	b.addSchema("Address", &parser.Schema{
		Type: "object",
		Properties: map[string]*parser.Schema{
			"name": {Type: "string"},
		},
	})
	b.addSchema("Location", &parser.Schema{
		Type: "object",
		Properties: map[string]*parser.Schema{
			"name": {Type: "string"},
		},
	})

	// Add a reference to Location
	b.addSchema("Order", &parser.Schema{
		Type: "object",
		Properties: map[string]*parser.Schema{
			"shipTo": {Ref: "#/definitions/Location"},
		},
	})

	doc, err := b.BuildOAS2()
	require.NoError(t, err)

	// Should have 2 definitions (Address canonical, Order)
	assert.Len(t, doc.Definitions, 2)

	// Check that Order's reference was rewritten to Address
	orderSchema := doc.Definitions["Order"]
	shipToRef := orderSchema.Properties["shipTo"].Ref
	expectedRef := "#/definitions/Address"
	assert.Equal(t, expectedRef, shipToRef)
}

func TestBuilder_WithSemanticDeduplication_Disabled(t *testing.T) {
	// Default behavior: deduplication disabled
	b := New(parser.OASVersion320).SetTitle("Test API").SetVersion("1.0.0")

	b.addSchema("Address", &parser.Schema{Type: "object"})
	b.addSchema("Location", &parser.Schema{Type: "object"})

	doc, err := b.BuildOAS3()
	require.NoError(t, err)

	// Should have both schemas (no dedup)
	assert.Len(t, doc.Components.Schemas, 2)
}

func TestBuilder_DeduplicateSchemas_MetadataPreserved(t *testing.T) {
	// Regression for issue #363: under the strict equivalence default, the
	// builder must not consolidate schemas that differ in documentation.
	// Doing so would replace the surviving canonical schema's docs at every
	// reference site, producing misleading API documentation.
	b := New(parser.OASVersion320, WithSemanticDeduplication(true)).SetTitle("Test API").SetVersion("1.0.0")

	b.addSchema("Address", &parser.Schema{
		Type:        "object",
		Title:       "An Address",
		Description: "Represents a physical address",
		Properties: map[string]*parser.Schema{
			"street": {Type: "string"},
		},
	})
	b.addSchema("Location", &parser.Schema{
		Type:        "object",
		Title:       "A Location",
		Description: "A place on earth",
		Properties: map[string]*parser.Schema{
			"street": {Type: "string"},
		},
	})

	doc, err := b.BuildOAS3()
	require.NoError(t, err)

	// Both schemas must survive because their documentation differs.
	assert.Len(t, doc.Components.Schemas, 2,
		"strict equivalence should preserve schemas with divergent metadata")
	assert.Equal(t, "An Address", doc.Components.Schemas["Address"].Title)
	assert.Equal(t, "A Location", doc.Components.Schemas["Location"].Title)
}

func TestBuilder_DeduplicateSchemas_MultipleGroups(t *testing.T) {
	b := New(parser.OASVersion320, WithSemanticDeduplication(true)).SetTitle("Test API").SetVersion("1.0.0")

	// Group 1: objects with name property
	b.addSchema("Address", &parser.Schema{
		Type:       "object",
		Properties: map[string]*parser.Schema{"name": {Type: "string"}},
	})
	b.addSchema("Location", &parser.Schema{
		Type:       "object",
		Properties: map[string]*parser.Schema{"name": {Type: "string"}},
	})

	// Group 2: simple strings
	b.addSchema("Name", &parser.Schema{Type: "string"})
	b.addSchema("Title", &parser.Schema{Type: "string"})

	// Unique schema
	b.addSchema("Age", &parser.Schema{Type: "integer"})

	doc, err := b.BuildOAS3()
	require.NoError(t, err)

	// Should have 3 schemas: Address (canonical), Age (unique), Name (canonical)
	assert.Len(t, doc.Components.Schemas, 3)

	// Verify canonical names
	assert.Contains(t, doc.Components.Schemas, "Address", "Expected Address to be canonical")
	assert.Contains(t, doc.Components.Schemas, "Name", "Expected Name to be canonical")
	assert.Contains(t, doc.Components.Schemas, "Age", "Expected Age to be present")
}

func TestBuilder_DeduplicateSchemas_NestedReferences(t *testing.T) {
	b := New(parser.OASVersion320, WithSemanticDeduplication(true)).SetTitle("Test API").SetVersion("1.0.0")

	// Add identical schemas
	b.addSchema("Address", &parser.Schema{
		Type:       "object",
		Properties: map[string]*parser.Schema{"street": {Type: "string"}},
	})
	b.addSchema("Location", &parser.Schema{
		Type:       "object",
		Properties: map[string]*parser.Schema{"street": {Type: "string"}},
	})

	// Add schema with nested reference to Location
	b.addSchema("Person", &parser.Schema{
		Type: "object",
		Properties: map[string]*parser.Schema{
			"home": {Ref: "#/components/schemas/Location"},
			"work": {Ref: "#/components/schemas/Location"},
		},
	})

	// Add allOf reference
	b.addSchema("Employee", &parser.Schema{
		AllOf: []*parser.Schema{
			{Ref: "#/components/schemas/Person"},
			{
				Type: "object",
				Properties: map[string]*parser.Schema{
					"office": {Ref: "#/components/schemas/Location"},
				},
			},
		},
	})

	doc, err := b.BuildOAS3()
	require.NoError(t, err)

	// Verify all Location refs are rewritten to Address
	person := doc.Components.Schemas["Person"]
	assert.Equal(t, "#/components/schemas/Address", person.Properties["home"].Ref)
	assert.Equal(t, "#/components/schemas/Address", person.Properties["work"].Ref)

	employee := doc.Components.Schemas["Employee"]
	officeRef := employee.AllOf[1].Properties["office"].Ref
	assert.Equal(t, "#/components/schemas/Address", officeRef)
}

func TestBuilder_DeduplicateSchemas_ManualCall(t *testing.T) {
	// Test calling DeduplicateSchemas manually (without option)
	b := New(parser.OASVersion320).SetTitle("Test API").SetVersion("1.0.0")

	b.addSchema("Address", &parser.Schema{Type: "object"})
	b.addSchema("Location", &parser.Schema{Type: "object"})

	// Manually call deduplication
	b.DeduplicateSchemas()

	// Verify aliases are set
	assert.Len(t, b.schemaAliases, 1)

	// Build should use the aliases for rewriting
	doc, err := b.BuildOAS3()
	require.NoError(t, err)

	assert.Len(t, doc.Components.Schemas, 1)
}

// address is the shape two names can share while still meaning different
// things.
func addressSchema() *parser.Schema {
	return &parser.Schema{
		Type:     "object",
		Required: []string{"street", "city"},
		Properties: map[string]*parser.Schema{
			"street": {Type: "string"},
			"city":   {Type: "string"},
		},
	}
}

// A schema referencing two same-shaped names is distinguishing them, so
// consolidating the two would leave a shipment's origin as its destination.
func TestBuilder_DeduplicateSchemas_KeepsNamesASchemaDistinguishes(t *testing.T) {
	b := New(parser.OASVersion320)
	b.addSchema("Shipment", &parser.Schema{
		Type:     "object",
		Required: []string{"shippedFrom", "shippedTo"},
		Properties: map[string]*parser.Schema{
			"shippedFrom": {Ref: "#/components/schemas/OriginAddress"},
			"shippedTo":   {Ref: "#/components/schemas/DestinationAddress"},
		},
	})
	b.addSchema("OriginAddress", addressSchema())
	b.addSchema("DestinationAddress", addressSchema())

	b.DeduplicateSchemas()

	assert.Len(t, b.schemas, 3)
	assert.Contains(t, b.schemas, "OriginAddress")
	assert.Contains(t, b.schemas, "DestinationAddress")
	assert.Empty(t, b.schemaAliases, "neither address was consolidated")
}

// The parent does not have to be a component: an operation's inline schema
// distinguishes the two names just as a declared one does.
func TestBuilder_DeduplicateSchemas_KeepsNamesAnInlineSchemaDistinguishes(t *testing.T) {
	b := New(parser.OASVersion320)
	b.addSchema("OriginAddress", addressSchema())
	b.addSchema("DestinationAddress", addressSchema())
	b.paths["/shipments"] = &parser.PathItem{Get: &parser.Operation{
		OperationID: "getShipment",
		Responses: &parser.Responses{Codes: map[string]*parser.Response{
			"200": {
				Description: "ok",
				Content: map[string]*parser.MediaType{
					"application/json": {Schema: &parser.Schema{
						Type: "object",
						Properties: map[string]*parser.Schema{
							"shippedFrom": {Ref: "#/components/schemas/OriginAddress"},
							"shippedTo":   {Ref: "#/components/schemas/DestinationAddress"},
						},
					}},
				},
			},
		}},
	}}

	b.DeduplicateSchemas()

	assert.Len(t, b.schemas, 2)
	assert.Empty(t, b.schemaAliases, "neither address was consolidated")
}

// Two same-shaped names that no single schema references together are what
// deduplication is for, and they still consolidate.
func TestBuilder_DeduplicateSchemas_MergesNamesNothingReferencesTogether(t *testing.T) {
	b := New(parser.OASVersion320)
	b.addSchema("Address", addressSchema())
	b.addSchema("Location", addressSchema())

	b.DeduplicateSchemas()

	assert.Len(t, b.schemas, 1)
	assert.Equal(t, "Address", b.schemaAliases["Location"])
}

// OAS 2.0 spells references at #/definitions, and reads the schemas from a
// different place in the snapshot, so it is checked on its own.
func TestBuilder_DeduplicateSchemas_KeepsNamesASchemaDistinguishes_OAS2(t *testing.T) {
	b := New(parser.OASVersion20)
	b.addSchema("Shipment", &parser.Schema{
		Type:     "object",
		Required: []string{"shippedFrom", "shippedTo"},
		Properties: map[string]*parser.Schema{
			"shippedFrom": {Ref: "#/definitions/OriginAddress"},
			"shippedTo":   {Ref: "#/definitions/DestinationAddress"},
		},
	})
	b.addSchema("OriginAddress", addressSchema())
	b.addSchema("DestinationAddress", addressSchema())

	b.DeduplicateSchemas()

	assert.Len(t, b.schemas, 3)
	assert.Empty(t, b.schemaAliases)
}

// TestBuilder_DeduplicateSchemas_ParentReferencesBoth covers the rule that a
// name's meaning can come from where it is referenced rather than from its
// shape. Order tells its two address fields apart only by the names they
// reference, so consolidating those names would leave both fields pointing at
// one schema (#501).
func TestBuilder_DeduplicateSchemas_ParentReferencesBoth(t *testing.T) {
	address := func() *parser.Schema {
		return &parser.Schema{
			Type:       "object",
			Properties: map[string]*parser.Schema{"street": {Type: "string"}},
		}
	}

	b := New(parser.OASVersion320, WithSemanticDeduplication(true)).SetTitle("Test API").SetVersion("1.0.0")
	b.addSchema("Address", address())
	b.addSchema("ShippingAddress", address())
	b.addSchema("Order", &parser.Schema{
		Type: "object",
		Properties: map[string]*parser.Schema{
			"billTo": {Ref: "#/components/schemas/Address"},
			"shipTo": {Ref: "#/components/schemas/ShippingAddress"},
		},
	})

	doc, err := b.BuildOAS3()
	require.NoError(t, err)

	assert.Len(t, doc.Components.Schemas, 3, "Order references both names, so both survive")
	assert.Contains(t, doc.Components.Schemas, "Address")
	assert.Contains(t, doc.Components.Schemas, "ShippingAddress")

	order := doc.Components.Schemas["Order"]
	assert.Equal(t, "#/components/schemas/Address", order.Properties["billTo"].Ref)
	assert.Equal(t, "#/components/schemas/ShippingAddress", order.Properties["shipTo"].Ref)
	assert.Empty(t, b.schemaAliases)
}

// TestBuilder_DeduplicateSchemas_UnreferencedTogetherStillMerges is the other
// half of the rule: holding two names apart does not exempt a third equivalent
// name that shares a schema tree with neither of them.
func TestBuilder_DeduplicateSchemas_UnreferencedTogetherStillMerges(t *testing.T) {
	address := func() *parser.Schema {
		return &parser.Schema{
			Type:       "object",
			Properties: map[string]*parser.Schema{"street": {Type: "string"}},
		}
	}

	b := New(parser.OASVersion320, WithSemanticDeduplication(true)).SetTitle("Test API").SetVersion("1.0.0")
	b.addSchema("Address", address())
	b.addSchema("ShippingAddress", address())
	b.addSchema("WarehouseAddress", address())
	b.addSchema("Order", &parser.Schema{
		Type: "object",
		Properties: map[string]*parser.Schema{
			"billTo": {Ref: "#/components/schemas/Address"},
			"shipTo": {Ref: "#/components/schemas/ShippingAddress"},
		},
	})
	b.addSchema("Warehouse", &parser.Schema{
		Type: "object",
		Properties: map[string]*parser.Schema{
			"located": {Ref: "#/components/schemas/WarehouseAddress"},
		},
	})

	doc, err := b.BuildOAS3()
	require.NoError(t, err)

	// WarehouseAddress shares a tree with neither of the others, so it joins
	// one of them and five schemas come out as four.
	assert.Len(t, doc.Components.Schemas, 4)
	assert.Contains(t, doc.Components.Schemas, "Address")
	assert.Contains(t, doc.Components.Schemas, "ShippingAddress")
	assert.NotContains(t, doc.Components.Schemas, "WarehouseAddress")

	// The part that absorbed it is the one the split settled on first, so
	// Warehouse now reaches the name that part kept.
	warehouse := doc.Components.Schemas["Warehouse"]
	assert.Equal(t, "#/components/schemas/Address", warehouse.Properties["located"].Ref)

	order := doc.Components.Schemas["Order"]
	assert.Equal(t, "#/components/schemas/Address", order.Properties["billTo"].Ref)
	assert.Equal(t, "#/components/schemas/ShippingAddress", order.Properties["shipTo"].Ref)
}

// Two OAS 2.0 schemas that differ only in an extension the builder writes for a
// keyword OAS 2.0 lacks are different schemas.
func TestBuilder_WithSemanticDeduplication_OAS2KeepsExtensionsApart(t *testing.T) {
	type Plain struct {
		F string  `json:"f"`
		G *string `json:"g,omitempty"`
	}
	type Marked struct {
		F string  `json:"f" oas:"writeOnly=true"`
		G *string `json:"g,omitempty"`
	}
	type Required struct {
		F string `json:"f"`
		G string `json:"g,omitempty"`
	}

	b := New(parser.OASVersion20, WithSemanticDeduplication(true)).SetTitle("t").SetVersion("1")
	b.AddOperation(http.MethodGet, "/a", WithResponse(http.StatusOK, Plain{}))
	b.AddOperation(http.MethodGet, "/b", WithResponse(http.StatusOK, Marked{}))
	b.AddOperation(http.MethodGet, "/c", WithResponse(http.StatusOK, Required{}))

	doc, err := b.BuildOAS2()
	require.NoError(t, err)
	assert.Len(t, doc.Definitions, 3)
}

// A schema that is only a $ref is not an empty one: two with the same target are
// one schema, and {} still equals nothing (#742).
func TestBuilder_DeduplicateSchemas_Aliases(t *testing.T) {
	b := New(parser.OASVersion320)
	b.addSchema("User", &parser.Schema{Type: "object"})
	b.addSchema("Order", &parser.Schema{Type: "array"})
	b.addSchema("Author", &parser.Schema{Ref: "#/components/schemas/User"})
	b.addSchema("Editor", &parser.Schema{Ref: "#/components/schemas/User"})
	b.addSchema("Item", &parser.Schema{Ref: "#/components/schemas/Order"})
	b.addSchema("AnyA", &parser.Schema{})
	b.addSchema("AnyB", &parser.Schema{})

	b.DeduplicateSchemas()

	assert.Equal(t, map[string]string{"Editor": "Author"}, b.schemaAliases)
}
