// Command newestyaml parses an OpenAPI 2.0 document, converts it to OpenAPI
// 3.0.3 and prints the result as YAML, then has kin-openapi read what was
// printed. scripts/newest-yaml-check.sh builds it in a module of its own,
// beside the newest release of the YAML library and of kin-openapi, and
// compares what it prints with want.txt.
package main

import (
	"fmt"
	"os"

	"github.com/erraggy/oastools/converter"
	"github.com/erraggy/oastools/parser"
	"github.com/getkin/kin-openapi/openapi3"
)

// document holds what releases of the YAML library have read or written
// differently: block text that begins with a tab or with spaces, a `<<` that is
// a value, and the empty list and object a writer has to keep.
const document = `swagger: "2.0"
info:
  title: Newest YAML
  version: "1.0"
  description: |-
    	A first line that begins with a tab,
    and a second one.
host: api.example.com
basePath: /v1
schemes: [https]
securityDefinitions:
  login:
    type: oauth2
    flow: implicit
    authorizationUrl: https://example.com/authorize
    scopes: {}
security:
  - login: []
paths:
  /marks:
    get:
      operationId: listMarks
      summary: "  two spaces first\nthen a line break"
      security: []
      produces: [application/json]
      parameters:
        - name: mark
          in: query
          type: string
          default: <<
          enum: [<<, ">>"]
      responses:
        200:
          description: The marks.
          schema:
            type: array
            items:
              $ref: "#/definitions/Mark"
definitions:
  Mark:
    type: object
    properties:
      text:
        type: string
        default: <<
      marks:
        type: array
        items:
          type: string
    example: {
      text: <<,
      marks: [<<]
    }
`

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(document)))
	if err != nil {
		return err
	}
	if len(parsed.Errors) > 0 {
		return fmt.Errorf("parse: %v", parsed.Errors)
	}
	converted, err := converter.ConvertWithOptions(converter.WithParsed(*parsed), converter.WithTargetVersion("3.0.3"))
	if err != nil {
		return err
	}
	written, err := converted.ToParseResult().MarshalOrderedYAML()
	if err != nil {
		return err
	}
	fmt.Print(string(written))

	loader := openapi3.NewLoader()
	read, err := loader.LoadFromData(written)
	if err != nil {
		return fmt.Errorf("kin-openapi: %w", err)
	}
	if err := read.Validate(loader.Context); err != nil {
		return fmt.Errorf("kin-openapi: %w", err)
	}
	fmt.Printf("# kin-openapi reads %q with %d paths\n", read.Info.Title, read.Paths.Len())
	return nil
}
