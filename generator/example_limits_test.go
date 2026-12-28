package generator_test

import (
	"errors"
	"fmt"
	"log"

	"github.com/erraggy/oastools/generator"
	"github.com/erraggy/oastools/oaserrors"
	"github.com/erraggy/oastools/parser"
)

// ExampleWithMaxOutputBytes demonstrates refusing a document whose generated
// code would be larger than the caller accepts. No partial code is returned.
func ExampleWithMaxOutputBytes() {
	spec := `
openapi: 3.0.3
info:
  title: Orders API
  version: 1.0.0
paths: {}
components:
  schemas:
    Order:
      type: object
      properties:
        id: {type: string}
        total: {type: number}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	if err != nil {
		log.Fatal(err)
	}

	// Zero is the default limit, which is 64 MiB or more.
	for _, limit := range []int{0, 100} {
		result, err := generator.GenerateWithOptions(
			generator.WithParsed(*parsed),
			generator.WithPackageName("orders"),
			generator.WithTypes(true),
			generator.WithMaxOutputBytes(limit),
		)
		switch {
		case errors.Is(err, oaserrors.ErrResourceLimit):
			fmt.Printf("limit %d: refused\n", limit)
		case err != nil:
			log.Fatal(err)
		default:
			fmt.Printf("limit %d: generated %d type(s)\n", limit, result.GeneratedTypes)
		}
	}

	// Output:
	// limit 0: generated 1 type(s)
	// limit 100: refused
}
