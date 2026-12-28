package joiner_test

import (
	"fmt"
	"log"

	"github.com/erraggy/oastools/joiner"
	"github.com/erraggy/oastools/parser"
)

// ExampleWithMaxWarnings demonstrates limiting the warnings a result lists, by
// number and by the text they hold. OmittedWarnings counts the rest, so the
// warnings listed and the ones omitted are together all of them.
func ExampleWithMaxWarnings() {
	// Both documents define the same three schemas, each with another type.
	ordersSpec := []byte(`openapi: "3.0.3"
info:
  title: Orders API
  version: "1.0"
paths: {}
components:
  schemas:
    Invoice: {type: string}
    Order: {type: string}
    Receipt: {type: string}
`)
	billingSpec := []byte(`openapi: "3.0.3"
info:
  title: Billing API
  version: "1.0"
paths: {}
components:
  schemas:
    Invoice: {type: integer}
    Order: {type: integer}
    Receipt: {type: integer}
`)

	orders, err := parser.ParseWithOptions(parser.WithBytes(ordersSpec))
	if err != nil {
		log.Fatal(err)
	}
	billing, err := parser.ParseWithOptions(parser.WithBytes(billingSpec))
	if err != nil {
		log.Fatal(err)
	}
	// A document read from bytes has no name of its own, and the join warns
	// about one left with a generic name.
	orders.SourcePath = "orders.yaml"
	billing.SourcePath = "billing.yaml"

	limits := []struct {
		name   string
		option joiner.Option
	}{
		{"two warnings", joiner.WithMaxWarnings(2)},
		// The warning that reaches the size is kept, so at least one is listed.
		{"one byte", joiner.WithMaxWarningBytes(1)},
	}
	for _, limit := range limits {
		result, err := joiner.JoinWithOptions(
			joiner.WithParsed(*orders, *billing),
			joiner.WithSchemaStrategy(joiner.StrategyAcceptLeft),
			limit.option,
		)
		if err != nil {
			log.Fatal(err)
		}
		listed := len(result.Warnings)
		fmt.Printf("%s: listed %d of %d warnings, %d omitted\n", limit.name,
			listed, listed+result.OmittedWarnings, result.OmittedWarnings)
		for _, warning := range result.StructuredWarnings {
			fmt.Printf("- %s: %s\n", warning.Category, warning.Path)
		}
	}

	// Output:
	// two warnings: listed 2 of 3 warnings, 1 omitted
	// - schema_collision: components.schemas.Invoice
	// - schema_collision: components.schemas.Order
	// one byte: listed 1 of 3 warnings, 2 omitted
	// - schema_collision: components.schemas.Invoice
}
