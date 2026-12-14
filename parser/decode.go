package parser

import "fmt"

// decodeDocumentFromMap builds the version-specific document from the generic
// map a parse decoded the bytes into. Every parse uses it, so the typed document
// costs no second decode of the bytes and no option changes which decoder built
// it (#810).
func decodeDocumentFromMap(data map[string]any, version string) (any, OASVersion, error) {
	v, ok := ParseVersion(version)
	if !ok {
		return nil, 0, fmt.Errorf("parser: invalid OAS version: %s", version)
	}
	switch v {
	case OASVersion20:
		var doc OAS2Document
		doc.decodeFromMap(data)
		doc.OASVersion = v
		return &doc, v, nil

	case OASVersion300, OASVersion301, OASVersion302, OASVersion303, OASVersion304,
		OASVersion310, OASVersion311, OASVersion312, OASVersion320, OASVersion321:
		var doc OAS3Document
		doc.decodeFromMap(data)
		doc.OASVersion = v
		return &doc, v, nil

	default:
		return nil, 0, fmt.Errorf("parser: unsupported OpenAPI version: %s (only 2.0 and 3.x versions are supported)", version)
	}
}
