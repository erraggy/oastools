package httpvalidator_test

import (
	"fmt"
	"net/http/httptest"
	"strings"

	"github.com/erraggy/oastools/httpvalidator"
	"github.com/erraggy/oastools/parser"
)

// ExampleWithMaxIssues demonstrates limiting how many errors a result lists,
// which a server that answers with them should do, since whoever sends a request
// chooses how many there are. Valid still speaks of every error found.
func ExampleWithMaxIssues() {
	specYAML := `
openapi: "3.0.3"
info:
  title: Pet Store
  version: "1.0"
paths:
  /tags:
    post:
      requestBody:
        content:
          application/json:
            schema:
              type: array
              items:
                type: string
      responses:
        "204":
          description: Stored
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(specYAML)))
	if err != nil {
		fmt.Println("Parse error:", err)
		return
	}

	limits := []struct {
		name   string
		option httpvalidator.Option
	}{
		{"two issues", httpvalidator.WithMaxIssues(2)},
		// The error that reaches the size is kept, so at least one is listed.
		{"one byte", httpvalidator.WithMaxIssueBytes(1)},
	}
	for _, limit := range limits {
		req := httptest.NewRequest("POST", "/tags", strings.NewReader(`[1, 2, 3, 4, 5]`))
		req.Header.Set("Content-Type", "application/json")

		result, err := httpvalidator.ValidateRequestWithOptions(req,
			httpvalidator.WithParsed(parsed),
			limit.option,
		)
		if err != nil {
			fmt.Println("Error:", err)
			return
		}
		fmt.Printf("%s: valid: %v, listed %d of %d errors, %d omitted\n", limit.name, result.Valid,
			len(result.Errors), len(result.Errors)+result.OmittedErrors, result.OmittedErrors)
	}

	// Output:
	// two issues: valid: false, listed 2 of 5 errors, 3 omitted
	// one byte: valid: false, listed 1 of 5 errors, 4 omitted
}

// ExampleSchemaValidator_ValidateCounted demonstrates validating a value with a
// limit on the errors returned, and learning how many more there are.
func ExampleSchemaValidator_ValidateCounted() {
	schema := &parser.Schema{
		Type:  "array",
		Items: &parser.Schema{Type: "string"},
	}

	v := httpvalidator.NewSchemaValidator()
	v.MaxIssues = 2

	errs, omitted := v.ValidateCounted([]any{1.0, 2.0, 3.0, 4.0, 5.0}, schema, "body")
	for _, e := range errs {
		fmt.Printf("%s: %s\n", e.Path, e.Message)
	}
	fmt.Println("Omitted:", omitted)

	// Output:
	// body[0]: expected type string but got number
	// body[1]: expected type string but got number
	// Omitted: 3
}
