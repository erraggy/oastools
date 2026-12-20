package parser

import (
	"encoding/json"
	"maps"

	"github.com/erraggy/oastools/parser/internal/jsonhelpers"
)

// MarshalJSON implements custom JSON marshaling for OAS3Document.
// This is required to flatten Extra fields (specification extensions like x-*)
// into the top-level JSON object, as Go's encoding/json doesn't support
// inline maps like yaml:",inline".
func (d *OAS3Document) MarshalJSON() ([]byte, error) {
	if d == nil {
		return []byte("null"), nil
	}
	// Fast path: no Extra fields, use standard marshaling
	if len(d.Extra) == 0 {
		type Alias OAS3Document
		return marshalToJSON((*Alias)(d))
	}

	// Build map directly to avoid double-marshal pattern
	m := make(map[string]any, 10+len(d.Extra))

	// Add known fields (omit zero values to match json:",omitempty" behavior)
	// OpenAPI and Info are required, always include
	m["openapi"] = d.OpenAPI
	m["info"] = d.Info
	if len(d.Servers) > 0 {
		m["servers"] = d.Servers
	}
	if d.Paths != nil {
		m["paths"] = d.Paths
	}
	if d.Webhooks != nil {
		m["webhooks"] = d.Webhooks
	}
	if d.Components != nil {
		m["components"] = d.Components
	}
	if len(d.Security) > 0 {
		m["security"] = d.Security
	}
	if len(d.Tags) > 0 {
		m["tags"] = d.Tags
	}
	if d.ExternalDocs != nil {
		m["externalDocs"] = d.ExternalDocs
	}
	if d.Self != "" {
		m["$self"] = d.Self
	}
	if d.JSONSchemaDialect != "" {
		m["jsonSchemaDialect"] = d.JSONSchemaDialect
	}

	// Add every key the type has no field for
	maps.Copy(m, d.Extra)

	return marshalToJSON(m)
}

// UnmarshalJSON implements custom JSON unmarshaling for OAS3Document.
// This keeps each key the type has no field for, an extension or any other, in
// the Extra map.
func (d *OAS3Document) UnmarshalJSON(data []byte) error {
	type Alias OAS3Document
	if err := json.Unmarshal(data, (*Alias)(d)); err != nil {
		return err
	}
	d.Extra = jsonhelpers.ExtractUndeclared(data, declaresOAS3DocumentJSON)
	return nil
}

// MarshalJSON implements custom JSON marshaling for Components.
// This is required to flatten Extra fields (specification extensions like x-*)
// into the top-level JSON object, as Go's encoding/json doesn't support
// inline maps like yaml:",inline".
func (c *Components) MarshalJSON() ([]byte, error) {
	if c == nil {
		return []byte("null"), nil
	}
	// Fast path: no Extra fields, use standard marshaling. CallbackRefs is
	// excluded because the struct tags cannot merge it back into the callbacks
	// object; see [Callback].
	if len(c.Extra) == 0 && len(c.CallbackRefs) == 0 {
		type Alias Components
		return marshalToJSON((*Alias)(c))
	}

	callbacks, err := mergedCallbacks(c.Callbacks, c.CallbackRefs)
	if err != nil {
		return nil, err
	}

	// Build map directly to avoid double-marshal pattern
	m := make(map[string]any, 10+len(c.Extra))

	// Add known fields (omit zero values to match json:",omitempty" behavior)
	if len(c.Schemas) > 0 {
		m["schemas"] = c.Schemas
	}
	if len(c.Responses) > 0 {
		m["responses"] = c.Responses
	}
	if len(c.Parameters) > 0 {
		m["parameters"] = c.Parameters
	}
	if len(c.Examples) > 0 {
		m["examples"] = c.Examples
	}
	if len(c.RequestBodies) > 0 {
		m["requestBodies"] = c.RequestBodies
	}
	if len(c.Headers) > 0 {
		m["headers"] = c.Headers
	}
	if len(c.SecuritySchemes) > 0 {
		m["securitySchemes"] = c.SecuritySchemes
	}
	if len(c.Links) > 0 {
		m["links"] = c.Links
	}
	if len(callbacks) > 0 {
		m["callbacks"] = callbacks
	}
	if len(c.MediaTypes) > 0 {
		m["mediaTypes"] = c.MediaTypes
	}
	if len(c.PathItems) > 0 {
		m["pathItems"] = c.PathItems
	}

	// Add every key the type has no field for
	maps.Copy(m, c.Extra)

	return marshalToJSON(m)
}

// UnmarshalJSON implements custom JSON unmarshaling for Components.
// This keeps each key the type has no field for, an extension or any other, in
// the Extra map.
func (c *Components) UnmarshalJSON(data []byte) error {
	type Alias Components
	refs, extra, err := unmarshalJSONWithCallbackRefs(data, (*Alias)(c), declaresComponentsJSON)
	if err != nil {
		return err
	}
	c.CallbackRefs, c.Extra = refs, extra
	return nil
}
