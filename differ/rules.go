package differ

import (
	"github.com/erraggy/oastools/internal/severity"
)

// SubType constants for rule matching
const (
	subTypeDescription = "description"
	subTypeRequired    = "required"
	subTypeType        = "type"
	subTypeMediaType   = "mediaType"
)

// BreakingChangeRule configures how a specific change type is treated.
type BreakingChangeRule struct {
	// Severity overrides the default severity for this change type.
	// If nil, the default severity is used.
	Severity *Severity

	// Ignore completely ignores this change type (not included in results).
	Ignore bool
}

// BreakingRulesConfig configures which changes are considered breaking
// and their severity levels. Use this to customize breaking change detection
// based on your organization's API compatibility policies.
//
// Example:
//
//	rules := &differ.BreakingRulesConfig{
//	    Operation: &differ.OperationRules{
//	        OperationIDModified: &differ.BreakingChangeRule{
//	            Severity: differ.SeverityPtr(differ.SeverityInfo), // Not breaking for us
//	        },
//	    },
//	    Server: &differ.ServerRules{
//	        Removed: &differ.BreakingChangeRule{Ignore: true}, // We handle this differently
//	    },
//	}
//	d := differ.New()
//	d.BreakingRules = rules
//
// Not every rule is applied yet. The rules that take effect are each group's
// Added and Removed, Operation.OperationIDModified and Extension.Modified; the
// others match no change. An Added or Removed rule applies to every change of
// that type in its group, so Schema.Removed also covers removed properties, enum
// values and required list entries. Enum changes are in the schema group wherever
// they stand, a parameter's included.
type BreakingRulesConfig struct {
	// Operation configures rules for operation-level changes
	Operation *OperationRules

	// Parameter configures rules for parameter changes
	Parameter *ParameterRules

	// RequestBody configures rules for request body changes
	RequestBody *RequestBodyRules

	// Response configures rules for response changes
	Response *ResponseRules

	// Schema configures rules for schema changes
	Schema *SchemaRules

	// Security configures rules for security scheme changes
	Security *SecurityRules

	// Server configures rules for server changes
	Server *ServerRules

	// Endpoint configures rules for endpoint (path) changes
	Endpoint *EndpointRules

	// Info configures rules for info object changes
	Info *InfoRules

	// Extension configures rules for extension (x-*) changes
	Extension *ExtensionRules
}

// OperationRules configures rules for HTTP operation changes.
type OperationRules struct {
	// Removed configures the rule for when an operation is removed.
	// Default: SeverityError
	Removed *BreakingChangeRule

	// OperationIDModified configures the rule for operationId changes.
	// Default: SeverityWarning
	OperationIDModified *BreakingChangeRule

	// SummaryModified configures the rule for summary changes.
	// The differ does not report this change yet, so the rule has no effect.
	SummaryModified *BreakingChangeRule

	// DescriptionModified configures the rule for description changes.
	// The differ does not report this change yet, so the rule has no effect.
	DescriptionModified *BreakingChangeRule

	// DeprecatedModified configures the rule for deprecated flag changes.
	// Default: SeverityWarning (deprecated) / SeverityInfo (no longer deprecated)
	DeprecatedModified *BreakingChangeRule

	// TagsModified configures the rule for operation tags changes.
	// The differ does not report this change yet, so the rule has no effect.
	TagsModified *BreakingChangeRule

	// Added configures the rule for when an operation is added.
	// Default: SeverityInfo
	Added *BreakingChangeRule
}

// ParameterRules configures rules for parameter changes. The defaults are those
// outside webhooks and callbacks, where the client answers the request instead of
// making it, so that for example a parameter becoming required is SeverityInfo.
type ParameterRules struct {
	// Removed configures the rule for when a parameter is removed.
	// Default: SeverityError, for an optional one too
	// A reusable parameter definition removed: SeverityWarning
	Removed *BreakingChangeRule

	// Added configures the rule for when a parameter is added.
	// Default: SeverityError (required) / SeverityInfo (optional)
	// A reusable parameter definition added: SeverityInfo
	Added *BreakingChangeRule

	// RequiredChanged configures the rule for required field changes.
	// Default: SeverityError (false→true) / SeverityInfo (true→false)
	RequiredChanged *BreakingChangeRule

	// TypeChanged configures the rule for type changes.
	// Default: SeverityError, or SeverityWarning for an OAS 2.0 integer to number change
	TypeChanged *BreakingChangeRule

	// FormatChanged configures the rule for format changes.
	// Default: SeverityError, or SeverityWarning for one removed or widened (int32 to int64)
	FormatChanged *BreakingChangeRule

	// StyleChanged configures the rule for style changes.
	// The differ does not report this change yet, so the rule has no effect.
	StyleChanged *BreakingChangeRule

	// SchemaChanged configures the rule for schema changes.
	// Default: varies by schema change
	SchemaChanged *BreakingChangeRule

	// DescriptionModified configures the rule for description changes.
	// The differ does not report this change yet, so the rule has no effect.
	DescriptionModified *BreakingChangeRule
}

