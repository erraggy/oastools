package parser

import (
	"encoding/json"

	"github.com/erraggy/oastools/parser/internal/jsonhelpers"
)

// MarshalJSON implements custom JSON marshaling for Info.
// This is required to flatten Extra fields (specification extensions like x-*)
// into the top-level JSON object, as Go's encoding/json doesn't support
// inline maps like yaml:",inline".
func (i *Info) MarshalJSON() ([]byte, error) {
	if i == nil {
		return []byte("null"), nil
	}
	// Fast path: no Extra fields, use standard marshaling
	if len(i.Extra) == 0 {
		type Alias Info
		return marshalToJSON((*Alias)(i))
	}

	// Build map with known fields
	m := map[string]any{
		jsonKeyTitle:   i.Title,   // Required field, always include
		jsonKeyVersion: i.Version, // Required field, always include
	}
	jsonhelpers.SetIfNotEmpty(m, jsonKeyDescription, i.Description)
	jsonhelpers.SetIfNotEmpty(m, "termsOfService", i.TermsOfService)
	jsonhelpers.SetIfNotNil(m, "contact", i.Contact)
	jsonhelpers.SetIfNotNil(m, "license", i.License)
	jsonhelpers.SetIfNotEmpty(m, "summary", i.Summary)

	// Merge in Extra fields and marshal
	return jsonhelpers.MarshalWithExtras(m, i.Extra)
}

// UnmarshalJSON implements custom JSON unmarshaling for Info.
// This keeps each key the type has no field for, an extension or any other, in
// the Extra map.
func (i *Info) UnmarshalJSON(data []byte) error {
	type Alias Info
	if err := json.Unmarshal(data, (*Alias)(i)); err != nil {
		return err
	}
	i.Extra = jsonhelpers.ExtractUndeclared(data, declaresInfoJSON)
	return nil
}

// MarshalJSON implements custom JSON marshaling for Contact.
// This is required to flatten Extra fields (specification extensions like x-*)
// into the top-level JSON object, as Go's encoding/json doesn't support
// inline maps like yaml:",inline".
func (c *Contact) MarshalJSON() ([]byte, error) {
	if c == nil {
		return []byte("null"), nil
	}
	// Fast path: no Extra fields, use standard marshaling
	if len(c.Extra) == 0 {
		type Alias Contact
		return marshalToJSON((*Alias)(c))
	}

	// Build map with known fields
	m := make(map[string]any, 3+len(c.Extra))
	jsonhelpers.SetIfNotEmpty(m, jsonKeyName, c.Name)
	jsonhelpers.SetIfNotEmpty(m, "url", c.URL)
	jsonhelpers.SetIfNotEmpty(m, "email", c.Email)

	// Merge in Extra fields and marshal
	return jsonhelpers.MarshalWithExtras(m, c.Extra)
}

// UnmarshalJSON implements custom JSON unmarshaling for Contact.
// This keeps each key the type has no field for, an extension or any other, in
// the Extra map.
func (c *Contact) UnmarshalJSON(data []byte) error {
	type Alias Contact
	if err := json.Unmarshal(data, (*Alias)(c)); err != nil {
		return err
	}
	c.Extra = jsonhelpers.ExtractUndeclared(data, declaresContactJSON)
	return nil
}

// MarshalJSON implements custom JSON marshaling for License.
// This is required to flatten Extra fields (specification extensions like x-*)
// into the top-level JSON object, as Go's encoding/json doesn't support
// inline maps like yaml:",inline".
func (l *License) MarshalJSON() ([]byte, error) {
	if l == nil {
		return []byte("null"), nil
	}
	// Fast path: no Extra fields, use standard marshaling
	if len(l.Extra) == 0 {
		type Alias License
		return marshalToJSON((*Alias)(l))
	}

	// Build map with known fields
	m := make(map[string]any, 3+len(l.Extra))
	jsonhelpers.SetIfNotEmpty(m, jsonKeyName, l.Name)
	jsonhelpers.SetIfNotEmpty(m, "url", l.URL)
	jsonhelpers.SetIfNotEmpty(m, "identifier", l.Identifier)

	// Merge in Extra fields and marshal
	return jsonhelpers.MarshalWithExtras(m, l.Extra)
}

