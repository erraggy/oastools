package joiner_test

import (
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/erraggy/oastools/joiner"
	"github.com/erraggy/oastools/parser"
)

// Example demonstrates basic usage of the joiner to combine two OpenAPI specifications.
func Example() {
	outputPath := filepath.Join(os.TempDir(), "joined-example.yaml")
	defer func() { _ = os.Remove(outputPath) }()
	config := joiner.DefaultConfig()
	j := joiner.New(config)
	result, err := j.Join([]string{
		"../testdata/join-base-3.0.yaml",
		"../testdata/join-extension-3.0.yaml",
	})
	if err != nil {
		log.Fatalf("failed to join: %v", err)
	}
	err = j.WriteResult(result, outputPath)
	if err != nil {
		log.Fatalf("failed to write result: %v", err)
	}
	fmt.Printf("Version: %s\n", result.Version)
	for _, warning := range result.Warnings {
		fmt.Println("Warning:", warning)
	}
	// Output:
	// Version: 3.0.3
	// Warning: the documents name different servers, so each document's servers are stated on its own path items and the joined document has none of its own
}

// Example_customStrategies demonstrates using custom collision strategies for different component types.
func Example_customStrategies() {
	outputPath := filepath.Join(os.TempDir(), "joined-custom.yaml")
	defer func() { _ = os.Remove(outputPath) }()
	config := joiner.JoinerConfig{
		DefaultStrategy:   joiner.StrategyFailOnCollision,
		PathStrategy:      joiner.StrategyFailOnPaths,
		SchemaStrategy:    joiner.StrategyAcceptLeft,
		ComponentStrategy: joiner.StrategyAcceptRight,
		DeduplicateTags:   true,
		MergeArrays:       true,
	}
	j := joiner.New(config)
	result, err := j.Join([]string{
		"../testdata/join-base-3.0.yaml",
		"../testdata/join-extension-3.0.yaml",
	})
	if err != nil {
		log.Fatalf("failed to join: %v", err)
	}
	err = j.WriteResult(result, outputPath)
	if err != nil {
		log.Fatalf("failed to write result: %v", err)
	}
	fmt.Printf("Joined successfully\n")
	fmt.Printf("Collisions resolved: %d\n", result.CollisionCount)
	// Output:
	// Joined successfully
	// Collisions resolved: 0
}

// Example_semanticDeduplication demonstrates automatic consolidation of identical schemas
// across multiple OpenAPI documents. When documents share structurally identical schemas
// (even if named differently), semantic deduplication identifies these duplicates and
// consolidates them to a single canonical schema.
func Example_semanticDeduplication() {
	outputPath := filepath.Join(os.TempDir(), "joined-dedup.yaml")
	defer func() { _ = os.Remove(outputPath) }()

	// Enable semantic deduplication in the joiner configuration
	config := joiner.JoinerConfig{
		DefaultStrategy:       joiner.StrategyAcceptLeft,
		SemanticDeduplication: true,   // Enable schema deduplication
		EquivalenceMode:       "deep", // Use deep structural comparison
		DeduplicateTags:       true,
		MergeArrays:           true,
	}

	j := joiner.New(config)
	result, err := j.Join([]string{
		"../testdata/join-base-3.0.yaml",
		"../testdata/join-extension-3.0.yaml",
	})
	if err != nil {
		log.Fatalf("failed to join: %v", err)
	}

	err = j.WriteResult(result, outputPath)
	if err != nil {
		log.Fatalf("failed to write result: %v", err)
	}

	// Semantic deduplication identifies structurally equivalent schemas
	// across documents and consolidates them, reducing duplication in the
	// merged output. No rename runs here, so the consolidated schema keeps
	// the alphabetically first of the equivalent names. See
	// Example_deduplicationCanonicalName for what happens when a rename has
	// invented a name to choose between.
	fmt.Printf("Joined successfully\n")
	fmt.Printf("Version: %s\n", result.Version)
	// Output:
	// Joined successfully
	// Version: 3.0.3
}

