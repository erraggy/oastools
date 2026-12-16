package parser

import (
	"encoding/json"

	"github.com/erraggy/oastools/parser/internal/jsonhelpers"
)

// MarshalJSON implements custom JSON marshaling for SecurityScheme.
// This is required to flatten Extra fields (specification extensions like x-*)
// into the top-level JSON object, as Go's encoding/json doesn't support
// inline maps like yaml:",inline".
func (ss *SecurityScheme) MarshalJSON() ([]byte, error) {
	if ss == nil {
		return []byte("null"), nil
	}
	// Fast path: no Extra fields, use standard marshaling
	if len(ss.Extra) == 0 {
		type Alias SecurityScheme
		return marshalToJSON((*Alias)(ss))
	}

	// Build map directly to avoid double-marshal pattern
	m := make(map[string]any, 11+len(ss.Extra))

	// Add known fields (omit zero values to match json:",omitempty" behavior)
	if ss.Ref != "" {
		m[jsonKeyRef] = ss.Ref
	}
	// Type is required, always include
	m[jsonKeyType] = ss.Type
	if ss.Description != "" {
		m[jsonKeyDescription] = ss.Description
	}
	if ss.Name != "" {
		m[jsonKeyName] = ss.Name
	}
	if ss.In != "" {
		m["in"] = ss.In
	}
	if ss.Scheme != "" {
		m["scheme"] = ss.Scheme
	}
	if ss.BearerFormat != "" {
		m["bearerFormat"] = ss.BearerFormat
	}
	if ss.Flows != nil {
		m["flows"] = ss.Flows
	}
	if ss.Flow != "" {
		m["flow"] = ss.Flow
	}
	if ss.AuthorizationURL != "" {
		m["authorizationUrl"] = ss.AuthorizationURL
	}
	if ss.TokenURL != "" {
		m["tokenUrl"] = ss.TokenURL
	}
	if ss.Scopes != nil {
		m["scopes"] = ss.Scopes
	}
	if ss.OpenIDConnectURL != "" {
		m["openIdConnectUrl"] = ss.OpenIDConnectURL
	}
	if ss.Deprecated {
		m["deprecated"] = ss.Deprecated
	}
	if ss.OAuth2MetadataURL != "" {
		m["oauth2MetadataUrl"] = ss.OAuth2MetadataURL
	}

	// Add every key the type has no field for
	for k, v := range ss.Extra {
		m[k] = v
	}

	return marshalToJSON(m)
}

// UnmarshalJSON implements custom JSON unmarshaling for SecurityScheme.
// This keeps each key the type has no field for, an extension or any other, in
// the Extra map.
func (ss *SecurityScheme) UnmarshalJSON(data []byte) error {
	type Alias SecurityScheme
	if err := json.Unmarshal(data, (*Alias)(ss)); err != nil {
		return err
	}
	ss.Extra = jsonhelpers.ExtractUndeclared(data, declaresSecuritySchemeJSON)
	return nil
}

// MarshalJSON implements custom JSON marshaling for OAuthFlows.
// This is required to flatten Extra fields (specification extensions like x-*)
// into the top-level JSON object, as Go's encoding/json doesn't support
// inline maps like yaml:",inline".
func (of *OAuthFlows) MarshalJSON() ([]byte, error) {
	if of == nil {
		return []byte("null"), nil
	}
	// Fast path: no Extra fields, use standard marshaling
	if len(of.Extra) == 0 {
		type Alias OAuthFlows
		return marshalToJSON((*Alias)(of))
	}

	// Build map directly to avoid double-marshal pattern
	m := make(map[string]any, 4+len(of.Extra))

	// Add known fields (omit zero values to match json:",omitempty" behavior)
	if of.Implicit != nil {
		m["implicit"] = of.Implicit
	}
	if of.Password != nil {
		m["password"] = of.Password
	}
	if of.ClientCredentials != nil {
		m["clientCredentials"] = of.ClientCredentials
	}
	if of.AuthorizationCode != nil {
		m["authorizationCode"] = of.AuthorizationCode
	}
	if of.DeviceAuthorization != nil {
		m["deviceAuthorization"] = of.DeviceAuthorization
	}

	// Add every key the type has no field for
	for k, v := range of.Extra {
		m[k] = v
	}

	return marshalToJSON(m)
}

// UnmarshalJSON implements custom JSON unmarshaling for OAuthFlows.
// This keeps each key the type has no field for, an extension or any other, in
// the Extra map.
func (of *OAuthFlows) UnmarshalJSON(data []byte) error {
	type Alias OAuthFlows
	if err := json.Unmarshal(data, (*Alias)(of)); err != nil {
		return err
	}
	of.Extra = jsonhelpers.ExtractUndeclared(data, declaresOAuthFlowsJSON)
	return nil
}

// MarshalJSON implements custom JSON marshaling for OAuthFlow.
// This is required to flatten Extra fields (specification extensions like x-*)
// into the top-level JSON object, as Go's encoding/json doesn't support
// inline maps like yaml:",inline".
func (of *OAuthFlow) MarshalJSON() ([]byte, error) {
	if of == nil {
		return []byte("null"), nil
	}
	// Fast path: no Extra fields, use standard marshaling
	if len(of.Extra) == 0 {
		type Alias OAuthFlow
		return marshalToJSON((*Alias)(of))
	}

	// Build map directly to avoid double-marshal pattern
	m := make(map[string]any, 4+len(of.Extra))

	// Add known fields (omit zero values to match json:",omitempty" behavior)
	if of.AuthorizationURL != "" {
		m["authorizationUrl"] = of.AuthorizationURL
	}
	if of.TokenURL != "" {
		m["tokenUrl"] = of.TokenURL
	}
	if of.RefreshURL != "" {
		m["refreshUrl"] = of.RefreshURL
	}
	// Scopes is required, always include
	m["scopes"] = of.Scopes
	if of.DeviceAuthorizationURL != "" {
		m["deviceAuthorizationUrl"] = of.DeviceAuthorizationURL
	}

	// Add every key the type has no field for
	for k, v := range of.Extra {
		m[k] = v
	}

	return marshalToJSON(m)
}

// UnmarshalJSON implements custom JSON unmarshaling for OAuthFlow.
// This keeps each key the type has no field for, an extension or any other, in
// the Extra map.
func (of *OAuthFlow) UnmarshalJSON(data []byte) error {
	type Alias OAuthFlow
	if err := json.Unmarshal(data, (*Alias)(of)); err != nil {
		return err
	}
	of.Extra = jsonhelpers.ExtractUndeclared(data, declaresOAuthFlowJSON)
	return nil
}
