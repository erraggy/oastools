package parser_test

import (
	"fmt"
	"hash/maphash"
	"log"
	"maps"
	"slices"

	"github.com/erraggy/oastools/parser"
)

// joinedPath is a position held as its parts. Joined with dots, they are the
// path as the validator spells it.
type joinedPath []string

// WriteHash adds the text of the path to h.
func (p joinedPath) WriteHash(h *maphash.Hash) {
	for i, part := range p {
		if i > 0 {
			_ = h.WriteByte('.')
		}
		_, _ = h.WriteString(part)
	}
}

// Len returns the length of that text.
func (p joinedPath) Len() int {
	n := max(len(p)-1, 0)
	for _, part := range p {
		n += len(part)
	}
	return n
}

// ExamplePositionPath demonstrates asking about values of the wrong type from a
// walk that holds its place as parts. The text of a path is as long as every name
// above it, and HasAt and EntriesAt read it without building it.
func ExamplePositionPath() {
	spec := []byte(`openapi: 3.0.3
info:
  title: Pet API
  version: "1.0"
paths:
  /owners:
    get:
      responses:
        "200":
          description: OK
  /pets:
    get:
      operationId: [listPets]
      tags: [pets, 7]
      responses:
        "200":
          description: OK
`)

	result, err := parser.ParseWithOptions(parser.WithBytes(spec))
	if err != nil {
		log.Fatal(err)
	}
	doc, ok := result.OAS3Document()
	if !ok {
		log.Fatal("expected OAS3 document")
	}

	positions := result.InvalidTypePositions()
	for _, pattern := range slices.Sorted(maps.Keys(doc.Paths)) {
		if doc.Paths[pattern].Get.OperationID != "" {
			continue
		}
		at := joinedPath{"paths", pattern, "get"}
		if positions.HasAt(at, "operationId") {
			fmt.Println(pattern, "has an operationId of the wrong type")
		} else {
			fmt.Println(pattern, "has no operationId")
		}
		fmt.Println("  tags of the wrong type:", positions.EntriesAt(at, "tags"))
	}
	// Output:
	// /owners has no operationId
	//   tags of the wrong type: 0
	// /pets has an operationId of the wrong type
	//   tags of the wrong type: 1
}