// Example_equivalenceDocs demonstrates controlling whether title, description,
// example, and examples participate in semantic-dedup equivalence comparison.
// The default ("include") is strict: schemas with differing docs are preserved
// as separate schemas. Use "ignore" to restore the legacy loose behavior.
func Example_equivalenceDocs() {
	outputPath := filepath.Join(os.TempDir(), "joined-dedup-loose.yaml")
	defer func() { _ = os.Remove(outputPath) }()

	// Opt in to loose equivalence: schemas differing only in docs are merged.
	// The surviving canonical schema's docs replace docs at every $ref site.
	config := joiner.JoinerConfig{
		DefaultStrategy:       joiner.StrategyAcceptLeft,
		SemanticDeduplication: true,
		EquivalenceMode:       "deep",
		EquivalenceDocs:       "ignore", // legacy loose behavior
		DeduplicateTags:       true,
		MergeArrays:           true,
	}

	j := joiner.New(config)
	result, err := j.Join([]string{
		"../testdata/join-base-3.0.yaml",
		"../testdata/join-extension-3.0.yaml",
	})
	if err != nil {
		log.Fatalf("failed to join: %v", err)
	}

	err = j.WriteResult(result, outputPath)
	if err != nil {
		log.Fatalf("failed to write result: %v", err)
	}

	fmt.Printf("Joined successfully\n")
	fmt.Printf("Version: %s\n", result.Version)
	// Output:
	// Joined successfully
	// Version: 3.0.3
}

// Example_deduplicationCanonicalName demonstrates which name an equivalence
// group keeps when a collision rename and semantic deduplication both run.
// A rename produces an alias such as "Api_Category"; semantic deduplication
// then finds that alias equivalent to the "Category" both documents declared
// and keeps the declared name, whatever the two sort like.
func Example_deduplicationCanonicalName() {
	catalogSpec := []byte(`openapi: "3.0.0"
info:
  title: Catalog API
  version: "1.0"
paths:
  /catalog/categories:
    get:
      responses:
        '200':
          description: OK
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Category'
components:
  schemas:
    Category:
      type: object
      properties:
        id:
          type: integer
        name:
          type: string
`)

	storeSpec := []byte(`openapi: "3.0.0"
info:
  title: Store API
  version: "1.0"
paths:
  /store/categories:
    get:
      responses:
        '200':
          description: OK
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Category'
components:
  schemas:
    Category:
      type: object
      properties:
        id:
          type: integer
        name:
          type: string
`)

	catalog, err := parser.ParseWithOptions(parser.WithBytes(catalogSpec))
	if err != nil {
		log.Fatal(err)
	}
	store, err := parser.ParseWithOptions(parser.WithBytes(storeSpec))
	if err != nil {
		log.Fatal(err)
	}

	result, err := joiner.JoinWithOptions(
		joiner.WithParsed(*catalog, *store),
		joiner.WithSchemaStrategy(joiner.StrategyRenameRight),
		// Every alias this template produces sorts before the name it came
		// from, so alphabetical order alone would pick the alias.
		joiner.WithRenameTemplate("Api_{{.Name}}"),
		joiner.WithSemanticDeduplication(true),
		joiner.WithEquivalenceMode("deep"),
	)
	if err != nil {
		log.Fatal(err)
	}

	doc := result.Document.(*parser.OAS3Document)
	names := slices.Sorted(maps.Keys(doc.Components.Schemas))

	// "Api_Category" is gone: the name both documents wrote survives.
	fmt.Printf("Schemas: %v\n", names)
	// Output:
	// Schemas: [Category]
}

// Example_deduplicationPointerMode demonstrates DeduplicationModePointer. Two
// documents describe one shape under names each of them declared, so the
// default would delete one of them. Here it stays, as a $ref to the survivor.
func Example_deduplicationPointerMode() {
	catalogSpec := []byte(`openapi: "3.0.0"
info:
  title: Catalog API
  version: "1.0"
paths:
  /catalog/categories:
    get:
      responses:
        '200':
          description: OK
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Category'
components:
  schemas:
    Category:
      type: object
      properties:
        id:
          type: integer
        name:
          type: string
`)

	storeSpec := []byte(`openapi: "3.0.0"
info:
  title: Store API
  version: "1.0"
paths:
  /store/groups:
    get:
      responses:
        '200':
          description: OK
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/ProductGroup'
components:
  schemas:
    ProductGroup:
      type: object
      properties:
        id:
          type: integer
        name:
          type: string
`)

	catalog, err := parser.ParseWithOptions(parser.WithBytes(catalogSpec))
	if err != nil {
		log.Fatal(err)
	}
	store, err := parser.ParseWithOptions(parser.WithBytes(storeSpec))
	if err != nil {
		log.Fatal(err)
	}

	result, err := joiner.JoinWithOptions(
		joiner.WithParsed(*catalog, *store),
		joiner.WithSemanticDeduplication(true),
		joiner.WithEquivalenceMode("deep"),
		joiner.WithDeduplicationMode(joiner.DeduplicationModePointer),
	)
	if err != nil {
		log.Fatal(err)
	}

	doc := result.Document.(*parser.OAS3Document)
	names := slices.Sorted(maps.Keys(doc.Components.Schemas))
	fmt.Printf("Schemas: %v\n", names)
	fmt.Printf("ProductGroup: $ref %s\n", doc.Components.Schemas["ProductGroup"].Ref)
	// Output:
	// Schemas: [Category ProductGroup]
	// ProductGroup: $ref #/components/schemas/Category
}