// RequestBodyRules configures rules for request body changes. The defaults are
// those outside webhooks and callbacks, as for [ParameterRules].
type RequestBodyRules struct {
	// Removed configures the rule for when a request body is removed.
	// Default: SeverityError, for an optional one too
	// A reusable request body definition removed: SeverityWarning
	Removed *BreakingChangeRule

	// Added configures the rule for when a request body is added.
	// Default: SeverityError (required) / SeverityInfo (optional)
	// A reusable request body definition added: SeverityInfo
	Added *BreakingChangeRule

	// RequiredChanged configures the rule for required field changes.
	// Default: SeverityError (false→true) / SeverityInfo (true→false)
	RequiredChanged *BreakingChangeRule

	// MediaTypeRemoved configures the rule for when a media type is removed.
	// Default: SeverityError
	MediaTypeRemoved *BreakingChangeRule

	// MediaTypeAdded configures the rule for when a media type is added.
	// Default: SeverityInfo
	MediaTypeAdded *BreakingChangeRule

	// SchemaChanged configures the rule for schema changes.
	// Default: varies by schema change
	SchemaChanged *BreakingChangeRule
}

// ResponseRules configures rules for response changes. The defaults are those
// outside webhooks and callbacks, as for [ParameterRules].
type ResponseRules struct {
	// Removed configures the rule for when a response is removed.
	// Default: SeverityError (success codes) / SeverityWarning (error codes)
	// A reusable response, header or link definition removed: SeverityWarning
	Removed *BreakingChangeRule

	// Added configures the rule for when a response is added.
	// Default: SeverityWarning (error codes) / SeverityInfo (others)
	// A reusable response, header or link definition added: SeverityInfo
	Added *BreakingChangeRule

	// DescriptionModified configures the rule for description changes.
	// Default: SeverityInfo
	DescriptionModified *BreakingChangeRule

	// MediaTypeRemoved configures the rule for when a media type is removed.
	// Default: SeverityError
	MediaTypeRemoved *BreakingChangeRule

	// MediaTypeAdded configures the rule for when a media type is added.
	// Default: SeverityInfo
	MediaTypeAdded *BreakingChangeRule

	// HeaderRemoved configures the rule for when a header is removed.
	// Default: SeverityError, for an optional header too
	HeaderRemoved *BreakingChangeRule

	// HeaderAdded configures the rule for when a header is added.
	// Default: SeverityInfo
	HeaderAdded *BreakingChangeRule

	// SchemaChanged configures the rule for schema changes.
	// Default: varies by schema change
	SchemaChanged *BreakingChangeRule
}

