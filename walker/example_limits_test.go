package walker_test

import (
	"errors"
	"fmt"
	"log"
	"slices"

	"github.com/erraggy/oastools/oaserrors"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/walker"
)

// ExampleWithMaxPathBytes demonstrates limiting how much path text a collector
// keeps. A collector that passes the limit returns an error and no items.
func ExampleWithMaxPathBytes() {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.0.3
info: {title: Pets, version: '1'}
paths: {}
components:
  schemas:
    Owner: {type: object}
    Pet: {type: object}
`)))
	if err != nil {
		log.Fatal(err)
	}

	for _, limit := range []int{walker.DefaultMaxPathBytes, 40} {
		schemas, err := walker.CollectSchemas(parsed, walker.WithMaxPathBytes(limit))
		switch {
		case errors.Is(err, oaserrors.ErrResourceLimit):
			fmt.Printf("limit %d: refused, no schemas: %v\n", limit, schemas == nil)
		case err != nil:
			log.Fatal(err)
		default:
			fmt.Printf("limit %d: %d schemas\n", limit, len(schemas.All))
		}
	}

	// Output:
	// limit 67108864: 2 schemas
	// limit 40: refused, no schemas: true
}

// ExampleParentInfo_Path demonstrates asking for the place of a parent in a walk
// that leaves out the text of paths, and sorting the places that were kept.
func ExampleParentInfo_Path() {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.0.3
info: {title: Pets, version: '1'}
paths: {}
components:
  schemas:
    Pet:
      type: object
      properties:
        name: {type: string}
    Owner:
      type: object
      properties:
        email: {type: string}
`)))
	if err != nil {
		log.Fatal(err)
	}

	var holders []walker.Path
	err = walker.Walk(parsed,
		walker.WithLazyPaths(),
		walker.WithParentTracking(),
		walker.WithSchemaHandler(func(wc *walker.WalkContext, schema *parser.Schema) walker.Action {
			if schema.Type == "string" && wc.Parent != nil {
				holders = append(holders, wc.Parent.Path())
			}
			return walker.Continue
		}),
	)
	if err != nil {
		log.Fatal(err)
	}

	slices.SortFunc(holders, walker.Path.Compare)
	for _, path := range holders {
		fmt.Println(path)
	}

	// Output:
	// $.components.schemas['Owner']
	// $.components.schemas['Pet']
}
