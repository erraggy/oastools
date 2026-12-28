package fixer_test

import (
	"fmt"
	"log"

	"github.com/erraggy/oastools/fixer"
	"github.com/erraggy/oastools/parser"
)

// ExampleWithMaxFixes demonstrates limiting the fixes a result lists, by number
// and by the text they hold. The limits are on the list alone: every fix is
// applied and counted in FixCount, and OmittedFixes says how many are not listed.
func ExampleWithMaxFixes() {
	// The path has three parameters, and none of them is declared.
	spec := `
openapi: 3.0.3
info:
  title: Orders API
  version: 1.0.0
paths:
  /shops/{shop}/orders/{order}/items/{item}:
    get:
      operationId: getItem
      responses:
        '200':
          description: Success
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	if err != nil {
		log.Fatal(err)
	}

	limits := []struct {
		name   string
		option fixer.Option
	}{
		{"two fixes", fixer.WithMaxFixes(2)},
		// The fix that reaches the size is listed, so there is at least one.
		{"one byte", fixer.WithMaxFixBytes(1)},
	}
	for _, limit := range limits {
		result, err := fixer.FixWithOptions(
			fixer.WithParsed(*parsed),
			limit.option,
		)
		if err != nil {
			log.Fatal(err)
		}
		doc := result.Document.(*parser.OAS3Document)
		operation := doc.Paths["/shops/{shop}/orders/{order}/items/{item}"].Get
		fmt.Printf("%s: listed %d of %d fixes, %d omitted, %d parameters declared\n", limit.name,
			len(result.Fixes), result.FixCount, result.OmittedFixes, len(operation.Parameters))
	}

	// Output:
	// two fixes: listed 2 of 3 fixes, 1 omitted, 3 parameters declared
	// one byte: listed 1 of 3 fixes, 2 omitted, 3 parameters declared
}