// Example_operationContext demonstrates operation-aware schema renaming.
// When OperationContext is enabled, the joiner traces schemas back to their
// originating operations, allowing rename templates to use fields like
// OperationID, Path, Method, and Tags.
func Example_operationContext() {
	// Join two specs that both define a "Response" schema.
	// Without operation context, collisions are resolved using Source/Index.
	// With operation context, we can use operationId for meaningful names.
	result, err := joiner.JoinWithOptions(
		joiner.WithFilePaths(
			"../testdata/join-operation-context-users-3.0.yaml",
			"../testdata/join-operation-context-orders-3.0.yaml",
		),
		joiner.WithOperationContext(true),
		joiner.WithSchemaStrategy(joiner.StrategyRenameRight),
		// Template uses OperationID with PascalCase conversion
		joiner.WithRenameTemplate("{{.OperationID | pascalCase}}{{.Name}}"),
	)
	if err != nil {
		log.Fatalf("failed to join: %v", err)
	}

	// The colliding "Response" schema from the orders API is renamed using
	// the operationId "createOrder" -> "CreateOrderResponse"
	fmt.Printf("Collisions resolved: %d\n", result.CollisionCount)
	fmt.Printf("Version: %s\n", result.Version)
	// Output:
	// Collisions resolved: 1
	// Version: 3.0.0
}

// Example_templateFunctions demonstrates the template functions available
// for operation-aware renaming: pathResource, pathClean, case conversions,
// and fallback functions like default and coalesce.
func Example_templateFunctions() {
	// Template using pathResource to extract "orders" from "/orders"
	// and pascalCase to convert it to "Orders"
	result, err := joiner.JoinWithOptions(
		joiner.WithFilePaths(
			"../testdata/join-operation-context-users-3.0.yaml",
			"../testdata/join-operation-context-orders-3.0.yaml",
		),
		joiner.WithOperationContext(true),
		joiner.WithSchemaStrategy(joiner.StrategyRenameRight),
		// pathResource extracts the first path segment (e.g., "/orders" -> "orders")
		// pascalCase converts to PascalCase (e.g., "orders" -> "Orders")
		joiner.WithRenameTemplate("{{pathResource .Path | pascalCase}}{{.Name}}"),
	)
	if err != nil {
		log.Fatalf("failed to join: %v", err)
	}

	// The colliding "Response" schema from /orders becomes "OrdersResponse"
	fmt.Printf("Collisions resolved: %d\n", result.CollisionCount)
	fmt.Printf("Version: %s\n", result.Version)
	// Output:
	// Collisions resolved: 1
	// Version: 3.0.0
}

// Example_preParsedSourceNames demonstrates setting meaningful source names
// when joining pre-parsed documents. This is the recommended workflow for
// high-performance joining (150x faster than file-based joining) while
// maintaining clear collision reports.
func Example_preParsedSourceNames() {
	// Simulate fetching API specs from multiple microservices
	// In practice, these would come from HTTP endpoints or a database
	usersSpec := []byte(`openapi: "3.0.0"
info:
  title: Users API
  version: "1.0"
paths:
  /users:
    get:
      summary: List users
      responses:
        '200':
          description: OK
`)

	ordersSpec := []byte(`openapi: "3.0.0"
info:
  title: Orders API
  version: "1.0"
paths:
  /orders:
    get:
      summary: List orders
      responses:
        '200':
          description: OK
`)

	// Parse each spec with a meaningful source name
	usersResult, err := parser.ParseWithOptions(
		parser.WithBytes(usersSpec),
		parser.WithSourceName("users-api"), // Set meaningful name
	)
	if err != nil {
		log.Fatal(err)
	}

	ordersResult, err := parser.ParseWithOptions(
		parser.WithBytes(ordersSpec),
		parser.WithSourceName("orders-api"), // Set meaningful name
	)
	if err != nil {
		log.Fatal(err)
	}

	// Join pre-parsed documents (150x faster than file-based)
	j := joiner.New(joiner.DefaultConfig())
	result, err := j.JoinParsed([]parser.ParseResult{*usersResult, *ordersResult})
	if err != nil {
		log.Fatal(err)
	}

	// Collision reports now show "users-api vs orders-api" instead of
	// "ParseBytes.yaml vs ParseBytes.yaml"
	fmt.Printf("Joined successfully\n")
	fmt.Printf("Version: %s\n", result.Version)
	fmt.Printf("Warnings: %d\n", len(result.Warnings))
	// Output:
	// Joined successfully
	// Version: 3.0.0
	// Warnings: 0
}

