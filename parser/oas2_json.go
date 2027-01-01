package parser

import (
	"encoding/json"

	"github.com/erraggy/oastools/parser/internal/jsonhelpers"
)

// MarshalJSON implements custom JSON marshaling for OAS2Document.
// This is required to flatten Extra fields (specification extensions like x-*)
// into the top-level JSON object, as Go's encoding/json doesn't support
// inline maps like yaml:",inline". The Extra map is merged after marshaling
// the base struct to ensure specification extensions appear at the root level.
func (d *OAS2Document) MarshalJSON() ([]byte, error) {
	if d == nil {
		return []byte("null"), nil
	}
	// Marshal the declared fields in struct order, then append the root
	// extensions, so a root extension does not reorder the other keys.
	type Alias OAS2Document
	base, err := marshalToJSON((*Alias)(d))
	if err != nil {
		return nil, err
	}
	return appendJSONExtras(base, d.Extra)
}

// UnmarshalJSON implements custom JSON unmarshaling for OAS2Document.
// This keeps each key the type has no field for, an extension or any other, in
// the Extra map.
func (d *OAS2Document) UnmarshalJSON(data []byte) error {
	type Alias OAS2Document
	if err := json.Unmarshal(data, (*Alias)(d)); err != nil {
		return err
	}
	d.Extra = jsonhelpers.ExtractUndeclared(data, declaresOAS2DocumentJSON)
	return nil
}
