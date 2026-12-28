package overlay_test

import (
	"fmt"
	"log"

	"github.com/erraggy/oastools/overlay"
	"github.com/erraggy/oastools/parser"
)

// Example_nullKeepsTarget demonstrates an update with a key written without a
// value, which is a null. It leaves an object or a list of the document as it
// is, and a WarnNullKeepsTarget warning says so.
func Example_nullKeepsTarget() {
	spec, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.0.3
info: {title: Pets, version: '1'}
paths: {}
components:
  schemas:
    Pet: {type: object}
`)))
	if err != nil {
		log.Fatal(err)
	}
	o, err := overlay.ParseOverlay([]byte(`overlay: 1.0.0
info: {title: Rename, version: '1'}
actions:
  - target: $
    update:
      info:
        title: Pet Store
      components:
`))
	if err != nil {
		log.Fatal(err)
	}

	result, err := overlay.ApplyWithOptions(
		overlay.WithSpecParsed(*spec),
		overlay.WithOverlayParsed(o),
	)
	if err != nil {
		log.Fatal(err)
	}

	doc := result.Document.(map[string]any)
	fmt.Println("Title:", doc["info"].(map[string]any)["title"])
	fmt.Println("Components kept:", doc["components"] != nil)
	for _, warning := range result.StructuredWarnings.ByCategory(overlay.WarnNullKeepsTarget) {
		fmt.Printf("%s: %s\n", warning.Category, warning.Message)
	}

	// Output:
	// Title: Pet Store
	// Components kept: true
	// null_keeps_target: update['components'] is null where the target holds an object, so the target's value is kept
}