// Example_toParseResult demonstrates using ToParseResult() to chain joiner
// output with other packages like validator, fixer, converter, or differ.
func Example_toParseResult() {
	// Join two OpenAPI specifications
	joinResult, err := joiner.JoinWithOptions(
		joiner.WithFilePaths(
			"../testdata/join-base-3.0.yaml",
			"../testdata/join-extension-3.0.yaml",
		),
	)
	if err != nil {
		log.Fatal(err)
	}

	// Convert to ParseResult for use with validator, fixer, differ, etc.
	parseResult := joinResult.ToParseResult()

	// The ParseResult can now be used with other packages:
	// - validator.ValidateParsed(*parseResult)
	// - fixer.FixParsed(*parseResult)
	// - differ.DiffParsed(*baseResult, *parseResult)
	// - converter.ConvertParsed(*parseResult, "3.1.0")

	fmt.Printf("Source: %s\n", parseResult.SourcePath)
	fmt.Printf("Version: %s\n", parseResult.Version)
	fmt.Printf("Has document: %v\n", parseResult.Document != nil)
	// Output:
	// Source: ../testdata/join-base-3.0.yaml
	// Version: 3.0.3
	// Has document: true
}

// Example_primaryOperationPolicy demonstrates how to select which operation
// provides the primary context when a schema is referenced by multiple operations.
// PolicyMostSpecific prefers operations with operationId over those without.
func Example_primaryOperationPolicy() {
	// When a schema is referenced by multiple operations, the policy determines
	// which operation's context is used for the primary fields (Path, Method,
	// OperationID). PolicyMostSpecific chooses the operation with the richest
	// metadata: first preferring those with operationId, then those with tags.
	result, err := joiner.JoinWithOptions(
		joiner.WithFilePaths(
			"../testdata/join-operation-context-users-3.0.yaml",
			"../testdata/join-operation-context-orders-3.0.yaml",
		),
		joiner.WithOperationContext(true),
		joiner.WithPrimaryOperationPolicy(joiner.PolicyMostSpecific),
		joiner.WithSchemaStrategy(joiner.StrategyRenameRight),
		// Use operationId if available; fallback to path resource
		joiner.WithRenameTemplate("{{coalesce .OperationID (pathResource .Path) .Source | pascalCase}}{{.Name}}"),
	)
	if err != nil {
		log.Fatalf("failed to join: %v", err)
	}

	// With PolicyMostSpecific, operations with operationId are preferred
	fmt.Printf("Collisions resolved: %d\n", result.CollisionCount)
	fmt.Printf("Version: %s\n", result.Version)
	// Output:
	// Collisions resolved: 1
	// Version: 3.0.0
}