// SchemaRules configures rules for schema changes.
//
// A schema used both in requests and in responses, or in neither, gets the more
// severe of the two defaults. In a webhook or a callback the two are swapped.
type SchemaRules struct {
	// Removed configures the rule for when a schema is removed.
	// Default: SeverityError
	Removed *BreakingChangeRule

	// Added configures the rule for when a schema is added.
	// Default: SeverityInfo
	Added *BreakingChangeRule

	// TypeChanged configures the rule for type changes.
	// Default: SeverityError, or SeverityWarning if the type only widened for a sent value or only narrowed for a received one
	TypeChanged *BreakingChangeRule

	// FormatChanged configures the rule for format changes.
	// Default: SeverityError, or SeverityWarning for one removed or widened (int32 to int64) in a request
	// and for one added or narrowed in a response
	FormatChanged *BreakingChangeRule

	// RequiredAdded configures the rule for when an entry is added to a schema's required list.
	// Default: SeverityError in a request, SeverityInfo in a response
	RequiredAdded *BreakingChangeRule

	// RequiredRemoved configures the rule for when an entry is removed from a schema's required list.
	// Default: SeverityInfo in a request, SeverityError in a response
	RequiredRemoved *BreakingChangeRule

	// PropertyRemoved configures the rule for when a property is removed.
	// Default: SeverityWarning, or SeverityError for a required one in a response.
	// SeverityError in a response whose schema writes additionalProperties and takes more under that name,
	// and in a request whose schema can no longer hold it (additionalProperties: false)
	PropertyRemoved *BreakingChangeRule

	// PropertyAdded configures the rule for when a property is added.
	// Default: SeverityInfo, or SeverityWarning for one newly required in a request.
	// SeverityError in a request whose schema wrote additionalProperties and took more under that name,
	// and in a response whose schema could not hold it (additionalProperties: false)
	PropertyAdded *BreakingChangeRule

	// EnumValueRemoved configures the rule for when an enum value is removed.
	// Default: SeverityError in a request, SeverityInfo in a response
	EnumValueRemoved *BreakingChangeRule

	// EnumValueAdded configures the rule for when an enum value is added.
	// Default: SeverityInfo in a request, SeverityError in a response
	EnumValueAdded *BreakingChangeRule

	// MaximumDecreased configures the rule for when maximum is decreased.
	// Default: SeverityError in a request, SeverityWarning in a response
	MaximumDecreased *BreakingChangeRule

	// MinimumIncreased configures the rule for when minimum is increased.
	// Default: SeverityError in a request, SeverityWarning in a response
	MinimumIncreased *BreakingChangeRule

	// MaxLengthDecreased configures the rule for when maxLength is decreased.
	// Default: SeverityError in a request, SeverityWarning in a response
	MaxLengthDecreased *BreakingChangeRule

	// MinLengthIncreased configures the rule for when minLength is increased.
	// Default: SeverityError in a request, SeverityWarning in a response
	MinLengthIncreased *BreakingChangeRule

	// PatternChanged configures the rule for when pattern is changed.
	// Default: SeverityError, or SeverityWarning for one added in a response or removed in a request
	PatternChanged *BreakingChangeRule

	// NullableRemoved configures the rule for when nullable is removed.
	// Default: SeverityError in a request, SeverityWarning in a response
	NullableRemoved *BreakingChangeRule

	// NullableAdded configures the rule for when nullable is added.
	// Default: SeverityWarning in a request, SeverityError in a response
	NullableAdded *BreakingChangeRule

	// AdditionalPropertiesChanged configures the rule for additionalProperties changes.
	// Default: SeverityError when a request accepts less or a response accepts more; otherwise depends on the change
	AdditionalPropertiesChanged *BreakingChangeRule

	// DescriptionModified configures the rule for description changes.
	// Default: SeverityInfo
	DescriptionModified *BreakingChangeRule
}

// SecurityRules configures rules for security scheme changes.
type SecurityRules struct {
	// Removed configures the rule for when a security scheme is removed.
	// Default: SeverityError
	Removed *BreakingChangeRule

	// Added configures the rule for when a security scheme is added.
	// Default: SeverityWarning
	Added *BreakingChangeRule

	// TypeChanged configures the rule for type changes.
	// Default: SeverityError
	TypeChanged *BreakingChangeRule

	// ScopeRemoved configures the rule for when a scope is removed.
	// The differ does not report this change yet, so the rule has no effect.
	ScopeRemoved *BreakingChangeRule

	// ScopeAdded configures the rule for when a scope is added.
	// The differ does not report this change yet, so the rule has no effect.
	ScopeAdded *BreakingChangeRule
}

// ServerRules configures rules for server changes.
type ServerRules struct {
	// Removed configures the rule for when a server is removed.
	// Default: SeverityWarning
	Removed *BreakingChangeRule

	// Added configures the rule for when a server is added.
	// Default: SeverityInfo
	Added *BreakingChangeRule

	// DescriptionModified configures the rule for description changes.
	// Default: SeverityInfo
	DescriptionModified *BreakingChangeRule

	// VariableChanged configures the rule for server variable changes.
	// The differ does not report this change yet, so the rule has no effect.
	VariableChanged *BreakingChangeRule
}