// UnmarshalJSON implements custom JSON unmarshaling for License.
// This keeps each key the type has no field for, an extension or any other, in
// the Extra map.
func (l *License) UnmarshalJSON(data []byte) error {
	type Alias License
	if err := json.Unmarshal(data, (*Alias)(l)); err != nil {
		return err
	}
	l.Extra = jsonhelpers.ExtractUndeclared(data, declaresLicenseJSON)
	return nil
}

// MarshalJSON implements custom JSON marshaling for ExternalDocs.
// This is required to flatten Extra fields (specification extensions like x-*)
// into the top-level JSON object, as Go's encoding/json doesn't support
// inline maps like yaml:",inline".
func (e *ExternalDocs) MarshalJSON() ([]byte, error) {
	if e == nil {
		return []byte("null"), nil
	}
	// Fast path: no Extra fields, use standard marshaling
	if len(e.Extra) == 0 {
		type Alias ExternalDocs
		return marshalToJSON((*Alias)(e))
	}

	// Build map with known fields
	m := map[string]any{
		"url": e.URL, // Required field, always include
	}
	jsonhelpers.SetIfNotEmpty(m, jsonKeyDescription, e.Description)

	// Merge in Extra fields and marshal
	return jsonhelpers.MarshalWithExtras(m, e.Extra)
}

// UnmarshalJSON implements custom JSON unmarshaling for ExternalDocs.
// This keeps each key the type has no field for, an extension or any other, in
// the Extra map.
func (e *ExternalDocs) UnmarshalJSON(data []byte) error {
	type Alias ExternalDocs
	if err := json.Unmarshal(data, (*Alias)(e)); err != nil {
		return err
	}
	e.Extra = jsonhelpers.ExtractUndeclared(data, declaresExternalDocsJSON)
	return nil
}

// MarshalJSON implements custom JSON marshaling for Tag.
// This is required to flatten Extra fields (specification extensions like x-*)
// into the top-level JSON object, as Go's encoding/json doesn't support
// inline maps like yaml:",inline".
func (t *Tag) MarshalJSON() ([]byte, error) {
	if t == nil {
		return []byte("null"), nil
	}
	// Fast path: no Extra fields, use standard marshaling
	if len(t.Extra) == 0 {
		type Alias Tag
		return marshalToJSON((*Alias)(t))
	}

	// Build map with known fields
	m := map[string]any{
		jsonKeyName: t.Name, // Required field, always include
	}
	jsonhelpers.SetIfNotEmpty(m, jsonKeyDescription, t.Description)
	jsonhelpers.SetIfNotNil(m, "externalDocs", t.ExternalDocs)
	jsonhelpers.SetIfNotEmpty(m, "summary", t.Summary)
	jsonhelpers.SetIfNotEmpty(m, "parent", t.Parent)
	jsonhelpers.SetIfNotEmpty(m, "kind", t.Kind)

	// Merge in Extra fields and marshal
	return jsonhelpers.MarshalWithExtras(m, t.Extra)
}

// UnmarshalJSON implements custom JSON unmarshaling for Tag.
// This keeps each key the type has no field for, an extension or any other, in
// the Extra map.
func (t *Tag) UnmarshalJSON(data []byte) error {
	type Alias Tag
	if err := json.Unmarshal(data, (*Alias)(t)); err != nil {
		return err
	}
	t.Extra = jsonhelpers.ExtractUndeclared(data, declaresTagJSON)
	return nil
}

// MarshalJSON implements custom JSON marshaling for Server.
// This is required to flatten Extra fields (specification extensions like x-*)
// into the top-level JSON object, as Go's encoding/json doesn't support
// inline maps like yaml:",inline".
func (s *Server) MarshalJSON() ([]byte, error) {
	if s == nil {
		return []byte("null"), nil
	}
	// Fast path: no Extra fields, use standard marshaling
	if len(s.Extra) == 0 {
		type Alias Server
		return marshalToJSON((*Alias)(s))
	}

	// Build map with known fields
	m := map[string]any{
		"url": s.URL, // Required field, always include
	}
	jsonhelpers.SetIfNotEmpty(m, jsonKeyDescription, s.Description)
	jsonhelpers.SetIfMapNotEmpty(m, "variables", s.Variables)
	jsonhelpers.SetIfNotEmpty(m, jsonKeyName, s.Name)

	// Merge in Extra fields and marshal
	return jsonhelpers.MarshalWithExtras(m, s.Extra)
}

