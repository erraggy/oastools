package fixer_test

import (
	"errors"
	"fmt"
	"log"

	"github.com/erraggy/oastools/fixer"
	"github.com/erraggy/oastools/oaserrors"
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

// ExampleWithMaxOutputBytes demonstrates limiting how large a fixed document
// may be. A fix that writes something for each use of what the document writes
// once can make a small document large, and a run that comes to more than the
// limit is refused.
func ExampleWithMaxOutputBytes() {
	// The path has three parameters, and neither operation declares any.
	spec := `
openapi: 3.0.3
info:
  title: Orders API
  version: 1.0.0
paths:
  /shops/{shop}/orders/{order}/items/{item}:
    get:
      responses:
        '200':
          description: Success
    delete:
      responses:
        '204':
          description: Deleted
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	if err != nil {
		log.Fatal(err)
	}

	// The default allows a document of this size 64 MiB.
	result, err := fixer.FixWithOptions(fixer.WithParsed(*parsed))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("default: %d parameters added\n", result.FixCount)

	// Six parameters, each with a schema of its own, take more than 2 KiB.
	_, err = fixer.FixWithOptions(
		fixer.WithParsed(*parsed),
		fixer.WithMaxOutputBytes(2<<10),
	)
	fmt.Println("2 KiB:", errors.Is(err, oaserrors.ErrResourceLimit))

	// Output:
	// default: 6 parameters added
	// 2 KiB: true
}