// EndpointRules configures rules for endpoint (path) changes.
type EndpointRules struct {
	// Removed configures the rule for when an endpoint is removed.
	// Default: SeverityCritical
	// A webhook removed: SeverityError; a reusable path item definition removed: SeverityWarning
	Removed *BreakingChangeRule

	// Added configures the rule for when an endpoint is added.
	// Default: SeverityInfo
	Added *BreakingChangeRule

	// DescriptionModified configures the rule for description changes.
	// The differ does not report this change yet, so the rule has no effect.
	DescriptionModified *BreakingChangeRule
}

// InfoRules configures rules for info object changes.
type InfoRules struct {
	// TitleModified configures the rule for title changes.
	// Default: SeverityInfo
	TitleModified *BreakingChangeRule

	// VersionModified configures the rule for version changes.
	// Default: SeverityInfo
	VersionModified *BreakingChangeRule

	// DescriptionModified configures the rule for description changes.
	// Default: SeverityInfo
	DescriptionModified *BreakingChangeRule
}

// ExtensionRules configures rules for specification extension (x-*) changes.
type ExtensionRules struct {
	// Removed configures the rule for when an extension is removed.
	// Default: SeverityInfo
	Removed *BreakingChangeRule

	// Added configures the rule for when an extension is added.
	// Default: SeverityInfo
	Added *BreakingChangeRule

	// Modified configures the rule for when an extension is modified.
	// Default: SeverityInfo
	Modified *BreakingChangeRule
}

// SeverityPtr is a helper function to create a pointer to a Severity value.
// This is useful when configuring BreakingChangeRule.Severity.
func SeverityPtr(s Severity) *Severity {
	return &s
}

// RuleKey identifies a specific change type for rule lookup.
type RuleKey struct {
	Category   ChangeCategory
	ChangeType ChangeType
	SubType    string // Additional context (e.g., "operationId", "required")
}

// getRule looks up the rule for a specific change type.
// Returns nil if no rule is configured (use default behavior).
func (c *BreakingRulesConfig) getRule(key RuleKey) *BreakingChangeRule {
	if c == nil {
		return nil
	}

	switch key.Category {
	case CategoryOperation:
		return c.getOperationRule(key)
	case CategoryParameter:
		return c.getParameterRule(key)
	case CategoryRequestBody:
		return c.getRequestBodyRule(key)
	case CategoryResponse:
		return c.getResponseRule(key)
	case CategorySchema:
		return c.getSchemaRule(key)
	case CategorySecurity:
		return c.getSecurityRule(key)
	case CategoryServer:
		return c.getServerRule(key)
	case CategoryEndpoint:
		return c.getEndpointRule(key)
	case CategoryInfo:
		return c.getInfoRule(key)
	case CategoryExtension:
		return c.getExtensionRule(key)
	}
	return nil
}

func (c *BreakingRulesConfig) getOperationRule(key RuleKey) *BreakingChangeRule {
	if c.Operation == nil {
		return nil
	}
	switch key.ChangeType {
	case ChangeTypeRemoved:
		return c.Operation.Removed
	case ChangeTypeAdded:
		return c.Operation.Added
	case ChangeTypeModified:
		switch key.SubType {
		case "operationId":
			return c.Operation.OperationIDModified
		case "summary":
			return c.Operation.SummaryModified
		case subTypeDescription:
			return c.Operation.DescriptionModified
		case "deprecated":
			return c.Operation.DeprecatedModified
		case "tags":
			return c.Operation.TagsModified
		}
	}
	return nil
}

func (c *BreakingRulesConfig) getParameterRule(key RuleKey) *BreakingChangeRule {
	if c.Parameter == nil {
		return nil
	}
	switch key.ChangeType {
	case ChangeTypeRemoved:
		return c.Parameter.Removed
	case ChangeTypeAdded:
		return c.Parameter.Added
	case ChangeTypeModified:
		switch key.SubType {
		case subTypeRequired:
			return c.Parameter.RequiredChanged
		case subTypeType:
			return c.Parameter.TypeChanged
		case "format":
			return c.Parameter.FormatChanged
		case "style":
			return c.Parameter.StyleChanged
		case string(CategorySchema):
			return c.Parameter.SchemaChanged
		case subTypeDescription:
			return c.Parameter.DescriptionModified
		}
	}
	return nil
}

