package validator_test

import (
	"fmt"
	"log"

	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
)

// ExampleWithMaxIssues demonstrates limiting the errors a result lists, by
// number and by the text they hold. ErrorCount and Valid still speak of every
// error found, and OmittedErrors says how many are not listed. Warnings have the
// same limits, with WarningCount and OmittedWarnings.
func ExampleWithMaxIssues() {
	// Each schema names a schema that is not there.
	spec := `
openapi: 3.0.3
info:
  title: Orders API
  version: 1.0.0
paths: {}
components:
  schemas:
    Invoice:
      $ref: '#/components/schemas/MissingInvoice'
    Order:
      $ref: '#/components/schemas/MissingOrder'
    Receipt:
      $ref: '#/components/schemas/MissingReceipt'
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	if err != nil {
		log.Fatal(err)
	}

	limits := []struct {
		name   string
		option validator.Option
	}{
		{"two issues", validator.WithMaxIssues(2)},
		// The error that reaches the size is kept, so at least one is listed.
		{"one byte", validator.WithMaxIssueBytes(1)},
	}
	for _, limit := range limits {
		result, err := validator.ValidateWithOptions(
			validator.WithParsed(*parsed),
			limit.option,
		)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%s: valid: %v, listed %d of %d errors, %d omitted\n", limit.name,
			result.Valid, len(result.Errors), result.ErrorCount, result.OmittedErrors)
		for _, issue := range result.Errors {
			fmt.Println("-", issue.Path)
		}
	}

	// Output:
	// two issues: valid: false, listed 2 of 3 errors, 1 omitted
	// - components.schemas.Invoice
	// - components.schemas.Order
	// one byte: valid: false, listed 1 of 3 errors, 2 omitted
	// - components.schemas.Invoice
}
