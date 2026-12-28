package converter_test

import (
	"errors"
	"fmt"
	"log"

	"github.com/erraggy/oastools/converter"
	"github.com/erraggy/oastools/oaserrors"
	"github.com/erraggy/oastools/parser"
)

// ExampleWithMaxIssues demonstrates limiting the issues a result lists, by
// number and by the text they hold. The counts and Success still speak of every
// issue found, and OmittedIssues says how many are not listed.
func ExampleWithMaxIssues() {
	// OAS 2.0 has no cookie parameters, so each of these is reported.
	spec := `
openapi: 3.0.3
info:
  title: Orders API
  version: 1.0.0
servers:
  - url: https://api.example.com/v1
paths:
  /orders:
    get:
      parameters:
        - {name: region, in: cookie, schema: {type: string}}
        - {name: session, in: cookie, schema: {type: string}}
        - {name: theme, in: cookie, schema: {type: string}}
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
		option converter.Option
	}{
		{"two issues", converter.WithMaxIssues(2)},
		// The issue that reaches the size is kept, so at least one is listed.
		{"one byte", converter.WithMaxIssueBytes(1)},
	}
	for _, limit := range limits {
		result, err := converter.ConvertWithOptions(
			converter.WithParsed(*parsed),
			converter.WithTargetVersion("2.0"),
			limit.option,
		)
		if err != nil {
			log.Fatal(err)
		}
		found := result.InfoCount + result.WarningCount + result.CriticalCount
		fmt.Printf("%s: listed %d of %d, %d omitted, success: %v\n",
			limit.name, len(result.Issues), found, result.OmittedIssues, result.Success)
	}

	// Output:
	// two issues: listed 2 of 3, 1 omitted, success: false
	// one byte: listed 1 of 3, 2 omitted, success: false
}

// ExampleWithMaxOutputBytes demonstrates refusing a conversion that would write
// too much. OAS 3.x states a response's schema for each media type, where OAS
// 2.0 states it once beside a list of them.
func ExampleWithMaxOutputBytes() {
	spec := `
swagger: "2.0"
info:
  title: Orders API
  version: 1.0.0
paths:
  /orders:
    get:
      produces: [application/json, application/xml, text/csv, text/plain]
      responses:
        '200':
          description: Success
          schema:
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
	for _, limit := range []int{0, 4096} {
		_, err := converter.ConvertWithOptions(
			converter.WithParsed(*parsed),
			converter.WithTargetVersion("3.0.3"),
			converter.WithMaxOutputBytes(limit),
		)
		fmt.Printf("limit %d: refused: %v\n", limit, errors.Is(err, oaserrors.ErrResourceLimit))
		if err != nil && !errors.Is(err, oaserrors.ErrResourceLimit) {
			log.Fatal(err)
		}
	}

	// Output:
	// limit 0: refused: false
	// limit 4096: refused: true
}