func (c *BreakingRulesConfig) getRequestBodyRule(key RuleKey) *BreakingChangeRule {
	if c.RequestBody == nil {
		return nil
	}
	switch key.ChangeType {
	case ChangeTypeRemoved:
		if key.SubType == subTypeMediaType {
			return c.RequestBody.MediaTypeRemoved
		}
		return c.RequestBody.Removed
	case ChangeTypeAdded:
		if key.SubType == subTypeMediaType {
			return c.RequestBody.MediaTypeAdded
		}
		return c.RequestBody.Added
	case ChangeTypeModified:
		switch key.SubType {
		case subTypeRequired:
			return c.RequestBody.RequiredChanged
		case string(CategorySchema):
			return c.RequestBody.SchemaChanged
		}
	}
	return nil
}

func (c *BreakingRulesConfig) getResponseRule(key RuleKey) *BreakingChangeRule {
	if c.Response == nil {
		return nil
	}
	switch key.ChangeType {
	case ChangeTypeRemoved:
		switch key.SubType {
		case subTypeMediaType:
			return c.Response.MediaTypeRemoved
		case "header":
			return c.Response.HeaderRemoved
		default:
			return c.Response.Removed
		}
	case ChangeTypeAdded:
		switch key.SubType {
		case subTypeMediaType:
			return c.Response.MediaTypeAdded
		case "header":
			return c.Response.HeaderAdded
		default:
			return c.Response.Added
		}
	case ChangeTypeModified:
		switch key.SubType {
		case subTypeDescription:
			return c.Response.DescriptionModified
		case string(CategorySchema):
			return c.Response.SchemaChanged
		}
	}
	return nil
}

func (c *BreakingRulesConfig) getSchemaRule(key RuleKey) *BreakingChangeRule {
	if c.Schema == nil {
		return nil
	}
	switch key.ChangeType {
	case ChangeTypeRemoved:
		switch key.SubType {
		case "property":
			return c.Schema.PropertyRemoved
		case subTypeRequired:
			return c.Schema.RequiredRemoved
		case "enum":
			return c.Schema.EnumValueRemoved
		case "nullable":
			return c.Schema.NullableRemoved
		default:
			return c.Schema.Removed
		}
	case ChangeTypeAdded:
		switch key.SubType {
		case "property":
			return c.Schema.PropertyAdded
		case subTypeRequired:
			return c.Schema.RequiredAdded
		case "enum":
			return c.Schema.EnumValueAdded
		case "nullable":
			return c.Schema.NullableAdded
		default:
			return c.Schema.Added
		}
	case ChangeTypeModified:
		switch key.SubType {
		case subTypeType:
			return c.Schema.TypeChanged
		case "format":
			return c.Schema.FormatChanged
		case "pattern":
			return c.Schema.PatternChanged
		case "maximum":
			return c.Schema.MaximumDecreased
		case "minimum":
			return c.Schema.MinimumIncreased
		case "maxLength":
			return c.Schema.MaxLengthDecreased
		case "minLength":
			return c.Schema.MinLengthIncreased
		case "additionalProperties":
			return c.Schema.AdditionalPropertiesChanged
		case subTypeDescription:
			return c.Schema.DescriptionModified
		}
	}
	return nil
}

func (c *BreakingRulesConfig) getSecurityRule(key RuleKey) *BreakingChangeRule {
	if c.Security == nil {
		return nil
	}
	switch key.ChangeType {
	case ChangeTypeRemoved:
		if key.SubType == "scope" {
			return c.Security.ScopeRemoved
		}
		return c.Security.Removed
	case ChangeTypeAdded:
		if key.SubType == "scope" {
			return c.Security.ScopeAdded
		}
		return c.Security.Added
	case ChangeTypeModified:
		if key.SubType == subTypeType {
			return c.Security.TypeChanged
		}
	}
	return nil
}

func (c *BreakingRulesConfig) getServerRule(key RuleKey) *BreakingChangeRule {
	if c.Server == nil {
		return nil
	}
	switch key.ChangeType {
	case ChangeTypeRemoved:
		return c.Server.Removed
	case ChangeTypeAdded:
		return c.Server.Added
	case ChangeTypeModified:
		switch key.SubType {
		case subTypeDescription:
			return c.Server.DescriptionModified
		case "variable":
			return c.Server.VariableChanged
		}
	}
	return nil
}