// Example_collisionHandler demonstrates using a collision handler callback
// for custom collision resolution. The handler is called for each collision,
// allowing you to observe collisions, override the configured strategy, or
// provide custom merged values.
func Example_collisionHandler() {
	// Track collisions for logging or metrics
	var collisionCount int

	// Define a handler that logs collisions and defers to the configured strategy
	handler := func(collision joiner.CollisionContext) (joiner.CollisionResolution, error) {
		collisionCount++
		fmt.Printf("Collision detected: %s %q (%s vs %s)\n",
			collision.Type, collision.Name, collision.LeftSource, collision.RightSource)
		// Defer to the configured strategy
		return joiner.ContinueWithStrategy(), nil
	}

	result, err := joiner.JoinWithOptions(
		joiner.WithFilePaths(
			"../testdata/join-collision-rename-base-3.0.yaml",
			"../testdata/join-collision-rename-ext-3.0.yaml",
		),
		joiner.WithSchemaStrategy(joiner.StrategyAcceptLeft),
		joiner.WithCollisionHandler(handler),
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Total collisions: %d\n", collisionCount)
	fmt.Printf("Version: %s\n", result.Version)
	// Output:
	// Collision detected: schema "User" (../testdata/join-collision-rename-base-3.0.yaml vs ../testdata/join-collision-rename-ext-3.0.yaml)
	// Total collisions: 1
	// Version: 3.0.3
}

// Example_collisionHandlerDecision demonstrates a collision handler that
// makes decisions based on the collision context. This allows overriding
// the configured strategy on a per-collision basis.
func Example_collisionHandlerDecision() {
	// Handler that accepts the right (newer) schema for User, left for others
	handler := func(collision joiner.CollisionContext) (joiner.CollisionResolution, error) {
		if collision.Type == joiner.CollisionTypeSchema && collision.Name == "User" {
			// Accept the newer schema definition
			return joiner.AcceptRightWithMessage("preferring newer User schema"), nil
		}
		// For all other collisions, defer to configured strategy
		return joiner.ContinueWithStrategy(), nil
	}

	result, err := joiner.JoinWithOptions(
		joiner.WithFilePaths(
			"../testdata/join-collision-rename-base-3.0.yaml",
			"../testdata/join-collision-rename-ext-3.0.yaml",
		),
		joiner.WithSchemaStrategy(joiner.StrategyAcceptLeft), // Default: keep left
		joiner.WithCollisionHandler(handler),
	)
	if err != nil {
		log.Fatal(err)
	}

	// Check which User schema was kept (right has "username" field)
	doc := result.Document.(*parser.OAS3Document)
	_, hasUsername := doc.Components.Schemas["User"].Properties["username"]
	fmt.Printf("Has username field (from right): %v\n", hasUsername)
	fmt.Printf("Version: %s\n", result.Version)
	// Output:
	// Has username field (from right): true
	// Version: 3.0.3
}

// Example_collisionHandlerForType demonstrates using WithCollisionHandlerFor
// to handle only specific collision types. This is useful when you want custom
// logic for schemas but default behavior for paths and other components.
func Example_collisionHandlerForType() {
	var schemaCollisions []string

	// Handler that only processes schema collisions
	handler := func(collision joiner.CollisionContext) (joiner.CollisionResolution, error) {
		schemaCollisions = append(schemaCollisions, collision.Name)
		return joiner.AcceptLeft(), nil
	}

	result, err := joiner.JoinWithOptions(
		joiner.WithFilePaths(
			"../testdata/join-collision-rename-base-3.0.yaml",
			"../testdata/join-collision-rename-ext-3.0.yaml",
		),
		// Handler only called for schema collisions
		joiner.WithCollisionHandlerFor(handler, joiner.CollisionTypeSchema),
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Schema collisions handled: %v\n", schemaCollisions)
	fmt.Printf("Version: %s\n", result.Version)
	// Output:
	// Schema collisions handled: [User]
	// Version: 3.0.3
}

// Example_collisionHandlerCustomMerge demonstrates using a collision handler
// to provide a custom merged schema. This is useful when you want to combine
// properties from both schemas rather than choosing one.
func Example_collisionHandlerCustomMerge() {
	// Handler that merges properties from both User schemas
	handler := func(collision joiner.CollisionContext) (joiner.CollisionResolution, error) {
		if collision.Type != joiner.CollisionTypeSchema {
			return joiner.ContinueWithStrategy(), nil
		}

		leftSchema := collision.LeftValue.(*parser.Schema)
		rightSchema := collision.RightValue.(*parser.Schema)

		// Create a merged schema with properties from both
		mergedSchema := &parser.Schema{
			Type:        "object",
			Description: "Merged User schema",
			Properties:  make(map[string]*parser.Schema),
		}

		// Copy properties from left schema
		for name, prop := range leftSchema.Properties {
			mergedSchema.Properties[name] = prop
		}
		// Add properties from right schema (may override)
		for name, prop := range rightSchema.Properties {
			mergedSchema.Properties[name] = prop
		}

		return joiner.UseCustomValueWithMessage(mergedSchema, "merged User schemas"), nil
	}

	result, err := joiner.JoinWithOptions(
		joiner.WithFilePaths(
			"../testdata/join-collision-rename-base-3.0.yaml",
			"../testdata/join-collision-rename-ext-3.0.yaml",
		),
		joiner.WithCollisionHandler(handler),
	)
	if err != nil {
		log.Fatal(err)
	}

	// Check merged schema has properties from both
	doc := result.Document.(*parser.OAS3Document)
	user := doc.Components.Schemas["User"]
	_, hasEmail := user.Properties["email"]       // from left
	_, hasUsername := user.Properties["username"] // from right
	fmt.Printf("Has email (from left): %v\n", hasEmail)
	fmt.Printf("Has username (from right): %v\n", hasUsername)
	fmt.Printf("Description: %s\n", user.Description)
	// Output:
	// Has email (from left): true
	// Has username (from right): true
	// Description: Merged User schema
}

// Example_deduplicationDistinctNames demonstrates which same-shaped schemas
// semantic deduplication consolidates and which it leaves alone.
//
// Deduplication compares shapes, and a name is not part of the comparison. So
// when one schema references two same-shaped names, their names are the only
// thing separating them: Shipment requires both shippedFrom and shippedTo, so
// consolidating OriginAddress and DestinationAddress would leave it saying a
// shipment's origin is its destination.
//
// A pair no single schema references together is the case deduplication is
// for. ShipmentLabel and TrackingLabel are the same shape in two documents,
// nothing references both, and they collapse to one name.
func Example_deduplicationDistinctNames() {
	shippingSpec := []byte(`openapi: "3.0.0"
info:
  title: Shipping API
  version: "1.0"
paths:
  /shipments:
    post:
      requestBody:
        content:
          application/json:
            schema:
              $ref: '#/components/schemas/ShipmentLabel'
      responses:
        '200':
          description: OK
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Shipment'
components:
  schemas:
    Shipment:
      type: object
      required: [shippedFrom, shippedTo]
      properties:
        shippedFrom:
          $ref: '#/components/schemas/OriginAddress'
        shippedTo:
          $ref: '#/components/schemas/DestinationAddress'
    OriginAddress:
      type: object
      properties:
        street:
          type: string
        city:
          type: string
    DestinationAddress:
      type: object
      properties:
        street:
          type: string
        city:
          type: string
    ShipmentLabel:
      type: object
      properties:
        code:
          type: string
`)

	trackingSpec := []byte(`openapi: "3.0.0"
info:
  title: Tracking API
  version: "1.0"
paths:
  /tracking:
    get:
      responses:
        '200':
          description: OK
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/TrackingLabel'
components:
  schemas:
    TrackingLabel:
      type: object
      properties:
        code:
          type: string
`)

	shipping, err := parser.ParseWithOptions(parser.WithBytes(shippingSpec))
	if err != nil {
		log.Fatal(err)
	}
	tracking, err := parser.ParseWithOptions(parser.WithBytes(trackingSpec))
	if err != nil {
		log.Fatal(err)
	}

	result, err := joiner.JoinWithOptions(
		joiner.WithParsed(*shipping, *tracking),
		joiner.WithSemanticDeduplication(true),
		joiner.WithEquivalenceMode("deep"),
	)
	if err != nil {
		log.Fatal(err)
	}

	doc := result.Document.(*parser.OAS3Document)
	names := slices.Sorted(maps.Keys(doc.Components.Schemas))

	// Both addresses survive; TrackingLabel is gone, consolidated into
	// ShipmentLabel.
	fmt.Printf("Schemas: %v\n", names)

	shipment := doc.Components.Schemas["Shipment"]
	fmt.Printf("shippedFrom: %s\n", shipment.Properties["shippedFrom"].Ref)
	fmt.Printf("shippedTo:   %s\n", shipment.Properties["shippedTo"].Ref)
	// Output:
	// Schemas: [DestinationAddress OriginAddress Shipment ShipmentLabel]
	// shippedFrom: #/components/schemas/OriginAddress
	// shippedTo:   #/components/schemas/DestinationAddress
}

// Example_deduplicationScope demonstrates limiting semantic deduplication to
// the names a collision rename generated.
//
// Under the default scope every equivalent name may fold, so a name a document
// declared can disappear from the joined document. Under
// DeduplicationScopeGeneratedOnly only a generated alias folds away, and every
// name a document declared survives, which keeps the joined document's schema
// names recognizable to a consumer of the source documents.
func Example_deduplicationScope() {
	// warehouse and depot both declare "Common" with divergent shapes, so a
	// collision rename generates an alias for the second one. inventory
	// declares two equivalent names of its own that nothing holds apart.
	warehouseSpec := []byte(`openapi: "3.0.0"
info:
  title: Warehouse API
  version: "1.0"
paths: {}
components:
  schemas:
    Common:
      type: object
      properties:
        fromWarehouse:
          type: string
`)

	depotSpec := []byte(`openapi: "3.0.0"
info:
  title: Depot API
  version: "1.0"
paths: {}
components:
  schemas:
    Common:
      type: object
      properties:
        fromDepot:
          type: string
`)

	inventorySpec := []byte(`openapi: "3.0.0"
info:
  title: Inventory API
  version: "1.0"
paths: {}
components:
  schemas:
    Inventory:
      type: object
      properties:
        sku:
          type: string
    Stock:
      type: object
      properties:
        sku:
          type: string
`)

	parse := func(spec []byte, sourceName string) parser.ParseResult {
		result, err := parser.ParseWithOptions(
			parser.WithBytes(spec),
			parser.WithSourceName(sourceName),
		)
		if err != nil {
			log.Fatal(err)
		}
		return *result
	}

	warehouse := parse(warehouseSpec, "warehouse")
	depot := parse(depotSpec, "depot")
	inventory := parse(inventorySpec, "inventory")

	join := func(scope joiner.DeduplicationScope) []string {
		result, err := joiner.JoinWithOptions(
			joiner.WithParsed(warehouse, depot, inventory),
			joiner.WithSchemaStrategy(joiner.StrategyDeduplicateOrRename),
			joiner.WithRenameTemplate("{{.Name}}_{{.Source}}"),
			joiner.WithSemanticDeduplication(true),
			joiner.WithEquivalenceMode("deep"),
			joiner.WithDeduplicationScope(scope),
		)
		if err != nil {
			log.Fatal(err)
		}
		doc := result.Document.(*parser.OAS3Document)
		return slices.Sorted(maps.Keys(doc.Components.Schemas))
	}

	// Under "all", Stock folds into the equivalent Inventory even though a
	// document declared it. Under "generated-only" both declared names stay.
	fmt.Printf("all:            %v\n", join(joiner.DeduplicationScopeAll))
	fmt.Printf("generated-only: %v\n", join(joiner.DeduplicationScopeGeneratedOnly))
	fmt.Printf("Valid scopes:   %v\n", joiner.ValidDeduplicationScopes())
	fmt.Printf("Valid: %v\n", joiner.IsValidDeduplicationScope("generated-only"))
	// Output:
	// all:            [Common Common_depot Inventory]
	// generated-only: [Common Common_depot Inventory Stock]
	// Valid scopes:   [all generated-only]
	// Valid: true
}

// Example_deduplicationReport demonstrates reporting what semantic
// deduplication folded. With WithDeduplicationReport enabled, JoinResult
// carries one Consolidation per surviving name, listing the names folded into
// it and whether a collision rename generated each one. A generated name was
// never in a source document, so folding it away is invisible to a consumer of
// the joined document; folding a declared name is not.
func Example_deduplicationReport() {
	warehouseSpec := []byte(`openapi: "3.0.0"
info:
  title: Warehouse API
  version: "1.0"
paths: {}
components:
  schemas:
    Common:
      type: object
      properties:
        fromWarehouse:
          type: string
`)

	depotSpec := []byte(`openapi: "3.0.0"
info:
  title: Depot API
  version: "1.0"
paths: {}
components:
  schemas:
    Common:
      type: object
      properties:
        sku:
          type: string
`)

	inventorySpec := []byte(`openapi: "3.0.0"
info:
  title: Inventory API
  version: "1.0"
paths: {}
components:
  schemas:
    Inventory:
      type: object
      properties:
        sku:
          type: string
    Stock:
      type: object
      properties:
        sku:
          type: string
`)

	parse := func(spec []byte, sourceName string) parser.ParseResult {
		result, err := parser.ParseWithOptions(
			parser.WithBytes(spec),
			parser.WithSourceName(sourceName),
		)
		if err != nil {
			log.Fatal(err)
		}
		return *result
	}

	result, err := joiner.JoinWithOptions(
		joiner.WithParsed(
			parse(warehouseSpec, "warehouse"),
			parse(depotSpec, "depot"),
			parse(inventorySpec, "inventory"),
		),
		joiner.WithSchemaStrategy(joiner.StrategyDeduplicateOrRename),
		joiner.WithRenameTemplate("{{.Name}}_{{.Source}}"),
		joiner.WithSemanticDeduplication(true),
		joiner.WithEquivalenceMode("deep"),
		joiner.WithDeduplicationReport(true),
	)
	if err != nil {
		log.Fatal(err)
	}

	for _, consolidation := range result.Consolidations {
		fmt.Printf("Survivor: %s (generated: %v)\n",
			consolidation.Survivor, consolidation.SurvivorGenerated)
		for _, folded := range consolidation.Folded {
			fmt.Printf("  folded: %s (generated: %v)\n", folded.Name, folded.Generated)
		}
	}
	// Output:
	// Survivor: Inventory (generated: false)
	//   folded: Common_depot (generated: true)
	//   folded: Stock (generated: false)
}

// ExampleWithExtensionStrategy demonstrates choosing which document's value a
// root or components extension keeps when two documents disagree, and
// refusing the join instead.
func ExampleWithExtensionStrategy() {
	usersSpec := []byte(`openapi: "3.0.0"
info:
  title: Users API
  version: "1.0"
x-owner: identity-team
paths:
  /users:
    get:
      responses:
        '200':
          description: OK
`)
	ordersSpec := []byte(`openapi: "3.0.0"
info:
  title: Orders API
  version: "1.0"
x-owner: commerce-team
paths:
  /orders:
    get:
      responses:
        '200':
          description: OK
`)

	users, err := parser.ParseWithOptions(parser.WithBytes(usersSpec))
	if err != nil {
		log.Fatal(err)
	}
	orders, err := parser.ParseWithOptions(parser.WithBytes(ordersSpec))
	if err != nil {
		log.Fatal(err)
	}

	// Keep the root extension of the later document.
	result, err := joiner.JoinWithOptions(
		joiner.WithParsed(*users, *orders),
		joiner.WithExtensionStrategy(joiner.StrategyAcceptRight),
	)
	if err != nil {
		log.Fatal(err)
	}
	doc := result.Document.(*parser.OAS3Document)
	fmt.Println("x-owner:", doc.Extra["x-owner"])

	// Refuse two documents that disagree on a root extension.
	_, err = joiner.JoinWithOptions(
		joiner.WithParsed(*users, *orders),
		joiner.WithExtensionStrategy(joiner.StrategyFailOnCollision),
	)
	var collision *joiner.CollisionError
	if errors.As(err, &collision) {
		fmt.Printf("refused: %s %s\n", collision.Section, collision.Key)
	}
	// Output:
	// x-owner: commerce-team
	// refused: document root x-owner
}

// ExampleCollisionsError demonstrates reading every path a join refused. Two
// or more refused paths come back as one *CollisionsError, and errors.As
// still finds the first of them as a *CollisionError.
func ExampleCollisionsError() {
	firstSpec := []byte(`openapi: "3.0.0"
info:
  title: Pets API
  version: "1.0"
paths:
  /pets:
    get:
      responses:
        '200':
          description: OK
  /owners:
    get:
      responses:
        '200':
          description: OK
`)
	secondSpec := []byte(`openapi: "3.0.0"
info:
  title: Pets API v2
  version: "2.0"
paths:
  /pets:
    get:
      responses:
        '200':
          description: OK
  /owners:
    get:
      responses:
        '200':
          description: OK
`)

	first, err := parser.ParseWithOptions(parser.WithBytes(firstSpec))
	if err != nil {
		log.Fatal(err)
	}
	second, err := parser.ParseWithOptions(parser.WithBytes(secondSpec))
	if err != nil {
		log.Fatal(err)
	}

	_, err = joiner.JoinWithOptions(
		joiner.WithParsed(*first, *second),
		joiner.WithPathStrategy(joiner.StrategyFailOnCollision),
	)

	// Every refused path is reported, not only the first.
	var collisions *joiner.CollisionsError
	if errors.As(err, &collisions) {
		for _, c := range collisions.Collisions {
			fmt.Printf("%s %s\n", c.Section, c.Key)
		}
	}

	// errors.As still finds the first one as a *CollisionError.
	var collision *joiner.CollisionError
	if errors.As(err, &collision) {
		fmt.Println("first:", collision.Key)
	}
	// Output:
	// paths /owners
	// paths /pets
	// first: /owners
}