// UnmarshalJSON implements custom JSON unmarshaling for Server.
// This keeps each key the type has no field for, an extension or any other, in
// the Extra map.
func (s *Server) UnmarshalJSON(data []byte) error {
	type Alias Server
	if err := json.Unmarshal(data, (*Alias)(s)); err != nil {
		return err
	}
	s.Extra = jsonhelpers.ExtractUndeclared(data, declaresServerJSON)
	return nil
}

// MarshalJSON implements custom JSON marshaling for ServerVariable.
// This is required to flatten Extra fields (specification extensions like x-*)
// into the top-level JSON object, as Go's encoding/json doesn't support
// inline maps like yaml:",inline".
//
// It has a value receiver because ServerVariable is held by value in
// Server.Variables, and encoding/json cannot call a pointer receiver method on a
// map element, which would drop the extensions of every variable in a map.
//
// The default is written when the variable has one, including "", and left out
// when the document wrote none, so writing a document out does not turn a missing
// default into a valid empty one.
func (sv ServerVariable) MarshalJSON() ([]byte, error) {
	// Fast path: no Extra fields, use standard marshaling
	if len(sv.Extra) == 0 {
		var out struct {
			Enum        []string `json:"enum,omitempty"`
			Default     *string  `json:"default,omitempty"`
			Description string   `json:"description,omitempty"`
		}
		out.Enum, out.Description = sv.Enum, sv.Description
		if sv.HasDefault() {
			out.Default = &sv.Default
		}
		return marshalToJSON(out)
	}

	// Build map with known fields
	m := map[string]any{}
	if sv.HasDefault() {
		m[jsonKeyDefault] = sv.Default
	}
	jsonhelpers.SetIfNotNil(m, jsonKeyEnum, sv.Enum)
	jsonhelpers.SetIfNotEmpty(m, jsonKeyDescription, sv.Description)

	// Merge in Extra fields and marshal
	return jsonhelpers.MarshalWithExtras(m, sv.Extra)
}

// UnmarshalJSON implements custom JSON unmarshaling for ServerVariable.
// This keeps each key the type has no field for, an extension or any other, in
// the Extra map.
func (sv *ServerVariable) UnmarshalJSON(data []byte) error {
	type Alias ServerVariable
	// The outer Default shadows the alias's string one, so the value is read
	// whatever its type. A string field would refuse a number outright and fail the
	// whole document, where the other decoders read it as no default and leave the
	// validator to say so.
	aux := struct {
		*Alias
		Default any `json:"default"`
	}{Alias: (*Alias)(sv)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	sv.Extra = jsonhelpers.ExtractUndeclared(data, declaresServerVariableJSON)

	// Only a string is a default. A missing key, a null, a number or a boolean is
	// none, and clears one the receiver already held, as the YAML and map decoders
	// do by replacing the value.
	text, isString := aux.Default.(string)
	sv.Default, sv.DefaultAbsent = text, !isString
	return nil
}

// MarshalJSON implements custom JSON marshaling for Reference.
// This is required to flatten Extra fields (specification extensions like x-*)
// into the top-level JSON object, as Go's encoding/json doesn't support
// inline maps like yaml:",inline".
func (r *Reference) MarshalJSON() ([]byte, error) {
	if r == nil {
		return []byte("null"), nil
	}
	// Fast path: no Extra fields, use standard marshaling
	if len(r.Extra) == 0 {
		type Alias Reference
		return marshalToJSON((*Alias)(r))
	}

	// Build map with known fields
	m := map[string]any{
		jsonKeyRef: r.Ref, // Required field, always include
	}
	jsonhelpers.SetIfNotEmpty(m, "summary", r.Summary)
	jsonhelpers.SetIfNotEmpty(m, jsonKeyDescription, r.Description)

	// Merge in Extra fields and marshal
	return jsonhelpers.MarshalWithExtras(m, r.Extra)
}

// UnmarshalJSON implements custom JSON unmarshaling for Reference.
// This keeps each key the type has no field for, an extension or any other, in
// the Extra map.
func (r *Reference) UnmarshalJSON(data []byte) error {
	type Alias Reference
	if err := json.Unmarshal(data, (*Alias)(r)); err != nil {
		return err
	}
	r.Extra = jsonhelpers.ExtractUndeclared(data, declaresReferenceJSON)
	return nil
}