func (c *BreakingRulesConfig) getEndpointRule(key RuleKey) *BreakingChangeRule {
	if c.Endpoint == nil {
		return nil
	}
	switch key.ChangeType {
	case ChangeTypeRemoved:
		return c.Endpoint.Removed
	case ChangeTypeAdded:
		return c.Endpoint.Added
	case ChangeTypeModified:
		if key.SubType == subTypeDescription {
			return c.Endpoint.DescriptionModified
		}
	}
	return nil
}

func (c *BreakingRulesConfig) getInfoRule(key RuleKey) *BreakingChangeRule {
	if c.Info == nil {
		return nil
	}
	if key.ChangeType == ChangeTypeModified {
		switch key.SubType {
		case "title":
			return c.Info.TitleModified
		case "version":
			return c.Info.VersionModified
		case subTypeDescription:
			return c.Info.DescriptionModified
		}
	}
	return nil
}

func (c *BreakingRulesConfig) getExtensionRule(key RuleKey) *BreakingChangeRule {
	if c.Extension == nil {
		return nil
	}
	switch key.ChangeType {
	case ChangeTypeRemoved:
		return c.Extension.Removed
	case ChangeTypeAdded:
		return c.Extension.Added
	case ChangeTypeModified:
		return c.Extension.Modified
	}
	return nil
}

// ApplyRule applies a rule to the given default severity.
// Returns the (possibly overridden) severity and whether to ignore the change.
func (r *BreakingChangeRule) ApplyRule(defaultSeverity Severity) (Severity, bool) {
	if r == nil {
		return defaultSeverity, false
	}
	if r.Ignore {
		return 0, true
	}
	if r.Severity != nil {
		return *r.Severity, false
	}
	return defaultSeverity, false
}

// DefaultRules returns a BreakingRulesConfig with all default behaviors.
// This is equivalent to not setting any rules.
func DefaultRules() *BreakingRulesConfig {
	return &BreakingRulesConfig{}
}

// StrictRules returns a BreakingRulesConfig that treats more changes as breaking.
// This elevates many warnings to errors.
//
// Of these overrides only Operation.OperationIDModified, Security.Added and
// Server.Removed currently take effect (see BreakingRulesConfig).
func StrictRules() *BreakingRulesConfig {
	return &BreakingRulesConfig{
		Operation: &OperationRules{
			OperationIDModified: &BreakingChangeRule{Severity: SeverityPtr(severity.SeverityError)},
		},
		Parameter: &ParameterRules{
			FormatChanged: &BreakingChangeRule{Severity: SeverityPtr(severity.SeverityError)},
			StyleChanged:  &BreakingChangeRule{Severity: SeverityPtr(severity.SeverityError)},
		},
		Schema: &SchemaRules{
			FormatChanged:      &BreakingChangeRule{Severity: SeverityPtr(severity.SeverityError)},
			PatternChanged:     &BreakingChangeRule{Severity: SeverityPtr(severity.SeverityError)},
			PropertyRemoved:    &BreakingChangeRule{Severity: SeverityPtr(severity.SeverityError)},
			MinLengthIncreased: &BreakingChangeRule{Severity: SeverityPtr(severity.SeverityError)},
		},
		Security: &SecurityRules{
			Added:        &BreakingChangeRule{Severity: SeverityPtr(severity.SeverityError)},
			ScopeRemoved: &BreakingChangeRule{Severity: SeverityPtr(severity.SeverityError)},
		},
		Server: &ServerRules{
			Removed:         &BreakingChangeRule{Severity: SeverityPtr(severity.SeverityError)},
			VariableChanged: &BreakingChangeRule{Severity: SeverityPtr(severity.SeverityError)},
		},
	}
}

// LenientRules returns a BreakingRulesConfig that treats fewer changes as breaking.
// This downgrades many errors to warnings.
//
// Of these overrides only Security.Removed currently takes effect (see
// BreakingRulesConfig).
func LenientRules() *BreakingRulesConfig {
	return &BreakingRulesConfig{
		Schema: &SchemaRules{
			EnumValueRemoved: &BreakingChangeRule{Severity: SeverityPtr(severity.SeverityWarning)},
			RequiredAdded:    &BreakingChangeRule{Severity: SeverityPtr(severity.SeverityWarning)},
		},
		Security: &SecurityRules{
			Removed: &BreakingChangeRule{Severity: SeverityPtr(severity.SeverityWarning)},
		},
		Parameter: &ParameterRules{
			RequiredChanged: &BreakingChangeRule{Severity: SeverityPtr(severity.SeverityWarning)},
		},
	}
}
